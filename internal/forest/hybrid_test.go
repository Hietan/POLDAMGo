package forest

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

func hybridSample() *tree.Forest {
	f, cpp := sample(), cppSample()
	f.Version = tree.HybridVersion
	for i := range f.Nodes {
		h := &cpp.Nodes[i]
		f.Nodes[i].CPP = &tree.CPPHashes{
			FlowHash: h.FlowHash, ParamHash: h.ParamHash,
			ControlFlowHash: h.ControlFlowHash, ControlParamHash: h.ControlParamHash,
		}
	}
	return f
}

func TestHybridJSON(t *testing.T) {
	t.Parallel()
	f := hybridSample()
	idx, err := loadTest(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if idx.Version() != tree.HybridVersion || !reflect.DeepEqual(idx.forest, f) {
		t.Fatal("hybrid JSON round trip lost data")
	}
	checkChildren(t, idx)
	for _, schema := range []string{legacy, current, tree.CPPVersion} {
		f.Version = schema
		if _, newErr := New(f); newErr == nil {
			t.Errorf("accepted C++ group on %s", schema)
		}
	}
}

func TestHybridInvalidJSON(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(n *tree.Node){
		"missing group":    func(n *tree.Node) { n.CPP = nil },
		"primary width":    func(n *tree.Node) { n.FlowHash = n.CPP.FlowHash },
		"secondary width":  func(n *tree.Node) { n.CPP.FlowHash = n.FlowHash },
		"primary forged":   func(n *tree.Node) { n.ControlFlowHash = "" },
		"secondary forged": func(n *tree.Node) { n.CPP.ControlParamHash = "" },
		"secondary case":   func(n *tree.Node) { n.CPP.FlowHash = strings.ToUpper(n.CPP.FlowHash) },
		"primary case":     func(n *tree.Node) { n.FlowHash = strings.ToUpper(n.FlowHash) },
		"missing value":    func(n *tree.Node) { n.CPP.FlowHash = "" },
	} {
		f := hybridSample()
		mutate(&f.Nodes[0])
		if _, err := loadTest(t, f); err == nil {
			t.Errorf("accepted invalid hybrid JSON (%s)", name)
		}
	}
}
