package selogger

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	methodIDColumn  = "MethodID"
	classNameColumn = "ClassName"
)

// Method identifies the enclosing Java method, including its JVM descriptor.
type Method struct {
	ID                      int
	Class, Name, Descriptor string
}

// Event joins a runtime record with its static data location.
type Event struct {
	Seq, Thread                        uint64
	DataID                             int
	Method                             Method
	Kind, Value, ValueDesc, Attributes string
	Line, Instruction                  int
	// Only ReadCPP populates these fields. Both depend solely on the DataID.
	CPPFlow, CPPParamType string
}

type row struct {
	cols   map[string]int
	fields []string
}

func (r row) get(name string) string {
	if i, ok := r.cols[name]; ok {
		return r.fields[i]
	}
	return ""
}

func (r row) id(name string) (int, error) {
	v := r.get(name)
	id, err := strconv.Atoi(v)
	if err != nil || id < 0 {
		return 0, fmt.Errorf("invalid %s %q", name, v)
	}
	return id, nil
}

func (r row) location(name string) (int, error) {
	if _, exists := r.cols[name]; !exists {
		return -1, nil
	}
	n, err := strconv.Atoi(r.get(name))
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q", name, r.get(name))
	}
	return n, nil
}

func (r row) method(id int) (Method, error) {
	m := Method{id, r.get(classNameColumn), r.get("MethodName"), r.get("MethodDesc")}
	if m.Class == "" || m.Name == "" || m.Descriptor == "" {
		return Method{}, fmt.Errorf(
			"incomplete method %d (need ClassName, MethodName and MethodDesc)",
			id,
		)
	}
	return m, nil
}

// Resolve columns by name because v0.6 inserted fields in the middle of dataids.txt.
func readColumns(in *csv.Reader, required []string) (map[string]int, error) {
	header, err := in.Read()
	if err != nil {
		return nil, fmt.Errorf("expected CSV header: %w", err)
	}
	cols := make(map[string]int, len(header))
	for i, name := range header {
		name = strings.TrimPrefix(name, "\ufeff")
		if _, ok := cols[name]; ok {
			return nil, fmt.Errorf("duplicate column %q", name)
		}
		cols[name] = i
	}
	for _, name := range required {
		if _, ok := cols[name]; !ok {
			return nil, fmt.Errorf("missing column %s", name)
		}
	}
	return cols, nil
}

func table(dir, name string, required []string, parse func(row) error) error {
	f, err := os.DirFS(dir).Open(name)
	if err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	in := csv.NewReader(f)
	in.ReuseRecord = true
	readErr := readRows(in, required, parse)
	closeErr := f.Close()
	if readErr != nil {
		return fmt.Errorf("%s: %w", filepath.Join(dir, name), readErr)
	}
	return closeErr
}

func readRows(in *csv.Reader, required []string, parse func(row) error) error {
	cols, err := readColumns(in, required)
	if err != nil {
		return err
	}
	for {
		fields, readErr := in.Read()
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		if parseErr := parse(row{cols, fields}); parseErr != nil {
			line, _ := in.FieldPos(0)
			return fmt.Errorf("line %d: %w", line, parseErr)
		}
	}
}

type methodIndex struct {
	entries    map[int]Method
	inlineOnly bool
}

func (idx methodIndex) add(r row) error {
	id, err := r.id(methodIDColumn)
	if err != nil {
		return err
	}
	if _, ok := idx.entries[id]; ok {
		return fmt.Errorf("duplicate MethodID %d", id)
	}
	m, err := r.method(id)
	if err != nil {
		return err
	}
	idx.entries[id] = m
	return nil
}

func (idx methodIndex) resolve(r row) (Method, error) {
	id, err := r.id(methodIDColumn)
	if err != nil {
		return Method{}, err
	}
	m, ok := idx.entries[id]
	if idx.inlineOnly {
		explicit, parseErr := r.method(id)
		if parseErr != nil {
			return Method{}, fmt.Errorf("methods.txt missing and %w", parseErr)
		}
		if ok && m != explicit {
			return Method{}, fmt.Errorf("conflicting MethodID %d", id)
		}
		idx.entries[id] = explicit
		return explicit, nil
	}
	if !ok {
		return Method{}, fmt.Errorf("unknown MethodID %d", id)
	}
	if _, inline := r.cols[classNameColumn]; inline {
		explicit, parseErr := r.method(id)
		if parseErr != nil || m != explicit {
			return Method{}, fmt.Errorf("MethodID %d disagrees with methods.txt", id)
		}
	}
	return m, nil
}

func (r row) locationEvent(id int, m Method) (Event, error) {
	line, err := r.location("Line")
	if err != nil {
		return Event{}, err
	}
	ins, err := r.location("InstructionIndex")
	if err != nil {
		return Event{}, err
	}
	kind := r.get("EventType")
	if kind == "" {
		return Event{}, errors.New("empty EventType")
	}
	return Event{
		DataID: id, Method: m, Kind: kind, Line: line, Instruction: ins,
		ValueDesc: r.get("ValueDesc"), Attributes: r.get("Attributes"),
	}, nil
}

func metadata(dir string, classes cppClasses) (map[int]Event, error) {
	methods := methodIndex{entries: make(map[int]Method)}
	columns := []string{methodIDColumn, classNameColumn, "MethodName", "MethodDesc"}
	err := table(dir, "methods.txt", columns, methods.add)
	methods.inlineOnly = errors.Is(err, os.ErrNotExist)
	if err != nil && !methods.inlineOnly {
		return nil, err
	}

	locations := make(map[int]Event)
	required := []string{"DataID", methodIDColumn, "EventType"}
	err = table(dir, "dataids.txt", required, func(r row) error {
		id, idErr := r.id("DataID")
		if idErr != nil {
			return idErr
		}
		if _, ok := locations[id]; ok {
			return fmt.Errorf("duplicate DataID %d", id)
		}
		m, methodErr := methods.resolve(r)
		if methodErr != nil {
			return methodErr
		}
		event, eventErr := r.locationEvent(id, m)
		if eventErr != nil {
			return eventErr
		}
		if classes != nil {
			if shapeErr := classes.shape(&event, r); shapeErr != nil {
				return shapeErr
			}
		}
		locations[id] = event
		return nil
	})
	return locations, err
}
