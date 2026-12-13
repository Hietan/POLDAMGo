package main

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	viewCommand = "view"
	treeFlag    = "--tree"
)

func commandOutput(t *testing.T, args ...string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := run(args, &buf, io.Discard); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return buf.String()
}

func TestSavedDiffViews(t *testing.T) {
	t.Parallel()
	a := saveTrace(t, diffTrace(t, "I", "11"), pdmFormat)
	b := saveTrace(t, diffTrace(t, "I", "12"), pdmFormat)
	if readDiff(t, a, b).Tree != nil {
		t.Fatal("flat report should not capture a hierarchy by default")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "changes.pdm")
	commandOutput(t, diffCommand, a, b, "-o", path)
	got := commandOutput(t, viewCommand, path)
	if got != commandOutput(t, diffCommand, a, b, treeFlag) ||
		!strings.Contains(got, "context  App#main") || !strings.Contains(got, "PH=changed") {
		t.Fatal(got)
	}
	for _, format := range []string{jsonFormat, textTree, htmlFormat, dotFormat} {
		name := "changes." + format
		commandOutput(t, "export", "-o", filepath.Join(dir, name), path)
		data, err := fs.ReadFile(os.DirFS(dir), name)
		if err != nil {
			t.Fatal(err)
		}
		want := commandOutput(t, diffCommand, a, b, treeFlag, "-f", format)
		if string(data) != want || commandOutput(t, viewCommand, path, "-f", format) != want {
			t.Errorf("direct and archived %s outputs differ", format)
		}
	}
}

func TestViewValidation(t *testing.T) {
	t.Parallel()
	a := saveTrace(t, diffTrace(t, "I", "11"), pdmFormat)
	path := filepath.Join(t.TempDir(), "result.pdm")
	commandOutput(t, diffCommand, a, a, "-o", path)
	for _, args := range [][]string{
		{viewCommand},
		{viewCommand, path, path},
		{viewCommand, path, "-f", pdmFormat},
		{viewCommand, path, "-f", jsonFormat, "-o", path},
		{viewCommand, a},
	} {
		if err := run(args, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	err := run([]string{diffCommand, path, a}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "poldam view") {
		t.Errorf("expected a hint for viewing a saved diff, got %v", err)
	}
	if !strings.Contains(commandOutput(t, viewCommand, path), "No differences") ||
		!strings.Contains(commandOutput(t, viewCommand, "--help"), "DIFF.pdm") {
		t.Fatal("missing view output or help")
	}
}
