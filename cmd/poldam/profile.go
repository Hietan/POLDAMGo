package main

import (
	"fmt"

	"github.com/Hietan/POLDAMGo/internal/diff"
	"github.com/Hietan/POLDAMGo/internal/tree"
)

func savedMode(version string) string {
	switch version {
	case tree.CPPVersion:
		return "cpp"
	case tree.V2Version:
		return "v2"
	default:
		return "hybrid"
	}
}

// projection serves one stored profile without reconstructing or rescanning
// any nodes. Underlying storage is still closed by the owning input.
type projection struct {
	diff.Source

	schema string
}

func (p projection) Version() string { return p.schema }
func (p projection) Node(id int) (tree.Node, error) {
	n, err := p.Source.Node(id)
	if err != nil {
		return tree.Node{}, err
	}
	if n.CPP == nil {
		return tree.Node{}, fmt.Errorf("missing hybrid component at node %d", id)
	}
	if p.schema == tree.CPPVersion {
		n.FlowHash, n.ParamHash = n.CPP.FlowHash, n.CPP.ParamHash
		n.ControlFlowHash, n.ControlParamHash = n.CPP.ControlFlowHash, n.CPP.ControlParamHash
	}
	n.CPP = nil
	return n, nil
}
