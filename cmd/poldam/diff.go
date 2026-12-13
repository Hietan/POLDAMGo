package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"

	"github.com/Hietan/POLDAMGo/internal/diff"
	"github.com/Hietan/POLDAMGo/internal/forest"
	"github.com/Hietan/POLDAMGo/internal/store"
	"github.com/Hietan/POLDAMGo/internal/tree"
)

const diffUsage = `Usage:
  poldam diff BEFORE AFTER [options]
  poldam diff -o ORIGIN -t TARGET [-d OUTPUT] [options]

Each input is a saved tree (.pdm or JSON) or an SELogger directory.
Use .pdm for repeated comparisons: equal subtrees need no descendant reads.

  --mode flow|param|both     Default both. Hybrid param covers arguments and returns.
  --hash hybrid|cpp|v2       Default hybrid for two raw logs. Hybrid saved trees can
                             also be viewed as cpp (call arguments) or v2 (returns).
  --flow / --param           Shortcuts for --mode. Both flags select both axes.
  --root CLASS#METHOD        Select subtrees. Append a JVM descriptor for one overload.
  --compute_hash_target RE   Restrict reported comparisons to matching classes
  -g, --filter RE            Filter visible changes only (full class name)
  -o, --output FILE          Save diff (with -t, -o means origin; use -d for output)
  -d, --diff_file_name FILE  Alias for --output
  --tree                     Print a tree, or include hierarchy in JSON
  -f, --format FORMAT        json (default), tree, html, dot or pdm (saved diff)
                             Inferred from -o extension. Use view for saved diffs.
  --limit N                  Keep first N visible changes, count all (1000; 0 unlimited)
  --quick                    Check selected root hashes only (may yield unknown)
  --strict                   Reject incomplete inputs and unknown comparisons
  --debug                    Print work counters to stderr
`

type diffFlags struct {
	before, after, shortO, output, format string
	class, method, target, display, hash  string
	flow, param, debug, strict            bool
	opts                                  diff.Options
}

func (o *diffFlags) flags() *flag.FlagSet {
	f := flag.NewFlagSet("diff", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.before, "origin_dir", "", "")
	f.StringVar(&o.after, "target_dir", "", "")
	f.StringVar(&o.after, "t", "", "")
	f.StringVar(&o.shortO, "o", "", "")
	f.StringVar(&o.output, "output", "", "")
	f.StringVar(&o.output, "diff_file_name", "", "")
	f.StringVar(&o.output, "d", "", "")
	f.StringVar(&o.format, "f", "", "")
	f.StringVar(&o.format, "format", "", "")
	f.StringVar(&o.opts.Mode, "mode", "", "")
	f.StringVar(&o.hash, "hash", "", "")
	f.BoolVar(&o.flow, "flow", false, "")
	f.BoolVar(&o.param, "param", false, "")
	f.BoolVar(&o.debug, "debug", false, "")
	f.BoolVar(&o.opts.Tree, "tree", false, "")
	f.BoolVar(&o.opts.Quick, "quick", false, "")
	f.BoolVar(&o.strict, "strict", false, "")
	f.IntVar(&o.opts.Limit, "limit", 1000, "")
	f.StringVar(&o.opts.Root, "root", "", "")
	f.StringVar(&o.class, "entry_class", "", "")
	f.StringVar(&o.class, "c", "", "")
	f.StringVar(&o.method, "entry_method", "", "")
	f.StringVar(&o.method, "m", "", "")
	f.StringVar(&o.target, "compute_hash_target", "", "")
	// Keep the original C++ spelling as a CLI alias.
	f.StringVar(&o.display, "filter"+"d_regexp", "", "")
	f.StringVar(&o.display, "filtered_regexp", "", "")
	f.StringVar(&o.display, "filter", "", "")
	f.StringVar(&o.display, "g", "", "")
	return f
}

