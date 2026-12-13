package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

const buildCommand = "build"

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func traceDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "methods.txt", "MethodID,ClassName,MethodName,MethodDesc\n0,C,m,()V\n")
	writeFile(
		t,
		dir,
		"dataids.txt",
		"DataID,MethodID,EventType\n10,0,METHOD_ENTRY\n11,0,METHOD_NORMAL_EXIT\n",
	)
	writeFile(t, dir, "log-00001.txt", "1,10,0,0\n2,11,0,0\n")
	return dir
}

func TestStdoutFormats(t *testing.T) {
	t.Parallel()
	dir := traceDir(t)
	var out bytes.Buffer
	if err := run([]string{buildCommand, dir}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var f tree.Forest
	if err := json.Unmarshal(out.Bytes(), &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Nodes) != 1 || f.Nodes[0].Method != "m" || f.Nodes[0].Outcome != "normal" {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := run([]string{buildCommand, "-f", "dot", dir}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "digraph") {
		t.Fatal(out.String())
	}
}

func TestPreserveFiles(t *testing.T) {
	t.Parallel()
	dir := traceDir(t)
	input := filepath.Join(dir, "log-00001.txt")
	output := filepath.Join(dir, "out.dot")
	files := os.DirFS(dir)
	build := []string{buildCommand, "--strict", dir, "-o", output}
	if err := run(build, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := run(
		[]string{buildCommand, dir, "-f", "json", "-o", input},
		io.Discard,
		io.Discard,
	); err == nil {
		t.Fatal("input log could be overwritten")
	}
	old, err := fs.ReadFile(files, "out.dot")
	if err != nil || !bytes.Contains(old, []byte("C#m")) {
		t.Fatalf("dot file: %s, %v", old, err)
	}
	writeFile(t, dir, "log-00001.txt", "1,10,0,0\n")
	if err = run(build, io.Discard, io.Discard); err == nil {
		t.Fatal("strict should fail")
	}
	got, err := fs.ReadFile(files, "out.dot")
	if err != nil || !bytes.Equal(got, old) {
		t.Fatal("overwrote valid file")
	}
}

func TestInvalidArguments(t *testing.T) {
	t.Parallel()
	const inputDir = "one"
	for _, args := range [][]string{
		{"diff"},
		{buildCommand},
		{buildCommand, inputDir, "two"},
		{buildCommand, inputDir, "-f", "html"},
		{buildCommand, inputDir, "--oops"},
		{buildCommand, inputDir, "-o", "out.bad"},
	} {
		if err := run(args, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestHelp(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := run(
		[]string{buildCommand, "--help"},
		&out,
		io.Discard,
	); err != nil ||
		!strings.Contains(out.String(), "Usage") {
		t.Fatalf("help: %v", err)
	}
}

type failedWriter struct{}

func (failedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestDiagnostics(t *testing.T) {
	t.Parallel()
	dir := traceDir(t)
	writeFile(t, dir, "log-00001.txt", "1,10,0,0\n")
	var diagnostics bytes.Buffer
	args := []string{buildCommand, dir}
	if err := run(
		args,
		io.Discard,
		&diagnostics,
	); err != nil ||
		!strings.Contains(diagnostics.String(), "warning") {
		t.Fatalf("%v: %s", err, diagnostics.String())
	}
	if err := run(args, io.Discard, failedWriter{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write error: %v", err)
	}
}

func TestFailedRenameCleansUp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "output.dot")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := save(path, "dot", &tree.Forest{}); err == nil {
		t.Fatal("replaced directory")
	}
	list, err := os.ReadDir(dir)
	if err != nil || len(list) != 1 || !list[0].IsDir() {
		t.Fatalf("temporary file left: %v, %v", list, err)
	}
}
