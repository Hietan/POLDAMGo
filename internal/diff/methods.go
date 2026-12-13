package diff

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// MethodOptions selects classes for the method census. A non-nil Changed
// restricts candidates to the supplied source changes, including an empty set.
type MethodOptions struct {
	Root    string
	Target  *regexp.Regexp
	Changed map[string]bool
}

// MethodReport counts distinct signatures shared by both executions.
// Either and Both count candidates after applying the optional source filter.
type MethodReport struct {
	Schema      string            `json:"schema"`
	InputIssues uint64            `json:"input_issues"`
	Common      int               `json:"common"`
	FH          int               `json:"fh"`
	PH          int               `json:"ph"`
	CFH         int               `json:"cfh"`
	CPH         int               `json:"cph"`
	Unknown     int               `json:"unknown"`
	Either      int               `json:"either"`
	Both        int               `json:"both"`
	Candidates  []MethodCandidate `json:"candidates"`
}

// MethodCandidate describes one signature. Before and After count calls.
// The node IDs locate the first paired local mismatch, or the first excess
// call for a count-only difference (zero on the absent side).
type MethodCandidate struct {
	Signature  string    `json:"signature"`
	Before     int       `json:"before"`
	After      int       `json:"after"`
	BeforeNode int       `json:"before_node"`
	AfterNode  int       `json:"after_node"`
	FH         string    `json:"fh"`
	PH         string    `json:"ph"`
	CFH        string    `json:"cfh"`
	CPH        string    `json:"cph"`
	Evidence   *Evidence `json:"evidence,omitempty"`
}

type methodIndex map[methodKey]*methodSeries

type methodKey struct {
	class, name, desc string
}

// CompareMethods scans both forests in entry order. The nth call of each
// signature is paired with the nth call in the other run, even if an ancestor
// was inserted or removed. Only old IDs and per-signature state are retained.
func CompareMethods(before, after Source, opts MethodOptions) (*MethodReport, error) {
	version := before.Version()
	if version == legacy || !supported(version) || version != after.Version() {
		return nil, fmt.Errorf(
			"method comparison needs matching local hashes, got %q and %q",
			version,
			after.Version(),
		)
	}
	series := make(methodIndex)
	if err := series.scan(before, opts, nil); err != nil {
		return nil, fmt.Errorf("before: %w", err)
	}
	if err := series.scan(after, opts, before); err != nil {
		return nil, fmt.Errorf("comparing calls: %w", err)
	}
	r := &MethodReport{
		Schema:      version,
		InputIssues: before.Issues() + after.Issues(),
		Candidates:  []MethodCandidate{},
	}
	for key, s := range series {
		if s.after > 0 {
			r.include(key, s, opts.Changed)
		}
	}
	sort.Slice(r.Candidates, func(i, j int) bool {
		a, b := &r.Candidates[i], &r.Candidates[j]
		if a.both() != b.both() {
			return a.both()
		}
		return a.Signature < b.Signature
	})
	return r, nil
}

// The first scan builds an index of old call IDs. The second consumes those IDs.
func (idx methodIndex) scan(src Source, opts MethodOptions, before Source) error {
	scope, err := newScope(src, opts)
	if err != nil {
		return err
	}
	return idx.scanInScope(src, scope, before)
}

func (idx methodIndex) scanInScope(src Source, scope *methodScope, before Source) error {
	hybrid := src.Version() == tree.HybridVersion
	for i := range src.Len() {
		n, err := src.Node(i + 1)
		if err != nil {
			return err
		}
		if hybrid != (n.CPP != nil) {
			return fmt.Errorf("inconsistent method profile at node %d", i+1)
		}
		class := strings.ReplaceAll(n.Class, ".", "/")
		if !scope.includes(&n, class) {
			continue
		}
		key := methodKey{class, n.Method, n.Descriptor}
		if before == nil {
			idx.add(key, &n)
		} else if series := idx[key]; series != nil {
			if e := series.compare(before, &n); e != nil {
				return e
			}
		}
	}
	if scope.selected != nil && !scope.found {
		return fmt.Errorf("no matching roots for %q", scope.opts.Root)
	}
	return nil
}

type methodScope struct {
	opts     MethodOptions
	root     tree.RootSelector
	selected []bool
	found    bool
}

func newScope(src Source, opts MethodOptions) (*methodScope, error) {
	s := &methodScope{opts: opts}
	if opts.Root != "" {
		r, err := tree.ParseRoot(opts.Root)
		if err != nil {
			return nil, err
		}
		s.root = r
		s.selected = make([]bool, src.Len()+1)
	}
	return s, nil
}

