// Package render writes a call forest without recursively traversing its nodes.
package render

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// Graphviz interprets backslash sequences in labels, including \N and \G.
// Only insert our own line breaks after escaping the text from the trace.
var dotEscape = strings.NewReplacer(
	`\`, `\\`, `"`, `\"`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`,
	"\t", "    ", "\x00", "�",
)

// Write preserves trace order in both formats. It does not close w.
func Write(w io.Writer, format string, f *tree.Forest) error {
	out := bufio.NewWriterSize(w, 64*1024)
	var err error
	switch format {
	case "json":
		err = writeJSON(out, f)
	case "dot":
		err = writeDOT(out, f)
	default:
		return fmt.Errorf("unknown output format %q (use json or dot)", format)
	}
	if err != nil {
		return err
	}
	return out.Flush()
}

func writeJSON(w *bufio.Writer, f *tree.Forest) error {
	version, err := json.Marshal(f.Version)
	if err != nil {
		return err
	}
	warnings, err := json.Marshal(f.Warnings)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, `{
  "version": %s,
  "events": %d,
  "issues": %d,
  "warnings": %s,
  "roots": [`, version, f.Events, f.Issues, warnings); err != nil {
		return err
	}
	separator := ""
	for _, id := range f.Roots {
		if _, err = fmt.Fprintf(w, "%s%d", separator, id); err != nil {
			return err
		}
		separator = ", "
	}
	if _, err = w.WriteString("],\n  \"nodes\": ["); err != nil {
		return err
	}
	return writeNodes(w, f.Nodes)
}

func writeNodes(w *bufio.Writer, nodes []tree.Node) error {
	prefix := "\n    "
	for i := range nodes {
		data, err := json.Marshal(&nodes[i])
		if err != nil {
			return err
		}
		if _, err = w.WriteString(prefix); err != nil {
			return err
		}
		if _, err = w.Write(data); err != nil {
			return err
		}
		prefix = ",\n    "
	}
	_, err := w.WriteString("\n  ]\n}\n")
	return err
}

func shortHash(hash string) string {
	if hash == "" {
		return "N/A"
	}
	if len(hash) == 16 {
		return hash
	}
	return hash[:min(12, len(hash))]
}

func hashLabel(n *tree.Node, version string) string {
	primary := fmt.Sprintf(
		`FH %s | PH %s\nCFH %s | CPH %s`,
		shortHash(
			n.FlowHash,
		),
		shortHash(n.ParamHash),
		shortHash(n.ControlFlowHash),
		shortHash(n.ControlParamHash),
	)
	if n.CPP != nil {
		h := n.CPP
		return fmt.Sprintf(
			`v2 %s\ncpp FH %s | PH %s\nCFH %s | CPH %s`,
			primary,
			shortHash(h.FlowHash),
			shortHash(h.ParamHash),
			shortHash(h.ControlFlowHash),
			shortHash(h.ControlParamHash),
		)
	}
	if version == tree.CPPVersion {
		return "cpp " + primary
	}
	return primary
}

func writeDOT(w *bufio.Writer, f *tree.Forest) error {
	if _, err := w.WriteString(`digraph POLDAMGo {
  graph [ordering=out, rankdir=TB];
  node [shape=box, style="rounded,filled", fontname="Helvetica", fontsize=11, color="#64748b"];
  edge [color="#64748b", arrowsize=0.65];
`); err != nil {
		return err
	}
	for i := range f.Nodes {
		n := &f.Nodes[i]
		label := dotEscape.Replace(n.Class + "#" + n.Method + n.Descriptor)
		exit := "?"
		if n.Exit != nil {
			exit = strconv.FormatUint(*n.Exit, 10)
		}
		fill := "#f0f9ff"
		switch n.Outcome {
		case "exceptional":
			fill = "#fee2e2"
		case "incomplete":
			fill = "#fef3c7"
		}
		if _, err := fmt.Fprintf(
			w,
			`  n%d [fillcolor="%s", label="%s\nthread %d | seq %d..%s | %s\n%s"];
`,
			n.ID,
			fill,
			label,
			n.Thread,
			n.Entry,
			exit,
			dotEscape.Replace(n.Outcome),
			hashLabel(n, f.Version),
		); err != nil {
			return err
		}
		if n.Parent != 0 {
			if _, err := fmt.Fprintf(w, "  n%d -> n%d;\n", n.Parent, n.ID); err != nil {
				return err
			}
		}
	}
	_, err := w.WriteString("}\n")
	return err
}
