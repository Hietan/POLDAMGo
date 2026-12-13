package selogger

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	firstLog = "log-1.txt"
	data6    = "DataID,ClassID,MethodID,ClassName,MethodName,MethodDesc,Line,InstructionIndex,EventType,ValueDesc,Attributes\n" +
		"11,2,9,org/Test,add,(I)I,77,3,METHOD_ENTRY,V,\"methodtype=static\"\n"
)
const logHeader = "Seqnum,DataId,ThreadId,Value,Timestamp\n"

func put(t *testing.T, dir, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyMetadata(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(
		t,
		dir,
		"methods.txt",
		"ClassID,MethodID,ClassName,MethodName,MethodDesc,Access,SourceFileName,MethodHash\n2,9,org/Test,add,(I)I,1,Test.java,123\n",
	)
	put(
		t,
		dir,
		"dataids.txt",
		"DataID,ClassID,MethodID,Line,InstructionIndex,EventType,ValueDesc,Attributes\n11,2,9,77,3,CALL_PARAM,I,\"index=0,type=I\"\n",
	)
	put(t, dir, "log-00001.txt", "5000000000,11,42,-123\n")
	want := Event{
		Seq:         5000000000,
		Thread:      42,
		DataID:      11,
		Method:      Method{9, "org/Test", "add", "(I)I"},
		Kind:        "CALL_PARAM",
		Value:       "-123",
		ValueDesc:   "I",
		Attributes:  "index=0,type=I",
		Line:        77,
		Instruction: 3,
	}
	err := Read(dir, func(got Event) error {
		if got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNumericOrderAndPerFileHeader(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, "dataids.txt", data6)
	for i := 1; i <= 10; i++ {
		put(t, dir, fmt.Sprintf("log-%d.txt", i), logHeader+fmt.Sprintf("%d,11,42,0,98765\n", i))
	}
	n := uint64(0)
	err := Read(dir, func(e Event) error {
		n++
		if e.Seq != n || e.Method.Name != "add" || e.Kind != "METHOD_ENTRY" {
			t.Fatalf("record %d: %+v", n, e)
		}
		return nil
	})
	if err != nil || n != 10 {
		t.Fatalf("%d events, err %v", n, err)
	}
}

func TestBinary(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var meta strings.Builder
	meta.WriteString(data6)
	input := []struct {
		desc string
		bits uint64
		want string
	}{
		{"Z", 1, "true"},
		{"Z", 0, "false"},
		{"J", ^uint64(0), "-1"},
		{"J", math.MaxInt64, "9223372036854775807"},
		{"J", 1 << 63, "-9223372036854775808"},
		{"F", uint64(math.Float32bits(-1.25)), "-1.25"},
		{"D", math.Float64bits(0.125), "0.125"},
	}
	for i, v := range input {
		fmt.Fprintf(&meta, "%d,2,9,org/Test,add,(I)I,77,3,CALL_PARAM,%s,\"index=1\"\n", i, v.desc)
		var buf [16]byte
		binary.BigEndian.PutUint32(buf[:4], uint32(i))
		binary.BigEndian.PutUint32(buf[4:8], 333)
		binary.BigEndian.PutUint64(buf[8:], v.bits)
		put(t, dir, fmt.Sprintf("log-%05d.slg", i+1), string(buf[:]))
	}
	put(t, dir, "dataids.txt", meta.String())
	var n uint64
	err := Read(dir, func(e Event) error {
		if e.Seq != n || e.Thread != 333 || e.Value != input[n].want {
			t.Fatalf("record %d: %+v", n, e)
		}
		n++
		return nil
	})
	if err != nil || n != uint64(len(input)) {
		t.Fatalf("%d events, err %v", n, err)
	}
}

func TestRejectsBrokenInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, path, s, want string }{
		{"empty", firstLog, logHeader, "empty"},
		{"truncated", "log-1.slg", "12345", "unexpected EOF"},
		{"gap", firstLog, "4,11,0,0\n6,11,0,0\n", "expected Seqnum 5"},
		{"shard", "log-2.txt", "0,11,0,0\n", "missing or duplicate"},
		{"unknown", firstLog, "0,12,0,0\n", "unknown DataID 12"},
		{"invalid", firstLog, "0,x,0,0\n", "invalid DataID"},
		{"mixed formats", "log-1.slg", "12345", "mixed .txt and .slg"},
		{"bad header", firstLog, "Seqnum,ThreadID,DataID,Value\n1,11,0,0\n", "unsupported event header"},
		{"bad time", firstLog, logHeader + "1,11,0,0,nan\n", "invalid Timestamp"},
		{"bad thread", firstLog, "1,11,-1,0\n", "invalid ThreadID"},
		{"missing value", firstLog, "1,11,0,\n", "missing Value"},
		{"malformed", firstLog, "0,11,0\n", "4 or 5 columns"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			put(t, dir, "dataids.txt", data6)
			put(t, dir, tc.path, tc.s)
			if tc.name == "mixed formats" {
				put(t, dir, firstLog, "0,11,0,0\n")
			}
			err := Read(dir, func(Event) error { return nil })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}

func TestStopOnVisitorError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, "dataids.txt", data6)
	put(t, dir, firstLog, "0,11,0,0\n1,11,0,0\n")
	stop := errors.New("stop")
	count := 0
	err := Read(dir, func(Event) error {
		count++
		return stop
	})
	if count != 1 || !errors.Is(err, stop) {
		t.Fatalf("%d calls, err %v", count, err)
	}
}

func TestRejectsInconsistentMetadata(t *testing.T) {
	t.Parallel()
	const methods = "MethodID,ClassName,MethodName,MethodDesc\n"
	const oldData = "DataID,MethodID,EventType\n11,9,METHOD_ENTRY\n"
	for _, tc := range []struct{ name, data, methods, want string }{
		{"missing methods", oldData, "", "methods.txt missing"},
		{"missing ID", oldData, methods, "unknown MethodID 9"},
		{"mismatch", data6, methods + "9,org/Test,different,(I)I\n", "disagrees"},
		{"duplicate method", data6, methods + "9,org/Test,add,(I)I\n9,org/Test,add,(I)I\n", "duplicate MethodID 9"},
		{"inline conflict", data6 + "12,2,9,org/Test,other,(I)I,77,3,METHOD_ENTRY,V,null\n", "", "conflicting MethodID 9"},
		{"duplicate data", data6 + "11,2,9,org/Test,add,(I)I,77,3,METHOD_ENTRY,V,null\n", "", "duplicate DataID 11"},
		{"duplicate column", "DataID,DataID\n", "", "duplicate column"},
		{"missing column", "DataID,MethodID\n", "", "missing column EventType"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.methods != "" {
				put(t, dir, "methods.txt", tc.methods)
			}
			put(t, dir, "dataids.txt", tc.data)
			put(t, dir, firstLog, "0,11,0,0\n")
			err := Read(dir, func(Event) error { return nil })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}
