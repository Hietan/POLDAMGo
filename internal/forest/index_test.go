package forest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/render"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

func call(id, parent int, thread, entry, exit uint64) tree.Node {
	return tree.Node{
		ID: id, Parent: parent, Thread: thread, Entry: entry, Exit: &exit,
		Class: "C", Method: "invoke", Descriptor: "()V", Outcome: "normal",
		FlowHash: strings.Repeat("a", 64), ParamHash: strings.Repeat("b", 64),
	}
}

func sample() *tree.Forest {
	nodes := []tree.Node{
		call(1, 0, 0, 500, 509), call(2, 1, 0, 501, 502),
		call(3, 0, 1, 503, 507), call(4, 1, 0, 504, 508),
		call(5, 3, 1, 505, 506),
	}
	children := [][]int{{2, 4}, nil, {5}, nil, nil}
	for i := len(nodes) - 1; i >= 0; i-- {
		n := &nodes[i]
		n.ControlFlowHash, n.ControlParamHash = tree.Control(n, children[i], nodes)
	}
	return &tree.Forest{
		Version:  current,
		Events:   10,
		Nodes:    nodes,
		Roots:    []int{1, 3},
		Issues:   1,
		Warnings: []string{"test"},
	}
}

func save(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadTest(t *testing.T, f *tree.Forest) (*Index, error) {
	t.Helper()
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return Load(save(t, raw))
}

func TestLoad(t *testing.T) {
	t.Parallel()
	f := sample()
	idx, err := loadTest(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if idx.Version() != current || idx.Len() != 5 || idx.Issues() != 1 {
		t.Fatal(idx)
	}
	for i := range f.Nodes {
		n, readErr := idx.Node(i + 1)
		if readErr != nil || !reflect.DeepEqual(n, f.Nodes[i]) {
			t.Fatalf("node %d %v %+v", i, readErr, n)
		}
	}
	checkChildren(t, idx)
}

func checkChildren(t *testing.T, idx *Index) {
	t.Helper()
	for i, expected := range [][]int{{1, 3}, {2, 4}, nil, {5}, nil, nil} {
		kids, readErr := idx.Children(i)
		if readErr != nil || !slices.Equal(kids, expected) {
			t.Fatalf("children of %d: %v %v", i, kids, readErr)
		}
	}
}

func TestBounds(t *testing.T) {
	t.Parallel()
	idx, err := New(sample())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{-1, 0, 6} {
		if _, nodeErr := idx.Node(id); nodeErr == nil {
			t.Errorf("invalid id %d accepted", id)
		}
		if _, childrenErr := idx.Children(id); childrenErr == nil && id != 0 {
			t.Errorf("invalid parent %d accepted", id)
		}
	}
	if _, err = New(nil); err == nil {
		t.Error("nil forest")
	}
}

func TestInvalid(t *testing.T) {
	t.Parallel()
	cases := map[string]func(f *tree.Forest){
		"future version":  func(f *tree.Forest) { f.Version = "v99" },
		"cycle":           func(f *tree.Forest) { f.Nodes[1].Parent = 2 },
		"wrong order":     func(f *tree.Forest) { f.Nodes[1].ID = 5 },
		"wrong roots":     func(f *tree.Forest) { f.Roots = []int{3, 1} },
		"cross thread":    func(f *tree.Forest) { f.Nodes[4].Thread = 0 },
		"reused seq":      func(f *tree.Forest) { *f.Nodes[2].Exit = 508 },
		"reused entry":    func(f *tree.Forest) { f.Nodes[2].Entry = 502 },
		"sibling overlap": func(f *tree.Forest) { *f.Nodes[1].Exit = 507 },
		"child outside":   func(f *tree.Forest) { *f.Nodes[2].Exit = 504 },
		"entry order":     func(f *tree.Forest) { f.Nodes[1].Entry = 500 },
		"timeline":        func(f *tree.Forest) { f.Events = 3 },
		"empty signature": func(f *tree.Forest) { f.Nodes[0].Descriptor = "" },
		"unknown outcome": func(f *tree.Forest) { f.Nodes[0].Outcome = "ok" },
		"bad local":       func(f *tree.Forest) { f.Nodes[1].FlowHash = "not a digest" },
		"missing PH":      func(f *tree.Forest) { f.Nodes[3].ParamHash = "" },
		"forged root":     func(f *tree.Forest) { f.Nodes[0].ControlFlowHash = f.Nodes[1].ControlFlowHash },
		"changed child":   func(f *tree.Forest) { f.Nodes[3].Method = "different" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := sample()
			mutate(f)
			if _, err := loadTest(t, f); err == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}
}

func TestMalformedJSON(t *testing.T) {
	t.Parallel()
	for _, s := range []string{`{}`, `{} {}`, `{"version":"x","version":"y"}`, `{"nodes":{}}`, `{"unknown":1}`, `{"nodes":[{`} {
		if _, err := Load(save(t, []byte(s))); err == nil {
			t.Error(s)
		}
	}
}

func TestIncomplete(t *testing.T) {
	t.Parallel()
	f := sample()
	n := &f.Nodes[3]
	n.Outcome = "incomplete"
	n.Exit = nil
	n.FlowHash, n.ParamHash, n.ControlFlowHash, n.ControlParamHash = "", "", "", ""
	f.Nodes[0].ControlFlowHash, f.Nodes[0].ControlParamHash = "", ""
	if _, err := loadTest(t, f); err != nil {
		t.Fatal(err)
	}
}

func TestLegacy(t *testing.T) {
	t.Parallel()
	f := sample()
	f.Version = legacy
	if _, err := loadTest(t, f); err == nil {
		t.Fatal("accepted mixed schemes")
	}
	for i := range f.Nodes {
		n := &f.Nodes[i]
		n.ControlFlowHash, n.ControlParamHash = "", ""
	}
	idx, err := loadTest(t, f)
	if err != nil || idx.Version() != legacy {
		t.Fatalf("legacy: %v", err)
	}
}

func cppSample() *tree.Forest {
	f := sample()
	f.Version = tree.CPPVersion
	children := [][]int{{2, 4}, nil, {5}, nil, nil}
	for i := len(f.Nodes) - 1; i >= 0; i-- {
		n := &f.Nodes[i]
		n.FlowHash = "ffffffffffffffff"
		n.ParamHash = "0000000000000000"
		if i == 4 {
			n.ParamHash = ""
		}
		n.ControlFlowHash, n.ControlParamHash = tree.CPPControl(n, children[i], f.Nodes)
	}
	return f
}

func TestCPPValidation(t *testing.T) {
	t.Parallel()
	f := cppSample()
	idx, err := loadTest(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if idx.Version() != tree.CPPVersion || !reflect.DeepEqual(idx.forest, f) {
		t.Fatal("C++ JSON round-trip mismatch")
	}
	checkChildren(t, idx)
	if f.Nodes[0].ControlFlowHash != "fffffffffffffffd" || f.Nodes[2].ControlParamHash != "" {
		t.Fatal("unexpected C++ controls for wrapping sum or missing child")
	}
}

func TestCPPInvalidHashes(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(f *tree.Forest){
		"mixed":       func(f *tree.Forest) { f.Version = current },
		"long":        func(f *tree.Forest) { f.Nodes[0].FlowHash = strings.Repeat("a", 64) },
		"upper":       func(f *tree.Forest) { f.Nodes[0].FlowHash = "FFFFFFFFFFFFFFFF" },
		"invalid":     func(f *tree.Forest) { f.Nodes[0].ParamHash = "x000000000000000" },
		"child":       func(f *tree.Forest) { f.Nodes[1].FlowHash = "0000000000000001" },
		"forged root": func(f *tree.Forest) { f.Nodes[0].ControlFlowHash = "" },
		"unknown":     func(f *tree.Forest) { f.Nodes[2].ControlParamHash = "0000000000000000" },
	} {
		f := cppSample()
		mutate(f)
		if _, err := loadTest(t, f); err == nil {
			t.Errorf("accepted invalid %s digest", name)
		}
	}
}

func TestBuildSaveLoad(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		"dataids.txt": `DataID,MethodID,ClassName,MethodName,MethodDesc,EventType,ValueDesc
1,0,C,outer,()V,METHOD_ENTRY,V
2,0,C,outer,()V,METHOD_NORMAL_EXIT,V
3,1,C,inner,()Ljava/lang/Object;,METHOD_ENTRY,V
4,1,C,inner,()Ljava/lang/Object;,METHOD_NORMAL_EXIT,Ljava/lang/Object;
`,
		"log-1.txt": "0,1,0,0\n1,3,0,0\n2,4,0,9\n3,2,0,0\n",
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, profile := range []string{"v2", "hybrid"} {
		checkOpaqueReturn(t, dir, profile)
	}
}

func checkOpaqueReturn(t *testing.T, dir, profile string) {
	t.Helper()
	f, err := tree.Build(dir, tree.Options{Hash: profile})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = render.Write(&out, "json", f); err != nil {
		t.Fatal(err)
	}
	idx, err := Load(save(t, out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(idx.forest, f) {
		t.Fatal("round-trip mismatch")
	}
	root := idx.forest.Nodes[0]
	if root.ControlFlowHash == "" || root.ControlParamHash != "" || root.ParamHash == "" {
		t.Fatalf("opaque child return must invalidate only ancestor CPH: %+v", root)
	}
	if root.CPP != nil && root.CPP.ControlParamHash == "" {
		t.Fatal("unknown v2 return must not invalidate the C++ argument digest")
	}
}
