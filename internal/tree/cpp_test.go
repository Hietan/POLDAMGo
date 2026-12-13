package tree

import (
	"strings"
	"testing"

	"github.com/Hietan/POLDAMGo/internal/cpphash"
)

const cppProfile = "cpp"

func TestArgumentString(t *testing.T) {
	t.Parallel()
	const argTrace = "0,3,0,0\n1,7,0,7\n2,4,0,28\n"
	dir := trace(t, argTrace)
	f := build(t, dir, Options{Hash: cppProfile})
	if f.Issues != 1 || f.Nodes[0].ParamHash != "" || f.Nodes[0].ControlParamHash != "" ||
		f.Nodes[0].ControlFlowHash == "" {
		t.Fatal(f)
	}
	if _, err := Build(dir, Options{Hash: cppProfile, Strict: true}); err == nil {
		t.Fatal("accepted missing String argument")
	}
	// The C++ parser uses the third comma-delimited field including the quote.
	write(t, dir, "LOG$String00001.txt", `7,3,"a,b"`)
	cpp := build(t, dir, Options{Hash: cppProfile, Strict: true})
	n := &cpp.Nodes[0]
	if n.ParamHash != digest64(cpphash.Sum64([]byte(`"a`))) || n.ParamHash != n.ControlParamHash {
		t.Fatal(n)
	}
	hybrid := build(t, dir, Options{Strict: true})
	if hybrid.Nodes[0].CPP.ParamHash != n.ParamHash {
		t.Fatal(hybrid)
	}
}

func TestCPPStringArgumentTypes(t *testing.T) {
	t.Parallel()
	const events = "0,3,0,0\n1,7,0,42\n2,9,0,7\n3,4,0,0\n"
	for _, typ := range []string{
		"Lokio/ByteString;", "okio.ByteString", "Ljava/lang/StringBuilder;",
		"[Ljava/lang/String;", "java.lang.String[]", "Lexample/String;",
	} {
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			dir := trace(t, events)
			data := strings.Replace(locations, "type=java.lang.String,", "type="+typ+",", 1)
			write(t, dir, "dataids.txt", data)
			// Only the true String has a LOG$ entry. Do not hash the other
			// object's runtime ID or let it mask the following argument.
			write(t, dir, "LOG$String00001.txt", `7,3,"abc"`)
			want := digest64(cpphash.Sum64([]byte(`"abc"`)))
			cpp := build(t, dir, Options{Hash: cppProfile, Strict: true})
			hybrid := build(t, dir, Options{Strict: true})
			if cpp.Nodes[0].ParamHash != want || hybrid.Nodes[0].CPP.ParamHash != want {
				t.Fatalf("unexpected argument hash for %s followed by String", typ)
			}
		})
	}
}

func TestCPPMissingStringAndExceptions(t *testing.T) {
	t.Parallel()
	dir := trace(t, "0,1,0,0\n1,3,0,0\n2,7,0,0\n3,5,0,7\n4,2,0,0\n")
	f := build(t, dir, Options{Strict: true})
	if f.Nodes[1].CPP.ParamHash != digest64(cpphash.Sum64(nil)) ||
		f.Nodes[1].CPP.FlowHash == digest64(
			cpphash.Sum64(nil),
		) || f.Nodes[0].CPP.ControlFlowHash == "" {
		t.Fatal(f)
	}
	dir = trace(t, "0,3,0,0\n1,7,0,bad\n2,4,0,0\n")
	if _, err := Build(dir, Options{}); err == nil {
		t.Fatal("accepted invalid reference")
	}
}

func TestCPPChildAddition(t *testing.T) {
	t.Parallel()
	dir := trace(t, "0,1,0,0\n1,3,0,0\n2,8,0,0\n3,4,0,7\n4,12,0,0\n5,13,0,0\n6,2,0,0\n")
	f := build(t, dir, Options{Hash: cppProfile, Strict: true})
	root := &f.Nodes[0]
	fh, ph := CPPControl(root, []int{3, 2}, f.Nodes)
	if fh != root.ControlFlowHash || ph != root.ControlParamHash {
		t.Fatal("additive hashes depend on order")
	}
	if bad, _ := CPPControl(root, []int{4}, f.Nodes); bad != "" {
		t.Fatal("invalid child accepted")
	}
}

func TestBothStringAxes(t *testing.T) {
	t.Parallel()
	dir := trace(t, "0,10,0,0\n1,7,0,7\n2,11,0,8\n")
	write(t, dir, "LOG$String00001.txt", "7,3,\"abc\"\n8,3,\"ret\"\n")
	f := build(t, dir, Options{Strict: true})
	old := build(t, dir, Options{Hash: cppProfile, Strict: true})
	v2 := build(t, dir, Options{Hash: testV2, Strict: true})
	n := &f.Nodes[0]
	if f.Version != HybridVersion || n.CPP.ParamHash != old.Nodes[0].ParamHash ||
		n.ParamHash != v2.Nodes[0].ParamHash {
		t.Fatal(f)
	}
}
