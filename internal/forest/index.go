// Package forest validates saved invocation trees and indexes direct children.
package forest

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

const (
	legacy  = "poldamgo/v1"
	current = tree.V2Version
)

// Index stores all child lists in one contiguous array. ID zero denotes a
// virtual parent for roots. The index and its underlying forest are read-only.
type Index struct {
	forest  *tree.Forest
	offsets []int
	ids     []int
}

// New indexes a trusted, freshly built forest without rehashing it. Use Load
// instead when accepting a saved forest from a file.
func New(f *tree.Forest) (*Index, error) {
	if f == nil {
		return nil, errors.New("nil forest")
	}
	switch f.Version {
	case legacy, current, tree.CPPVersion, tree.HybridVersion:
	default:
		return nil, fmt.Errorf("unsupported forest version %q", f.Version)
	}
	hybrid := f.Version == tree.HybridVersion
	n := len(f.Nodes)
	idx := &Index{forest: f, offsets: make([]int, n+2), ids: make([]int, n)}
	for i := range f.Nodes {
		node := &f.Nodes[i]
		if !validID(node, i) {
			return nil, fmt.Errorf("node %d: invalid ID %d or parent %d", i+1, node.ID, node.Parent)
		}
		if hybrid != (node.CPP != nil) {
			return nil, fmt.Errorf(
				"node %d: C++ digest group does not match %s",
				node.ID,
				f.Version,
			)
		}
		idx.offsets[node.Parent]++
	}
	// Convert counts to exclusive ends. Filling backwards turns those ends
	// into starts without a second cursor table, preserving sibling order.
	for i := 1; i < len(idx.offsets); i++ {
		idx.offsets[i] += idx.offsets[i-1]
	}
	for i := n - 1; i >= 0; i-- {
		parent := f.Nodes[i].Parent
		idx.offsets[parent]--
		idx.ids[idx.offsets[parent]] = i + 1
	}
	if !slices.Equal(f.Roots, idx.children(0)) {
		return nil, errors.New("forest roots do not match parent IDs in entry order")
	}
	return idx, nil
}

func validID(node *tree.Node, i int) bool {
	return node.ID == i+1 && node.Parent >= 0 && node.Parent < node.ID
}

// Version identifies the hash and serialization scheme.
func (idx *Index) Version() string { return idx.forest.Version }

// Len returns the number of invocation nodes.
func (idx *Index) Len() int { return len(idx.forest.Nodes) }

// Issues reports the original build's total warning count.
func (idx *Index) Issues() uint64 { return idx.forest.Issues }

// Node looks up one invocation by its one-based ID.
func (idx *Index) Node(id int) (tree.Node, error) {
	if id < 1 || id > idx.Len() {
		return tree.Node{}, fmt.Errorf("invalid node ID %d", id)
	}
	return idx.forest.Nodes[id-1], nil
}

// Children returns a borrowed, read-only slice of the direct child IDs in
// invocation order. Request parent zero to obtain all root IDs.
func (idx *Index) Children(parent int) ([]int, error) {
	if parent < 0 || parent > idx.Len() {
		return nil, fmt.Errorf("invalid parent ID %d", parent)
	}
	return idx.children(parent), nil
}

func (idx *Index) children(parent int) []int {
	start, end := idx.offsets[parent], idx.offsets[parent+1]
	return idx.ids[start:end:end]
}
