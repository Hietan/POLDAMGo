package tree

import (
	"strings"
	"testing"
)

func TestBuildWithOverloadedRoot(t *testing.T) {
	t.Parallel()
	dir := trace(t, "0,1,0,0\n1,3,0,0\n2,4,0,41\n3,2,0,0\n4,1,0,0\n5,2,0,0\n")
	write(t, dir, "dataids.txt", strings.ReplaceAll(locations, "start,()V", "run,()V"))
	exact := build(t, dir, Options{Root: "a.B#run(I)I", Strict: true})
	if len(exact.Nodes) != 1 || exact.Nodes[0].Descriptor != "(I)I" || exact.Nodes[0].Entry != 1 {
		t.Fatalf("expected only the nested overload: %+v", exact.Nodes)
	}
	all := build(t, dir, Options{Root: "a/B#run", Strict: true})
	if len(all.Roots) != 2 || len(all.Nodes) != 3 || all.Nodes[1].Parent != 1 {
		t.Fatalf("bare method name lost calls: %+v", all.Nodes)
	}
	if _, err := Build(dir, Options{Root: "a/B#run(I)V"}); err == nil {
		t.Fatal("selected a different return type")
	}
}

func TestRootDescriptorSyntax(t *testing.T) {
	t.Parallel()
	const desc = "([[Ljava/lang/String;IJ)[Lpkg/A$B;"
	root, err := ParseRoot("pkg/Main#call" + desc)
	if err != nil || !root.Matches("pkg.Main", "call", desc) {
		t.Fatalf("array signature: %+v, %v", root, err)
	}
	for _, invalid := range []string{"(I)", "([V)I", "(V)V", "(Ljava/lang/Object)I", "()Vx"} {
		if _, err := ParseRoot("pkg/Main#call" + invalid); err == nil {
			t.Errorf("accepted malformed descriptor %q", invalid)
		}
	}
}
