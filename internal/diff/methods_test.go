package diff

import (
	"errors"
	"regexp"
	"slices"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/forest"
	"github.com/Hietan/POLDAMGo/internal/tree"
)

func compareMethods(t *testing.T, a, b Source, opts MethodOptions) *MethodReport {
	t.Helper()
	r, err := CompareMethods(a, b, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func methodTree(t *testing.T, version string, nodes ...tree.Node) *forest.Index {
	t.Helper()
	f := tree.Forest{Version: version, Nodes: nodes, Roots: []int{1}, Issues: 2}
	for i := range f.Nodes {
		f.Nodes[i].ID = i + 1
		f.Nodes[i].Parent = i
	}
	idx, err := forest.New(&f)
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

func TestMethodScanChangedParent(t *testing.T) {
	t.Parallel()
	before := tree.Node{
		Class:      "lib/API",
		Method:     "init",
		Descriptor: voidDescriptor,
		FlowHash:   "x",
		ParamHash:  "void",
		CPP:        &tree.CPPHashes{FlowHash: "a", ParamHash: "value"},
	}
	after := before
	after.Class, after.FlowHash = "lib.API", "y"
	after.CPP = &tree.CPPHashes{FlowHash: "a", ParamHash: "other"}
	wrapper := tree.Node{
		Class:      "extra/Wrapper",
		Method:     "call",
		Descriptor: before.Descriptor,
		CPP:        &tree.CPPHashes{},
	}
	overload := before
	overload.Descriptor = "(I)V"
	left := methodTree(t, tree.HybridVersion, before, overload)
	right := methodTree(t, tree.HybridVersion, wrapper, after)
	r := compareMethods(t, left, right, MethodOptions{})
	counts := [...]int{r.Common, r.Both, r.Unknown}
	if counts != [...]int{1, 1, 0} || r.InputIssues != 4 {
		t.Fatalf("unexpected hybrid totals %+v", r)
	}
	c := &r.Candidates[0]
	if c.Signature != "lib/API#init()V" || c.BeforeNode != 1 || c.AfterNode != 2 ||
		c.CPH != unknown || c.CFH != unknown {
		t.Fatalf("moved method not identified %+v", c)
	}
	want := &Evidence{
		CPPPH: changed, CPPFH: same, V2FH: changed, V2PH: same,
		V2CFH: unknown, V2CPH: unknown, CPPCPH: unknown, CPPCFH: unknown,
	}
	if !sameEvidence(c.Evidence, want) {
		t.Fatalf("missing profile details %+v", c.Evidence)
	}
}

func TestMethodScanMissingAndCount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		left, right           []string
		ph                    string
		firstLeft, firstRight int
	}{
		{[]string{"a1", "a"}, []string{"a1"}, unknown, 3, 0},
		{[]string{"a1"}, []string{"a1", "a"}, unknown, 0, 3},
		{[]string{"a1", "a2"}, []string{"a1"}, changed, 3, 0},
		{[]string{"a1"}, []string{"a1", "a2"}, changed, 0, 3},
		{[]string{"a", "a1", "a2"}, []string{"a", "a2"}, changed, 3, 3},
		{[]string{"a1", "a2"}, []string{"a2", "a1"}, changed, 2, 2},
	} {
		left, right := flat(t, tc.left...), flat(t, tc.right...)
		r := compareMethods(t, left, right, MethodOptions{})
		if r.Common != 2 || r.Either != 1 || (r.Unknown > 0) != (tc.ph == unknown) {
			t.Fatalf("%v -> %v totals %+v", tc.left, tc.right, r)
		}
		c := &r.Candidates[0]
		if c.PH != tc.ph || c.BeforeNode != tc.firstLeft || c.AfterNode != tc.firstRight ||
			c.Before != len(tc.left) || c.After != len(tc.right) {
			t.Fatalf("%v -> %v candidate %+v", tc.left, tc.right, c)
		}
	}
}

func TestMethodScanCandidates(t *testing.T) {
	t.Parallel()
	a := flat(t, "a1", "z1", "b1", "c1", "d", "x1")
	b := flat(t, "z1", "z1", "b2", "a2", "c1", "d", "y1")
	r := compareMethods(t, a, b, MethodOptions{})
	counts := [...]int{r.Common, r.FH, r.PH, r.CFH, r.CPH, r.Unknown}
	if counts != [...]int{6, 1, 3, 2, 3, 1} {
		t.Fatalf("unexpected counts %+v", r)
	}
	got := make([]string, len(r.Candidates))
	for i := range r.Candidates {
		got[i] = r.Candidates[i].Signature
	}
	want := []string{"lib/API#z()I", "lib/API#a()I", "lib/API#b()I"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	checkMethodFilters(t, a, b, want)
}

func checkMethodFilters(t *testing.T, a, b Source, want []string) {
	t.Helper()
	opts := MethodOptions{
		Target:  regexp.MustCompile("^lib/"),
		Changed: map[string]bool{want[0]: false, want[1]: true},
	}
	r := compareMethods(t, a, b, opts)
	if r.Common != 5 || r.Either != 1 || r.Both != 0 || r.PH != 3 ||
		r.Candidates[0].Signature != want[1] {
		t.Fatalf("unexpected filtered counts %+v", r)
	}
	opts.Changed = map[string]bool{}
	r = compareMethods(t, a, b, opts)
	if r.Either != 0 || r.Both != 0 || r.Candidates == nil {
		t.Fatalf("empty source change set %+v", r)
	}
}

func TestMethodScanPartialHybrid(t *testing.T) {
	t.Parallel()
	old := tree.Node{
		Class:      "lib/Value",
		Method:     "f",
		Descriptor: "()I",
		FlowHash:   "1",
		CPP:        &tree.CPPHashes{ParamHash: "a"},
	}
	second := old
	second.ParamHash = "ok"
	r := compareMethods(
		t,
		methodTree(t, tree.HybridVersion, old),
		methodTree(t, tree.HybridVersion, old, second),
		MethodOptions{},
	)
	if r.Both != 1 || r.Unknown != 0 {
		t.Fatal(r)
	}
	e := r.Candidates[0].Evidence
	if e == nil || e.CPPFH != unknown || e.V2PH != unknown || e.CPPPH != changed ||
		e.V2FH != changed {
		t.Fatalf("merged incomplete sequences incorrectly %+v", e)
	}
}

func TestMethodScanErrors(t *testing.T) {
	t.Parallel()
	for _, version := range []string{legacy, tree.CPPVersion} {
		a := methodTree(t, version, tree.Node{})
		b := a
		if version == tree.CPPVersion {
			b = flat(t)
		}
		if _, err := CompareMethods(a, b, MethodOptions{}); err == nil {
			t.Fatalf("accepted %s and %s", a.Version(), b.Version())
		}
	}
	for _, pair := range [][2]int{{128, 0}, {0, 128}, {127, 0}} {
		a, b := &virtual{reads: pair[0], leaf: 1}, &virtual{reads: pair[1], leaf: 1}
		if _, err := CompareMethods(a, b, MethodOptions{}); err == nil {
			t.Fatalf("ignored read error %+v", pair)
		}
	}
}

type countedCalls struct {
	Source

	reads int
}

func (s *countedCalls) Node(id int) (tree.Node, error) {
	s.reads++
	if s.reads > 2*s.Len() {
		return tree.Node{}, errors.New("method scan reread a call more than once")
	}
	return s.Source.Node(id)
}

func TestMethodScanReadBudget(t *testing.T) {
	t.Parallel()
	a, b := &countedCalls{
		Source: flat(t, "a1", "a1", "a1"),
	}, &countedCalls{
		Source: flat(t, "a1", "a2", "a1"),
	}
	r := compareMethods(t, a, b, MethodOptions{})
	if a.reads != 2*a.Len() || b.reads != b.Len() || r.PH != 1 || r.Candidates[0].BeforeNode != 3 {
		t.Fatal(a.reads, b.reads, r)
	}
}
