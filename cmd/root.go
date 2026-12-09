package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rontrandev/md2html/internal/convert"
	"github.com/spf13/cobra"
)

type commonOptions struct {
	title  string
	noOpen bool
}

type runtimeError struct {
	err error
}

func (e runtimeError) Error() string {
	return e.err.Error()
}

func (e runtimeError) Unwrap() error {
	return e.err
}

// Execute runs the CLI with the given arguments and standard streams, returning an exit code.
func Execute(args []string, stdout, stderr io.Writer) int {
	return run(args, stdout, stderr, openBrowser)
}

func run(args []string, stdout, stderr io.Writer, browser func(string) error) int {
	cmd := NewRootCmd(browser)
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	err := cmd.Execute()
	if err == nil {
		return 0
	}
	var rtErr runtimeError
	if errors.As(err, &rtErr) {
		fmt.Fprintln(stderr, rtErr.Error())
		return 1
	}
	fmt.Fprintln(stderr, err)
	return 2
}

// NewRootCmd constructs the root Cobra command for md2html.
func NewRootCmd(browser func(string) error) *cobra.Command {
	var common commonOptions
	var out string
	var force bool

	rootCmd := &cobra.Command{
		Use:               "md2html [flags] INPUT",
		Short:             "Convert a Markdown file to a standalone HTML page",
		Version:           resolveVersion(),
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeMarkdownArg,
		SilenceUsage:      true,
		SilenceErrors:     true,
		RunE: func(cmd *cobra.Command, args []string) error {
			input := args[0]
			stem := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
			options := convert.Options{Title: common.title, FallbackTitle: stem}

			info, err := os.Stat(input)
			if err != nil {
				return runtimeError{err: err}
			}
			if !info.Mode().IsRegular() {
				return runtimeError{err: errors.New("input must be a regular file")}
			}
			data, err := os.ReadFile(input)
			if err != nil {
				return runtimeError{err: err}
			}
			if out == "" {
				ext := filepath.Ext(input)
				out = strings.TrimSuffix(input, ext) + ".html"
			}
			existing, err := os.Lstat(out)
			if err != nil && !os.IsNotExist(err) {
				return runtimeError{err: err}
			}
			if err == nil {
				if existing.Mode()&os.ModeSymlink != 0 || !existing.Mode().IsRegular() {
					return runtimeError{err: errors.New("output must not be a symlink or non-regular file")}
				}
				if os.SameFile(info, existing) {
					return runtimeError{err: errors.New("output aliases input")}
				}
				if !force {
					return runtimeError{err: errors.New("output already exists (use --force to replace it)")}
				}
			}
			f, err := os.CreateTemp(filepath.Dir(out), ".md-to-html-*")
			if err != nil {
				return runtimeError{err: err}
			}
			defer os.Remove(f.Name())
			err = convert.Render(f, data, options)
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return runtimeError{err: err}
			}
			// Recheck immediately before replacement to prevent overwriting a newly created symlink or input alias.
			if force {
				if current, e := os.Lstat(out); e == nil {
					if !current.Mode().IsRegular() || os.SameFile(info, current) {
						return runtimeError{err: errors.New("output must be a regular file distinct from input")}
					}
				} else if !os.IsNotExist(e) {
					return runtimeError{err: e}
				}
				err = os.Rename(f.Name(), out)
			} else {
				err = os.Link(f.Name(), out)
			}
			if err != nil {
				return runtimeError{err: err}
			}
			if !common.noOpen && browser != nil {
				target, err := browserFileURL(out)
				if err == nil {
					err = browser(target)
				}
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "HTML saved to %q. Could not open the browser: %v\n", out, err)
				}
			}
			return nil
		},
	}

	rootCmd.PersistentFlags().StringVar(&common.title, "title", "", "browser title")
	rootCmd.PersistentFlags().BoolVar(&common.noOpen, "no-open", false, "do not open the browser automatically")
	rootCmd.Flags().StringVarP(&out, "output", "o", "", "output path")
	_ = rootCmd.MarkFlagFilename("output", "html", "htm")
	rootCmd.Flags().BoolVarP(&force, "force", "f", false, "replace an existing output")
	rootCmd.AddCommand(newServeCmd(&common, browser), newVersionCmd())

	return rootCmd
}

func completeMarkdownArg(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return []string{"md", "markdown"}, cobra.ShellCompDirectiveFilterFileExt
}
