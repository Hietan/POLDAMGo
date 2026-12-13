// Package selogger reads SELogger omni and omnibinary traces.
package selogger

import (
	"bufio"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var shardName = regexp.MustCompile(`^log-(\d+)[.](txt|slg)$`)

type shard struct {
	index int
	path  string
}

func shards(dir string) ([]string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	parts := make([]shard, 0, len(files))
	var format string
	for _, file := range files {
		match := shardName.FindStringSubmatch(file.Name())
		if match == nil {
			continue
		}
		n, parseErr := strconv.Atoi(match[1])
		if parseErr != nil || n < 1 {
			return nil, fmt.Errorf("invalid SELogger shard %q", file.Name())
		}
		if format != "" && format != match[2] {
			return nil, fmt.Errorf("%s: mixed .txt and .slg logs; use a single trace format", dir)
		}
		format = match[2]
		parts = append(parts, shard{n, file.Name()})
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf(
			"%s: no log-NNNNN.txt or log-NNNNN.slg files; use SELogger format=omni or format=omnibinary",
			dir,
		)
	}
	return orderShards(dir, parts)
}

func orderShards(dir string, parts []shard) ([]string, error) {
	sort.Slice(parts, func(i, j int) bool { return parts[i].index < parts[j].index })
	paths := make([]string, len(parts))
	for i, p := range parts {
		if p.index != i+1 {
			return nil, fmt.Errorf(
				"%s: missing or duplicate log shard (expected %d, got %d)",
				dir,
				i+1,
				p.index,
			)
		}
		paths[i] = p.path
	}
	return paths, nil
}

// Read joins each record with its data location and visits it in sequence order.
// The memory used by the reader is independent of the number of runtime events.
func Read(dir string, visit func(Event) error) error {
	return read(dir, nil, visit)
}

func read(dir string, classes cppClasses, visit func(Event) error) error {
	paths, err := shards(dir)
	if err != nil {
		return err
	}
	meta, err := metadata(dir, classes)
	if err != nil {
		return err
	}
	fs := os.DirFS(dir)
	var next uint64
	for i, path := range paths {
		f, openErr := fs.Open(path)
		if openErr != nil {
			return fmt.Errorf("%s: %w", dir, openErr)
		}
		if filepath.Ext(path) == ".slg" {
			next, err = readBinary(f, meta, next, visit)
		} else {
			next, err = readText(f, meta, next, i == 0, visit)
		}
		closeErr := f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Join(dir, path), err)
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// The sequence number is continuous across shards, even when each repeats the header.
func readText(
	src io.Reader,
	meta map[int]Event,
	next uint64,
	first bool,
	visit func(Event) error,
) (uint64, error) {
	in := csv.NewReader(src)
	in.ReuseRecord = true
	fields, err := firstRecord(in)
	if errors.Is(err, io.EOF) {
		return 0, errors.New("empty log shard")
	}
	for err == nil {
		line, _ := in.FieldPos(0)
		event, parseErr := textEvent(fields, meta)
		if parseErr != nil {
			return 0, fmt.Errorf("line %d: %w", line, parseErr)
		}
		if !first && event.Seq != next {
			return 0, fmt.Errorf("line %d: expected Seqnum %d, got %d", line, next, event.Seq)
		}
		if visitErr := visit(event); visitErr != nil {
			return 0, fmt.Errorf("line %d: %w", line, visitErr)
		}
		first = false
		next = event.Seq + 1
		fields, err = in.Read()
	}
	if errors.Is(err, io.EOF) {
		return next, nil
	}
	return 0, err
}

func firstRecord(in *csv.Reader) ([]string, error) {
	const header = "Seqnum,DataId,ThreadId,Value"
	fields, err := in.Read()
	if err != nil {
		return nil, err
	}
	fields[0] = strings.TrimPrefix(fields[0], "\ufeff")
	if !strings.EqualFold(fields[0], "Seqnum") {
		return fields, nil
	}
	name := strings.Join(fields, ",")
	if !strings.EqualFold(name, header) && !strings.EqualFold(name, header+",Timestamp") {
		line, _ := in.FieldPos(0)
		return nil, fmt.Errorf("line %d: unsupported event header", line)
	}
	return in.Read()
}

func textEvent(fields []string, meta map[int]Event) (Event, error) {
	if len(fields) != 4 && len(fields) != 5 {
		return Event{}, errors.New("expected 4 or 5 columns")
	}
	seq, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return Event{}, fmt.Errorf("invalid Seqnum %q", fields[0])
	}
	id, err := strconv.Atoi(fields[1])
	if err != nil {
		return Event{}, fmt.Errorf("invalid DataID %q", fields[1])
	}
	event, ok := meta[id]
	if !ok {
		return Event{}, fmt.Errorf("unknown DataID %d", id)
	}
	event.Thread, err = strconv.ParseUint(fields[2], 10, 64)
	if err != nil {
		return Event{}, fmt.Errorf("invalid ThreadID %q", fields[2])
	}
	if fields[3] == "" {
		return Event{}, errors.New("missing Value")
	}
	if len(fields) == 5 {
		if _, tsErr := strconv.ParseInt(fields[4], 10, 64); tsErr != nil {
			return Event{}, fmt.Errorf("invalid Timestamp %q", fields[4])
		}
	}
	event.Seq, event.Value = seq, fields[3]
	return event, nil
}

// BinaryStreamLogger writes Big Endian (int DataID, int ThreadID, long Value).
// There is no sequence field, so number records across files from zero.
func readBinary(
	src io.Reader,
	meta map[int]Event,
	next uint64,
	visit func(Event) error,
) (uint64, error) {
	in := bufio.NewReader(src)
	var record [16]byte
	for i := 1; ; i++ {
		_, err := io.ReadFull(in, record[:])
		if errors.Is(err, io.EOF) {
			if i == 1 {
				return 0, errors.New("empty log shard")
			}
			return next, nil
		}
		if err != nil {
			return 0, fmt.Errorf("binary record %d: %w", i, err)
		}
		id := int(binary.BigEndian.Uint32(record[:4]))
		event, ok := meta[id]
		if !ok {
			return 0, fmt.Errorf("binary record %d: unknown DataID %d", i, id)
		}
		event.Thread = uint64(binary.BigEndian.Uint32(record[4:8]))
		event.Seq = next
		event.Value = binaryValue(record[8:], event.ValueDesc)
		if visitErr := visit(event); visitErr != nil {
			return 0, fmt.Errorf("binary record %d: %w", i, visitErr)
		}
		next++
	}
}

func binaryValue(raw []byte, desc string) string {
	bits := binary.BigEndian.Uint64(raw)
	switch desc {
	case "Z":
		return strconv.FormatBool(bits != 0)
	case "F":
		return strconv.FormatFloat(
			float64(math.Float32frombits(binary.BigEndian.Uint32(raw[4:]))),
			'g',
			-1,
			32,
		)
	case "D":
		return strconv.FormatFloat(math.Float64frombits(bits), 'g', -1, 64)
	default:
		// Java writes signed longs in two's complement, including Long.MIN_VALUE.
		if bits > math.MaxInt64 {
			return "-" + strconv.FormatUint(^bits+1, 10)
		}
		return strconv.FormatUint(bits, 10)
	}
}
