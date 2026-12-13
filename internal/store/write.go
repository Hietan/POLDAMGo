package store

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"slices"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// adjacency groups child IDs by parent without a separate slice per invocation.
type adjacency struct {
	offsets, ids []int
	size         int
	format       layout
}

func group(f *tree.Forest) (adjacency, error) {
	var a adjacency
	for _, l := range layouts {
		if l.version == f.Version {
			a.format = l
			break
		}
	}
	if a.format.width == 0 {
		return a, fmt.Errorf("cannot index forest version %q", f.Version)
	}
	count := len(f.Nodes)
	a.offsets, a.ids = make([]int, count+2), make([]int, count)
	a.size = headerSize + slotSize*(count+1)
	if err := a.count(f); err != nil {
		return a, err
	}
	for i := 1; i < len(a.offsets); i++ {
		a.offsets[i] += a.offsets[i-1]
	}
	// Walk backwards to reuse end positions as start positions.
	for i := count - 1; i >= 0; i-- {
		p := f.Nodes[i].Parent
		a.offsets[p]--
		a.ids[a.offsets[p]] = i + 1
	}
	if !slices.Equal(a.children(0), f.Roots) {
		return a, errors.New("roots do not match parent IDs")
	}
	return a, nil
}

func (a *adjacency) count(f *tree.Forest) error {
	for i := range f.Nodes {
		node := &f.Nodes[i]
		size := a.format.nodeSize(node)
		if node.ID != i+1 || node.Parent < 0 || node.Parent > i || size > maxSize {
			return fmt.Errorf("invalid ID, parent or size at node %d", i+1)
		}
		if node.Parent != 0 && f.Nodes[node.Parent-1].Thread != node.Thread {
			return fmt.Errorf("node %d crosses threads", node.ID)
		}
		if a.size > math.MaxInt-size-8-checksum {
			return errors.New("forest too large")
		}
		if a.offsets[node.Parent] == 0 {
			a.size += checksum
		}
		a.offsets[node.Parent]++
		a.size += size + 8
	}
	return nil
}

func (a *adjacency) children(id int) []int {
	return a.ids[a.offsets[id]:a.offsets[id+1]]
}

func (a *adjacency) index(w io.Writer, f *tree.Forest) error {
	var header [headerSize]byte
	if a.size < 0 {
		return errors.New("negative file size")
	}
	copy(header[:], a.format.magic)
	binary.LittleEndian.PutUint64(header[8:], uint64(len(f.Nodes)))
	binary.LittleEndian.PutUint64(header[16:], f.Issues)
	binary.LittleEndian.PutUint64(header[24:], uint64(a.size))
	seal(header[:], 0)
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	var raw [slotSize]byte
	offset := headerSize + slotSize*(len(f.Nodes)+1)
	for id := 0; id <= len(f.Nodes); id++ {
		size := 0
		if id != 0 {
			size = a.format.nodeSize(&f.Nodes[id-1])
		}
		count := len(a.children(id))
		entry := slot{offset, size, count}
		if err := entry.encode(raw[:], id); err != nil {
			return err
		}
		if _, err := w.Write(raw[:]); err != nil {
			return err
		}
		offset += size
		if count > 0 {
			offset += 8*count + checksum
		}
	}
	return nil
}

func (s slot) encode(data []byte, id int) error {
	if s.offset < 0 || s.size < 0 || s.count < 0 {
		return errors.New("invalid directory entry")
	}
	binary.LittleEndian.PutUint64(data, uint64(s.offset))
	binary.LittleEndian.PutUint64(data[8:], uint64(s.size))
	binary.LittleEndian.PutUint64(data[16:], uint64(s.count))
	seal(data, id)
	return nil
}

func writeIDs(w io.Writer, id int, ids []int, buf []byte) error {
	if len(ids) == 0 {
		return nil
	}
	sum := seed(id)
	for len(ids) > 0 {
		k := min(len(ids), len(buf)/8)
		for i, v := range ids[:k] {
			if v < 1 {
				return errors.New("invalid child ID")
			}
			binary.LittleEndian.PutUint64(buf[i*8:], uint64(v))
		}
		sum = crc32.Update(sum, crc32.IEEETable, buf[:k*8])
		if _, err := w.Write(buf[:k*8]); err != nil {
			return err
		}
		ids = ids[k:]
	}
	binary.LittleEndian.PutUint32(buf, sum)
	_, err := w.Write(buf[:checksum])
	return err
}

// Write serializes the forest in linear time using two extra integers per node.
// It doesn't seek or close the destination.
func Write(w io.Writer, f *tree.Forest) error {
	if f == nil || len(f.Nodes) == 0 {
		return errors.New("expected a non-empty forest")
	}
	a, err := group(f)
	if err != nil {
		return err
	}
	out := bufio.NewWriterSize(w, 64<<10)
	if err := a.index(out, f); err != nil {
		return err
	}
	return a.payload(out, f)
}

func (a *adjacency) payload(out *bufio.Writer, f *tree.Forest) error {
	scratch := make([]byte, pageSize)
	if err := writeIDs(out, 0, f.Roots, scratch); err != nil {
		return err
	}
	for i := range f.Nodes {
		n := &f.Nodes[i]
		size := a.format.nodeSize(n)
		if size > len(scratch) {
			scratch = make([]byte, size)
		}
		record := scratch[:size]
		clear(record)
		if err := a.format.encode(record, n); err != nil {
			return fmt.Errorf("node %d: %w", i+1, err)
		}
		if _, err := out.Write(record); err != nil {
			return err
		}
		if err := writeIDs(out, n.ID, a.children(n.ID), scratch); err != nil {
			return err
		}
	}
	return out.Flush()
}
