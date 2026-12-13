package cpphash

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
)

// Reference values come from std::hash<std::string> in Apple libc++ ABI v1,
// compiled for arm64. Input i is the first i bytes of the following pattern.
func pattern() []byte {
	p := make([]byte, 2000)
	var x byte = 71
	for i := range p {
		p[i] = x
		x += 137
	}
	return p
}

func TestLibcxxVectors(t *testing.T) {
	t.Parallel()
	p := pattern()
	for _, tc := range []struct {
		size int
		want uint64
	}{
		{0, 0x9ae16a3b2f90404f},
		{1, 0xadda5e5e6680c563},
		{3, 0x845ebd258425fbc6},
		{4, 0xc24865a16ad55185},
		{8, 0xce91867f0c004ff9},
		{9, 0xcf84eecb3276b576},
		{16, 0x6379abb88b749a1e},
		{17, 0x270212a4e0a37fc2},
		{32, 0x1db7f51ffdc870cf},
		{33, 0x4b5842c63ebdb789},
		{64, 0x75d8b5a8ad8d6285},
		{65, 0xb7b3dc210fabb913},
		{128, 0x5c957fb28207eb31},
		{129, 0x1868d890e7a8c7e6},
		{2000, 0xee664b31d4f37784},
	} {
		if got := Sum64(p[:tc.size]); got != tc.want {
			t.Errorf("length %d: got %016x, want %016x", tc.size, got, tc.want)
		}
	}
}

func TestAllPrefixes(t *testing.T) {
	t.Parallel()
	// SHA-256 of 2,001 native libc++ uint64 results in little-endian order.
	const want = "fa88e46c42620a33d57728d1fb13fcff9671c2148fd6e771c852c4f54ec98390"
	p := pattern()
	sums := make([]byte, 0, (len(p)+1)*8)
	for n := range len(p) + 1 {
		sums = binary.LittleEndian.AppendUint64(sums, Sum64(p[:n]))
	}
	digest := sha256.Sum256(sums)
	if hex.EncodeToString(digest[:]) != want {
		t.Fatalf("unexpected digest %x", digest)
	}
}

func TestSumParts(t *testing.T) {
	t.Parallel()
	data := pattern()
	s := string(data)
	for _, n := range []int{0, 1, 4, 8, 9, 16, 17, 32, 33, 63, 64, 65, 127, 128, 129, 256, 2000} {
		want := Sum64(data[:n])
		for cut := range n + 1 {
			parts := []string{"", s[:cut], "", s[cut:n], ""}
			if got := SumParts(parts); got != want {
				t.Fatalf("length %d cut %d: got %016x, want %016x", n, cut, got, want)
			}
		}
	}
	parts := []string{"", "a", "bc", strings.Repeat("1234567", 8192), "", s}
	if SumParts(parts) != Sum64([]byte(strings.Join(parts, ""))) {
		t.Fatal("long part mixed with short parts")
	}
}

func BenchmarkSumParts(b *testing.B) {
	chunk := strings.Repeat("abc", 32)
	parts := make([]string, 16384)
	for i := range parts {
		parts[i] = chunk
	}
	b.SetBytes(int64(len(parts) * len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		SumParts(parts)
	}
}

func FuzzSumParts(f *testing.F) {
	p := pattern()
	for _, n := range []int{0, 4, 8, 16, 17, 32, 33, 64, 65, 257, 2000} {
		f.Add(string(p[:n]), uint8(7))
	}
	f.Fuzz(func(t *testing.T, s string, stride uint8) {
		step := int(stride) + 1
		parts := make([]string, 0, len(s)/step+1)
		for i := 0; i < len(s); i += step {
			parts = append(parts, s[i:min(i+step, len(s))])
		}
		if got, want := SumParts(parts), Sum64([]byte(s)); got != want {
			t.Fatalf("length %d chunk %d: got %016x, want %016x", len(s), step, got, want)
		}
	})
}
