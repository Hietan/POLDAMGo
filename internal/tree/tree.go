// Package tree folds ordered SELogger events into one invocation forest.
// Invocation IDs are 1-based offsets in Nodes. Parent 0 means a root.
package tree

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"regexp"
	"slices"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/selogger"
)

const (
	exceptionalExit = "METHOD_EXCEPTIONAL_EXIT"
	unfinished      = "incomplete"
	fieldType       = `\[*(?:[BCDFIJSZ]|L[^;#()[.]+;)`
)

var methodDescriptor = regexp.MustCompile(`^\((?:` + fieldType + `)*\)(?:V|` + fieldType + `)$`)

// Forest holds the recorded invocations in entry order, including all root IDs.
type Forest struct {
	Version  string   `json:"version"`
	Events   uint64   `json:"events"`
	Roots    []int    `json:"roots"`
	Issues   uint64   `json:"issues"`
	Warnings []string `json:"warnings"`
	Nodes    []Node   `json:"nodes"`
}

// Node holds local FH/PH and subtree digests CFH/CPH of one invocation.
type Node struct {
	ID               int        `json:"id"`
	Parent           int        `json:"parent"`
	Thread           uint64     `json:"thread"`
	Class            string     `json:"class"`
	Method           string     `json:"method"`
	Descriptor       string     `json:"descriptor"`
	Entry            uint64     `json:"entry"`
	Exit             *uint64    `json:"exit"`
	Outcome          string     `json:"outcome"`
	FlowHash         string     `json:"flow_hash"`
	ParamHash        string     `json:"param_hash"`
	ControlFlowHash  string     `json:"control_flow_hash"`
	ControlParamHash string     `json:"control_param_hash"`
	CPP              *CPPHashes `json:"cpp,omitempty"`
}

// CPPHashes preserves the independent C++ calculations alongside v2 on a
// hybrid node. A nil pointer means that the secondary profile was not recorded.
type CPPHashes struct {
	FlowHash         string `json:"flow_hash"`
	ParamHash        string `json:"param_hash"`
	ControlFlowHash  string `json:"control_flow_hash"`
	ControlParamHash string `json:"control_param_hash"`
}

// Options selects the calls to include and how to handle incomplete traces.
type Options struct {
	Root   string // Class#method with optional JVM descriptor, or empty for all roots
	Hash   string // hybrid, cpp or v2
	Strict bool
}

type frame struct {
	id, methodID int
	flow         hash.Hash
	children     controls
	cpp          *cppFrame
	broken       bool
}

type builder struct {
	scratch    []byte
	forest     Forest
	dir        string
	root       RootSelector
	stacks     map[uint64][]frame
	strings    map[uint64][32]byte
	cppStrings map[uint64]string
	spare      *cppFrame
}

// RootSelector matches a method name or an exact JVM signature.
// The zero value selects every root.
type RootSelector struct {
	class, method, descriptor string
}

// ParseRoot accepts Class#method and Class#method(args)returnType.
func ParseRoot(root string) (RootSelector, error) {
	if root == "" {
		return RootSelector{}, nil
	}
	class, method, ok := strings.Cut(root, "#")
	var desc string
	if i := strings.IndexByte(method, '('); i >= 0 {
		method, desc = method[:i], method[i:]
	}
	if !ok || class == "" || method == "" || strings.ContainsAny(method, "#)") ||
		(desc != "" && !methodDescriptor.MatchString(desc)) {
		return RootSelector{}, fmt.Errorf(
			"invalid root %q: expected Class#method with optional JVM descriptor",
			root,
		)
	}
	return RootSelector{strings.ReplaceAll(class, ".", "/"), method, desc}, nil
}

// Matches compares only the requested overload when a descriptor is present.
func (r RootSelector) Matches(class, method, descriptor string) bool {
	return r.class == "" || r.method == method &&
		(r.descriptor == "" || r.descriptor == descriptor) &&
		r.class == strings.ReplaceAll(class, ".", "/")
}

// Build reads a single SELogger run and groups invocations by thread.
func Build(dir string, opts Options) (*Forest, error) {
	version, err := HashVersion(opts.Hash)
	if err != nil {
		return nil, err
	}
	root, err := ParseRoot(opts.Root)
	if err != nil {
		return nil, err
	}
	b := builder{
		root: root,
		forest: Forest{
			Version:  version,
			Roots:    []int{},
			Nodes:    []Node{},
			Warnings: []string{},
		},
		dir:    dir,
		stacks: make(map[uint64][]frame),
	}
	read := selogger.Read
	if version != V2Version {
		read = selogger.ReadCPP
	}
	err = read(dir, func(e selogger.Event) error {
		return b.consume(&e)
	})
	if err != nil {
		return nil, err
	}
	if len(b.forest.Nodes) == 0 {
		if opts.Root != "" {
			return nil, fmt.Errorf("no METHOD_ENTRY matching %q", opts.Root)
		}
		return nil, errors.New("no METHOD_ENTRY found: enable EXEC when recording the trace")
	}
	b.warnUnclosed()
	if opts.Strict && b.forest.Issues > 0 {
		return nil, fmt.Errorf("strict mode: %s (%d issues)", b.forest.Warnings[0], b.forest.Issues)
	}
	return &b.forest, nil
}

