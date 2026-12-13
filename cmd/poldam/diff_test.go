package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hietan/POLDAMGo/internal/diff"
)

const (
	diffCommand     = "diff"
	hashFlag        = "--hash"
	v2Mode          = "v2"
	strictFlag      = "--strict"
	inputTrace      = "log-00001.txt"
	resultFile      = "result.json"
	targetClass     = "lib/Helper"
	flowOpt         = "--flow"
	modeOpt         = "--mode"
	onlyParam       = "--param"
	differentStatus = "different"
	equalStatus     = "equal"
)

func diffTrace(t *testing.T, desc, value string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "methods.txt", "MethodID,ClassName,MethodName,MethodDesc\n"+
		"0,App,main,()V\n1,lib/Helper,get,()"+desc+"\n")
	writeFile(t, dir, "dataids.txt", `DataID,MethodID,EventType
1,0,METHOD_ENTRY
2,1,METHOD_ENTRY
3,1,METHOD_NORMAL_EXIT
4,0,METHOD_NORMAL_EXIT
`)
	writeFile(t, dir, inputTrace, "0,1,0,0\n1,2,0,0\n2,3,0,"+value+"\n3,4,0,0\n")
	return dir
}

func saveTrace(t *testing.T, dir, suffix string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tree."+suffix)
	if err := run(
		[]string{buildCommand, dir, hashFlag, v2Mode, "-o", path},
		io.Discard,
		io.Discard,
	); err != nil {
		t.Fatal(err)
	}
	return path
}

