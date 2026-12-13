package diff

import (
	"regexp"
	"testing"
)

func TestSharedAncestorAndPrunedSiblings(t *testing.T) {
	t.Parallel()
	a := flat(t, "a1", "b1", "c1", "d1", "e1")
	b := flat(t, "a1", "b2", "c1", "d2", "e1")
	r := compare(t, a, b, Options{Tree: true})
	h := r.Tree
	if len(h.Roots) != 1 || h.Roots[0] != 1 || h.Pruned != 0 || len(h.Nodes) != 3 {
		t.Fatalf("unexpected hierarchy: %+v", h)
	}
	checkContext(t, &h.Nodes[0])
	checkChangedChildren(t, h)
	r = compare(t, a, b, Options{Tree: true, Limit: 1})
	if r.Omitted != 1 || len(r.Tree.Nodes) != 2 || r.Tree.Nodes[0].Pruned != 3 {
		t.Fatal(r)
	}
}

func checkContext(t *testing.T, root *Branch) {
	t.Helper()
	if root.Parent != 0 || root.Kind != contextKind || root.Pruned != 3 ||
		root.FH != same || root.PH != same || root.CFH != same || root.CPH != changed {
		t.Fatal(root)
	}
}

func checkChangedChildren(t *testing.T, h *Hierarchy) {
	t.Helper()
	for i, id := range []int{3, 5} {
		n := &h.Nodes[i+1]
		if n.Parent != 1 || n.Before != id || n.After != id || n.PH != changed ||
			n.Kind != changed {
			t.Fatal(n)
		}
	}
}

func TestTreeSelection(t *testing.T) {
	t.Parallel()
	a, b := flat(t, "a1", "b1"), flat(t, "a1", "b2")
	r := compare(t, a, b, Options{Tree: true, Root: "lib.API#b"})
	if len(r.Tree.Nodes) != 1 || r.Tree.Nodes[0].Parent != 0 || r.Tree.Nodes[0].BeforeParent != 1 {
		t.Fatal(r.Tree)
	}
	r = compare(t, a, b, Options{Tree: true, Display: regexp.MustCompile("Root")})
	if r.Hidden != 1 || len(r.Tree.Nodes) != 0 || len(r.Tree.Roots) != 0 {
		t.Fatal(r)
	}
	r = compare(t, a, b, Options{Tree: true, Mode: modeFlow})
	if r.Tree.Pruned != 1 || len(r.Tree.Nodes) != 0 {
		t.Fatal(r.Tree)
	}
}

func TestTreeReadBudget(t *testing.T) {
	t.Parallel()
	a, b := &virtual{leaf: 1 << 29}, &virtual{leaf: 1 << 29, edit: true}
	r := compare(t, a, b, Options{Tree: true})
	if a.reads != 59 || b.reads != 59 || r.Pruned != 29 || len(r.Tree.Nodes) != 30 {
		t.Fatalf("reads=%d/%d, report=%+v", a.reads, b.reads, r)
	}
	checkLeafPath(t, r.Tree)
}

func checkLeafPath(t *testing.T, h *Hierarchy) {
	t.Helper()
	for i := range h.Nodes {
		n := &h.Nodes[i]
		kind, pruned := contextKind, 1
		if i == len(h.Nodes)-1 {
			kind, pruned = changed, 0
		}
		if n.Parent != i || n.Before != 1<<i || n.After != n.Before || n.Kind != kind ||
			n.Pruned != pruned {
			t.Fatalf("invalid branch at depth %d: %+v", i, n)
		}
	}
}
