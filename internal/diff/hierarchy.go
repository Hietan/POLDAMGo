package diff

import "github.com/Hietan/POLDAMGo/internal/tree"

// Hierarchy retains the union of the visible paths in alignment order.
// Pruned counts skipped roots. Pruning inside a call belongs to that branch.
type Hierarchy struct {
	Roots  []int    `json:"roots"`
	Nodes  []Branch `json:"nodes"`
	Pruned int      `json:"pruned"`
}

// Branch is an aligned invocation. IDs and parent IDs are 1-based in their
// respective forests. Zero denotes a missing side or the virtual root.
type Branch struct {
	ID           int       `json:"id"`
	Parent       int       `json:"parent"`
	Before       int       `json:"before"`
	After        int       `json:"after"`
	BeforeParent int       `json:"before_parent"`
	AfterParent  int       `json:"after_parent"`
	Class        string    `json:"class"`
	Method       string    `json:"method"`
	Descriptor   string    `json:"descriptor"`
	Kind         string    `json:"kind"`
	FH           string    `json:"fh"`
	PH           string    `json:"ph"`
	CFH          string    `json:"cfh"`
	CPH          string    `json:"cph"`
	Pruned       int       `json:"pruned"`
	Evidence     *Evidence `json:"evidence,omitempty"`
}

const (
	contextKind   = "context"
	notApplicable = "n/a"
	notSelected   = "off"
)

// Only the live DFS path is buffered. It is committed once a finding survives
// selection, the display filter and the limit. Shared prefixes are emitted once.
type lineage []Branch

func (d *engine) resume(depth int) {
	if d.report.Tree == nil {
		return
	}
	clear(d.path[depth:])
	d.path = d.path[:depth]
}

func state(selected bool, a, b string) string {
	if !selected {
		return notSelected
	}
	if s := delta(true, a, b); s != "" {
		return s
	}
	return statusEqual
}

func (d *engine) descend(a, b *tree.Node, facts *Evidence) {
	if d.report.Tree == nil {
		return
	}
	n := Branch{
		Kind: contextKind, Before: a.ID, After: b.ID, BeforeParent: a.Parent, AfterParent: b.Parent,
		Class: a.Class, Method: a.Method, Descriptor: a.Descriptor,
		FH: notApplicable, PH: notApplicable, CFH: notApplicable, CPH: notApplicable,
	}
	switch {
	case a.ID == 0:
		n.Class, n.Method, n.Descriptor = b.Class, b.Method, b.Descriptor
	case facts != nil:
		n.Evidence = facts
		n.FH, n.PH, n.CFH, n.CPH = facts.merged()
	case b.ID != 0:
		flowOn, paramOn := d.opts.Mode != paramMode, d.opts.Mode != flowMode
		n.CFH = state(flowOn, a.ControlFlowHash, b.ControlFlowHash)
		n.CPH = state(paramOn, a.ControlParamHash, b.ControlParamHash)
		if d.report.Schema != legacy {
			n.FH = state(flowOn, a.FlowHash, b.FlowHash)
			n.PH = state(paramOn, a.ParamHash, b.ParamHash)
		}
	}
	d.path = append(d.path, n)
}

func (d *engine) fold() {
	d.report.Pruned++
	view := d.report.Tree
	if view == nil {
		return
	}
	if len(d.path) == 0 {
		view.Pruned++
		return
	}
	parent := &d.path[len(d.path)-1]
	parent.Pruned++
	if parent.ID != 0 {
		view.Nodes[parent.ID-1].Pruned = parent.Pruned
	}
}

func (d *engine) show(kind string) {
	view := d.report.Tree
	if view == nil {
		return
	}
	p := d.path
	p[len(p)-1].Kind = kind
	start := len(p)
	for start > 0 && p[start-1].ID == 0 {
		start--
	}
	for i := start; i < len(p); i++ {
		n := &p[i]
		n.ID = len(view.Nodes) + 1
		if i == 0 {
			view.Roots = append(view.Roots, n.ID)
		} else {
			n.Parent = p[i-1].ID
		}
		view.Nodes = append(view.Nodes, *n)
	}
}
