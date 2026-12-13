// Package diff compares ordered invocation forests by pruning equal Merkle subtrees.
package diff

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// Source allows pruning before loading any child records. ID 0 denotes the forest.
type Source interface {
	Version() string
	Len() int
	Issues() uint64
	Children(parent int) ([]int, error)
	Node(id int) (tree.Node, error)
}

// Options scopes the comparison separately from the displayed changes.
type Options struct {
	Tree    bool // Capture ancestors for a hierarchical output.
	Mode    string
	Root    string
	Target  *regexp.Regexp
	Display *regexp.Regexp
	Limit   int
	Quick   bool
}

// Change describes one corresponding call or one unmatched subtree root.
type Change struct {
	Kind         string    `json:"kind"`
	Before       int       `json:"before,omitempty"`
	After        int       `json:"after,omitempty"`
	BeforeParent int       `json:"before_parent,omitempty"`
	AfterParent  int       `json:"after_parent,omitempty"`
	Class        string    `json:"class"`
	Method       string    `json:"method"`
	Descriptor   string    `json:"descriptor"`
	Flow         string    `json:"flow,omitempty"`
	Param        string    `json:"param,omitempty"`
	Evidence     *Evidence `json:"evidence,omitempty"`
}

// Report counts all findings independently of output filters and truncation.
type Report struct {
	Tree         *Hierarchy `json:"tree,omitempty"`
	Version      string     `json:"version"`
	Schema       string     `json:"tree_version"`
	Mode         string     `json:"mode"`
	Status       string     `json:"status"`
	Quick        bool       `json:"quick"`
	Before       int        `json:"before_nodes"`
	After        int        `json:"after_nodes"`
	InputIssues  uint64     `json:"input_issues"`
	Compared     int        `json:"compared_pairs"`
	Pruned       int        `json:"pruned_subtrees"`
	FlowSkipped  int        `json:"flow_shortcuts"`
	ParamSkipped int        `json:"param_shortcuts"`
	Added        int        `json:"added"`
	Removed      int        `json:"removed"`
	Changed      int        `json:"changed"`
	BothChanged  int        `json:"both_changed"`
	Unanchored   int        `json:"unanchored_pairs"`
	Unknown      int        `json:"unknown"`
	Hidden       int        `json:"filtered"`
	Omitted      int        `json:"omitted"`
	Changes      []Change   `json:"changes"`
}

const (
	bothMode        = "both"
	flowMode        = "flow"
	paramMode       = "param"
	statusEqual     = "equal"
	statusDifferent = "different"
	subtreeKind     = "subtree"
	legacyKind      = "legacy_subtree"
	reportVersion   = "poldamgo/diff-v1"
	treeVersion     = tree.V2Version
	flow            = 1
	param           = 2
	legacy          = "poldamgo/v1"
	changed         = "changed"
	unknown         = "unknown"
	added           = "added"
	removed         = "removed"
)

type engine struct {
	path        lineage
	left, right Source
	opts        Options
	report      Report
	separate    map[int]int
}

func axes(mode string) (int, error) {
	switch mode {
	case flowMode:
		return flow, nil
	case paramMode:
		return param, nil
	case bothMode:
		return flow | param, nil
	default:
		return 0, fmt.Errorf("unknown mode %q: use flow, param or both", mode)
	}
}

func supported(version string) bool {
	return version == legacy || version == treeVersion || version == tree.CPPVersion ||
		version == tree.HybridVersion
}

// Compare processes all differing branches iteratively. It never aligns on runtime IDs.
func Compare(before, after Source, opts Options) (*Report, error) {
	if !supported(before.Version()) {
		return nil, fmt.Errorf("unsupported tree version %q", before.Version())
	}
	if before.Version() != after.Version() {
		return nil, fmt.Errorf(
			"incompatible tree versions %q and %q: rebuild from logs with matching --hash hybrid, cpp or v2",
			before.Version(),
			after.Version(),
		)
	}
	if opts.Mode == "" {
		opts.Mode = bothMode
	}
	if opts.Quick && opts.Target != nil {
		return nil, errors.New("--quick cannot restrict comparisons to descendant classes")
	}
	if opts.Limit < 0 {
		return nil, errors.New("negative result limit")
	}
	active, err := axes(opts.Mode)
	if err != nil {
		return nil, err
	}
	d := newEngine(before, after, opts)
	if err := d.walk(active); err != nil {
		return nil, err
	}
	d.report.finalize()
	return &d.report, nil
}

func newEngine(before, after Source, opts Options) *engine {
	d := &engine{left: before, right: after, opts: opts}
	d.report = Report{
		Version: reportVersion, Quick: opts.Quick, Schema: before.Version(), Mode: opts.Mode,
		Before: before.Len(), After: after.Len(), InputIssues: before.Issues() + after.Issues(),
		Changes: []Change{},
	}
	if opts.Tree {
		d.report.Tree = &Hierarchy{Roots: []int{}, Nodes: []Branch{}}
	}
	return d
}

func (r *Report) finalize() {
	switch {
	case r.Added+r.Removed+r.Changed > 0:
		r.Status = statusDifferent
	case r.Unknown > 0 || r.InputIssues > 0:
		r.Status = unknown
	default:
		r.Status = statusEqual
	}
}

func (d *engine) walk(active int) error {
	a, err := roots(d.left, d.opts.Root)
	if err != nil {
		return err
	}
	b, err := roots(d.right, d.opts.Root)
	if err != nil {
		return err
	}
	if len(a)+len(b) == 0 {
		return fmt.Errorf("no matching roots for %q", d.opts.Root)
	}
	return d.visit(&siblings{left: a, right: b, active: active})
}

