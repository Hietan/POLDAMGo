package main

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/diff"
)

const (
	candidateCommand = "candidates"
	changedFlag      = "--changed"
	bothFlag         = "--both"
	codeFlag         = "--bytecode"
	candidateSig     = "lib/Codec#decode()I"
)

func wrapperTrace(t *testing.T, changed bool) string {
	t.Helper()
	dir := t.TempDir()
	hash := "aaa"
	if changed {
		hash = "bbb"
	}
	writeFile(t, dir, "methods.txt", "MethodID,ClassName,MethodName,MethodDesc,MethodHash\n"+
		"0,Test,run,()V,aaa\n1,lib/Wrapper,call,()V,aaa\n2,lib/Codec,decode,()I,"+hash+"\n")
	writeFile(t, dir, "dataids.txt", `DataID,MethodID,EventType
1,0,METHOD_ENTRY
2,1,METHOD_ENTRY
3,2,METHOD_ENTRY
4,2,LINE_NUMBER
5,2,METHOD_NORMAL_EXIT
7,1,METHOD_NORMAL_EXIT
8,0,METHOD_NORMAL_EXIT
`)
	log := "0,1,0,0\n1,3,0,0\n2,4,0,0\n3,5,0,10\n4,8,0,0\n"
	if changed {
		log = "0,1,0,0\n1,2,0,0\n2,3,0,0\n3,4,0,0\n4,4,0,0\n5,5,0,20\n6,7,0,0\n7,8,0,0\n"
	}
	writeFile(t, dir, inputTrace, log)
	return dir
}

func TestCandidatesAcrossWrapper(t *testing.T) {
	t.Parallel()
	a, b := wrapperTrace(t, false), wrapperTrace(t, true)
	raw := commandOutput(
		t,
		candidateCommand,
		a,
		b,
		"--root",
		"Test#run()V",
		"--filter",
		"lib/.*",
		codeFlag,
		bothFlag,
	)
	var result diff.MethodReport
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	if result.Common != 1 || result.Both != 1 || len(result.Candidates) != 1 {
		t.Fatal(raw)
	}
	c := &result.Candidates[0]
	if c.Signature != candidateSig || c.BeforeNode != 2 || c.AfterNode != 3 {
		t.Fatal(raw)
	}
	checkCandidateArchive(t, a, b, c.Signature)
}

func checkCandidateArchive(t *testing.T, a, b, sig string) {
	t.Helper()
	oldTree, newTree := saveProfile(t, a, combinedHash), saveProfile(t, b, combinedHash)
	out := t.TempDir()
	writeFile(t, out, "changes.txt", "# source change\nlib.Codec#decode()I\n")
	archive := filepath.Join(out, "focused.pdm")
	commandOutput(
		t,
		candidateCommand,
		oldTree,
		newTree,
		changedFlag,
		filepath.Join(out, "changes.txt"),
		bothFlag,
		"-o",
		archive,
	)
	actual := commandOutput(t, viewCommand, archive)
	if !strings.Contains(actual, candidateSig) || !strings.Contains(actual, "#2 → #3") {
		t.Fatal(actual)
	}
	direct := commandOutput(t, diffCommand, oldTree, newTree, "--root", sig, treeFlag)
	if direct != actual {
		t.Fatalf("focused tree %s vs explicit root %s", actual, direct)
	}
}

func TestCandidateSelection(t *testing.T) {
	t.Parallel()
	a, b := diffTrace(t, "I", "10"), diffTrace(t, "I", "11")
	path := filepath.Join(t.TempDir(), "empty.txt")
	writeFile(t, filepath.Dir(path), filepath.Base(path), "")
	for _, opts := range [][]string{{bothFlag}, {changedFlag, path}, {"--filter", "other/.*"}} {
		args := append([]string{candidateCommand, a, b}, opts...)
		data := commandOutput(t, args...)
		if !strings.Contains(data, `"candidates": []`) {
			t.Fatal(data)
		}
	}
	methods := commandOutput(t, candidateCommand, a, b)
	if !strings.Contains(methods, "lib/Helper#get()I") {
		t.Fatal(methods)
	}
	if data := commandOutput(
		t,
		candidateCommand,
		a,
		b,
		"-f",
		htmlFormat,
	); !strings.Contains(
		data,
		"lib/Helper",
	) {
		t.Fatal("missing method")
	}
}

func TestCandidateErrors(t *testing.T) {
	t.Parallel()
	dir := traceDir(t)
	writeFile(t, dir, "bad.txt", "lib/Class#invalid()\n")
	path := filepath.Join(dir, "bad.txt")
	for _, opts := range [][]string{
		{changedFlag, path},
		{changedFlag, path, "-f", jsonFormat, "-o", path},
		{codeFlag},
		{codeFlag, changedFlag, path},
		{"--filter", "["},
		{"--root", "No#such"},
		{"--root", "X#bad("},
		{"--limit", "-1"},
		{hashFlag, "unknown-mode"},
		{"--bogus"},
	} {
		args := append([]string{candidateCommand, dir, dir}, opts...)
		if err := run(args, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestCommandHelpAndVersion(t *testing.T) {
	t.Parallel()
	for _, name := range []string{candidateCommand, viewCommand, buildCommand, diffCommand} {
		if !strings.Contains(commandOutput(t, "help", name), "Usage") {
			t.Fatal(name)
		}
	}
	if !strings.HasPrefix(commandOutput(t, "--version"), "poldam ") {
		t.Fatal("version")
	}
}