func (b *builder) warnUnclosed() {
	// Stable diagnostics even if several threads ended inside a method.
	threads := make([]uint64, 0, len(b.stacks))
	for tid, frames := range b.stacks {
		if len(frames) > 0 {
			threads = append(threads, tid)
		}
	}
	slices.Sort(threads)
	for _, tid := range threads {
		for _, fr := range b.stacks[tid] {
			b.warnf("thread %d: node %d has no exit at end of trace", tid, fr.id)
		}
	}
}

func (b *builder) warnf(format string, args ...any) {
	b.forest.Issues++
	if len(b.forest.Warnings) < 10 {
		b.forest.Warnings = append(b.forest.Warnings, fmt.Sprintf(format, args...))
	}
}

func (b *builder) consume(e *selogger.Event) error {
	b.forest.Events++
	stack := b.stacks[e.Thread]
	if e.Kind == "METHOD_ENTRY" {
		b.enter(e, stack)
		return nil
	}

	if len(stack) == 0 {
		if b.root.class == "" {
			b.warnf("seq %d thread %d: %s outside a method", e.Seq, e.Thread, e.Kind)
		}
		return nil
	}

	switch e.Kind {
	case "METHOD_NORMAL_EXIT", exceptionalExit:
		return b.exit(e, stack)
	default:
		top := &stack[len(stack)-1]
		if top.flow != nil {
			b.record(top, e.Kind)
		}
		if top.cpp != nil {
			return b.recordCPP(top.cpp, e)
		}
		return nil
	}
}

func (b *builder) enter(e *selogger.Event, stack []frame) {
	m := e.Method
	parent := 0
	if len(stack) > 0 {
		parent = stack[len(stack)-1].id
	} else if !b.root.Matches(m.Class, m.Name, m.Descriptor) {
		return
	}
	id := len(b.forest.Nodes) + 1
	if parent == 0 {
		b.forest.Roots = append(b.forest.Roots, id)
	}
	b.forest.Nodes = append(b.forest.Nodes, Node{
		ID:         id,
		Parent:     parent,
		Thread:     e.Thread,
		Class:      m.Class,
		Method:     m.Name,
		Descriptor: m.Descriptor,
		Entry:      e.Seq,
		Outcome:    unfinished,
	})
	fr := frame{id: id, methodID: m.ID}
	if b.forest.Version != V2Version {
		fr.cpp = b.newCPPFrame()
	}
	if b.forest.Version == HybridVersion {
		b.forest.Nodes[id-1].CPP = &CPPHashes{}
	}
	if b.forest.Version != CPPVersion {
		fr.flow = sha256.New()
		b.record(&fr, "flow/v2", e.Kind)
	}
	b.stacks[e.Thread] = append(stack, fr)
}

func (b *builder) exit(e *selogger.Event, stack []frame) error {
	m := e.Method
	// Never pop a frame belonging to another invocation on an orphan exit.
	i := len(stack) - 1
	for i >= 0 && stack[i].methodID != m.ID {
		i--
	}
	if i < 0 {
		b.warnf("seq %d thread %d: unmatched exit for %s#%s", e.Seq, e.Thread, m.Class, m.Name)
		stack[len(stack)-1].broken = true
		return nil
	}
	if i < len(stack)-1 {
		b.warnf("seq %d thread %d: %d unclosed calls before exit", e.Seq, e.Thread, len(stack)-1-i)
		stack[i].broken = true
	}
	return b.finish(e, stack[:i+1])
}

func (b *builder) finish(e *selogger.Event, stack []frame) error {
	i := len(stack) - 1
	top := &stack[i]
	n := &b.forest.Nodes[top.id-1]
	seq := e.Seq
	n.Exit = &seq
	n.Outcome = "normal"
	if e.Kind == exceptionalExit {
		n.Outcome = "exceptional"
	}
	if !top.broken {
		if err := b.completeHashes(top, n, e); err != nil {
			return err
		}
	}
	if i > 0 {
		parent := &stack[i-1]
		parent.broken = parent.broken || top.broken
		parent.pushChild(n)
	}
	if top.cpp != nil {
		b.recycleCPP(top.cpp)
	}
	clear(b.stacks[e.Thread][i:])
	b.stacks[e.Thread] = stack[:i]
	return nil
}

func (f *frame) pushChild(n *Node) {
	if f.flow != nil {
		f.children.push(n)
	}
	if f.cpp != nil {
		f.cpp.children.push(n)
	}
}

func (b *builder) completeHashes(top *frame, n *Node, e *selogger.Event) error {
	if top.cpp != nil {
		top.cpp.finish(n, e)
		if top.flow == nil {
			return nil
		}
	}
	b.record(top, e.Kind)
	var digest [sha256.Size]byte
	n.FlowHash = toHex(top.flow.Sum(digest[:0]))
	param, err := b.returnValue(e)
	if err != nil {
		return err
	}
	n.ParamHash = param
	n.ControlFlowHash, n.ControlParamHash = top.children.finish(n)
	return nil
}