func (d *engine) visit(start *siblings) error {
	stack := []siblings{*start}
	for len(stack) > 0 {
		last := len(stack) - 1
		row := &stack[last]
		if row.empty() {
			stack[last] = siblings{}
			stack = stack[:last]
			continue
		}
		next, stepErr := d.step(row)
		if stepErr != nil {
			return stepErr
		}
		// Tail calls (including very deep chains) need no extra stack frame.
		if row.empty() {
			*row = next
		} else if !next.empty() {
			stack = append(stack, next)
		}
	}
	return nil
}

func roots(src Source, selector string) ([]int, error) {
	ids, err := src.Children(0)
	if selector == "" || err != nil {
		return ids, err
	}
	root, err := tree.ParseRoot(selector)
	if err != nil {
		return nil, err
	}

	var found []int
	err = selectRoots(src, ids, func(n *tree.Node, _ int) bool {
		if !root.Matches(n.Class, n.Method, n.Descriptor) {
			return false
		}
		found = append(found, n.ID)
		return true
	})
	return found, err
}

// selectRoots walks to a selection boundary, retaining only pending siblings.
func selectRoots(src Source, ids []int, take func(*tree.Node, int) bool) error {
	type cursor struct {
		ids   []int
		depth int
	}
	todo := []cursor{{ids: ids}}
	for len(todo) > 0 {
		i := len(todo) - 1
		if len(todo[i].ids) == 0 {
			todo = todo[:i]
			continue
		}
		id, depth := todo[i].ids[0], todo[i].depth
		todo[i].ids = todo[i].ids[1:]
		if len(todo[i].ids) == 0 {
			todo[i] = cursor{}
			todo = todo[:i]
		}
		n, readErr := src.Node(id)
		if readErr != nil {
			return readErr
		}
		if take(&n, depth) {
			continue
		}
		children, childErr := src.Children(id)
		if childErr != nil {
			return childErr
		}
		if len(children) > 0 {
			todo = append(todo, cursor{children, depth + 1})
		}
	}
	return nil
}

func (d *engine) step(row *siblings) (siblings, error) {
	d.resume(row.depth)
	a, b, err := d.next(row)
	if err != nil {
		return siblings{}, err
	}
	if a.ID == 0 || b.ID == 0 {
		return siblings{}, d.unmatched(&a, &b)
	}
	// A selected child pair gets its own root. Avoid rescanning nested candidates.
	if row.depth > 0 && d.separate[a.ID] == b.ID {
		return siblings{}, nil
	}
	d.report.Compared++
	active := d.remaining(&a, &b, row.active)
	if active == 0 {
		d.fold()
		return siblings{}, nil
	}
	return d.detail(&a, &b, active)
}

func (d *engine) detail(a, b *tree.Node, active int) (siblings, error) {
	facts := d.evidence(a, b)
	d.descend(a, b, facts)
	if d.inScope(a) {
		d.classify(a, b, active, facts)
	}
	if d.opts.Quick {
		return siblings{}, nil
	}
	left, err := d.left.Children(a.ID)
	if err != nil {
		return siblings{}, err
	}
	right, err := d.right.Children(b.ID)
	return siblings{left: left, right: right, active: active, depth: len(d.path)}, err
}

func equal(x, y string) bool { return x != "" && x == y }

func (d *engine) remaining(a, b *tree.Node, active int) int {
	if active&flow != 0 && sameFlow(a, b) {
		d.report.FlowSkipped++
		active &^= flow
	}
	if active&param != 0 && sameParam(a, b) {
		d.report.ParamSkipped++
		active &^= param
	}
	return active
}

func delta(active bool, a, b string) string {
	switch {
	case !active || equal(a, b):
		return ""
	case a == "" || b == "":
		return unknown
	default:
		return changed
	}
}

func (d *engine) classify(a, b *tree.Node, active int, facts *Evidence) {
	fh, ph := d.differences(a, b, active, facts)
	if fh == "" && ph == "" {
		return
	}
	kind := unknown
	if fh == changed || ph == changed {
		kind = d.changeKind()
		d.report.Changed++
	}
	if fh == changed && ph == changed {
		d.report.BothChanged++
	}
	if fh == unknown || ph == unknown || facts.partial(d.opts.Quick) {
		d.report.Unknown++
	}
	d.record(&Change{
		Kind:         kind,
		Before:       a.ID,
		After:        b.ID,
		BeforeParent: a.Parent,
		AfterParent:  b.Parent,
		Class:        a.Class,
		Method:       a.Method,
		Descriptor:   a.Descriptor,
		Flow:         fh,
		Param:        ph,
		Evidence:     facts,
	})
}

func (d *engine) record(change *Change) {
	r := &d.report
	if d.opts.Display != nil && !d.opts.Display.MatchString(change.Class) {
		r.Hidden++
		return
	}
	if d.opts.Limit > 0 && len(r.Changes) >= d.opts.Limit {
		r.Omitted++
		return
	}
	r.Changes = append(r.Changes, *change)
	d.show(change.Kind)
}

func (d *engine) differences(a, b *tree.Node, active int, facts *Evidence) (fh, ph string) {
	if facts != nil {
		return facts.deltas(active, d.opts.Quick)
	}
	if d.opts.Quick {
		return delta(
				active&flow != 0,
				a.ControlFlowHash,
				b.ControlFlowHash,
			), delta(
				active&param != 0,
				a.ControlParamHash,
				b.ControlParamHash,
			)
	}
	return delta(
			active&flow != 0,
			a.FlowHash,
			b.FlowHash,
		), delta(
			active&param != 0,
			a.ParamHash,
			b.ParamHash,
		)
}

func (d *engine) changeKind() string {
	switch {
	case d.report.Schema == legacy:
		return legacyKind
	case d.opts.Quick:
		return subtreeKind
	default:
		return changed
	}
}
