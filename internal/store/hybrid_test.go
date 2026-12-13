package store

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

func hybridForest() *tree.Forest {
	f, cpp := testForest(), cppForest()
	f.Version = tree.HybridVersion
	for i := range f.Nodes {
		h := &cpp.Nodes[i]
		f.Nodes[i].CPP = &tree.CPPHashes{
			FlowHash: h.FlowHash, ParamHash: h.ParamHash,
			ControlFlowHash: h.ControlFlowHash, ControlParamHash: h.ControlParamHash,
		}
	}
	return f
}

func TestHybridRoundTrip(t *testing.T) {
	t.Parallel()
	f := hybridForest()
	checkRoundTrip(t, f)
	data := encoded(t, f)
	if ok, err := IsIndexed(pathFor(t, data)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if !bytes.HasPrefix(data, []byte("PDH1\r\n\x1a\n")) {
		t.Fatalf("bad hybrid magic %x", data[:8])
	}
	if len(data)-len(encoded(t, testForest())) != len(f.Nodes)*32 {
		t.Fatal("expected 32 extra bytes per hybrid invocation")
	}
	for i, want := range []byte{0xff, 0x5f, 0xff, 0} {
		pos := readInt(data[headerSize+slotSize*(i+1):])
		if got := data[pos+32]; got != want {
			t.Errorf("node %d presence bits %08b, want %08b", i+1, got, want)
		}
	}
}

func TestHybridInvalidWrite(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(f *tree.Forest){
		"missing group":    func(f *tree.Forest) { f.Nodes[3].CPP = nil },
		"unexpected group": func(f *tree.Forest) { f.Version = version },
		"wrong width":      func(f *tree.Forest) { f.Nodes[0].CPP.FlowHash = f.Nodes[0].FlowHash },
		"uppercase":        func(f *tree.Forest) { f.Nodes[0].CPP.ParamHash = strings.Repeat("F", 16) },
		"missing local":    func(f *tree.Forest) { f.Nodes[0].CPP.ParamHash = "" },
		"incomplete":       func(f *tree.Forest) { f.Nodes[3].CPP.ParamHash = strings.Repeat("0", 16) },
	} {
		f := hybridForest()
		mutate(f)
		if err := Write(io.Discard, f); err == nil {
			t.Errorf("accepted invalid hybrid node (%s)", name)
		}
	}
}

func TestHybridCorruption(t *testing.T) {
	t.Parallel()
	data := encoded(t, hybridForest())
	index := headerSize + slotSize
	start := readInt(data[index:])
	for _, off := range []int{32, digestStart, hybridStart, hybridStart + 31} {
		damaged := bytes.Clone(data)
		damaged[start+off] ^= 1
		if _, err := reader(t, damaged).Node(1); err == nil {
			t.Errorf("missed corrupt hybrid record at byte %d", off)
		}
	}
	// A known C++ subtree digest requires a known local digest on that axis.
	data[start+32] &^= 1 << 4
	seal(data[start:start+readInt(data[index+8:])], 1)
	if _, err := reader(t, data).Node(1); err == nil {
		t.Fatal("accepted inconsistent hybrid presence flags")
	}
}
