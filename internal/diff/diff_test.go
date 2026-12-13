package diff

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/forest"
	"github.com/Hietan/POLDAMGo/internal/tree"
)

const (
	voidDescriptor = "()V"
	abc            = "a1 b1 c1"
	current        = "poldamgo/v2"
	same           = "equal"
	different      = "different"
	modeParam      = "param"
	modeFlow       = "flow"
)

// Each child's label encodes a single-character method name and a return token.
func flat(t *testing.T, labels ...string) *forest.Index {
	t.Helper()
	f := tree.Forest{Version: current, Roots: []int{1}, Nodes: []tree.Node{
		{
			ID:         1,
			Class:      "example/Root",
			Method:     "start",
			Descriptor: voidDescriptor,
			FlowHash:   strings.Repeat("c", 64),
			ParamHash:  strings.Repeat("d", 64),
		},
	}}
	ids := make([]int, len(labels))
	for i, label := range labels {
		id := i + 2
		ids[i] = id
		n := tree.Node{
			ID:         id,
			Parent:     1,
			Class:      "lib/API",
			Method:     label[:1],
			Descriptor: "()I",
			FlowHash:   strings.Repeat("e", 64),
			ParamHash:  strings.Repeat(label[1:], 64),
		}
		n.ControlFlowHash, n.ControlParamHash = tree.Control(&n, nil, nil)
		f.Nodes = append(f.Nodes, n)
	}
	root := &f.Nodes[0]
	root.ControlFlowHash, root.ControlParamHash = tree.Control(root, ids, f.Nodes)
	idx, err := forest.New(&f)
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

func compare(t *testing.T, a, b Source, opts Options) *Report {
	t.Helper()
	r, err := Compare(a, b, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSiblingEdits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		left, right       string
		add, del, changes int
	}{
		{abc, "a1 x1 b1 c1", 1, 0, 0},
		{abc, "b1 c1", 0, 1, 0},
		{abc, "a1 b1 c1 d1 e1", 2, 0, 0},
		{abc, "a1 c1 b1", 1, 1, 0},
		{abc, "a1 z1 c1", 1, 1, 0},
		{"a1 a2 a3", "a1 a9 a2 a3", 1, 0, 0},
		{"a1 a2 a3", "a9 a1 a2 a4", 1, 0, 1},
		{"a1 b1 c1 d1", "a2 b1 c2 d2", 0, 0, 3},
		{abc, "a1 " + strings.Repeat("z1 ", 80) + "b1 c1", 80, 0, 0},
	}
	for _, tc := range tests {
		a, b := flat(t, strings.Fields(tc.left)...), flat(t, strings.Fields(tc.right)...)
		r := compare(t, a, b, Options{})
		if r.Status != different || r.Added != tc.add || r.Removed != tc.del ||
			r.Changed != tc.changes {
			t.Errorf("%q -> %q: %+v", tc.left, tc.right, r)
		}
	}
}

func TestSelectorsAndLimits(t *testing.T) {
	t.Parallel()
	a, b := flat(t, "a1", "b1", "c1"), flat(t, "a2", "b2", "c2")
	r := compare(t, a, b, Options{Limit: 1})
	if len(r.Changes) != 1 || r.Omitted != 2 || r.Changed != 3 {
		t.Fatal(r)
	}
	r = compare(t, a, b, Options{Root: "lib.API#b"})
	if r.Changed != 1 || r.Changes[0].Method != "b" {
		t.Fatal(r)
	}
}

func TestMode(t *testing.T) {
	t.Parallel()
	a, b := flat(t, "a1", "b1", "c1"), flat(t, "a2", "b2", "c2")
	r := compare(t, a, b, Options{Mode: modeFlow})
	if r.Compared != 1 || r.Status != same {
		t.Fatal(r)
	}
	r = compare(t, a, b, Options{Mode: modeParam})
	if r.Changed != 3 || r.Changes[0].Flow != "" {
		t.Fatal(r)
	}
	r = compare(t, a, b, Options{Target: regexp.MustCompile("Root")})
	if r.Status != same {
		t.Fatal(r)
	}
	r = compare(t, a, b, Options{Display: regexp.MustCompile("Root")})
	if r.Hidden != 3 || r.Status != different {
		t.Fatal(r)
	}
}

func TestUnknownDoesNotProveEquality(t *testing.T) {
	t.Parallel()
	a := flat(t, "a", "b1")
	r := compare(t, a, a, Options{})
	if r.Status != unknown || r.Unknown != 1 || r.Pruned != 1 || r.Changes[0].Before != 2 {
		t.Fatal(r)
	}
	if r = compare(t, a, a, Options{Mode: modeFlow}); r.Status != same || r.Compared != 1 {
		t.Fatal(r)
	}
	b := flat(t, "a", "b2")
	r = compare(t, a, b, Options{})
	if r.Status != different || r.Unknown != 1 || r.Changed != 1 {
		t.Fatal(r)
	}
}

func TestLegacy(t *testing.T) {
	t.Parallel()
	mk := func(hash string) *forest.Index {
		f := tree.Forest{
			Version: legacy,
			Roots:   []int{1},
			Nodes:   []tree.Node{{ID: 1, FlowHash: "a", ParamHash: hash}},
		}
		idx, err := forest.New(&f)
		if err != nil {
			t.Fatal(err)
		}
		return idx
	}
	a, b := mk("b"), mk("c")
	if r := compare(t, a, b, Options{}); r.Changed != 1 || r.Changes[0].Kind != "legacy_subtree" {
		t.Fatal(r)
	}
	if _, err := Compare(a, flat(t), Options{}); err == nil {
		t.Fatal("mixed hash definitions")
	}
}

// A virtual full binary tree makes any accidental scan fail the read budget.
// Only the leftmost leaf changes its return, and only its ancestors know.
type virtual struct {
	leaf, reads int
	edit        bool
}

func (*virtual) Version() string { return current }
func (s *virtual) Len() int      { return 2*s.leaf - 1 }
func (*virtual) Issues() uint64  { return 0 }
func (s *virtual) Children(p int) ([]int, error) {
	switch {
	case p == 0:
		return []int{1}, nil
	case p >= s.leaf:
		return []int{}, nil
	default:
		return []int{p * 2, p*2 + 1}, nil
	}
}

func (s *virtual) Node(id int) (tree.Node, error) {
	s.reads++
	if s.reads > 128 {
		return tree.Node{}, errors.New("read budget exceeded")
	}
	n := tree.Node{
		ID:               id,
		Parent:           id / 2,
		Method:           "call",
		ParamHash:        "x",
		FlowHash:         "y",
		ControlFlowHash:  "z",
		ControlParamHash: "q",
	}
	if s.edit && id&(id-1) == 0 {
		n.ControlParamHash = "p"
		if id == s.leaf {
			n.ParamHash = "new"
		}
	}
	return n, nil
}

func TestSublinearVisits(t *testing.T) {
	t.Parallel()
	a, b := &virtual{leaf: 1 << 29}, &virtual{leaf: 1 << 29}
	r := compare(t, a, b, Options{})
	if a.reads != 1 || b.reads != 1 || r.Pruned != 1 {
		t.Fatal(r)
	}
	b.edit = true
	r = compare(t, a, b, Options{})
	if r.Compared != 59 || r.FlowSkipped != 1 || r.Pruned != 29 || r.Changed != 1 ||
		r.Changes[0].Before != a.leaf {
		t.Fatal(r)
	}
}

func BenchmarkCompare(b *testing.B) {
	for _, edit := range []bool{false, true} {
		b.Run(fmt.Sprintf("leafChange=%t", edit), func(b *testing.B) {
			a, c := &virtual{leaf: 1 << 29}, &virtual{leaf: 1 << 29, edit: edit}
			b.ReportAllocs()
			for range b.N {
				a.reads, c.reads = 0, 0
				if _, err := Compare(a, c, Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestQuickNeedsOnlyControlHashes(t *testing.T) {
	t.Parallel()
	a, b := &virtual{leaf: 1 << 29}, &virtual{leaf: 1 << 29, edit: true}
	r := compare(t, a, b, Options{Quick: true})
	if !r.Quick || r.Changed != 1 || r.Changes[0].Kind != "subtree" || a.reads != 1 ||
		b.reads != 1 {
		t.Fatal(r)
	}
	missing := flat(t, "a")
	if r = compare(t, missing, missing, Options{Quick: true}); r.Status != unknown {
		t.Fatal(r)
	}
}

func TestAddedScope(t *testing.T) {
	t.Parallel()
	a, b := flat(t, "a1", "b1"), flat(t, "a1", "d1", "b1")
	r := compare(t, a, b, Options{Target: regexp.MustCompile("lib/")})
	if r.Added != 1 || r.Status != different {
		t.Fatal(r)
	}
	r = compare(t, a, b, Options{Display: regexp.MustCompile("Root")})
	if r.Added != 1 || r.Hidden != 1 || r.Status != different {
		t.Fatal(r)
	}
}

func TestRejectInvalidOptions(t *testing.T) {
	t.Parallel()
	a := flat(t, "a1")
	for _, o := range []Options{
		{Root: "missing#method"},
		{Root: "missing"},
		{Mode: "bad"},
		{Limit: -1},
		{Quick: true, Target: regexp.MustCompile("lib/")},
	} {
		if _, err := Compare(a, a, o); err == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
}
