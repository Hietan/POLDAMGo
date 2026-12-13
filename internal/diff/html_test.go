package diff

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestStandaloneHTML(t *testing.T) {
	t.Parallel()
	const hostile = "</script><img src=x onerror=alert(1)>"
	r := Report{
		Schema: "poldamgo/v2", Status: statusDifferent, Mode: "both",
		Omitted: 12, Hidden: 7, Changed: 20,
		Tree: &Hierarchy{Roots: []int{1}, Nodes: []Branch{
			{
				ID:     1,
				Before: 2,
				After:  3,
				Class:  "example.Main",
				Method: hostile,
				Kind:   contextKind,
				Pruned: 5,
			},
			{
				ID:     2,
				Parent: 1,
				Before: 4,
				After:  5,
				Class:  "日本語",
				Method: "execute",
				Kind:   changed,
				PH:     changed,
			},
		}},
		Changes: []Change{{Class: "DuplicateMeNot"}},
	}
	var out bytes.Buffer
	if err := writeHTML(&out, &r); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	if strings.Count(html, "</script>") != 1 || strings.Contains(html, hostile) ||
		strings.Contains(html, ".innerHTML") {
		t.Fatal("unsafe HTML output")
	}
	if strings.Contains(html, "DuplicateMeNot") || len(r.Changes) != 1 {
		t.Fatal("duplicated changes or mutated report")
	}
	verifyHTMLData(t, html, hostile)
}

func verifyHTMLData(t *testing.T, html, hostile string) {
	t.Helper()
	_, rest, ok := strings.Cut(html, "const data = ")
	if !ok {
		t.Fatal("missing data")
	}
	var restored Report
	if err := json.NewDecoder(strings.NewReader(rest)).Decode(&restored); err != nil {
		t.Fatal(err)
	}
	if restored.Tree.Nodes[0].Method != hostile || restored.Tree.Nodes[1].Parent != 1 ||
		restored.Omitted != 12 ||
		restored.Hidden != 7 {
		t.Fatal("missing or corrupted report data")
	}
}

type viewerWriteError struct{}

func (viewerWriteError) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestHTMLEmptyAndWriteFailure(t *testing.T) {
	t.Parallel()
	r := Report{Tree: &Hierarchy{}, Status: statusEqual}
	if err := writeHTML(io.Discard, &r); err != nil {
		t.Fatal(err)
	}
	if err := writeHTML(viewerWriteError{}, &r); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}
