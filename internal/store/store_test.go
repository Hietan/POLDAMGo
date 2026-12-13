package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

func testForest() *tree.Forest {
	a, b, c := uint64(11), uint64(4), uint64(8)
	digest := strings.Repeat("ac", 32)
	node := tree.Node{
		ID:               1,
		Class:            "Foo",
		Method:           "a",
		Descriptor:       "()V",
		Entry:            0,
		Exit:             &a,
		Outcome:          "normal",
		FlowHash:         digest,
		ParamHash:        strings.Repeat("00", 32),
		ControlFlowHash:  strings.Repeat("fe", 32),
		ControlParamHash: strings.Repeat("aa", 32),
	}
	other, child, unknown := node, node, node
	other.ID, other.Thread, other.Entry, other.Exit = 2, 1, 1, &b
	child.ID, child.Parent, child.Entry, child.Exit, child.Outcome = 3, 1, 3, &c, "exceptional"
	child.Class = strings.Repeat("a", 2*pageSize)
	unknown.ID, unknown.Entry, unknown.Thread = 4, 9, 2
	unknown.Outcome, unknown.Exit = "incomplete", nil
	unknown.FlowHash, unknown.ParamHash, unknown.ControlFlowHash, unknown.ControlParamHash = "", "", "", ""
	return &tree.Forest{
		Version: version,
		Issues:  1,
		Roots:   []int{1, 2, 4},
		Nodes:   []tree.Node{node, other, child, unknown},
	}
}

func encoded(tb testing.TB, forest *tree.Forest) []byte {
	tb.Helper()
	var data bytes.Buffer
	if err := Write(&data, forest); err != nil {
		tb.Fatal(err)
	}
	return data.Bytes()
}

func pathFor(tb testing.TB, raw []byte) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "forest.pdm")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		tb.Fatal(err)
	}
	return path
}

func reader(tb testing.TB, raw []byte) *File {
	tb.Helper()
	f, err := Open(pathFor(tb, raw))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		if closeErr := f.Close(); closeErr != nil {
			tb.Error(closeErr)
		}
	})
	return f
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	checkRoundTrip(t, testForest())
}

func checkRoundTrip(t *testing.T, forest *tree.Forest) {
	t.Helper()
	f := reader(t, encoded(t, forest))
	if f.Version() != forest.Version || f.Len() != len(forest.Nodes) ||
		f.Issues() != forest.Issues {
		t.Fatal("bad header")
	}
	for _, id := range []int{4, 2, 3, 1, 4} {
		n, err := f.Node(id)
		if err != nil || !reflect.DeepEqual(n, forest.Nodes[id-1]) {
			t.Fatalf("node %d: %v", id, err)
		}
	}
	for parent, want := range [][]int{forest.Roots, {3}, nil, nil, nil} {
		got, err := f.Children(parent)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("parent %d: %v, %v", parent, got, err)
		}
	}
}

func cppForest() *tree.Forest {
	f := testForest()
	f.Version = tree.CPPVersion
	children := [][]int{{3}, nil, nil, nil}
	for i := len(f.Nodes) - 1; i >= 0; i-- {
		n := &f.Nodes[i]
		if n.Exit == nil {
			continue
		}
		n.FlowHash, n.ParamHash = "ffffffffffffffff", "0000000000000000"
		if i == 1 {
			n.ParamHash = ""
		}
		n.ControlFlowHash, n.ControlParamHash = tree.CPPControl(n, children[i], f.Nodes)
	}
	return f
}

