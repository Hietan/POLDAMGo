package selogger

import (
	"strings"
	"testing"
)

func TestCPPShapeLegacy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, "classes.txt", "ClassID,FileName,ClassName\n4,Main.class,Main\n")
	put(t, dir, "methods.txt", "MethodID,ClassName,MethodName,MethodDesc\n3,Main,run,()V\n")
	put(t, dir, "dataids.txt", `DataID,ClassID,MethodID,EventType,ValueDesc,Attributes
0,4,3,METHOD_ENTRY,V,"methodtype=static"
1,4,3,METHOD_PARAM,I,"index=0,type=int"
2,4,3,CALL,V,"opcode=INVOKESTATIC,owner=java/lang/Math,name=max,desc=(II)I,methodtype=static"
3,4,3,CALL_PARAM,I,"index=0,type=I"
4,4,3,CALL_RETURN,I,"type=int"
5,4,3,ARRAY_STORE_VALUE,I,"null"
6,4,3,METHOD_NORMAL_EXIT,V,"type=void"
`)
	put(
		t,
		dir,
		firstLog,
		"0,0,0,0\n1,1,0,1\n2,2,0,0\n3,3,0,1\n4,4,0,1\n5,5,0,1\n6,5,0,2\n7,6,0,0\n",
	)
	const suffix = "Mainrun()VMainMain.class"
	const call = "7Vdesc(II)ImethodtypestaticnamemaxopcodeINVOKESTATICownerjava/lang/Math"
	want := []string{"", "", call + suffix, "", "9Itypeint" + suffix, "51Inullnull" + suffix, ""}
	n := 0
	err := ReadCPP(dir, func(e Event) error {
		n++
		if e.CPPFlow != want[e.DataID] || (e.DataID == 3) != (e.CPPParamType == "I") {
			t.Errorf("unexpected event %+v", e)
		}
		return nil
	})
	if err != nil || n != 8 {
		t.Fatalf("events=%d error=%v", n, err)
	}
}

func TestCPPInlineFallback(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, "dataids.txt", data6+`12,2,9,org/Test,add,(I)I,77,4,LOCAL_LOAD,I,"type=int,name=v"
13,2,9,org/Test,add,(I)I,77,5,CALL_PARAM,Ljava/lang/Object;,"type=java.lang.String,index=0"
`)
	put(t, dir, firstLog, logHeader+"0,12,0,99,0\n1,13,0,100,1\n")
	err := ReadCPP(dir, func(e Event) error {
		if e.DataID == 12 && e.CPPFlow != "51Inamevtypeintorg/Testadd(I)Iorg/Testorg/Test" {
			t.Fatal(e)
		}
		if e.DataID == 13 && e.CPPParamType != "java.lang.String" {
			t.Fatal(e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCPPClassesOptional(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, "classes.txt", "ClassID,ClassName,FileName\n2,C,F\n")
	put(t, dir, "dataids.txt", "DataID,MethodID,ClassName,MethodName,MethodDesc,EventType\n"+
		"0,3,Demo,ping,()V,METHOD_EXCEPTIONAL_EXIT\n")
	put(t, dir, firstLog, "0,0,0,1\n")
	err := ReadCPP(dir, func(e Event) error {
		if e.CPPFlow != "6Demoping()VDemoDemo" {
			t.Fatalf("missing ClassID fallback: %+v", e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, "classes.txt", "ClassID,ClassName,FileName\n2,C,F\n2,C,F\n")
	ignore := func(Event) error { return nil }
	if err := ReadCPP(
		dir,
		ignore,
	); err == nil ||
		!strings.Contains(err.Error(), "duplicate ClassID") {
		t.Fatalf("bad classes.txt: %v", err)
	}
	if err := Read(dir, ignore); err != nil {
		t.Fatalf("ordinary reader should ignore classes.txt: %v", err)
	}
}

func TestCPPAttributeRules(t *testing.T) {
	t.Parallel()
	if got := cppAttrString("z=first,x,b=two=extra,z=last"); got != "btwoxxzlast" {
		t.Fatal(got)
	}
}
