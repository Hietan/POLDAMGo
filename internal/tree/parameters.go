package tree

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/selogger"
)

// Share immutable sentinel digests across all invocations.
var (
	stringFile    = regexp.MustCompile(`^LOG\$String\d+\.txt$`)
	exceptionalPH = digest("ph/v2", "exceptional")
	voidPH        = digest("ph/v2", "void")
	nullPH        = digest("ph/v2", "null")
)

// SANER 2024, III-C: PH is the method's exit value, never its arguments.
// The JVM method descriptor carries the precise declared return type, even
// when SELogger 0.5 records all objects as Ljava/lang/Object;.
func (b *builder) returnValue(e *selogger.Event) (string, error) {
	if e.Kind == exceptionalExit {
		return exceptionalPH, nil
	}
	_, typ, ok := strings.Cut(e.Method.Descriptor, ")")
	if !ok || typ == "" {
		typ = e.ValueDesc
	}
	switch {
	case typ == "V":
		return voidPH, nil
	case strings.HasPrefix(typ, "L") || strings.HasPrefix(typ, "["):
		return b.referenceReturn(e, typ)
	case typ == "":
		b.warnf("seq %d: unknown return descriptor", e.Seq)
		return "", nil
	default:
		return primitive(e, typ)
	}
}

func primitive(e *selogger.Event, typ string) (string, error) {
	raw := e.Value
	// The text and binary backends can print the same number differently.
	if typ == "F" || typ == "D" {
		bits := 64
		if typ == "F" {
			bits = 32
		}
		value, err := strconv.ParseFloat(raw, bits)
		if err != nil {
			return "", fmt.Errorf("seq %d: invalid floating point return: %w", e.Seq, err)
		}
		raw = strconv.FormatFloat(value, 'g', -1, bits)
	}
	return digest("ph/v2", "primitive", typ, raw), nil
}

func (b *builder) referenceReturn(e *selogger.Event, typ string) (string, error) {
	id, err := strconv.ParseUint(e.Value, 10, 64)
	if err != nil {
		return "", fmt.Errorf("seq %d: invalid reference ID %q", e.Seq, e.Value)
	}
	if id == 0 {
		return nullPH, nil
	}
	// Runtime IDs cannot prove equal contents across independent JVM runs.
	if typ != "Ljava/lang/String;" {
		return "", nil
	}
	if b.strings == nil {
		b.strings, err = readStrings(b.dir, func(value, _ string) [32]byte {
			return sha256.Sum256([]byte(value))
		})
		if err != nil {
			return "", err
		}
	}
	if value, ok := b.strings[id]; ok {
		return digest("ph/v2", "string", string(value[:])), nil
	}
	b.warnf("seq %d: missing String ID %d in LOG$String*.txt", e.Seq, id)
	return "", nil
}

type stringTable[T any] struct {
	values  map[uint64]T
	convert func(value, raw string) T
}

func readStrings[T any](dir string, convert func(value, raw string) T) (map[uint64]T, error) {
	files := os.DirFS(dir)
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	table := stringTable[T]{values: make(map[uint64]T), convert: convert}
	for _, entry := range entries {
		if !stringFile.MatchString(entry.Name()) {
			continue
		}
		if err := table.load(files, entry.Name()); err != nil {
			return nil, err
		}
	}
	return table.values, nil
}

func (table stringTable[T]) load(files fs.FS, path string) error {
	f, err := files.Open(path)
	if err != nil {
		return err
	}
	err = table.decode(path, bufio.NewReader(f))
	return errors.Join(err, f.Close())
}

func (table stringTable[T]) decode(path string, in *bufio.Reader) error {
	for lineNo := 1; ; lineNo++ {
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		if line != "" {
			if parseErr := table.parse(line); parseErr != nil {
				return fmt.Errorf("%s:%d: %w", path, lineNo, parseErr)
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

// SELogger writes ID,UTF16-length,JSON-quoted-string. This isn't RFC 4180 CSV.
func (table stringTable[T]) parse(line string) error {
	parts := strings.SplitN(strings.TrimSpace(line), ",", 3)
	id, parseErr := strconv.ParseUint(parts[0], 10, 64)
	var value string
	if len(parts) != 3 || id == 0 || parseErr != nil || !strings.HasPrefix(parts[2], "\"") ||
		json.Unmarshal([]byte(parts[2]), &value) != nil {
		return errors.New("malformed String record")
	}
	length, err := strconv.Atoi(parts[1])
	if err != nil || length != utf16Length(value) {
		return fmt.Errorf("incorrect UTF-16 length for String ID %d", id)
	}
	if _, ok := table.values[id]; ok {
		return fmt.Errorf("duplicate String ID %d", id)
	}
	table.values[id] = table.convert(value, parts[2])
	return nil
}

func utf16Length(value string) int {
	length := 0
	for _, r := range value {
		length++
		if r > 0xffff {
			length++ // surrogate pair
		}
	}
	return length
}