func (o *diffFlags) parse(args []string) error {
	inputs, err := parseInputs(o.flags(), args)
	if err != nil {
		return err
	}
	if err := o.paths(inputs); err != nil {
		return err
	}
	if err := o.selectMode(); err != nil {
		return err
	}
	if _, err := tree.HashVersion(o.hash); err != nil {
		return err
	}
	return o.scope()
}

func parseInputs(f *flag.FlagSet, args []string) ([]string, error) {
	var inputs []string
	for len(args) > 0 {
		if err := f.Parse(args); err != nil {
			return nil, err
		}
		if f.NArg() == 0 {
			break
		}
		inputs = append(inputs, f.Arg(0))
		args = f.Args()[1:]
	}
	return inputs, nil
}

func (o *diffFlags) scope() error {
	if o.class != "" || o.method != "" {
		if o.class == "" || o.method == "" || o.opts.Root != "" {
			return errors.New("use -c CLASS -m METHOD together, or --root")
		}
		o.opts.Root = o.class + "#" + o.method
	}
	return o.filters()
}

func (o *diffFlags) paths(inputs []string) error {
	switch {
	case len(inputs) == 2 && o.before == "" && o.after == "":
		o.before, o.after = inputs[0], inputs[1]
	case len(inputs) == 0 && o.after != "":
		if o.before == "" {
			o.before, o.shortO = o.shortO, ""
		}
	default:
		return errors.New("expected two inputs: poldam diff BEFORE AFTER (see --help)")
	}
	if o.before == "" || o.after == "" {
		return errors.New("missing origin or target")
	}
	return o.destination()
}

func (o *diffFlags) destination() error {
	if o.shortO != "" {
		if o.output != "" {
			return errors.New("multiple output paths")
		}
		o.output = o.shortO
	}
	if o.output == "" {
		o.output = "-"
	}
	fallback := jsonFormat
	if o.opts.Tree {
		fallback = textTree
	}
	format, err := chooseFormat(o.format, o.output, fallback)
	if err != nil {
		return err
	}
	o.format = format
	o.opts.Tree = o.opts.Tree || format != jsonFormat
	return nil
}

func (o *diffFlags) selectMode() error {
	if o.opts.Mode != "" && (o.flow || o.param) {
		return errors.New("use --mode or --flow/--param, not both syntaxes")
	}
	switch {
	case o.flow && !o.param:
		o.opts.Mode = "flow"
	case o.param && !o.flow:
		o.opts.Mode = "param"
	case o.opts.Mode == "":
		o.opts.Mode = "both"
	}
	switch o.opts.Mode {
	case "flow", "param", "both":
	default:
		return fmt.Errorf("invalid mode %q", o.opts.Mode)
	}

	return nil
}

func (o *diffFlags) filters() error {
	if o.opts.Limit < 0 {
		return errors.New("negative result limit")
	}
	for _, filter := range []struct {
		dest    **regexp.Regexp
		pattern string
	}{
		{&o.opts.Target, o.target}, {&o.opts.Display, o.display},
	} {
		dest, pattern := filter.dest, filter.pattern
		if pattern == "" {
			continue
		}
		re, err := regexp.Compile("^(?:" + pattern + ")$")
		if err != nil {
			return fmt.Errorf("class filter %q: %w", pattern, err)
		}
		*dest = re
	}
	return nil
}

type input struct {
	diff.Source

	file *store.File
}

func (in input) close() error {
	if in.file == nil {
		return nil
	}
	return in.file.Close()
}

func openTree(path, output, mode, root string) (input, error) {
	info, err := os.Stat(path)
	if err != nil {
		return input{}, err
	}
	if info.IsDir() {
		if output != "-" {
			if outErr := checkOutput(path, output); outErr != nil {
				return input{}, outErr
			}
		}
		f, buildErr := tree.Build(path, tree.Options{Hash: mode, Root: root})
		if buildErr != nil {
			return input{}, buildErr
		}
		idx, indexErr := forest.New(f)
		return input{Source: idx}, indexErr
	}
	dest, statErr := os.Stat(output)
	if output != "-" && statErr == nil && os.SameFile(info, dest) {
		return input{}, fmt.Errorf("refusing to replace input tree %q", path)
	}
	if !info.Mode().IsRegular() {
		return input{}, fmt.Errorf("expected a directory or regular saved tree: %s", path)
	}
	return openProfile(path, mode)
}

