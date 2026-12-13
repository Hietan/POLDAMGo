package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// File provides random access to an indexed forest. Each comparison should own its
// handles; readers cache two pages and are not safe for concurrent use.
type File struct {
	file         fs.File
	src          io.ReaderAt
	size, count  int
	issues       uint64
	format       layout
	dir, records page
}

type page struct {
	start int
	buf   []byte
}

type slot struct {
	offset, size, count int
}

// Open validates the directory header but does not scan the forest.
func Open(path string) (*File, error) {
	file, err := os.DirFS(filepath.Dir(path)).Open(filepath.Base(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f := &File{file: file}
	if err = f.open(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, errors.Join(err, file.Close()))
	}
	return f, nil
}

func (f *File) open() error {
	info, err := f.file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < headerSize || info.Size() > math.MaxInt {
		return errors.New("invalid indexed forest size or file type")
	}
	f.size = int(info.Size())
	src, ok := f.file.(io.ReaderAt)
	if !ok {
		return errors.New("indexed tree requires random access")
	}
	f.src = src
	var header [headerSize]byte
	if _, err = src.ReadAt(header[:], 0); err != nil {
		return err
	}
	return f.parseHeader(header[:])
}

func (f *File) parseHeader(header []byte) error {
	format, ok := identify(string(header[:8]))
	if !ok || !valid(header, 0) {
		return errors.New("invalid indexed tree header or checksum")
	}
	count := readInt(header[8:])
	f.issues = binary.LittleEndian.Uint64(header[16:])
	if readInt(header[24:]) != f.size || count <= 0 ||
		count > f.size/(slotSize+format.minSize()) {
		return errors.New("invalid indexed tree length or node count")
	}
	f.format = format
	f.count = count
	return nil
}

// Close releases the underlying file descriptor.
func (f *File) Close() error {
	f.src = nil
	return f.file.Close()
}

// Version identifies the Merkle hash semantics.
func (f *File) Version() string { return f.format.version }

// Issues returns the number of recorded build diagnostics.
func (f *File) Issues() uint64 { return f.issues }

// Len returns the number of invocations.
func (f *File) Len() int { return f.count }

// read returns a short-lived window that is valid until the next read on p.
func (f *File) read(p *page, offset, size int) ([]byte, error) {
	if f.src == nil {
		return nil, fs.ErrClosed
	}
	if size <= 0 || size > maxSize || offset < 0 || offset > f.size-size {
		return nil, errors.New("indexed tree read out of bounds")
	}
	if offset >= p.start && offset+size <= p.start+len(p.buf) {
		i := offset - p.start
		return p.buf[i : i+size], nil
	}
	length := min(max(size, pageSize), f.size-offset)
	if cap(p.buf) < length {
		p.buf = make([]byte, length)
	}
	p.buf = p.buf[:length]
	p.start = offset
	if _, err := f.src.ReadAt(p.buf, int64(offset)); err != nil {
		p.buf = nil
		return nil, err
	}
	return p.buf[:size], nil
}

func (f *File) lookup(id int) (slot, error) {
	if id < 0 || id > f.count {
		return slot{}, fmt.Errorf("invalid node ID %d", id)
	}
	raw, err := f.read(&f.dir, headerSize+id*slotSize, slotSize)
	if err != nil {
		return slot{}, err
	}
	if !valid(raw, id) {
		return slot{}, fmt.Errorf("corrupt directory at node %d", id)
	}
	offset := readInt(raw)
	size := readInt(raw[8:])
	count := readInt(raw[16:])
	if offset < headerSize+slotSize*(f.count+1) || size > maxSize || count < 0 ||
		count > f.count-id {
		return slot{}, fmt.Errorf("invalid directory bounds at node %d", id)
	}
	s := slot{offset, size, count}
	if !s.fits(id, f.size, f.format.minSize()) {
		return slot{}, fmt.Errorf("invalid record extent at node %d", id)
	}
	return s, nil
}

func (s slot) fits(id, size, minSize int) bool {
	if id == 0 && (s.size != 0 || s.count == 0) {
		return false
	}
	if id > 0 && s.size < minSize {
		return false
	}
	length := s.size
	if s.count > 0 {
		length += 8*s.count + checksum
	}
	return length <= size-s.offset
}

// Node reads just the requested invocation, without loading any of its children.
func (f *File) Node(id int) (tree.Node, error) {
	if id <= 0 {
		return tree.Node{}, fmt.Errorf("invalid node ID %d", id)
	}
	s, err := f.lookup(id)
	if err != nil {
		return tree.Node{}, err
	}
	raw, err := f.read(&f.records, s.offset, s.size)
	if err != nil {
		return tree.Node{}, err
	}
	return f.format.decode(raw, id)
}

// Children returns ordered child IDs. Parent zero is the virtual forest root.
func (f *File) Children(parent int) ([]int, error) {
	s, err := f.lookup(parent)
	if err != nil || s.count == 0 {
		return []int{}, err
	}
	pos := s.offset + s.size
	sum := seed(parent)
	ids := make([]int, 0, min(s.count, 1<<20))
	last := parent
	for len(ids) < s.count {
		length := min(pageSize, (s.count-len(ids))*8)
		raw, readErr := f.read(&f.records, pos, length)
		if readErr != nil {
			return nil, readErr
		}
		sum = crc32.Update(sum, crc32.IEEETable, raw)
		for i := 0; i < length; i += 8 {
			id := readInt(raw[i:])
			if id <= last || id > f.count {
				return nil, fmt.Errorf("invalid child ID at parent %d", parent)
			}
			last = id
			ids = append(ids, last)
		}
		pos += length
	}
	raw, err := f.read(&f.records, pos, checksum)
	if err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint32(raw) != sum {
		return nil, fmt.Errorf("corrupt child list at parent %d", parent)
	}
	return ids, nil
}

// IsIndexed recognizes PDM2, PDC1 and PDH1 independently of filename extensions, including
// files written via the stdout pipe or an explicit format override.
func IsIndexed(path string) (bool, error) {
	f, err := os.DirFS(filepath.Dir(path)).Open(filepath.Base(path))
	if err != nil {
		return false, err
	}
	var prefix [len(magic)]byte
	_, err = io.ReadFull(f, prefix[:])
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	if string(prefix[:4]) == "PDD1" {
		err = errors.Join(err, errors.New("saved comparison, use poldam view DIFF.pdm"))
	}
	_, ok := identify(string(prefix[:]))
	return ok, errors.Join(err, f.Close())
}
