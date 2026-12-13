// Package store encodes indexed POLDAMGo forests for subtree comparison.
// A little-endian header and a fixed-size directory precede interleaved node
// and child-list records. ID zero holds the ordered list of roots.
// CRC-32 detects accidental corruption in the blocks actually read.
package store

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

const (
	version     = tree.V2Version
	magic       = "PDM2\r\n\x1a\n"
	cppMagic    = "PDC1\r\n\x1a\n"
	hybridMagic = "PDH1\r\n\x1a\n"
	checksum    = 4
	headerSize  = 8 + 8 + 8 + 8 + checksum
	slotSize    = 8 + 8 + 8 + checksum
	digestCount = 4
	digestStart = 4*8 + 1
	cppWidth    = 8
	hybridStart = digestStart + digestCount*sha256.Size
	maxSize     = 1 << 20 // Larger than three maximum-size JVM names.
	pageSize    = 16 << 10
)

// Keep the directory and header layouts identical. The magic value selects the
// hash semantics and the number and width of the digest slots in a node.
type layout struct {
	magic, version string
	width          int
}

var layouts = [...]layout{
	{magic, version, sha256.Size},
	{cppMagic, tree.CPPVersion, cppWidth},
	{hybridMagic, tree.HybridVersion, sha256.Size},
}

func identify(signature string) (layout, bool) {
	for _, l := range layouts {
		if l.magic == signature {
			return l, true
		}
	}
	return layout{}, false
}

func (l layout) nameOffset() int {
	if l.version == tree.HybridVersion {
		return hybridStart + digestCount*cppWidth
	}
	return digestStart + digestCount*l.width
}

func (l layout) minSize() int { return l.nameOffset() + 3 + checksum }

// An unrepresentable offset/count is invalid wherever it appears.
func readInt(raw []byte) int {
	n := binary.LittleEndian.Uint64(raw)
	if n > math.MaxInt {
		return -1
	}
	return int(n)
}

// Seed the checksum with the node ID to detect a swapped directory entry.
func seed(id int) uint32 {
	var data [8]byte
	if id >= 0 {
		binary.LittleEndian.PutUint64(data[:], uint64(id))
	}
	return crc32.ChecksumIEEE(data[:])
}

func seal(data []byte, id int) {
	end := len(data) - checksum
	sum := crc32.Update(seed(id), crc32.IEEETable, data[:end])
	binary.LittleEndian.PutUint32(data[end:], sum)
}

func valid(data []byte, id int) bool {
	end := len(data) - checksum
	return crc32.Update(
		seed(id),
		crc32.IEEETable,
		data[:end],
	) == binary.LittleEndian.Uint32(
		data[end:],
	)
}

func (l layout) nodeSize(n *tree.Node) int {
	return l.minSize() + len(n.Class) + len(n.Method) + len(n.Descriptor) + len(n.Outcome)
}

func (l layout) validate(n *tree.Node) error {
	if n.Class == "" || n.Method == "" || n.Descriptor == "" {
		return errors.New("missing method signature")
	}
	if (l.version == tree.HybridVersion) != (n.CPP != nil) {
		return errors.New("unexpected or missing C++ digest group for tree format")
	}
	if err := validateGroup(mainRefs(n), n.Outcome); err != nil {
		return err
	}
	if n.CPP != nil {
		if err := validateGroup(cppRefs(n.CPP), n.Outcome); err != nil {
			return err
		}
	}
	return validateOutcome(n)
}

func validateGroup(h digestRefs, outcome string) error {
	flow, param := *h[0], *h[1]
	if (*h[2] != "" && flow == "") || (*h[3] != "" && param == "") {
		return errors.New("control digest without a local digest")
	}
	if outcome == "incomplete" && (flow != "" || param != "") {
		return errors.New("unexpected digest on incomplete invocation")
	}
	return nil
}

func validateOutcome(n *tree.Node) error {
	switch n.Outcome {
	case "normal", "exceptional":
		if n.Exit == nil || *n.Exit <= n.Entry {
			return errors.New("invalid exit sequence")
		}
	case "incomplete":
		if n.Exit != nil {
			return errors.New("unexpected exit on incomplete invocation")
		}
	default:
		return errors.New("invalid outcome")
	}
	return nil
}

