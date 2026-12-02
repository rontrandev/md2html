package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rontrandev/md2html/internal/convert"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, openBrowser)) }
func run(args []string, stdout, stderr io.Writer, browser func(string) error) int {
	fs := flag.NewFlagSet("md2html", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "", "output path")
	title := fs.String("title", "", "browser title")
	force := fs.Bool("force", false, "replace an existing output")
	serve := fs.Bool("serve", false, "serve a local page that saves checkbox changes to the Markdown file")
	noOpen := fs.Bool("no-open", false, "do not open the browser automatically")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: md2html [-o OUTPUT] [--title TITLE] [--force] [--no-open] INPUT\n       md2html --serve [--title TITLE] [--no-open] INPUT")
		fs.PrintDefaults()
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fs.SetOutput(stdout)
		fs.Usage()
		return 0
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	input := fs.Arg(0)
	if *noOpen {
		browser = nil
	}
	stem := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	options := convert.Options{Title: *title, FallbackTitle: stem}
	if *serve {
		if *out != "" || *force {
			fmt.Fprintln(stderr, "--serve cannot be combined with -o or --force")
			return 2
		}
		if err := serveMarkdown(input, options, stdout, stderr, browser); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	info, err := os.Stat(input)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !info.Mode().IsRegular() {
		fmt.Fprintln(stderr, "input must be a regular file")
		return 1
	}
	data, err := os.ReadFile(input)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *out == "" {
		ext := filepath.Ext(input)
		*out = strings.TrimSuffix(input, ext) + ".html"
	}
	existing, err := os.Lstat(*out)
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err == nil {
		if existing.Mode()&os.ModeSymlink != 0 || !existing.Mode().IsRegular() {
			fmt.Fprintln(stderr, "output must not be a symlink or non-regular file")
			return 1
		}
		if os.SameFile(info, existing) {
			fmt.Fprintln(stderr, "output aliases input")
			return 1
		}
		if !*force {
			fmt.Fprintln(stderr, "output already exists (use --force to replace it)")
			return 1
		}
	}
	f, err := os.CreateTemp(filepath.Dir(*out), ".md-to-html-*")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer os.Remove(f.Name())
	err = convert.Render(f, data, options)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// Recheck immediately before replacement to prevent overwriting a newly created symlink or input alias.
	if *force {
		if current, e := os.Lstat(*out); e == nil {
			if !current.Mode().IsRegular() || os.SameFile(info, current) {
				fmt.Fprintln(stderr, "output must be a regular file distinct from input")
				return 1
			}
		} else if !os.IsNotExist(e) {
			fmt.Fprintln(stderr, e)
			return 1
		}
		err = os.Rename(f.Name(), *out)
	} else {
		err = os.Link(f.Name(), *out)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if browser != nil {
		target, err := browserFileURL(*out)
		if err == nil {
			err = browser(target)
		}
		if err != nil {
			fmt.Fprintf(stderr, "HTML saved to %q. Could not open the browser: %v\n", *out, err)
		}
	}
	return 0
}