// Parents precede their children, even across interleaved threads. Determine
// reachability before filtering classes, so wrappers never hide library calls.
func (s *methodScope) includes(n *tree.Node, class string) bool {
	if s.selected != nil {
		if !s.selected[n.Parent] && !s.root.Matches(class, n.Method, n.Descriptor) {
			return false
		}
		s.selected[n.ID] = true
		s.found = true
	}
	return s.opts.Target == nil || s.opts.Target.MatchString(class)
}

func (idx methodIndex) add(key methodKey, n *tree.Node) {
	s := idx[key]
	if s == nil {
		s = &methodSeries{}
		idx[key] = s
	}
	s.ids = append(s.ids, n.ID)
	s.observeMissing(n)
}

// Keep missing values and known mismatches independent for each profile.
// With unequal counts, even a missing value on an unpaired call matters.
type methodSeries struct {
	ids                            []int
	after, firstBefore, firstAfter int
	missing, mismatch              [8]bool
}

func methodHashes(n *tree.Node) [8]string {
	out := [8]string{n.FlowHash, n.ParamHash, n.ControlFlowHash, n.ControlParamHash}
	if c := n.CPP; c != nil {
		out[4], out[5], out[6], out[7] = c.FlowHash, c.ParamHash, c.ControlFlowHash, c.ControlParamHash
	}
	return out
}

func (s *methodSeries) observeMissing(n *tree.Node) {
	for i, h := range methodHashes(n) {
		if h == "" {
			s.missing[i] = true
		}
	}
}

func (s *methodSeries) compare(src Source, n *tree.Node) error {
	s.after++
	s.observeMissing(n)
	if s.after > len(s.ids) {
		if s.firstAfter == 0 {
			s.firstAfter = n.ID
		}
		return nil
	}
	a, err := src.Node(s.ids[s.after-1])
	if err != nil {
		return fmt.Errorf("before: %w", err)
	}
	left := methodHashes(&a)
	for i, h := range methodHashes(n) {
		if h == "" || left[i] == "" || h == left[i] {
			continue
		}
		s.mismatch[i] = true
		if i%4 < 2 && s.firstAfter == 0 {
			s.firstBefore, s.firstAfter = a.ID, n.ID
		}
	}
	return nil
}

func (s *methodSeries) axis(i int) string {
	switch {
	case s.mismatch[i]:
		return changed
	case s.missing[i]:
		return unknown
	case len(s.ids) != s.after:
		return changed
	default:
		return statusEqual
	}
}

func (s *methodSeries) result(hybrid bool) MethodCandidate {
	c := MethodCandidate{
		Before: len(s.ids), After: s.after, BeforeNode: s.firstBefore, AfterNode: s.firstAfter,
		FH: s.axis(0), PH: s.axis(1), CFH: s.axis(2), CPH: s.axis(3),
	}
	if s.after < len(s.ids) && s.firstBefore == 0 {
		c.BeforeNode = s.ids[s.after]
	}
	if hybrid {
		c.Evidence = &Evidence{
			V2FH: c.FH, V2PH: c.PH, V2CFH: c.CFH, V2CPH: c.CPH,
			CPPFH: s.axis(4), CPPPH: s.axis(5), CPPCFH: s.axis(6), CPPCPH: s.axis(7),
		}
		c.FH, c.PH, c.CFH, c.CPH = c.Evidence.merged()
	}
	return c
}

func (r *MethodReport) include(key methodKey, s *methodSeries, changes map[string]bool) {
	c := s.result(r.Schema == tree.HybridVersion)
	r.count(&c)
	if c.FH != changed && c.PH != changed {
		return
	}
	c.Signature = key.class + "#" + key.name + key.desc
	if changes != nil && !changes[c.Signature] {
		return
	}
	r.Either++
	if c.both() {
		r.Both++
	}
	r.Candidates = append(r.Candidates, c)
}

func (c *MethodCandidate) both() bool { return c.FH == changed && c.PH == changed }

func (r *MethodReport) count(c *MethodCandidate) {
	r.Common++
	if c.FH == changed {
		r.FH++
	}
	if c.PH == changed {
		r.PH++
	}
	if c.CFH == changed {
		r.CFH++
	}
	if c.CPH == changed {
		r.CPH++
	}
	if c.FH == unknown || c.PH == unknown {
		r.Unknown++
	}
}