func TestCPPRoundTrip(t *testing.T) {
	t.Parallel()
	forest := cppForest()
	checkRoundTrip(t, forest)
	data := encoded(t, forest)
	if ok, err := IsIndexed(pathFor(t, data)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if !bytes.HasPrefix(data, []byte("PDC1\r\n\x1a\n")) {
		t.Fatalf("bad C++ signature: %x", data[:8])
	}
	v2 := encoded(t, testForest())
	if len(v2)-len(data) != len(forest.Nodes)*4*(32-8) {
		t.Fatal("C++ digests must use 8 bytes per field")
	}
}

func TestCPPInvalidWrite(t *testing.T) {
	t.Parallel()
	for _, hash := range []string{strings.Repeat("0", 64), "ABCD1234567890EF", "z123456789abcded"} {
		f := cppForest()
		f.Nodes[0].FlowHash = hash
		if err := Write(io.Discard, f); err == nil {
			t.Errorf("accepted invalid C++ digest %q", hash)
		}
	}
	missing := cppForest()
	missing.Nodes[0].FlowHash = ""
	if err := Write(io.Discard, missing); err == nil {
		t.Fatal("accepted a control digest hiding a missing local value")
	}
	f := cppForest()
	f.Version = version
	if err := Write(io.Discard, f); err == nil {
		t.Fatal("v2 accepted C++ hashes")
	}
	f.Version = "unsupported"
	if err := Write(io.Discard, f); err == nil {
		t.Fatal("indexed an unknown format")
	}
}

func TestCPPCorruption(t *testing.T) {
	t.Parallel()
	data := encoded(t, cppForest())
	index := headerSize + slotSize
	start := readInt(data[index:])
	for _, offset := range []int{index, start + digestStart, start + digestStart + 31} {
		damaged := bytes.Clone(data)
		damaged[offset] ^= 1
		if _, err := reader(t, damaged).Node(1); err == nil {
			t.Errorf("did not detect corruption at %d", offset)
		}
	}
	// A rewritten header alone cannot turn the compact records into PDM2.
	copy(data, magic)
	seal(data[:headerSize], 0)
	if _, err := reader(t, data).Node(1); err == nil {
		t.Fatal("accepted a short C++ record as PDM2")
	}
}

type counter struct {
	io.ReaderAt

	n int
}

func (c *counter) ReadAt(p []byte, offset int64) (int, error) {
	c.n += len(p)
	return c.ReaderAt.ReadAt(p, offset)
}

func wide(size int) *tree.Forest {
	n := testForest().Nodes[0]
	end := uint64(math.MaxUint64)
	n.Exit = &end
	nodes := make([]tree.Node, size+1)
	nodes[0] = n
	n.Parent = 1
	for i := 1; i < len(nodes); i++ {
		n.ID = i + 1
		nodes[i] = n
	}
	return &tree.Forest{Version: version, Roots: []int{1}, Nodes: nodes}
}

func TestWideTreeSkipsChildren(t *testing.T) {
	t.Parallel()
	const count = 10000
	f := reader(t, encoded(t, wide(count)))
	src := &counter{ReaderAt: f.src}
	f.src = src
	roots, err := f.Children(0)
	if err != nil || !slices.Equal(roots, []int{1}) {
		t.Fatal(roots, err)
	}
	if _, err = f.Node(1); err != nil {
		t.Fatal(err)
	}
	if src.n > 2*pageSize {
		t.Fatalf("root lookup read %d bytes", src.n)
	}
	children, err := f.Children(1)
	if err != nil || len(children) != count {
		t.Fatal(err)
	}
	for i, id := range children {
		if id != i+2 {
			t.Fatalf("child %d = %d", i, id)
		}
	}
}

func TestInvalidHeader(t *testing.T) {
	t.Parallel()
	data := encoded(t, testForest())
	corrupt := bytes.Clone(data)
	corrupt[0] ^= 1
	for _, item := range [][]byte{corrupt, data[:len(data)-1], data[:7]} {
		if _, err := Open(pathFor(t, item)); err == nil {
			t.Fatal("accepted broken header")
		}
	}
}

func TestCorruptBlocks(t *testing.T) {
	t.Parallel()
	data := encoded(t, testForest())
	index := headerSize + slotSize
	start := readInt(data[index:])
	end := start + readInt(data[index+8:])
	for _, offset := range []int{index, start, end + 1} {
		damaged := bytes.Clone(data)
		damaged[offset] ^= 1
		f := reader(t, damaged)
		_, err := f.Node(1)
		if offset > end {
			_, err = f.Children(1)
		}
		if err == nil {
			t.Errorf("did not detect corruption at offset %d", offset)
		}
	}
	binary.LittleEndian.PutUint64(data[index:], math.MaxUint64)
	seal(data[index:index+slotSize], 1)
	if _, err := reader(t, data).Node(1); err == nil {
		t.Fatal("invalid offset accepted")
	}
}

func TestBoundsAndCycles(t *testing.T) {
	t.Parallel()
	data := encoded(t, testForest())
	f := reader(t, data)
	for _, id := range []int{-1, 0, 5, math.MaxInt} {
		if _, err := f.Node(id); err == nil {
			t.Errorf("invalid ID %d accepted", id)
		}
	}
	slot1, err := f.lookup(1)
	if err != nil {
		t.Fatal(err)
	}
	start := slot1.offset + slot1.size
	list := data[start : start+8+checksum]
	binary.LittleEndian.PutUint64(list, 1)
	seal(list, 1)
	if _, err = reader(t, data).Children(1); err == nil {
		t.Fatal("self-edge accepted")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestInvalidWrite(t *testing.T) {
	t.Parallel()
	f := testForest()
	if !errors.Is(Write(failWriter{}, f), io.ErrClosedPipe) {
		t.Fatal("lost write error")
	}
	f.Nodes[0].ParamHash = "invalid"
	if Write(io.Discard, f) == nil {
		t.Fatal("invalid digest accepted")
	}
	f = testForest()
	f.Nodes[0].Parent = 1
	if Write(io.Discard, f) == nil {
		t.Fatal("cycle accepted")
	}
	f = testForest()
	f.Roots = []int{1}
	if Write(io.Discard, f) == nil {
		t.Fatal("missing root accepted")
	}
}

func BenchmarkIndexedRoot(b *testing.B) {
	f := reader(b, encoded(b, wide(100000)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		roots, err := f.Children(0)
		if err != nil {
			b.Fatal(err)
		}
		if _, err = f.Node(roots[0]); err != nil {
			b.Fatal(err)
		}
	}
}
