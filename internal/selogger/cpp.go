package selogger

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// cppClasses maps class IDs to the suffix used by GraphBuilder::shapeLogString.
// A nil map selects the ordinary reader. An empty map enables the fallback for
// traces that lack classes.txt.
type cppClasses map[int]string

// ReadCPP reads the same traces as Read and precomputes the C++ hash inputs
// once per static data location, independently of its runtime execution count.
func ReadCPP(dir string, visit func(Event) error) error {
	classes := make(cppClasses)
	err := table(dir, "classes.txt", []string{"ClassID", classNameColumn, "FileName"}, classes.add)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return read(dir, classes, visit)
}

func (classes cppClasses) add(r row) error {
	id, err := r.id("ClassID")
	if err != nil {
		return err
	}
	if _, ok := classes[id]; ok {
		return fmt.Errorf("duplicate ClassID %d", id)
	}
	classes[id] = r.get(classNameColumn) + r.get("FileName")
	return nil
}

func (classes cppClasses) shape(e *Event, r row) error {
	switch e.Kind {
	case "METHOD_ENTRY", "METHOD_PARAM", "METHOD_NORMAL_EXIT":
		return nil
	case "CALL_PARAM":
		e.CPPParamType = cppAttributes(e.Attributes)["type"]
		return nil
	}
	m := e.Method
	var suffix string
	if r.get("ClassID") != "" && len(classes) > 0 {
		id, err := r.id("ClassID")
		if err != nil {
			return err
		}
		suffix = classes[id]
	}
	if suffix == "" {
		suffix = m.Class + m.Class
	}
	e.CPPFlow = cppKind(e.Kind) + e.ValueDesc + cppAttrString(e.Attributes) +
		m.Class + m.Name + m.Descriptor + suffix
	return nil
}

// The published C++ getEventType recognizes only a subset of its enum.
// All other events, even LABEL and ARRAY_STORE_VALUE, map to UNDEFINED (51).
func cppKind(kind string) string {
	switch {
	case strings.Contains(kind, "METHOD_EXCEPTIONAL_EXIT"):
		return "6"
	case strings.Contains(kind, "CALL_RETURN"):
		return "9"
	case strings.Contains(kind, "CALL"):
		return "7"
	default:
		return "51"
	}
}

// DataIdsParser uses a std::map. A bare attribute is both key and value,
// duplicate keys keep their last value, and only the first value field counts.
func cppAttributes(raw string) map[string]string {
	attrs := make(map[string]string)
	for raw != "" {
		part, rest, _ := strings.Cut(raw, ",")
		raw = rest
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			value = key
		} else {
			value, _, _ = strings.Cut(value, "=")
		}
		attrs[key] = value
	}
	return attrs
}

func cppAttrString(raw string) string {
	switch raw {
	case "":
		return ""
	case "null":
		return "nullnull"
	}
	attrs := cppAttributes(raw)
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var result strings.Builder
	result.Grow(len(raw))
	for _, k := range keys {
		result.WriteString(k)
		result.WriteString(attrs[k])
	}
	return result.String()
}
