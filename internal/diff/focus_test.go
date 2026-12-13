package diff

import (
	"bytes"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

func TestNestedCandidates(t *testing.T) {
	t.Parallel()
	makeChain := func(class, hash string) Source {
		parent := tree.Node{
			Class:            class,
			Method:           "outer",
			Descriptor:       voidDescriptor,
			FlowHash:         hash,
			ParamHash:        hash,
			ControlFlowHash:  "same",
			ControlParamHash: "same",
		}
		child := parent
		child.Method = "nested"
		return methodTree(t, tree.CPPVersion, parent, child)
	}
	old, newer := makeChain("pkg/Caller", "a"), makeChain("pkg.Caller", "b")
	m := compareMethods(t, old, newer, MethodOptions{})
	r, err := CandidateTrees(old, newer, m, 0)
	if err != nil {
		t.Fatal(err)
	}
	if r.Changed != 2 || r.Compared != 2 || len(r.Tree.Roots) != 2 {
		t.Fatal(r)
	}
	var saved bytes.Buffer
	if err = Save(&saved, r); err != nil {
		t.Fatal(err)
	}
}

func TestCandidateExcess(t *testing.T) {
	t.Parallel()
	a, b := flat(t, "a1"), flat(t, "a1", "a1")
	for _, pair := range [][2]Source{{a, b}, {b, a}} {
		left, right := pair[0], pair[1]
		m := compareMethods(t, left, right, MethodOptions{})
		r, err := CandidateTrees(left, right, m, 0)
		if err != nil || r.Added+r.Removed != 1 || r.Changed != 0 {
			t.Fatal(r, err)
		}
	}
}

func TestSelectedCandidateRoot(t *testing.T) {
	t.Parallel()
	a, b := flat(t, "a1", "b1"), flat(t, "a2", "b3")
	m := compareMethods(t, a, b, MethodOptions{Root: "lib.API#a"})
	if m.Common != 1 || m.Either != 1 {
		t.Fatal(m)
	}
	if _, err := CompareMethods(a, b, MethodOptions{Root: "lib.API#x"}); err == nil {
		t.Fatal("missing root accepted")
	}
}
