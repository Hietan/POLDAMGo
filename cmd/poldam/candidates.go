package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/diff"
	"github.com/Hietan/POLDAMGo/internal/selogger"
	"github.com/Hietan/POLDAMGo/internal/tree"
)

const candidateUsage = `Usage:
  poldam candidates BEFORE AFTER [options]

Scan two PDM trees, JSON trees or trace directories in entry order.
Compare common JVM signatures across caller changes. Report local FH or PH
changes, with methods that changed on both axes listed first.

  --root CLASS#METHOD    Scan only the matching subtrees (descriptor optional)
  --both                 Only show candidates with changes on both axes
  --filter RE            Full class regex (use / as package separator)
  --changed FILE         Intersect with a list of changed JVM signatures
                         (one pkg/Class#method(I)V per line)
  --bytecode             Intersect with MethodHash changes in methods.txt
                         (requires two trace directories)
  --hash hybrid|cpp|v2   Use the stored profile by default
  --tree                 Show one representative per method (with JSON: include tree)
  --limit N              Cap individual findings in tree output (0 = all, default 0)
  -o, --output FILE      Output file (default stdout)
  -f, --format FORMAT    json (method list), tree, html, dot or pdm (diff trees)
  -h, --help             Show usage

Examples:
  poldam candidates old.pdm new.pdm --filter 'org/example/.*' -o methods.json
  poldam candidates old.pdm new.pdm --both -o causes.html
  poldam candidates old/logs new/logs --bytecode --tree
`

type candidateFlags struct {
	pair           diffFlags
	changed        string
	bytecode, both bool
}

func (o *candidateFlags) parse(args []string) error {
	f := flag.NewFlagSet("candidates", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.changed, "changed", "", "")
	f.BoolVar(&o.bytecode, "bytecode", false, "")
	f.BoolVar(&o.both, "both", false, "")
	p := &o.pair
	f.StringVar(&p.hash, "hash", "", "")
	f.StringVar(&p.output, "o", "", "")
	f.StringVar(&p.output, "output", "", "")
	f.StringVar(&p.format, "f", "", "")
	f.StringVar(&p.format, "format", "", "")
	f.StringVar(&p.opts.Root, "root", "", "")
	f.StringVar(&p.target, "filter", "", "")
	f.IntVar(&p.opts.Limit, "limit", 0, "")
	f.BoolVar(&p.opts.Tree, "tree", false, "")
	inputs, err := parseInputs(f, args)
	if err != nil {
		return err
	}
	if len(inputs) != 2 {
		return errors.New("expected two inputs: poldam candidates BEFORE AFTER (see --help)")
	}
	if err := p.paths(inputs); err != nil {
		return err
	}
	if _, err := tree.HashVersion(p.hash); err != nil {
		return err
	}
	if o.bytecode && o.changed != "" {
		return errors.New("choose either --bytecode or --changed")
	}
	if !p.opts.Tree && p.opts.Limit != 0 {
		return errors.New("--limit requires tree output")
	}
	return p.filters()
}

func (o *candidateFlags) selection() (diff.MethodOptions, error) {
	opts := diff.MethodOptions{Target: o.pair.opts.Target, Root: o.pair.opts.Root}
	var err error
	switch {
	case o.bytecode:
		opts.Changed, err = selogger.ChangedMethods(o.pair.before, o.pair.after)
	case o.changed != "":
		opts.Changed, err = loadChanges(o.changed, o.pair.output)
	}
	return opts, err
}

func loadChanges(path, output string) (map[string]bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("--changed requires a regular file")
	}
	if out, statErr := os.Stat(output); output != "-" && statErr == nil && os.SameFile(info, out) {
		return nil, errors.New("refusing to replace --changed input")
	}
	f, err := os.DirFS(filepath.Dir(path)).Open(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	result, readErr := readChanges(f)
	return result, errors.Join(readErr, f.Close())
}

func readChanges(r io.Reader) (map[string]bool, error) {
	out := make(map[string]bool)
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 1<<20)
	for line := 1; scan.Scan(); line++ {
		value := strings.TrimSpace(strings.TrimPrefix(scan.Text(), "\ufeff"))
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		class, tail, _ := strings.Cut(value, "#")
		if _, err := tree.ParseRoot(value); err != nil || !strings.Contains(tail, "(") {
			return nil, fmt.Errorf("--changed line %d: expected pkg/Class#method(I)V", line)
		}
		out[strings.ReplaceAll(class, ".", "/")+"#"+tail] = true
	}
	return out, scan.Err()
}

func runCandidates(args []string, stdout, stderr io.Writer) error {
	var opts candidateFlags
	if err := opts.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, writeErr := io.WriteString(stdout, candidateUsage)
			return writeErr
		}
		return err
	}
	methods, details, err := opts.compare()
	if err != nil {
		return err
	}
	p := &opts.pair
	if details != nil {
		_, err = fmt.Fprintf(
			stderr,
			"%d common methods, %d FH or PH, %d FH and PH, %d selected, %d unknown, %d findings omitted\n",
			methods.Common,
			methods.Either,
			methods.Both,
			len(methods.Candidates),
			methods.Unknown,
			details.Omitted,
		)
		if err != nil {
			return err
		}
		return outputReport(stdout, p.output, p.format, details)
	}
	write := func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(methods)
	}
	if p.output == "-" {
		return write(stdout)
	}
	return saveFile(p.output, write)
}

func (o *candidateFlags) compare() (*diff.MethodReport, *diff.Report, error) {
	opts, err := o.selection()
	if err != nil {
		return nil, nil, err
	}
	left, right, err := o.pair.inputs(opts.Root)
	if err != nil {
		return nil, nil, err
	}
	methods, err := diff.CompareMethods(left.Source, right.Source, opts)
	var details *diff.Report
	if err == nil {
		if o.both {
			methods.Candidates = methods.Candidates[:methods.Both]
		}
		if o.pair.opts.Tree {
			details, err = diff.CandidateTrees(
				left.Source,
				right.Source,
				methods,
				o.pair.opts.Limit,
			)
		}
	}
	return methods, details, errors.Join(err, left.close(), right.close())
}
