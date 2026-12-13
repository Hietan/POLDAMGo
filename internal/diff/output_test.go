package diff

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const (
	textFormat  = "tree"
	graphFormat = "dot"
	outputJSON  = "json"
)

func formatted(t *testing.T, format string, r *Report) string {
	t.Helper()
	var out bytes.Buffer
	if err := Write(&out, format, r); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func requireParts(t *testing.T, out string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(out, part) {
			t.Errorf("missing %q in %s", part, out)
		}
	}
}

func TestTextTree(t *testing.T) {
	t.Parallel()
	r := compare(
		t,
		flat(t, strings.Fields(abc)...),
		flat(t, strings.Fields("a1 b2 c1")...),
		Options{Tree: true},
	)
	out := formatted(t, textFormat, r)
	requireParts(t, out,
		"1 changed", "2 pruned", "└─ d1 · context  example/Root#start()V",
		"   └─ d2 ~ changed  lib/API#b()I", "[#3 → #3]",
		"FH=equal  PH=equal  CFH=equal  CPH=changed",
		"FH=equal  PH=changed  CFH=equal  CPH=changed",
	)
}

func TestVisibleAndOmittedCounts(t *testing.T) {
	t.Parallel()
	r := compare(
		t,
		flat(t, strings.Fields(abc)...),
		flat(t, strings.Fields("a2 b2 c2")...),
		Options{Tree: true, Limit: 2},
	)
	out := formatted(t, textFormat, r)
	requireParts(t, out, "3 changed", "1 omitted by limit", "├─ d2 ~ changed", "└─ d3 ~ changed")
	if strings.Contains(out, "lib/API#c") {
		t.Fatal(out)
	}
}

func TestMergedDiffDOT(t *testing.T) {
	t.Parallel()
	r := compare(
		t,
		flat(t, strings.Fields(abc)...),
		flat(t, strings.Fields("a1 z1 c1")...),
		Options{Tree: true},
	)
	view := formatted(t, textFormat, r)
	requireParts(t, view, "− removed", "+ added", "[#3 → —]", "[— → #3]")
	r.Tree.Nodes[0].Class = "C\"; end\n\\N\x00\x1b[31m"
	for _, format := range []string{textFormat, graphFormat} {
		out := formatted(t, format, r)
		if strings.ContainsAny(out, "\x00\x1b") || strings.Contains(out, "end\n") {
			t.Fatalf("unescaped control character in %q", out)
		}
	}
	dot := formatted(t, graphFormat, r)
	requireParts(t, dot, "digraph Diff", "d1 -> d2;", "d1 -> d3;", "lib/API#b", "lib/API#z")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "dot", "-Tdot")
	if errors.Is(cmd.Err, exec.ErrNotFound) {
		t.Skip("Graphviz is unavailable")
	}
	cmd.Stdin = strings.NewReader(dot)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
}

func TestEmptyOutput(t *testing.T) {
	t.Parallel()
	r := compare(
		t,
		flat(t, strings.Fields(abc)...),
		flat(t, strings.Fields(abc)...),
		Options{Tree: true},
	)
	for _, format := range []string{textFormat, graphFormat} {
		requireParts(t, formatted(t, format, r), "No differences", "1 pruned (1 roots)")
		incomplete := &Report{Status: unknown, InputIssues: 1, Tree: &Hierarchy{}}
		requireParts(t, formatted(t, format, incomplete), "Insufficient data", "1 input issues")
		filtered := &Report{Status: different, Hidden: 2, Tree: &Hierarchy{}}
		requireParts(t, formatted(t, format, filtered), "No visible differences", "2 filtered")
	}
}

func TestDeepTextOutput(t *testing.T) {
	t.Parallel()
	const count = 4096
	h := &Hierarchy{Roots: []int{1}, Nodes: make([]Branch, count)}
	for i := range h.Nodes {
		h.Nodes[i] = Branch{ID: i + 1, Parent: i, Before: i + 1, After: i + 1, Kind: contextKind}
	}
	out := formatted(t, textFormat, &Report{Tree: h})
	requireParts(t, out, "depth 4095 (parent d4095)", "└─ d4096")
	if len(out) > count*250 {
		t.Fatalf("unexpected output size %d", len(out))
	}
}

type failedOutput struct{}

func (failedOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestOutputErrors(t *testing.T) {
	t.Parallel()
	r := compare(
		t,
		flat(t, strings.Fields(abc)...),
		flat(t, strings.Fields("a1 b2 c1")...),
		Options{},
	)
	raw := formatted(t, outputJSON, r)
	if !json.Valid([]byte(raw)) || strings.Contains(raw, `"tree":`) {
		t.Fatal(raw)
	}
	for _, format := range []string{textFormat, graphFormat} {
		if err := Write(
			io.Discard,
			format,
			r,
		); err == nil ||
			!strings.Contains(err.Error(), "hierarchy") {
			t.Errorf("missing hierarchy: %v", err)
		}
	}
	r.Tree = &Hierarchy{}
	for _, format := range []string{textFormat, graphFormat, outputJSON} {
		if err := Write(failedOutput{}, format, r); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("format %s: %v", format, err)
		}
	}
	if err := Write(io.Discard, "bad", r); err == nil {
		t.Fatal("invalid format")
	}
}
