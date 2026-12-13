package diff

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/tree"
)

// Write exports a bounded report. Only JSON can represent a flat report.
func Write(w io.Writer, format string, r *Report) error {
	if r == nil {
		return errors.New("missing diff report")
	}
	if format == "json" {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	if r.Tree == nil {
		return fmt.Errorf("%s output requires a diff hierarchy: enable tree capture", format)
	}
	out := bufio.NewWriterSize(w, 64*1024)
	var err error
	switch format {
	case "html":
		err = writeHTML(out, r)
	case "pdm":
		err = Save(out, r)
	case "tree":
		err = writeTree(out, r)
	case "dot":
		err = writeDOT(out, r)
	default:
		return fmt.Errorf("invalid diff format %q", format)
	}
	if err != nil {
		return err
	}
	return out.Flush()
}

// Render names on a single line. Escape terminal control sequences, bidi
// overrides and line breaks even when a report came from an external file.
func printable(value string) string {
	quoted := strconv.Quote(value)
	return quoted[1 : len(quoted)-1]
}

func title(r *Report) string {
	mode := printable(r.Mode)
	switch r.Schema {
	case tree.HybridVersion:
		mode += " · hybrid (cpp + v2)"
	case tree.CPPVersion:
		mode += " · cpp (PH=call arguments)"
	}
	return fmt.Sprintf("%s · %s | %d changed · %d added · %d removed · %d unknown",
		printable(r.Status), mode, r.Changed, r.Added, r.Removed, r.Unknown)
}

func counts(r *Report) string {
	result := fmt.Sprintf("%d compared · %d pruned (%d roots) · %d filtered · %d omitted by limit",
		r.Compared, r.Pruned, r.Tree.Pruned, r.Hidden, r.Omitted)
	if r.InputIssues > 0 {
		result += fmt.Sprintf(" · %d input issues", r.InputIssues)
	}
	if r.Quick {
		result += " · quick (roots only)"
	}
	return result
}

func emptyLabel(r *Report) string {
	switch {
	case r.Hidden > 0 || r.Omitted > 0:
		return "No visible differences after filtering or truncation."
	case r.Status == unknown:
		return "Insufficient data to establish equality."
	case r.Status == statusEqual:
		return "No differences in the selected comparison."
	default:
		return "No visible calls."
	}
}

func callID(id int) string {
	if id == 0 {
		return "—"
	}
	return "#" + strconv.Itoa(id)
}

func appearance(kind string) (symbol, color string) {
	switch kind {
	case added:
		return "+", "#d1fae5"
	case removed:
		return "−", "#ffe4e6"
	case unknown:
		return "?", "#ede9fe"
	case changed:
		return "~", "#fef3c7"
	case subtreeKind, legacyKind:
		return "Δ", "#ffedd5"
	default:
		return "·", "#f1f5f9"
	}
}

func branchName(b *Branch) string {
	symbol, _ := appearance(b.Kind)
	return symbol + " " + printable(b.Kind) + "  " + printable(b.Class+"#"+b.Method+b.Descriptor)
}

func branchIDs(b *Branch) string {
	result := callID(b.Before) + " → " + callID(b.After)
	if b.Pruned > 0 {
		result += fmt.Sprintf(" · %d pruned", b.Pruned)
	}
	return result
}

func branchHashes(b *Branch) string {
	if b.Kind == added || b.Kind == removed {
		return ""
	}
	if e := b.Evidence; e != nil {
		return printable(
			"cpp[FH=" + e.CPPFH + " args=" + e.CPPPH + " CFH=" + e.CPPCFH + " CPH=" + e.CPPCPH +
				"] v2[FH=" + e.V2FH + " return=" + e.V2PH + " CFH=" + e.V2CFH + " CPH=" + e.V2CPH + "]",
		)
	}
	return printable("FH=" + b.FH + "  PH=" + b.PH + "  CFH=" + b.CFH + "  CPH=" + b.CPH)
}

// Each stack entry notes the last displayed child so vertical lines stop at
// the right sibling. The indentation window bounds output even for deep chains.
type pathItem struct {
	id   int
	last bool
}

func treePrefix(path []pathItem, last bool) string {
	const maxIndent = 10
	var prefix strings.Builder
	if len(path) > maxIndent {
		fmt.Fprintf(&prefix, "… depth %d (parent d%d) ", len(path), path[len(path)-1].id)
		path = path[len(path)-maxIndent:]
	}
	for _, item := range path {
		if item.last {
			prefix.WriteString("   ")
		} else {
			prefix.WriteString("│  ")
		}
	}
	if last {
		prefix.WriteString("└─ ")
	} else {
		prefix.WriteString("├─ ")
	}
	return prefix.String()
}

func writeTree(w io.Writer, r *Report) error {
	if _, err := fmt.Fprintf(w, "%s\n%s\n", title(r), counts(r)); err != nil {
		return err
	}
	if len(r.Tree.Nodes) == 0 {
		_, err := fmt.Fprintln(w, emptyLabel(r))
		return err
	}
	last := make([]int, len(r.Tree.Nodes)+1)
	for i := range r.Tree.Nodes {
		b := &r.Tree.Nodes[i]
		if b.ID != i+1 || b.Parent < 0 || b.Parent >= b.ID {
			return fmt.Errorf("invalid hierarchy at node %d", i+1)
		}
		last[b.Parent] = b.ID
	}
	return writeBranches(w, r.Tree.Nodes, last)
}

func writeBranches(w io.Writer, nodes []Branch, last []int) error {
	var path []pathItem
	for i := range nodes {
		b := &nodes[i]
		for len(path) > 0 && path[len(path)-1].id != b.Parent {
			path = path[:len(path)-1]
		}
		if len(path) == 0 && b.Parent != 0 {
			return fmt.Errorf("non-DFS hierarchy at node %d", b.ID)
		}
		tail := last[b.Parent] == b.ID
		label := branchName(b) + "  [" + branchIDs(b) + "]"
		if states := branchHashes(b); states != "" {
			label += "  " + states
		}
		if _, err := fmt.Fprintf(w, "%sd%d %s\n", treePrefix(path, tail), b.ID, label); err != nil {
			return err
		}
		path = append(path, pathItem{b.ID, tail})
	}
	return nil
}

var escapeDOT = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func writeDOT(w io.Writer, r *Report) error {
	const header = `digraph Diff {
  graph [label="%s", labelloc=t, labeljust=l, rankdir=TB, ordering=out, pad=0.25, nodesep=0.3, ranksep=0.5, fontname="Helvetica", fontcolor="#0f172a"];
  node [shape=box, style="rounded,filled", fontname="Helvetica", fontsize=11, color="#94a3b8", fontcolor="#0f172a", margin="0.16,0.12"];
  edge [color="#64748b", arrowsize=0.65];
`
	if _, err := fmt.Fprintf(w, header, escapeDOT.Replace(title(r)+"\n"+counts(r))); err != nil {
		return err
	}
	if len(r.Tree.Nodes) == 0 {
		if _, err := fmt.Fprintf(
			w,
			"  empty [label=\"%s\", fillcolor=\"#f8fafc\"];\n",
			emptyLabel(r),
		); err != nil {
			return err
		}
	}
	for i := range r.Tree.Nodes {
		if err := writeVertex(w, &r.Tree.Nodes[i]); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "}\n")
	return err
}

func writeVertex(w io.Writer, b *Branch) error {
	_, color := appearance(b.Kind)
	label := branchName(b) + "\n" + branchIDs(b)
	if states := branchHashes(b); states != "" {
		label += "\n" + states
	}
	if _, err := fmt.Fprintf(
		w,
		"  d%d [label=\"%s\", fillcolor=\"%s\"];\n",
		b.ID,
		escapeDOT.Replace(label),
		color,
	); err != nil {
		return err
	}
	if b.Parent > 0 {
		_, err := fmt.Fprintf(w, "  d%d -> d%d;\n", b.Parent, b.ID)
		return err
	}
	return nil
}
