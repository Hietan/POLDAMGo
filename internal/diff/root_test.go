package diff

import (
	"slices"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/forest"
	"github.com/Hietan/POLDAMGo/internal/tree"
)

func TestRootSelectsNestedOverload(t *testing.T) {
	t.Parallel()
	const inner = "(I)I"
	call := func(id, parent int, desc string) tree.Node {
		return tree.Node{ID: id, Parent: parent, Class: "a/B", Method: "run", Descriptor: desc}
	}
	idx, err := forest.New(&tree.Forest{
		Version: current,
		Roots:   []int{1, 4},
		Nodes: []tree.Node{
			call(1, 0, "(J)I"),
			call(2, 1, inner),
			call(3, 2, inner),
			call(4, 0, inner),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for selector, want := range map[string][]int{
		"a.B#run":     {1, 4},
		"a/B#run(I)I": {2, 4},
		"a.B#run(J)I": {1},
		"a.B#run(I)V": nil,
	} {
		got, rootErr := roots(idx, selector)
		if rootErr != nil || !slices.Equal(got, want) {
			t.Errorf("roots(%s) = %v, %v, want %v", selector, got, rootErr, want)
		}
	}
}
