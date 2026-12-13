package render

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func sample() *tree.Forest {
	end := uint64(4)
	return &tree.Forest{
		Version: "poldamgo/v2", Events: 5, Roots: []int{1, 3}, Issues: 1,
		Warnings: []string{"quoted \"warning\"\nline 2"},
		Nodes: []tree.Node{
			{
				ID:               1,
				Thread:           42,
				Class:            "app/Main",
				Method:           "start",
				Descriptor:       "()V",
				Entry:            0,
				Exit:             &end,
				Outcome:          "normal",
				FlowHash:         "abcdefghijklmnopqrst",
				ParamHash:        "123",
				ControlFlowHash:  "abc",
				ControlParamHash: "456",
			},
			{
				ID:         2,
				Parent:     1,
				Thread:     42,
				Class:      "x\n\"\\N",
				Method:     "<init>",
				Descriptor: "()V",
				Entry:      1,
				Outcome:    "exceptional",
			},
			{ID: 3, Thread: 9, Class: "他", Method: "run", Entry: 3, Outcome: "incomplete"},
		},
	}
}

func TestJSONRoundTrip(t *testing.T) {
	t.Parallel()

	f := sample()
	var out bytes.Buffer
	if err := Write(&out, "json", f); err != nil {
		t.Fatal(err)
	}
	var got tree.Forest
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*f, got) {
		t.Fatalf("tree changed in transit: %s", out.String())
	}
}

func TestDOT(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	if err := Write(&out, "dot", sample()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"n1 -> n2;", "thread 42 | seq 0..4 | normal", "FH abcdefghijkl | PH 123", "CFH abc | CPH 456",
		`x\n\"\\N#<init>()V`, "exceptional", "seq 3..? | incomplete", "CPH N/A",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if strings.Count(out.String(), " -> ") != 1 {
		t.Errorf("unrelated roots were joined: %s", out.String())
	}
}

func TestGraphviz(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	if err := Write(&out, "dot", sample()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "dot", "-Tdot")
	if errors.Is(cmd.Err, exec.ErrNotFound) {
		t.Skip("Graphviz not installed")
	}
	cmd.Stdin = &out
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Graphviz failed: %v\n%s", err, data)
	}
}

func TestWriteErrors(t *testing.T) {
	t.Parallel()

	if Write(io.Discard, "bad", sample()) == nil {
		t.Fatal("unknown format accepted")
	}
	// Exercise both the final flush and writes that overflow the output buffer.
	large := sample()
	large.Nodes[0].Class = strings.Repeat("a", 128*1024)
	for _, format := range []string{"json", "dot"} {
		for _, forest := range []*tree.Forest{sample(), large} {
			if err := Write(brokenWriter{}, format, forest); !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("%s did not return the writer error: %v", format, err)
			}
		}
	}
}
