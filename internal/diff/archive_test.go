package diff

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func archivePath(t *testing.T, raw []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "comparison.pdm")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func archiveBytes(t *testing.T, r *Report) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := Save(&data, r); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestCompareRoundTrip(t *testing.T) {
	t.Parallel()
	a := flat(t, "a1", "b1", "c1")
	b := flat(t, "x1", "a3", "b1", "d1")
	for _, opts := range []Options{
		{Tree: true},
		{Tree: true, Quick: true},
		{Tree: true, Limit: 1},
		{Tree: true, Mode: modeFlow},
		{Tree: true, Root: "lib.API#a"},
	} {
		roundTrip(t, compare(t, a, b, opts))
	}
	roundTrip(t, compare(t, a, a, Options{Tree: true}))
}

func roundTrip(t *testing.T, r *Report) {
	t.Helper()
	data := archiveBytes(t, r)
	got, err := Load(archivePath(t, data))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r, got) {
		t.Fatalf("report changed after loading: %+v / %+v", r, got)
	}
	if !bytes.Equal(data, archiveBytes(t, got)) {
		t.Fatal("non-deterministic archive")
	}
}

func TestArchiveDamage(t *testing.T) {
	t.Parallel()
	r := compare(t, flat(t, "a1"), flat(t, "a2"), Options{Tree: true})
	data := archiveBytes(t, r)
	badCRC := bytes.Clone(data)
	badCRC[len(badCRC)-8] ^= 1
	for _, bad := range [][]byte{data[:2], data[:len(data)-1], badCRC, append(bytes.Clone(data), 0), []byte("JSON")} {
		if _, err := Load(archivePath(t, bad)); err == nil {
			t.Fatal("broken archive accepted")
		}
	}
	if _, err := Load(
		archivePath(t, []byte("PDM2")),
	); err == nil ||
		!strings.Contains(err.Error(), "poldam diff") {
		t.Fatalf("expected a build tree diagnostic, got %v", err)
	}
}

// Bypass Save validation to exercise the loader against well-compressed bad data.
func expectInvalid(t *testing.T, r *Report) {
	t.Helper()
	var out bytes.Buffer
	out.WriteString(archiveMagic)
	zipped := gzip.NewWriter(&out)
	if err := writeArchive(json.NewEncoder(zipped), r); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(archivePath(t, out.Bytes())); err == nil {
		t.Fatal("invalid hierarchy accepted")
	}
}

func TestArchiveValidation(t *testing.T) {
	t.Parallel()
	for _, corrupt := range []func(*Report){
		func(r *Report) { r.Version = "unsupported-format" },
		func(r *Report) { r.Schema = "unsupported-schema" },
		func(r *Report) { r.Tree.Nodes[0].Parent = 1 },
		func(r *Report) { r.Tree.Nodes[1].Parent = 2 },
		func(r *Report) { r.Tree.Nodes[1].ID = 1 },
		func(r *Report) { r.Tree.Nodes[1].Kind = "unsupported" },
		func(r *Report) { r.Tree.Nodes[1].Before = -1 },
		func(r *Report) { r.Tree.Nodes[1].CPH = "invalid" },
		func(r *Report) { r.Tree.Roots = []int{2} },
		func(r *Report) { r.Changes[0].Method = "unlinked" },
		func(r *Report) { r.Tree.Pruned = -1 },
		func(r *Report) { r.After = 1 },
	} {
		r := compare(t, flat(t, "a1"), flat(t, "a2"), Options{Tree: true})
		corrupt(r)
		expectInvalid(t, r)
	}
}

type archiveFailure struct{}

func (archiveFailure) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestArchiveWriteError(t *testing.T) {
	t.Parallel()
	r := compare(t, flat(t, "a1"), flat(t, "a2"), Options{Tree: true})
	if !errors.Is(Save(archiveFailure{}, r), io.ErrClosedPipe) {
		t.Fatal("write error lost")
	}
	r.Tree = nil
	if Save(io.Discard, r) == nil {
		t.Fatal("missing hierarchy accepted")
	}
}
