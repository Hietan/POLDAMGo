package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/diff"
)

const viewUsage = `Usage:
  poldam view DIFF.pdm [options]
  poldam export DIFF.pdm -o FILE

Read a saved comparison without the original execution trees.
  -o, --output FILE   Output path (default stdout)
  -f, --format FORMAT tree (default), html, dot or json
  -h, --help          Show usage

Examples:
  poldam diff before.pdm after.pdm -o changes.pdm
  poldam view changes.pdm
  poldam view changes.pdm -o changes.html
`

func chooseFormat(format, path, fallback string) (string, error) {
	if format != "" {
		switch format {
		case jsonFormat, textTree, dotFormat, pdmFormat, htmlFormat:
			return format, nil
		default:
			return "", fmt.Errorf("invalid diff format %q", format)
		}
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case "":
		return fallback, nil
	case ".txt", ".tree":
		return textTree, nil
	case ".dot", ".gv":
		return dotFormat, nil
	case ".json":
		return jsonFormat, nil
	case ".html", ".htm":
		return htmlFormat, nil
	case ".pdm":
		return pdmFormat, nil
	default:
		return "", fmt.Errorf("cannot infer diff format from %q", path)
	}
}

func outputReport(w io.Writer, path, format string, r *diff.Report) error {
	if path == "-" {
		return diff.Write(w, format, r)
	}
	return saveFile(path, func(out io.Writer) error { return diff.Write(out, format, r) })
}

type viewFlags struct {
	path, output, format string
}

func (o *viewFlags) parse(args []string) error {
	f := flag.NewFlagSet("view", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.output, "o", "-", "")
	f.StringVar(&o.output, "output", "-", "")
	f.StringVar(&o.format, "f", "", "")
	f.StringVar(&o.format, "format", "", "")
	for len(args) > 0 {
		if err := f.Parse(args); err != nil {
			return err
		}
		if f.NArg() == 0 {
			break
		}
		if o.path != "" {
			return errors.New("expected only one saved comparison")
		}
		o.path = f.Arg(0)
		args = f.Args()[1:]
	}
	if o.path == "" {
		return errors.New("expected a saved comparison: poldam view DIFF.pdm")
	}
	format, err := chooseFormat(o.format, o.output, textTree)
	if err != nil {
		return err
	}
	if format == pdmFormat {
		return errors.New("view outputs tree, html, dot or json")
	}
	o.format = format
	return nil
}

func runView(args []string, stdout io.Writer) error {
	var opts viewFlags
	if err := opts.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, writeErr := io.WriteString(stdout, viewUsage)
			return writeErr
		}
		return err
	}
	info, err := os.Stat(opts.path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a saved diff file: %s", opts.path)
	}
	if opts.output != "-" {
		dst, statErr := os.Stat(opts.output)
		if statErr == nil && os.SameFile(info, dst) {
			return errors.New("refusing to replace the input comparison")
		}
	}
	report, err := diff.Load(opts.path)
	if err != nil {
		return err
	}
	return outputReport(stdout, opts.output, opts.format, report)
}
