package forest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// Load streams JSON one invocation at a time, validates its topology and
// recomputes stored control hashes before the caller can prune any subtree.
func Load(path string) (*Index, error) {
	file, err := os.DirFS(filepath.Dir(path)).Open(filepath.Base(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f, readErr := decode(file)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	idx, err := New(f)
	if err == nil {
		err = idx.validate()
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return idx, nil
}

func decode(file fs.File) (*tree.Forest, error) {
	in := json.NewDecoder(file)
	in.DisallowUnknownFields()
	if err := expect(in, '{'); err != nil {
		return nil, err
	}
	var f tree.Forest
	seen := make(map[string]bool)
	for in.More() {
		token, err := in.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok || seen[key] {
			return nil, fmt.Errorf("invalid or duplicate forest key %q", key)
		}
		seen[key] = true
		if err = readField(in, &f, key, file); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	if err := expect(in, '}'); err != nil {
		return nil, err
	}
	if _, err := in.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after forest")
	}
	if !populated(&f) {
		return nil, errors.New("expected a forest with events, roots and nodes")
	}
	return &f, nil
}

func populated(f *tree.Forest) bool {
	return len(f.Nodes) > 0 && len(f.Roots) > 0 && f.Events > 0
}

func readField(in *json.Decoder, f *tree.Forest, key string, file fs.File) error {
	switch key {
	case "version":
		return in.Decode(&f.Version)
	case "events":
		return in.Decode(&f.Events)
	case "issues":
		return in.Decode(&f.Issues)
	case "warnings":
		return in.Decode(&f.Warnings)
	case "roots":
		return in.Decode(&f.Roots)
	case "nodes":
		return readNodes(in, f, file)
	default:
		return fmt.Errorf("unknown forest field %q", key)
	}
}

func expect(in *json.Decoder, want json.Delim) error {
	got, err := in.Token()
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("expected %c at byte %d", want, in.InputOffset())
	}
	return nil
}

func readNodes(in *json.Decoder, f *tree.Forest, file fs.File) error {
	if err := expect(in, '['); err != nil {
		return err
	}
	// Capacity is an estimate only. Limit speculation for sparse or malformed files.
	if stat, err := file.Stat(); err == nil && stat.Size() > 0 {
		f.Nodes = make([]tree.Node, 0, min(stat.Size()/400, 1<<18))
	}
	pool := make(interner)
	for in.More() {
		f.Nodes = append(f.Nodes, tree.Node{})
		n := &f.Nodes[len(f.Nodes)-1]
		if err := in.Decode(n); err != nil {
			return fmt.Errorf("record %d: %w", len(f.Nodes), err)
		}
		n.Class = pool.intern(n.Class)
		n.Method = pool.intern(n.Method)
		n.Descriptor = pool.intern(n.Descriptor)
		n.Outcome = pool.intern(n.Outcome)
	}
	return expect(in, ']')
}

// Identifiers are usually shared by many calls. Bound the table even when
// every method in the trace is unique.
type interner map[string]string

func (p interner) intern(s string) string {
	if found, ok := p[s]; ok {
		return found
	}
	if len(p) < 65536 {
		p[s] = s
	}
	return s
}
