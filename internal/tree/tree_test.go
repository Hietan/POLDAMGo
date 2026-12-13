package tree

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testV2 = "v2"

const locations = `DataID,MethodID,ClassName,MethodName,MethodDesc,InstructionIndex,EventType,ValueDesc,Attributes
1,42,a/B,start,()V,0,METHOD_ENTRY,V,"null"
2,42,a/B,start,()V,10,METHOD_NORMAL_EXIT,V,"null"
3,9,a/B,run,(I)I,0,METHOD_ENTRY,V,"null"
4,9,a/B,run,(I)I,3,METHOD_NORMAL_EXIT,I,"null"
5,9,a/B,run,(I)I,6,METHOD_EXCEPTIONAL_EXIT,Ljava/lang/Object;,"null"
6,9,a/B,run,(I)I,0,METHOD_PARAM,I,"index=0,type=I"
7,9,a/B,run,(I)I,2,CALL_PARAM,Ljava/lang/Object;,"type=java.lang.String,index=1"
8,9,a/B,run,(I)I,1,LINE,V,"null"
9,9,a/B,run,(I)I,1,CALL_PARAM,Ljava/lang/Object;,"index=1,type=Ljava/lang/String;"
10,7,a/B,token,()Ljava/lang/String;,0,METHOD_ENTRY,V,"null"
11,7,a/B,token,()Ljava/lang/String;,1,METHOD_NORMAL_EXIT,Ljava/lang/Object;,"null"
12,8,a/B,items,()[I,0,METHOD_ENTRY,V,"null"
13,8,a/B,items,()[I,1,METHOD_NORMAL_EXIT,Ljava/lang/Object;,"null"
`

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func trace(t *testing.T, logs ...string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "dataids.txt", locations)
	for i, log := range logs {
		write(t, dir, fmt.Sprintf("log-%05d.txt", i+1), log)
	}
	return dir
}

