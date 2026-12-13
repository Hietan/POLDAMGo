package selogger

import "strings"

// ChangedMethods returns common JVM signatures with different SELogger
// MethodHash values. An empty result still represents an active filter.
func ChangedMethods(beforeDir, afterDir string) (map[string]bool, error) {
	before, err := methodHashes(beforeDir)
	if err != nil {
		return nil, err
	}
	after, err := methodHashes(afterDir)
	if err != nil {
		return nil, err
	}
	changed := make(map[string]bool)
	for key, old := range before {
		if next := after[key]; old != "" && next != "" && old != next {
			changed[key] = true
		}
	}
	return changed, nil
}

func methodHashes(dir string) (map[string]string, error) {
	hashes := make(map[string]string)
	columns := []string{methodIDColumn, classNameColumn, "MethodName", "MethodDesc", "MethodHash"}
	err := table(dir, "methods.txt", columns, func(r row) error {
		id, err := r.id(methodIDColumn)
		if err != nil {
			return err
		}
		m, err := r.method(id)
		if err != nil {
			return err
		}
		key := strings.ReplaceAll(m.Class, ".", "/") + "#" + m.Name + m.Descriptor
		hash := strings.ToLower(strings.TrimSpace(r.get("MethodHash")))
		// Multiple class loaders can supply different bodies for one name.
		// Keep an ambiguous signature unknown even if another row follows.
		prior, seen := hashes[key]
		if hash == "null" || hash == "-" || (seen && prior != hash) {
			hash = ""
		}
		hashes[key] = hash
		return nil
	})
	return hashes, err
}