func openProfile(path, mode string) (input, error) {
	in, err := openSaved(path)
	if err != nil || mode == "" {
		return in, err
	}
	version, err := tree.HashVersion(mode)
	if err == nil && in.Version() == tree.HybridVersion && version != tree.HybridVersion {
		in.Source = projection{Source: in.Source, schema: version}
		return in, nil
	}
	if err == nil && in.Version() != version {
		err = fmt.Errorf(
			"%q uses %q, cannot apply --hash %s to a saved tree; rebuild from the trace",
			path,
			in.Version(),
			mode,
		)
	}
	if err != nil {
		return input{}, errors.Join(err, in.close())
	}
	return in, nil
}

func openSaved(path string) (input, error) {
	indexed, probeErr := store.IsIndexed(path)
	if probeErr != nil {
		return input{}, probeErr
	}
	if indexed {
		disk, openErr := store.Open(path)
		return input{Source: disk, file: disk}, openErr
	}
	idx, loadErr := forest.Load(path)
	return input{Source: idx}, loadErr
}

// When one input is a trace, use its saved counterpart's hash definition.
// Never reinterpret the digests in a persisted tree.
func (o *diffFlags) inputs(buildRoot string) (left, right input, err error) {
	info, err := os.Stat(o.before)
	if err != nil {
		return input{}, input{}, fmt.Errorf("origin: %w", err)
	}
	first, second := o.before, o.after
	if info.IsDir() {
		first, second = second, first
	}
	a, err := openTree(first, o.output, o.hash, buildRoot)
	if err != nil {
		return input{}, input{}, fmt.Errorf("%s: %w", first, err)
	}
	mode := o.hash
	meta, statErr := os.Stat(second)
	if statErr == nil && meta.IsDir() && mode == "" {
		mode = savedMode(a.Version())
	}
	b, err := openTree(second, o.output, mode, buildRoot)
	if err != nil {
		return input{}, input{}, errors.Join(fmt.Errorf("%s: %w", second, err), a.close())
	}
	if info.IsDir() {
		return b, a, nil
	}
	return a, b, nil
}

func (o *diffFlags) compare() (*diff.Report, error) {
	left, right, err := o.inputs("")
	if err != nil {
		return nil, err
	}
	report, cmpErr := diff.Compare(left.Source, right.Source, o.opts)
	if err := errors.Join(cmpErr, left.close(), right.close()); err != nil {
		return nil, err
	}
	if o.strict && (report.InputIssues > 0 || report.Unknown > 0) {
		return nil, fmt.Errorf(
			"strict diff: %d input issues, %d unknown comparisons",
			report.InputIssues,
			report.Unknown,
		)
	}
	return report, nil
}

func runDiff(args []string, stdout, stderr io.Writer) error {
	var opts diffFlags
	if err := opts.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, writeErr := io.WriteString(stdout, diffUsage)
			return writeErr
		}
		return err
	}
	report, err := opts.compare()
	if err != nil {
		return err
	}
	if opts.debug {
		_, err = fmt.Fprintf(
			stderr,
			"status=%s compared=%d pruned=%d flow_shortcuts=%d param_shortcuts=%d unknown=%d\n",
			report.Status,
			report.Compared,
			report.Pruned,
			report.FlowSkipped,
			report.ParamSkipped,
			report.Unknown,
		)
		if err != nil {
			return err
		}
	}
	if report.Omitted > 0 && opts.format == pdmFormat {
		if _, warnErr := fmt.Fprintf(
			stderr,
			"warning: %d findings omitted from archive (use --limit 0 to keep all)\n",
			report.Omitted,
		); warnErr != nil {
			return warnErr
		}
	}
	return outputReport(stdout, opts.output, opts.format, report)
}
