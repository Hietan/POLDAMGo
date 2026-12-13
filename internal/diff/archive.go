package diff

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const archiveMagic = "PDD1"

// PDD1 contains one CRC-protected gzip member. The first JSON record carries
// all scalar fields plus the three list lengths. Each root, change and branch
// follows in its own record so encoding/json buffers at most one at a time.
type archiveHeader struct {
	Summary Report `json:"summary"`
	Roots   int    `json:"root_count"`
	Changes int    `json:"change_count"`
	Nodes   int    `json:"branch_count"`
}

// Save persists a self-contained comparison, including its visible hierarchy.
// No tree or trace files are needed to display the result again.
func Save(w io.Writer, r *Report) error {
	if err := validateArchive(r); err != nil {
		return err
	}
	if _, err := io.WriteString(w, archiveMagic); err != nil {
		return err
	}
	zipped, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return err
	}
	writeErr := writeArchive(json.NewEncoder(zipped), r)
	return errors.Join(writeErr, zipped.Close())
}

func writeArchive(enc *json.Encoder, r *Report) error {
	h := archiveHeader{
		Summary: *r,
		Roots:   len(r.Tree.Roots),
		Changes: len(r.Changes),
		Nodes:   len(r.Tree.Nodes),
	}
	tree := *r.Tree
	tree.Nodes = tree.Nodes[:0]
	tree.Roots = tree.Roots[:0]
	h.Summary.Tree = &tree
	h.Summary.Changes = r.Changes[:0]
	if err := enc.Encode(&h); err != nil {
		return err
	}
	if err := writeList(enc, r.Tree.Roots); err != nil {
		return err
	}
	if err := writeList(enc, r.Changes); err != nil {
		return err
	}
	return writeList(enc, r.Tree.Nodes)
}

func writeList[T any](enc *json.Encoder, items []T) error {
	for i := range items {
		if err := enc.Encode(&items[i]); err != nil {
			return err
		}
	}
	return nil
}

// Load reads and verifies a comparison archive. An execution tree must be
// passed to the diff command first.
func Load(path string) (*Report, error) {
	file, err := os.DirFS(filepath.Dir(path)).Open(filepath.Base(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	r, readErr := loadArchive(bufio.NewReader(file))
	if err = errors.Join(readErr, file.Close()); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

func loadArchive(in *bufio.Reader) (*Report, error) {
	var magic [len(archiveMagic)]byte
	if _, err := io.ReadFull(in, magic[:]); err != nil {
		return nil, fmt.Errorf("expected a PDD1 comparison archive: %w", err)
	}
	if string(magic[:]) == "PDM2" || string(magic[:]) == "PDC1" || string(magic[:]) == "PDH1" {
		return nil, errors.New(
			"this is a build tree, not a comparison archive: run poldam diff first",
		)
	}
	if string(magic[:]) != archiveMagic {
		return nil, errors.New("expected a PDD1 comparison archive")
	}
	zipped, err := gzip.NewReader(in)
	if err != nil {
		return nil, err
	}
	zipped.Multistream(false)
	r, readErr := decodeArchive(json.NewDecoder(zipped))
	if closeErr := errors.Join(readErr, zipped.Close()); closeErr != nil {
		return nil, closeErr
	}
	if _, err = in.Peek(1); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after comparison archive")
	}
	return r, nil
}

func decodeArchive(dec *json.Decoder) (*Report, error) {
	dec.DisallowUnknownFields()
	var h archiveHeader
	if err := dec.Decode(&h); err != nil {
		return nil, fmt.Errorf("invalid comparison header: %w", err)
	}
	if err := h.check(); err != nil {
		return nil, err
	}
	r := &h.Summary
	if err := readList(dec, &r.Tree.Roots, h.Roots); err != nil {
		return nil, err
	}
	if err := readList(dec, &r.Changes, h.Changes); err != nil {
		return nil, err
	}
	if err := readList(dec, &r.Tree.Nodes, h.Nodes); err != nil {
		return nil, err
	}
	// gzip verifies its checksum only when read to EOF.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fmt.Errorf("invalid comparison footer: %w", err)
		}
		return nil, errors.New("unexpected record after comparison tree")
	}
	if err := validateArchive(r); err != nil {
		return nil, err
	}
	return r, nil
}

func (h *archiveHeader) check() error {
	r := &h.Summary
	if r.Tree == nil || len(r.Changes) != 0 || len(r.Tree.Roots) != 0 || len(r.Tree.Nodes) != 0 {
		return errors.New("invalid comparison header lists")
	}
	if h.Roots < 0 || h.Changes < 0 || h.Nodes < h.Roots || h.Nodes < h.Changes {
		return errors.New("invalid comparison record counts")
	}
	return validateSummary(r)
}

func readList[T any](dec *json.Decoder, list *[]T, n int) error {
	// Do not reserve memory based on an untrusted record count.
	var zero T
	for i := range n {
		*list = append(*list, zero)
		if err := dec.Decode(&(*list)[i]); err != nil {
			return fmt.Errorf("invalid comparison record %d: %w", i+1, err)
		}
	}
	return nil
}

