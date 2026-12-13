package tree

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// Each frame accumulates only its own event names. Reuse the scratch buffer
// across every thread and event, including very long loops in a single frame.
func (b *builder) record(f *frame, fields ...string) {
	b.scratch = encodeFields(b.scratch[:0], fields...)
	f.flow.Write(b.scratch)
}

func encodeFields(dst []byte, fields ...string) []byte {
	for _, field := range fields {
		dst = binary.AppendUvarint(dst, uint64(len(field)))
		dst = append(dst, field...)
	}
	return dst
}

func toHex(digest []byte) string {
	var buf [sha256.Size * 2]byte
	hex.Encode(buf[:], digest)
	return string(buf[:])
}

func digest(fields ...string) string {
	var scratch [256]byte
	sum := sha256.Sum256(encodeFields(scratch[:0], fields...))
	return toHex(sum[:])
}

// Fold the fixed-size child digests from left to right. This stores 32 bytes
// per axis per frame even when a call has millions of immediate children.
type chain struct {
	sum         [sha256.Size]byte
	unavailable bool
}

func (c *chain) push(child string) {
	if c.unavailable {
		return
	}
	if len(child) != sha256.Size*2 {
		c.unavailable = true
		return
	}
	var block [sha256.Size * 3]byte
	copy(block[:], c.sum[:])
	copy(block[sha256.Size:], child)
	c.sum = sha256.Sum256(block[:])
}

func (c *chain) finish(n *Node, tag, local string) string {
	if c.unavailable || len(local) != sha256.Size*2 {
		return ""
	}
	return digest(tag, n.Class, n.Method, n.Descriptor, local, string(c.sum[:]))
}

type controls struct{ flow, param chain }

func (c *controls) push(n *Node) {
	c.flow.push(n.ControlFlowHash)
	c.param.push(n.ControlParamHash)
}

func (c *controls) finish(n *Node) (flow, param string) {
	if n.Outcome == unfinished {
		return "", ""
	}
	return c.flow.finish(n, "cfh/v2", n.FlowHash), c.param.finish(n, "cph/v2", n.ParamHash)
}

// Control computes CFH and CPH from local hashes and direct children in
// invocation order. Children are 1-based IDs in nodes, processed bottom up.
// An unavailable child digest invalidates only its own axis.
func Control(n *Node, children []int, nodes []Node) (flow, param string) {
	var c controls
	for _, id := range children {
		if id < 1 || id > len(nodes) {
			return "", ""
		}
		c.push(&nodes[id-1])
	}
	return c.finish(n)
}
