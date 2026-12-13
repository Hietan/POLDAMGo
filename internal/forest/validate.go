package forest

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

type span struct {
	id  int
	end uint64
}

// Validation is iterative, including for recursive traces of arbitrary depth.
func (idx *Index) validate() error {
	f := idx.forest
	stacks := make(map[uint64][]span)
	endpoints := make(map[uint64]bool)
	events := uint64(len(f.Nodes))
	first := f.Nodes[0].Entry
	for i := range f.Nodes {
		n := &f.Nodes[i]
		if i > 0 && n.Entry <= f.Nodes[i-1].Entry {
			return fmt.Errorf("node %d: entries out of order", n.ID)
		}
		if n.Exit != nil {
			events++
		}
		if err := validNode(n, first, f.Events); err != nil {
			return fmt.Errorf("node %d: %w", n.ID, err)
		}
		stack, err := nest(stacks[n.Thread], n, endpoints)
		if err != nil {
			return fmt.Errorf("node %d thread %d: %w", n.ID, n.Thread, err)
		}
		stacks[n.Thread] = stack
	}
	if events > f.Events {
		return errors.New("fewer events than method entries and exits")
	}
	return idx.validateHashes()
}

func validNode(n *tree.Node, first, events uint64) error {
	if n.Class == "" || n.Method == "" || n.Descriptor == "" {
		return errors.New("missing method signature")
	}
	if n.Entry-first >= events {
		return errors.New("entry outside event range")
	}
	return validExit(n, first, events)
}

func validExit(n *tree.Node, first, events uint64) error {
	switch n.Outcome {
	case "normal", "exceptional":
		if n.Exit == nil || *n.Exit <= n.Entry || *n.Exit-first >= events {
			return errors.New("invalid exit sequence")
		}
	case "incomplete":
		if n.Exit != nil || n.FlowHash != "" || n.ParamHash != "" {
			return errors.New("incomplete call has an exit or local hash")
		}
	default:
		return fmt.Errorf("unknown outcome %q", n.Outcome)
	}
	return nil
}

func nest(stack []span, n *tree.Node, endpoints map[uint64]bool) ([]span, error) {
	for len(stack) > 0 && stack[len(stack)-1].end < n.Entry {
		delete(endpoints, stack[len(stack)-1].end)
		stack = stack[:len(stack)-1]
	}
	if err := reserveExit(endpoints, n); err != nil {
		return nil, err
	}
	parent := span{end: math.MaxUint64}
	if len(stack) > 0 {
		parent = stack[len(stack)-1]
	}
	if parent.id != n.Parent {
		return nil, fmt.Errorf("expected parent %d, got %d", parent.id, n.Parent)
	}
	// An unclosed child may be dropped when a recorded ancestor exits.
	end := parent.end
	if n.Exit != nil {
		end = *n.Exit
	}
	if parent.id != 0 && n.Exit != nil && end >= parent.end {
		return nil, errors.New("child spans its parent's exit")
	}
	return append(stack, span{id: n.ID, end: end}), nil
}

// Entry order is strictly increasing, so only pending exits can collide
// with another thread. Keep their sequence numbers until their stack unwinds.
func reserveExit(endpoints map[uint64]bool, n *tree.Node) error {
	if endpoints[n.Entry] {
		return errors.New("entry duplicates an exit sequence")
	}
	if n.Exit != nil {
		if endpoints[*n.Exit] {
			return errors.New("duplicate exit sequence")
		}
		endpoints[*n.Exit] = true
	}
	return nil
}

func (idx *Index) validateHashes() error {
	nodes := idx.forest.Nodes
	for i := len(nodes) - 1; i >= 0; i-- {
		n := &nodes[i]
		if err := idx.validatePrimary(n); err != nil {
			return err
		}
		if n.CPP != nil {
			if err := idx.validateSecondary(n); err != nil {
				return err
			}
		}
	}
	return nil
}

func (idx *Index) validatePrimary(n *tree.Node) error {
	schema := idx.Version()
	if !digest(n.FlowHash, schema) || !digest(n.ParamHash, schema) {
		return fmt.Errorf("node %d: invalid local %s digest", n.ID, schema)
	}
	if schema == legacy {
		return validateLegacy(n, idx.forest.Nodes)
	}
	control := tree.Control
	if schema == tree.CPPVersion {
		control = tree.CPPControl
	}
	flow, param := control(n, idx.children(n.ID), idx.forest.Nodes)
	if n.ControlFlowHash != flow || n.ControlParamHash != param {
		return fmt.Errorf("node %d: inconsistent %s control hashes", n.ID, schema)
	}
	return nil
}

func (idx *Index) validateSecondary(n *tree.Node) error {
	h := n.CPP
	if n.Outcome == "incomplete" && (h.FlowHash != "" || h.ParamHash != "") {
		return fmt.Errorf("node %d: incomplete call has local C++ hashes", n.ID)
	}
	if !digest(h.FlowHash, tree.CPPVersion) || !digest(h.ParamHash, tree.CPPVersion) {
		return fmt.Errorf("node %d: invalid local C++ digest", n.ID)
	}
	flow, param := tree.CPPControl(n, idx.children(n.ID), idx.forest.Nodes)
	if h.ControlFlowHash != flow || h.ControlParamHash != param {
		return fmt.Errorf("node %d: inconsistent C++ control hashes", n.ID)
	}
	return nil
}

// A v1 digest cannot be regenerated from the saved subtree summary alone.
// Still reject any parent that claims a digest above a missing child digest.
func validateLegacy(n *tree.Node, nodes []tree.Node) error {
	if n.ControlFlowHash != "" || n.ControlParamHash != "" {
		return fmt.Errorf("node %d: v1 cannot contain v2 control hashes", n.ID)
	}
	if n.Parent == 0 {
		return nil
	}
	parent := &nodes[n.Parent-1]
	if (n.FlowHash == "" && parent.FlowHash != "") ||
		(n.ParamHash == "" && parent.ParamHash != "") {
		return fmt.Errorf("node %d: missing v1 digest hidden by parent", n.ID)
	}
	return nil
}

func digest(s, schema string) bool {
	if s == "" {
		return true
	}
	length := 64
	if schema == tree.CPPVersion {
		length = 16
	}
	if len(s) != length ||
		((schema == tree.CPPVersion || schema == tree.HybridVersion) && strings.ContainsAny(s, "ABCDEF")) {
		return false
	}
	var out [32]byte
	_, err := hex.Decode(out[:], []byte(s))
	return err == nil
}