func (l layout) encode(data []byte, n *tree.Node) error {
	if err := l.validate(n); err != nil {
		return err
	}
	if n.Parent < 0 {
		return errors.New("negative parent ID")
	}
	binary.LittleEndian.PutUint64(data, uint64(n.Parent))
	binary.LittleEndian.PutUint64(data[8:], n.Thread)
	binary.LittleEndian.PutUint64(data[16:], n.Entry)
	if n.Exit != nil {
		binary.LittleEndian.PutUint64(data[24:], *n.Exit)
	}
	if err := l.putDigests(data, n); err != nil {
		return err
	}
	offset := l.nameOffset()
	for _, s := range []string{n.Class, n.Method, n.Descriptor, n.Outcome} {
		if strings.IndexByte(s, 0) >= 0 {
			return errors.New("NUL in signature")
		}
		offset += copy(data[offset:], s) + 1
	}
	seal(data, n.ID)
	return nil
}

// The low four presence bits belong to the primary digests. PDH1 uses the
// remaining four bits for C++ digests, keeping zero distinct from missing.
type digestGroup struct {
	offset, width, firstBit int
}

type digestRefs [digestCount]*string

func mainRefs(n *tree.Node) digestRefs {
	return digestRefs{&n.FlowHash, &n.ParamHash, &n.ControlFlowHash, &n.ControlParamHash}
}

func cppRefs(h *tree.CPPHashes) digestRefs {
	return digestRefs{&h.FlowHash, &h.ParamHash, &h.ControlFlowHash, &h.ControlParamHash}
}

var additional = digestGroup{hybridStart, cppWidth, digestCount}

func (l layout) putDigests(data []byte, n *tree.Node) error {
	primary := digestGroup{digestStart, l.width, 0}
	if err := primary.put(data, mainRefs(n), l.version); err != nil {
		return err
	}
	if n.CPP != nil {
		return additional.put(data, cppRefs(n.CPP), l.version)
	}
	return nil
}

func (g digestGroup) put(data []byte, refs digestRefs, schema string) error {
	for i, ref := range refs {
		s := *ref
		if s == "" {
			continue
		}
		if len(s) != g.width*2 || (schema != version && strings.ContainsAny(s, "ABCDEF")) {
			return fmt.Errorf("invalid %s digest", schema)
		}
		if _, err := hex.Decode(data[g.offset+i*g.width:], []byte(s)); err != nil {
			return err
		}
		data[32] |= 1 << (g.firstBit + i)
	}
	return nil
}

func (g digestGroup) get(data []byte, refs digestRefs) {
	for i, dest := range refs {
		if data[32]&(1<<(g.firstBit+i)) != 0 {
			pos := g.offset + i*g.width
			*dest = hex.EncodeToString(data[pos : pos+g.width])
		}
	}
}

// The three JVM names and the outcome share one backing string.
func (l layout) decode(data []byte, id int) (tree.Node, error) {
	var n tree.Node
	if !valid(data, id) || (l.version != tree.HybridVersion && data[32] >= 1<<digestCount) {
		return n, fmt.Errorf("corrupt node %d", id)
	}
	parent := readInt(data)
	if parent < 0 || parent >= id {
		return n, fmt.Errorf("invalid parent for node %d", id)
	}
	n.ID, n.Parent = id, parent
	n.Thread = binary.LittleEndian.Uint64(data[8:])
	n.Entry = binary.LittleEndian.Uint64(data[16:])
	exit := binary.LittleEndian.Uint64(data[24:])
	if exit != 0 {
		n.Exit = &exit
	}
	names := strings.SplitN(string(data[l.nameOffset():len(data)-checksum]), "\x00", 4)
	if len(names) != 4 {
		return n, fmt.Errorf("invalid signature at node %d", id)
	}
	n.Class, n.Method, n.Descriptor, n.Outcome = names[0], names[1], names[2], names[3]
	primary := digestGroup{digestStart, l.width, 0}
	primary.get(data, mainRefs(&n))
	if l.version == tree.HybridVersion {
		n.CPP = &tree.CPPHashes{}
		additional.get(data, cppRefs(n.CPP))
	}
	err := l.validate(&n)
	return n, err
}