func validateSummary(r *Report) error {
	if r.Version != reportVersion || !supported(r.Schema) {
		return fmt.Errorf("unsupported comparison schema %q / %q", r.Version, r.Schema)
	}
	if _, err := axes(r.Mode); err != nil {
		return err
	}
	for _, n := range []int{
		r.Before, r.After, r.Compared, r.Pruned, r.FlowSkipped, r.ParamSkipped,
		r.Added, r.Removed, r.Changed, r.BothChanged, r.Unanchored, r.Unknown, r.Hidden, r.Omitted, r.Tree.Pruned,
	} {
		if n < 0 {
			return errors.New("negative comparison count")
		}
	}
	summary := *r
	summary.finalize()
	if summary.Status != r.Status {
		return errors.New("comparison status disagrees with totals")
	}
	return nil
}

func validateArchive(r *Report) error {
	if r == nil || r.Tree == nil {
		return errors.New("comparison archive requires a hierarchy")
	}
	if err := validateSummary(r); err != nil {
		return err
	}
	if err := validateChanges(r); err != nil {
		return err
	}
	return validateBranches(r)
}

func validSides(kind string, before, after int) bool {
	switch kind {
	case added:
		return before == 0 && after > 0
	case removed:
		return before > 0 && after == 0
	case contextKind:
		return before > 0 || after > 0
	case changed, unknown, legacyKind, subtreeKind:
		return before > 0 && after > 0
	default:
		return false
	}
}

func validSourceID(id, parent, count int) bool {
	if id == 0 {
		return parent == 0
	}
	return parent >= 0 && parent < id && id <= count
}

func validBranch(r *Report, n *Branch) bool {
	if n.Pruned < 0 || n.Class == "" || n.Method == "" || n.Descriptor == "" {
		return false
	}
	if !validEvidence(r, n) || !validSides(n.Kind, n.Before, n.After) ||
		!validSourceID(n.Before, n.BeforeParent, r.Before) ||
		!validSourceID(n.After, n.AfterParent, r.After) {
		return false
	}
	return validStates(n)
}

func validStates(n *Branch) bool {
	for _, state := range []string{n.FH, n.PH, n.CFH, n.CPH} {
		switch state {
		case statusEqual, changed, unknown, notApplicable, notSelected:
		default:
			return false
		}
	}
	return true
}

func validateChanges(r *Report) error {
	changes := r.Changes
	for i := range r.Tree.Nodes {
		n := &r.Tree.Nodes[i]
		if n.Kind == contextKind {
			continue
		}
		if len(changes) == 0 || !sameFinding(n, &changes[0]) {
			return fmt.Errorf("branch %d disagrees with change list", i+1)
		}
		for _, delta := range []string{changes[0].Flow, changes[0].Param} {
			if delta != "" && delta != changed && delta != unknown {
				return fmt.Errorf("invalid change state at branch %d", n.ID)
			}
		}
		changes = changes[1:]
	}
	if len(changes) != 0 {
		return errors.New("unlinked comparison changes")
	}
	return nil
}

func sameFinding(n *Branch, c *Change) bool {
	return sameEvidence(n.Evidence, c.Evidence) && c.Kind == n.Kind &&
		c.Before == n.Before && c.After == n.After &&
		c.BeforeParent == n.BeforeParent && c.AfterParent == n.AfterParent &&
		c.Method == n.Method && c.Class == n.Class &&
		c.Descriptor == n.Descriptor
}

// Walk the links of previously validated nodes to ensure depth-first order.
// Each link is climbed at most once, with no stack proportional to tree depth.
func validParent(nodes []Branch, i int) bool {
	n := &nodes[i]
	previous := i
	for previous != 0 && previous != n.Parent {
		previous = nodes[previous-1].Parent
	}
	if n.Parent == 0 {
		return true
	}
	if previous != n.Parent {
		return false
	}
	p := &nodes[previous-1]
	return (n.Before == 0 || n.BeforeParent == p.Before) &&
		(n.After == 0 || n.AfterParent == p.After)
}

func validateBranches(r *Report) error {
	roots := r.Tree.Roots
	for i := range r.Tree.Nodes {
		n := &r.Tree.Nodes[i]
		if n.ID != i+1 || !validBranch(r, n) {
			return fmt.Errorf("invalid branch %d", i+1)
		}
		if !validParent(r.Tree.Nodes, i) {
			return fmt.Errorf("branch %d has invalid DFS parent %d", n.ID, n.Parent)
		}
		if n.Parent == 0 {
			if len(roots) == 0 || roots[0] != n.ID {
				return fmt.Errorf("branch %d missing from roots", n.ID)
			}
			roots = roots[1:]
		}
	}
	if len(roots) != 0 {
		return errors.New("extra comparison roots")
	}
	return nil
}
