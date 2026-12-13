package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

const (
	oldHash      = "cpp"
	combinedHash = "hybrid"
	hashChanged  = "changed"
)

func hybridTrace(t *testing.T, method, arg, result, retType string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(
		t,
		dir,
		"dataids.txt",
		`DataID,MethodID,ClassName,MethodName,MethodDesc,EventType,ValueDesc,Attributes
1,0,Test,run,()V,METHOD_ENTRY,V,"null"
2,1,Util,fee,()`+retType+`,METHOD_ENTRY,V,"null"
3,1,Util,fee,()`+retType+`,CALL,V,"owner=java/lang/Math,name=`+method+`,desc=(II)I"
4,1,Util,fee,()`+retType+`,CALL_PARAM,I,"index=0,type=I"
5,1,Util,fee,()`+retType+`,METHOD_NORMAL_EXIT,`+retType+`,"null"
6,0,Test,run,()V,METHOD_NORMAL_EXIT,V,"null"
`,
	)
	writeFile(
		t,
		dir,
		inputTrace,
		"0,1,0,0\n1,2,0,0\n2,3,0,0\n3,4,0,"+arg+"\n4,5,0,"+result+"\n5,6,0,0\n",
	)
	return dir
}

func saveProfile(t *testing.T, dir, mode string) string {
	t.Helper()
	output := filepath.Join(t.TempDir(), "result.pdm")
	commandOutput(t, buildCommand, dir, hashFlag, mode, "-o", output)
	return output
}

func TestHybridComponents(t *testing.T) {
	t.Parallel()
	a := hybridTrace(t, "max", "10", "500", "I")
	for _, tc := range []struct{ method, arg, ret, cpp, v2 string }{
		{"max", "10", "499", equalStatus, differentStatus},
		{"min", "10", "500", differentStatus, equalStatus},
		{"max", "13", "500", differentStatus, equalStatus},
		{"min", "13", "499", differentStatus, differentStatus},
	} {
		b := hybridTrace(t, tc.method, tc.arg, tc.ret, "I")
		r := readDiff(t, a, b, treeFlag, "-f", jsonFormat)
		if r.Schema != tree.HybridVersion || r.Status != differentStatus || r.Changed != 1 ||
			len(r.Tree.Nodes) != 2 || r.Changes[0].Evidence == nil {
			t.Fatal(r)
		}
		if readDiff(t, a, b, hashFlag, oldHash).Status != tc.cpp ||
			readDiff(t, a, b, hashFlag, v2Mode).Status != tc.v2 {
			t.Fatal(tc)
		}
	}
}

func TestHybridUnknownPlusDefinite(t *testing.T) {
	t.Parallel()
	a := hybridTrace(t, "max", "10", "15", "[I")
	b := hybridTrace(t, "max", "11", "16", "[I")
	for _, args := range [][]string{{a, b}, {a, b, "--quick"}, {a, b, onlyParam}} {
		r := readDiff(t, args...)
		if r.Status != differentStatus || r.Unknown != 1 || r.Changed != 1 {
			t.Fatal(r)
		}
	}
	r := readDiff(t, a, b)
	details := r.Changes[0].Evidence
	if details.CPPPH != hashChanged || details.V2PH != "unknown" ||
		r.Changes[0].Param != hashChanged {
		t.Fatal(r)
	}
	if readDiff(t, a, b, flowOpt).Status != equalStatus {
		t.Fatal("param leaked to flow")
	}
	if err := run([]string{diffCommand, a, b, strictFlag}, io.Discard, io.Discard); err == nil {
		t.Fatal("unknown ignored")
	}
}

func TestHybridProjectionAndReplay(t *testing.T) {
	t.Parallel()
	a := hybridTrace(t, "max", "10", "500", "I")
	b := hybridTrace(t, "min", "10", "500", "I")
	ha, hb := saveProfile(t, a, combinedHash), saveProfile(t, b, combinedHash)
	for _, mode := range []string{oldHash, v2Mode, combinedHash} {
		want := commandOutput(t, diffCommand, a, b, hashFlag, mode)
		left := saveProfile(t, a, mode)
		for _, args := range [][]string{{diffCommand, left, b}, {diffCommand, ha, hb, hashFlag, mode}, {diffCommand, left, hb, hashFlag, mode}} {
			if got := commandOutput(t, args...); got != want {
				t.Fatal(args, got)
			}
		}
	}
	file := filepath.Join(t.TempDir(), "diff.pdm")
	commandOutput(t, diffCommand, ha, hb, "-o", file)
	if commandOutput(t, viewCommand, file) != commandOutput(t, diffCommand, a, b, treeFlag) {
		t.Fatal("archive output mismatch")
	}
	if !strings.Contains(commandOutput(t, viewCommand, file, "-f", htmlFormat), "cpp_fh") {
		t.Fatal("missing hybrid evidence")
	}
}

func TestDenyMixedProfiles(t *testing.T) {
	t.Parallel()
	dir := hybridTrace(t, "max", "10", "500", "I")
	old, modern := saveProfile(t, dir, oldHash), saveProfile(t, dir, v2Mode)
	for _, args := range [][]string{
		{diffCommand, old, modern},
		{diffCommand, modern, old},
		{diffCommand, old, dir, hashFlag, combinedHash},
		{diffCommand, dir, dir, hashFlag, "invalid"},
		{buildCommand, dir, hashFlag, "invalid"},
	} {
		if err := run(args, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
