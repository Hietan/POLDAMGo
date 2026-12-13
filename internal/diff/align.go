package diff

import (
	"fmt"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// Keep a cursor per open call, not a task per node. The slices borrow the
// direct child IDs of the two parents. Never build a |left| x |right| matrix.
type siblings struct {
	depth               int
	left, right         []int
	active              int
	trimmed             bool
	skipLeft, skipRight int
}

func (s *siblings) empty() bool { return len(s.left) == 0 && len(s.right) == 0 }

func signature(a, b *tree.Node) bool {
	return a.Class == b.Class && a.Method == b.Method && a.Descriptor == b.Descriptor
}

func matches(a, b *tree.Node, mask int) bool {
	return signature(a, b) &&
		(mask&flow == 0 || sameFlow(a, b)) &&
		(mask&param == 0 || sameParam(a, b))
}

func (d *engine) read(src Source, id int) (tree.Node, error) {
	if id == 0 {
		return tree.Node{}, nil
	}
	n, err := src.Node(id)
	if err == nil && d.report.Schema == tree.HybridVersion && n.CPP == nil {
		return tree.Node{}, fmt.Errorf("missing hybrid digests at node %d", id)
	}
	if d.report.Schema == legacy {
		n.ControlFlowHash = n.FlowHash
		n.ControlParamHash = n.ParamHash
	}
	return n, err
}

func (d *engine) pair(a, b int) (before, after tree.Node, readErr error) {
	left, err := d.read(d.left, a)
	if err != nil {
		return tree.Node{}, tree.Node{}, err
	}
	right, err := d.read(d.right, b)
	return left, right, err
}

func (d *engine) next(s *siblings) (before, after tree.Node, readErr error) {
	if len(s.left) == 0 || len(s.right) == 0 || s.skipLeft+s.skipRight > 0 {
		return d.single(s)
	}
	a, b, err := d.pair(s.left[0], s.right[0])
	if err != nil {
		return a, b, err
	}
	if !matches(&a, &b, s.active) {
		if err := d.align(s, &a, &b); err != nil {
			return a, b, err
		}
		if len(s.left) == 0 || len(s.right) == 0 || s.skipLeft+s.skipRight > 0 {
			return d.single(s)
		}
	}
	s.left = s.left[1:]
	s.right = s.right[1:]
	return a, b, nil
}

func (d *engine) single(s *siblings) (before, after tree.Node, readErr error) {
	if len(s.right) == 0 || s.skipLeft > 0 {
		id := s.left[0]
		s.left = s.left[1:]
		s.skipLeft = max(0, s.skipLeft-1)
		return d.pair(id, 0)
	}
	id := s.right[0]
	s.right = s.right[1:]
	s.skipRight = max(0, s.skipRight-1)
	return d.pair(0, id)
}

// Trim an exact suffix once per sibling list, even when the edit is much
// larger than the lookahead window. Each such comparison prunes a subtree.
func (d *engine) suffix(s *siblings) error {
	s.trimmed = true
	for len(s.left) > 0 && len(s.right) > 0 {
		i, j := len(s.left)-1, len(s.right)-1
		a, b, err := d.pair(s.left[i], s.right[j])
		if err != nil {
			return err
		}
		if !matches(&a, &b, s.active) {
			break
		}
		d.report.Compared++
		d.fold()
		d.remaining(&a, &b, s.active)
		s.left, s.right = s.left[:i], s.right[:j]
	}
	return nil
}

func (d *engine) align(s *siblings, a, b *tree.Node) error {
	if !s.trimmed && len(s.left) != len(s.right) {
		if err := d.suffix(s); err != nil {
			return err
		}
		if len(s.left) == 0 || len(s.right) == 0 {
			return nil
		}
	}
	if signature(a, b) {
		// Repeated calls of the same method may contain a single insertion.
		return d.repeated(s, a, b)
	}
	return d.anchor(s, a, b)
}

// Bound resynchronization work even for unrelated, very wide sibling lists.
const window = 32

func (d *engine) repeated(s *siblings, a, b *tree.Node) error {
	var err error
	if len(s.left) > len(s.right) {
		s.skipLeft, err = d.find(d.left, s.left, b, s.active, true)
	} else if len(s.right) > len(s.left) {
		s.skipRight, err = d.find(d.right, s.right, a, s.active, true)
	}
	return err
}

func (d *engine) anchor(s *siblings, a, b *tree.Node) error {
	l, err := d.find(d.left, s.left, b, s.active, false)
	if err != nil {
		return err
	}
	r, err := d.find(d.right, s.right, a, s.active, false)
	if err != nil {
		return err
	}
	switch {
	case l == 0 && r == 0:
		// Replacement with no nearby anchor. Do not match unrelated methods.
		d.report.Unanchored++
		s.skipLeft, s.skipRight = 1, 1
	case r == 0 || (l != 0 && l <= r):
		s.skipLeft = l
	default:
		s.skipRight = r
	}
	return nil
}

func (d *engine) find(src Source, ids []int, want *tree.Node, mask int, exact bool) (int, error) {
	for i := 1; i < min(len(ids), window+1); i++ {
		candidate, err := d.read(src, ids[i])
		if err != nil {
			return 0, err
		}
		if signature(&candidate, want) && (!exact || matches(&candidate, want, mask)) {
			return i, nil
		}
	}
	return 0, nil
}

// Collapse unmatched subtrees to one structural change. With a class filter,
// continue through excluded callers until the requested boundary is reached.
func (d *engine) unmatched(a, b *tree.Node) error {
	if a.ID == 0 {
		return d.side(d.right, b, added)
	}
	return d.side(d.left, a, removed)
}

func (d *engine) side(src Source, n *tree.Node, kind string) error {
	d.oneSide(n, kind)
	if d.inScope(n) {
		d.structural(n, kind)
		return nil
	}
	ids, err := src.Children(n.ID)
	if err != nil {
		return err
	}
	base := len(d.path)
	return selectRoots(src, ids, func(child *tree.Node, depth int) bool {
		d.resume(base + depth)
		d.oneSide(child, kind)
		if !d.inScope(child) {
			return false
		}
		d.structural(child, kind)
		return true
	})
}

func (d *engine) inScope(n *tree.Node) bool {
	return d.opts.Target == nil || d.opts.Target.MatchString(n.Class)
}

func (d *engine) structural(n *tree.Node, kind string) {
	c := Change{Kind: kind, Class: n.Class, Method: n.Method, Descriptor: n.Descriptor}
	if kind == added {
		c.After = n.ID
		c.AfterParent = n.Parent
		d.report.Added++
	} else {
		c.Before = n.ID
		c.BeforeParent = n.Parent
		d.report.Removed++
	}
	d.record(&c)
}

func (d *engine) oneSide(n *tree.Node, kind string) {
	if kind == added {
		d.descend(&tree.Node{}, n, nil)
	} else {
		d.descend(n, &tree.Node{}, nil)
	}
}
