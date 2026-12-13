// Command poldam builds and compares SELogger invocation forests.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/render"
	"github.com/Hietan/POLDAMGo/internal/store"
	"github.com/Hietan/POLDAMGo/internal/tree"
)

const (
	jsonFormat = "json"
	dotFormat  = "dot"
	pdmFormat  = "pdm"
	textTree   = "tree"
	htmlFormat = "html"
)

const usage = `POLDAMGo — build and compare Merkle call forests from SELogger runs

Usage:
  poldam build TRACE_DIR [options]
  poldam build [options] TRACE_DIR
  poldam diff BEFORE AFTER [options]  (see poldam diff --help)
  poldam candidates BEFORE AFTER [options]  (see poldam candidates --help)
  poldam view DIFF.pdm [options]      (see poldam view --help)
  poldam --version

Options:
  -o, --output FILE    Write to FILE (default: stdout, "-")
  -f, --format FORMAT  json, dot or pdm (default: infer from FILE, otherwise json)
      --hash hybrid|cpp|v2
                       hybrid (default): compute both profiles on one tree
                       cpp: C++ call arguments and additive controls
                       v2: return values and ordered SHA-256 controls
      --root CLASS#METHOD
                       All overloads, or append a descriptor: 'pkg.Class#method(I)V'
      --strict         Fail on incomplete calls or missing String values
  -h, --help           Show this help

Input: SELogger omni (.txt) or omnibinary (.slg), with EXEC events.
Examples:
  poldam build ./selogger_out -o tree.json
  poldam build ./selogger_out -o tree.pdm
  poldam build ./selogger_out --hash v2 -o returns.pdm
  poldam diff before.pdm after.pdm --tree
  poldam candidates before.pdm after.pdm --both -o suspects.html
  poldam diff before.pdm after.pdm -o changes.pdm
  poldam view changes.pdm -o changes.html
  poldam build ./selogger_out --root 'com.example.Main#main' -o tree.dot
  poldam build -f dot ./selogger_out | dot -Tsvg -o tree.svg
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "poldam:", err)
		os.Exit(1)
	}
}

type buildOptions struct {
	dir, output, format string
	tree                tree.Options
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 2 && args[0] == "help" {
		args = []string{args[1], "--help"}
	}
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version", "-v":
			return printVersion(stdout)
		case "candidates":
			return runCandidates(args[1:], stdout, stderr)
		case "diff":
			return runDiff(args[1:], stdout, stderr)
		case "view", "export":
			return runView(args[1:], stdout)
		}
	}
	return runBuild(args, stdout, stderr)
}

func runBuild(args []string, stdout, stderr io.Writer) error {
	opts, err := parseArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = io.WriteString(stdout, usage)
		return err
	}
	if err != nil {
		return err
	}
	forest, err := tree.Build(opts.dir, opts.tree)
	if err != nil {
		return err
	}
	if err := reportWarnings(stderr, forest); err != nil {
		return err
	}
	if opts.output == "-" {
		return writeTree(stdout, opts.format, forest)
	}
	if err := save(opts.output, opts.format, forest); err != nil {
		return err
	}
	_, summaryErr := fmt.Fprintf(stderr, "%d events, %d calls, %d roots, %d issues -> %s\n",
		forest.Events, len(forest.Nodes), len(forest.Roots), forest.Issues, opts.output)
	return summaryErr
}

func parseArgs(args []string) (buildOptions, error) {
	var opts buildOptions
	if len(args) == 0 {
		return opts, flag.ErrHelp
	}
	switch args[0] {
	case "help", "--help", "-h":
		return opts, flag.ErrHelp
	case "build":
		if err := opts.parseBuild(args[1:]); err != nil {
			return opts, err
		}
	default:
		return opts, fmt.Errorf("unknown command %q (try poldam --help)", args[0])
	}
	if err := opts.resolveFormat(); err != nil {
		return opts, err
	}
	if opts.output == "-" {
		return opts, nil
	}
	return opts, checkOutput(opts.dir, opts.output)
}

func (opts *buildOptions) parseBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.output, "o", "-", "")
	fs.StringVar(&opts.output, "output", "-", "")
	fs.StringVar(&opts.format, "format", "", "")
	fs.StringVar(&opts.format, "f", "", "")
	fs.StringVar(&opts.tree.Root, "root", "", "")
	fs.StringVar(&opts.tree.Hash, "hash", "", "")
	fs.BoolVar(&opts.tree.Strict, "strict", false, "")
	// Allow options on either side of TRACE_DIR.
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return fmt.Errorf("%w (try poldam build --help)", err)
		}
		if fs.NArg() == 0 {
			break
		}
		if opts.dir != "" {
			return fmt.Errorf("unexpected argument %q: expected one trace directory", fs.Arg(0))
		}
		opts.dir = fs.Arg(0)
		args = fs.Args()[1:]
	}
	if opts.dir == "" {
		return errors.New("expected one trace directory (try poldam build --help)")
	}
	return nil
}

func (opts *buildOptions) resolveFormat() error {
	switch opts.format {
	case jsonFormat, dotFormat, pdmFormat:
		return nil
	case "":
		switch strings.ToLower(filepath.Ext(opts.output)) {
		case ".pdm":
			opts.format = pdmFormat
		case ".dot", ".gv":
			opts.format = dotFormat
		case ".json", "":
			opts.format = jsonFormat
		default:
			return fmt.Errorf(
				"cannot infer format from %q: specify -f json, dot or pdm",
				opts.output,
			)
		}
		return nil
	default:
		return fmt.Errorf("unsupported format %q: choose json, dot or pdm", opts.format)
	}
}

// Even with an explicit -f, don't replace the input logs.
func checkOutput(dir, output string) error {
	in, err := os.Stat(dir)
	if err != nil {
		return err
	}
	dst, err := os.Stat(filepath.Dir(output))
	if err != nil {
		return err
	}
	if !os.SameFile(in, dst) {
		return nil
	}
	name := strings.ToLower(filepath.Base(output))
	switch name {
	case "classes.txt", "methods.txt", "dataids.txt", "trace.json", "log.txt":
	default:
		if !strings.HasPrefix(name, "log-") && !strings.HasPrefix(name, "log$") {
			return nil
		}
	}
	return fmt.Errorf("refusing to replace an input trace file %q", output)
}

func reportWarnings(w io.Writer, forest *tree.Forest) error {
	for _, msg := range forest.Warnings {
		if _, err := fmt.Fprintln(w, "warning:", msg); err != nil {
			return err
		}
	}
	if n := forest.Issues - uint64(len(forest.Warnings)); n > 0 {
		_, err := fmt.Fprintf(w, "warning: %d additional issues\n", n)
		return err
	}
	return nil
}

func writeTree(w io.Writer, format string, f *tree.Forest) error {
	if format == pdmFormat {
		return store.Write(w, f)
	}
	return render.Write(w, format, f)
}

func save(path, format string, forest *tree.Forest) error {
	return saveFile(path, func(w io.Writer) error { return writeTree(w, format, forest) })
}

// Replace the output only once all writes and the file close have succeeded.
func saveFile(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".poldam-*")
	if err != nil {
		return err
	}
	writeErr := write(f)
	if err = errors.Join(writeErr, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return nil
}