func build(t *testing.T, dir string, opts Options) *Forest {
	t.Helper()
	f, err := Build(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestThreadsRecursionAndExceptionsAcrossFiles(t *testing.T) {
	t.Parallel()
	dir := trace(
		t,
		"0,1,0,0\n1,3,1,0\n2,3,0,0\n3,3,0,0\n",
		"4,5,0,27\n5,4,1,0\n6,4,0,0\n7,2,0,0\n8,1,0,0\n9,2,0,0\n",
	)
	f := build(t, dir, Options{Hash: testV2, Strict: true})
	if f.Events != 10 || !slices.Equal(f.Roots, []int{1, 2, 5}) || len(f.Nodes) != 5 {
		t.Fatalf("%+v", f)
	}
	checkParents(t, f)
	if f.Nodes[3].Outcome != "exceptional" || *f.Nodes[3].Exit != 4 || *f.Nodes[1].Exit != 5 {
		t.Fatal(f.Nodes)
	}
	checkRoots(t, dir, f)
}

func checkParents(t *testing.T, f *Forest) {
	t.Helper()
	for i, parent := range []int{0, 0, 1, 3, 0} {
		n := f.Nodes[i]
		if n.ID != i+1 || n.Parent != parent || n.Exit == nil || len(n.FlowHash) != 64 ||
			len(
				n.ParamHash,
			) != 64 || len(n.ControlFlowHash) != 64 || len(n.ControlParamHash) != 64 {
			t.Fatalf("%+v", n)
		}
	}
}

func checkRoots(t *testing.T, dir string, f *Forest) {
	t.Helper()
	sub := build(t, dir, Options{Hash: testV2, Root: "a.B#run", Strict: true})
	if len(sub.Nodes) != 3 || sub.Nodes[2].Parent != 2 ||
		sub.Nodes[1].ControlFlowHash != f.Nodes[2].ControlFlowHash {
		t.Fatal(sub)
	}
	for _, root := range []string{"a.B", "a.B#absent"} {
		if _, err := Build(dir, Options{Hash: testV2, Root: root}); err == nil {
			t.Errorf("accepted %s", root)
		}
	}
}

func TestMerklePropagation(t *testing.T) {
	t.Parallel()
	makeTree := func(arg, returned, action string) *Forest {
		dir := trace(
			t,
			"0,1,0,0\n1,3,0,0\n2,6,0,"+arg+"\n3,"+action+",0,0\n4,4,0,"+returned+"\n5,2,0,0\n",
		)
		return build(t, dir, Options{Hash: testV2, Strict: true})
	}
	a := makeTree("7", "3", "8")
	b := makeTree("8", "3", "8")
	c := makeTree("7", "4", "8")
	d := makeTree("7", "3", "9")
	root := a.Nodes[0]
	if root.ControlParamHash != b.Nodes[0].ControlParamHash ||
		root.ControlFlowHash != b.Nodes[0].ControlFlowHash {
		t.Fatal("argument value affected the hashes")
	}
	if root.ControlParamHash == c.Nodes[0].ControlParamHash ||
		root.ControlFlowHash != c.Nodes[0].ControlFlowHash {
		t.Fatal("wrong return propagation")
	}
	if root.ControlParamHash != d.Nodes[0].ControlParamHash ||
		root.ControlFlowHash == d.Nodes[0].ControlFlowHash {
		t.Fatal("wrong flow propagation")
	}
	checkLocalHashes(t, a, b, c, d)
}

func checkLocalHashes(t *testing.T, forests ...*Forest) {
	t.Helper()
	root := forests[0].Nodes[0]
	for _, f := range forests {
		n := &f.Nodes[0]
		if root.ParamHash != n.ParamHash || root.FlowHash != n.FlowHash {
			t.Fatal("child execution affected local hashes")
		}
		fh, ph := Control(n, []int{2}, f.Nodes)
		if fh != n.ControlFlowHash || ph != n.ControlParamHash {
			t.Fatal("inconsistent subtree hashes")
		}
	}
}

func TestStringLookupAndMissingData(t *testing.T) {
	t.Parallel()
	data := "0,1,0,0\n1,10,0,0\n2,11,0,65\n3,2,0,0\n"
	dir := trace(t, data)
	f := build(t, dir, Options{Hash: testV2})
	if f.Issues != 1 || f.Nodes[0].ParamHash == "" || f.Nodes[1].ParamHash != "" ||
		f.Nodes[0].ControlFlowHash == "" ||
		f.Nodes[0].ControlParamHash != "" {
		t.Fatal(f)
	}
	if _, err := Build(dir, Options{Hash: testV2, Strict: true}); err == nil {
		t.Fatal("accepted missing String")
	}
	write(t, dir, "LOG$String00001.txt", "1,3,\"foo\"\n")
	write(t, dir, "LOG$String00002.txt", `65,5,"a,\"b\n"`)
	a := build(t, dir, Options{Hash: testV2, Strict: true})
	write(t, dir, "LOG$String00002.txt", `65,3,"bar"`)
	b := build(t, dir, Options{Hash: testV2, Strict: true})
	if a.Nodes[0].ControlParamHash == b.Nodes[0].ControlParamHash ||
		a.Nodes[1].ParamHash == b.Nodes[1].ParamHash {
		t.Fatal("String value not hashed")
	}
	write(t, dir, "LOG$String00002.txt", "bad")
	if _, err := Build(dir, Options{Hash: testV2}); err == nil {
		t.Fatal("malformed record")
	}
	// Null has no backing record and needs no LOG$ files.
	build(
		t,
		trace(t, strings.Replace(data, ",65\n", ",0\n", 1)),
		Options{Hash: testV2, Strict: true},
	)
}

func TestReferenceReturn(t *testing.T) {
	t.Parallel()
	dir := trace(t, "0,1,0,0\n1,12,0,0\n2,13,0,1\n3,2,0,0\n")
	f := build(t, dir, Options{Hash: testV2, Strict: true})
	if f.Nodes[1].ParamHash != "" || f.Nodes[0].ParamHash == "" ||
		f.Nodes[0].ControlParamHash != "" ||
		f.Nodes[0].ControlFlowHash == "" {
		t.Fatal("opaque reference should only invalidate its own PH and ancestor CPH")
	}
}

func TestOrdering(t *testing.T) {
	t.Parallel()
	dir := trace(t, "0,1,0,0\n1,3,0,0\n2,4,0,7\n3,12,0,0\n4,13,0,0\n5,2,0,0\n")
	f := build(t, dir, Options{Hash: testV2, Strict: true})
	n := &f.Nodes[0]
	flow, param := Control(n, []int{2, 3}, f.Nodes)
	if flow != n.ControlFlowHash || param != n.ControlParamHash {
		t.Fatal("ordered children not reproduced")
	}
	swappedFlow, swappedParam := Control(n, []int{3, 2}, f.Nodes)
	if flow == swappedFlow || param == swappedParam {
		t.Fatal("order change missed")
	}
}

func TestBrokenStack(t *testing.T) {
	t.Parallel()
	for _, events := range []string{
		"0,1,0,0\n1,3,0,0\n",
		"0,1,0,0\n1,3,0,0\n2,2,0,0\n",
		"0,1,0,0\n1,4,0,0\n2,2,0,0\n",
	} {
		dir := trace(t, events)
		f := build(t, dir, Options{Hash: testV2})
		if f.Issues == 0 || f.Nodes[0].FlowHash != "" || f.Nodes[0].ParamHash != "" {
			t.Fatal(f)
		}
		if _, err := Build(dir, Options{Hash: testV2, Strict: true}); err == nil {
			t.Fatal("accepted unbalanced trace")
		}
	}
	_, err := Build(trace(t, "0,8,0,0\n"), Options{Hash: testV2})
	if err == nil || !strings.Contains(err.Error(), "METHOD_ENTRY") {
		t.Fatal(err)
	}
}

func TestStringIDIndependentOfRun(t *testing.T) {
	t.Parallel()
	returnHash := func(id string) string {
		dir := trace(t, "0,10,0,0\n1,11,0,"+id+"\n")
		write(t, dir, "LOG$String00001.txt", id+`,3,"🌳x"`)
		f := build(t, dir, Options{Hash: testV2, Strict: true})
		return f.Nodes[0].ControlParamHash
	}
	if a, b := returnHash("53"), returnHash("932"); a == "" || a != b {
		t.Fatalf("object ID affected String result hash: %q / %q", a, b)
	}
}

func TestFloatNormalization(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"F", "D"} {
		returnHash := func(raw string) string {
			dir := trace(t, "0,3,0,0\n1,4,0,"+raw+"\n")
			data := strings.ReplaceAll(locations, "(I)I", "(I)"+typ)
			write(
				t,
				dir,
				"dataids.txt",
				strings.ReplaceAll(data, "METHOD_NORMAL_EXIT,I", "METHOD_NORMAL_EXIT,"+typ),
			)
			f := build(t, dir, Options{Hash: testV2, Strict: true})
			return f.Nodes[0].ControlParamHash
		}
		if returnHash("1.0") != returnHash("1") || returnHash("1") == returnHash("1.25") {
			t.Fatal("numeric return normalized incorrectly", typ)
		}
	}
}
