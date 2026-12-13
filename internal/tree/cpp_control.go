package tree

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
)

const (
	// CPPVersion describes the 64-bit libc++ profile of the original C++ implementation.
	CPPVersion = "poldamgo/cpp-libcxx64-v1"
	// V2Version describes the ordered SHA-256 profile based on return values.
	V2Version = "poldamgo/v2"
	// HybridVersion stores both sets of digests on a single shared tree.
	HybridVersion = "poldamgo/hybrid-v1"
)

// HashVersion returns the schema for a requested trace hashing mode.
func HashVersion(mode string) (string, error) {
	switch mode {
	case "", "hybrid":
		return HybridVersion, nil
	case "cpp":
		return CPPVersion, nil
	case "v2":
		return V2Version, nil
	default:
		return "", fmt.Errorf("unknown hash mode %q: choose hybrid, cpp or v2", mode)
	}
}

func digest64(value uint64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], value)
	return hex.EncodeToString(buf[:])
}

// The original uses std::hash<size_t> on the sum, which is the identity
// for this ABI. Overflow wraps modulo 2^64. A missing digest is distinct
// from a known zero and only invalidates its own axis.
type cppSum struct {
	value   uint64
	missing bool
}

func (s *cppSum) add(hash string) {
	v, err := strconv.ParseUint(hash, 16, 64)
	if err != nil || len(hash) != 16 {
		s.missing = true
		return
	}
	s.value += v
}

func (s *cppSum) finish(hash string) string {
	total := *s
	total.add(hash)
	if total.missing {
		return ""
	}
	return digest64(total.value)
}

type cppSums struct{ flow, param cppSum }

func (s *cppSums) push(n *Node) {
	if n.CPP != nil {
		s.flow.add(n.CPP.ControlFlowHash)
		s.param.add(n.CPP.ControlParamHash)
		return
	}
	s.flow.add(n.ControlFlowHash)
	s.param.add(n.ControlParamHash)
}

func (s *cppSums) finish(n *Node) (flow, param string) {
	if n.Outcome == unfinished {
		return "", ""
	}
	if n.CPP != nil {
		return s.flow.finish(n.CPP.FlowHash), s.param.finish(n.CPP.ParamHash)
	}
	return s.flow.finish(n.FlowHash), s.param.finish(n.ParamHash)
}

// CPPControl verifies a saved node's additive hashes using its direct children.
func CPPControl(n *Node, children []int, nodes []Node) (flow, param string) {
	var acc cppSums
	for _, id := range children {
		if id < 1 || id > len(nodes) {
			return "", ""
		}
		acc.push(&nodes[id-1])
	}
	return acc.finish(n)
}
