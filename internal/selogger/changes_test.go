package selogger

import (
	"errors"
	"maps"
	"os"
	"strings"
	"testing"
)

const hashHeader = "MethodID,ClassName,MethodName,MethodDesc,MethodHash\n"

func TestChangedMethods(t *testing.T) {
	t.Parallel()
	before, after := t.TempDir(), t.TempDir()
	put(t, before, "methods.txt", hashHeader+`0,pkg.C,f,()V,abc
1,pkg.C,f,(I)V,cba
2,pkg.C,g,()V,000
3,pkg.C,f,()V,abc
`)
	put(
		t,
		after,
		"methods.txt",
		"\ufeffMethodHash,ClassName,MethodID,MethodDesc,MethodName,Access\n"+`CBA,pkg/C,8,(I)V,f,1
def,pkg/C,9,()V,f,1
123,pkg/C,10,()V,h,1
`,
	)
	want := map[string]bool{"pkg/C#f()V": true}
	for _, pair := range [][2]string{{before, after}, {after, before}} {
		got, err := ChangedMethods(pair[0], pair[1])
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("got %v, %v; want %v", got, err, want)
		}
	}
}

func TestChangedMethodsUncertain(t *testing.T) {
	t.Parallel()
	before, after := t.TempDir(), t.TempDir()
	put(t, before, "methods.txt", hashHeader+`0,C,a,()V,
1,C,b,()V, null
2,C,c,()V,aaa
3,C,c,()V,bbb
4,C,c,()V,aaa
5,C,d,()V,ccc
6,C,d,()V,
`)
	put(t, after, "methods.txt", hashHeader+`1,C,a,()V,123
2,C,b,()V,456
3,C,c,()V,789
4,C,d,()V,abc
`)
	for _, pair := range [][2]string{{before, after}, {after, before}} {
		got, err := ChangedMethods(pair[0], pair[1])
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("expected active, empty filter, got %v, %v", got, err)
		}
	}
}

func TestChangedMethodsInvalidInput(t *testing.T) {
	t.Parallel()
	before, after := t.TempDir(), t.TempDir()
	if _, err := ChangedMethods(before, after); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	put(t, before, "methods.txt", hashHeader)
	for _, tc := range []struct{ table, want string }{
		{"MethodID,ClassName,MethodName,MethodDesc\n", "missing column MethodHash"},
		{hashHeader + "1,C,,()V,abc\n", "incomplete method"},
		{hashHeader + "x,C,f,()V,abc\n", "invalid MethodID"},
	} {
		put(t, after, "methods.txt", tc.table)
		_, err := ChangedMethods(before, after)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %q, got %v", tc.want, err)
		}
	}
}