func readDiff(t *testing.T, args ...string) *diff.Report {
	t.Helper()
	var out bytes.Buffer
	if err := run(append([]string{diffCommand}, args...), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var report diff.Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return &report
}

func TestDiffFormats(t *testing.T) {
	t.Parallel()
	origin := diffTrace(t, "I", "30")
	target := diffTrace(t, "I", "40")
	left := saveTrace(t, origin, pdmFormat)
	right := saveTrace(t, target, jsonFormat)
	compareExact(t, left, origin)
	if r := readDiff(t, origin, flowOpt, right); r.Status != equalStatus || r.Pruned != 1 {
		t.Fatal(r)
	}
	checkParamDelta(t, readDiff(t, left, right))
}

func compareExact(t *testing.T, left, origin string) {
	t.Helper()
	exact := readDiff(t, left, origin)
	if exact.Status != equalStatus || exact.Compared != 1 || exact.Pruned != 1 {
		t.Fatal(exact)
	}
}

func checkParamDelta(t *testing.T, result *diff.Report) {
	t.Helper()
	if result.Status != differentStatus || result.Changed != 1 || len(result.Changes) != 1 {
		t.Fatal(result)
	}
	change := result.Changes[0]
	if change.Param != "changed" || change.Flow != "" || change.Class != targetClass {
		t.Fatal(change)
	}
}

func TestLegacyDiffOptions(t *testing.T) {
	t.Parallel()
	origin := diffTrace(t, "I", "1")
	target := diffTrace(t, "I", "2")
	out := t.TempDir()
	args := []string{
		diffCommand, hashFlag, v2Mode, "-o", origin, "-t", target, "-c", targetClass, "-m", "get",
		"-d", filepath.Join(out, resultFile), "-g", "lib/.*", onlyParam, "--debug",
	}
	var debug bytes.Buffer
	if err := run(args, io.Discard, &debug); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(debug.String(), "compared=1") {
		t.Fatal(debug.String())
	}
	raw, err := fs.ReadFile(os.DirFS(out), resultFile)
	if err != nil {
		t.Fatal(err)
	}
	var r diff.Report
	if err = json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if r.Mode != "param" || r.Status != differentStatus || r.Changed != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestScopeAndDisplay(t *testing.T) {
	t.Parallel()
	origin := diffTrace(t, "I", "1")
	target := diffTrace(t, "I", "2")
	filtered := readDiff(
		t,
		hashFlag, v2Mode, "--origin_dir",
		origin,
		"--target_dir",
		target,
		"--filter"+"d_regexp",
		"App",
		flowOpt,
		onlyParam,
	)
	if filtered.Status != differentStatus || filtered.Hidden != 1 || len(filtered.Changes) != 0 {
		t.Fatal(filtered)
	}
	scoped := readDiff(t, origin, target, "--compute_hash_target", "App")
	if scoped.Status != equalStatus || scoped.Changed != 0 {
		t.Fatal(scoped)
	}
}

func TestMissingReturnAndStrict(t *testing.T) {
	t.Parallel()
	dir := diffTrace(t, "Ljava/lang/String;", "99")
	disk := saveTrace(t, dir, pdmFormat)
	r := readDiff(t, dir, disk)
	if r.Status != "unknown" || r.Unknown == 0 || r.InputIssues == 0 {
		t.Fatal(r)
	}
	out := t.TempDir()
	writeFile(t, out, resultFile, "keep")
	args := []string{diffCommand, dir, disk, strictFlag, "-o", filepath.Join(out, resultFile)}
	if err := run(
		args,
		io.Discard,
		io.Discard,
	); err == nil ||
		!strings.Contains(err.Error(), "strict") {
		t.Fatalf("strict: %v", err)
	}
	if data, err := fs.ReadFile(os.DirFS(out), resultFile); err != nil || string(data) != "keep" {
		t.Fatal("previous output lost")
	}
}

func TestDiffOverwrite(t *testing.T) {
	t.Parallel()
	dir := diffTrace(t, "I", "7")
	left := saveTrace(t, dir, pdmFormat)
	right := saveTrace(t, dir, jsonFormat)
	for _, pair := range [][2]string{{dir, filepath.Join(dir, inputTrace)}, {right, right}, {left, left}} {
		args := []string{diffCommand, dir, pair[0], "-o", pair[1], "-f", jsonFormat}
		if err := run(
			args,
			io.Discard,
			io.Discard,
		); err == nil ||
			!strings.Contains(err.Error(), "refus") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if r := readDiff(t, left, right); r.Status != equalStatus {
		t.Fatal(r)
	}
}

func TestDiffFlags(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"a"},
		{"a", "b", "c"},
		{"a", "b", modeOpt, "bad"},
		{"a", "b", modeOpt, "flow", flowOpt},
		{"a", "b", "--limit", "-1"},
		{"a", "b", "-c", "A"},
		{"a", "b", "-g", "["},
		{"a", "b", "-o", "result.out"},
		{"a", "b", "-f", "text"},
		{"a", "b", "--unrecognized"},
		{"a", "b", "-o", "x", "-d", "y"},
		{"-t", "one"},
	} {
		var flags diffFlags
		if err := flags.parse(args); err == nil {
			t.Errorf("invalid arguments accepted: %v", args)
		}
	}
	var help bytes.Buffer
	if err := run([]string{diffCommand, "--help"}, &help, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(help.String(), "BEFORE AFTER") {
		t.Fatal(help.String())
	}
}

func TestDiffGraphviz(t *testing.T) {
	t.Parallel()
	origin := diffTrace(t, "I", "10")
	target := diffTrace(t, "I", "20")
	var out bytes.Buffer
	if err := run(
		[]string{diffCommand, origin, target, hashFlag, v2Mode, "-f", dotFormat},
		&out,
		io.Discard,
	); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "digraph") || !strings.Contains(out.String(), targetClass) {
		t.Fatal(out.String())
	}
	_, err := exec.LookPath(dotFormat)
	if err != nil {
		t.Skip("Graphviz not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "dot", "-Tdot")
	cmd.Stdin = &out
	if data, cmdErr := cmd.CombinedOutput(); cmdErr != nil {
		t.Fatalf("%v: %s", cmdErr, data)
	}
}

// Definite flow differences must survive a missing return on the same call.
// Strict mode can still reject this partial result.
func TestDiffStatusPriority(t *testing.T) {
	t.Parallel()
	before := diffTrace(t, "Ljava/lang/Object;", "19")
	after := diffTrace(t, "Ljava/lang/Object;", "24")
	writeFile(t, after, "dataids.txt", `DataID,MethodID,EventType
1,0,METHOD_ENTRY
2,1,METHOD_ENTRY
3,1,METHOD_NORMAL_EXIT
4,0,METHOD_NORMAL_EXIT
5,1,LINE_NUMBER
`)
	writeFile(t, after, inputTrace, "0,1,0,0\n1,2,0,0\n2,5,0,0\n3,3,0,24\n4,4,0,0\n")
	r := readDiff(t, before, after, hashFlag, v2Mode)
	if r.Status != differentStatus || r.Unknown != 1 || r.Changed != 1 || r.InputIssues != 0 {
		t.Fatal(r)
	}
	if strictErr := run(
		[]string{diffCommand, before, after, strictFlag, hashFlag, v2Mode},
		io.Discard,
		io.Discard,
	); strictErr == nil {
		t.Fatal("strict comparison accepted unknown return values")
	}
	if flow := readDiff(
		t,
		before,
		after,
		hashFlag, v2Mode,
		flowOpt,
		strictFlag,
	); flow.Status != differentStatus ||
		flow.Unknown != 0 {
		t.Fatal(flow)
	}
}
