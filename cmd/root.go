package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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
	for _, arg := range args {
		if arg == "start" || arg == "__desktop" || arg == "__install-app" || arg == "update" || arg == "version" || arg == "completion" || arg == "--help" || arg == "-h" || arg == "--version" || arg == "-v" || strings.HasPrefix(arg, "__complete") {
			goto execute
		}
	}
	notifyUpdate(stderr)
execute:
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
		ValidArgsFunction: completeRootArg,
		SilenceUsage:      true,
		SilenceErrors:     true,
		RunE: func(cmd *cobra.Command, args []string) error {
			input := args[0]
			if out == "" {
				ext := filepath.Ext(input)
				out = strings.TrimSuffix(input, ext) + ".html"
			}
			if info, err := os.Stat(out); err == nil && info.IsDir() {
				name := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input)) + ".html"
				out = filepath.Join(out, name)
			} else if err != nil && !os.IsNotExist(err) {
				return runtimeError{err: err}
			}
			if err := exportDocuments(input, out, common.title, force); err != nil {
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
	rootCmd.Flags().StringVarP(&out, "output", "o", "", "output file or existing directory")
	_ = rootCmd.MarkFlagFilename("output", "html", "htm")
	rootCmd.Flags().BoolVarP(&force, "force", "f", false, "replace an existing output")
	rootCmd.AddCommand(newServeCmd(&common, browser), newStartCmd(), newDesktopCmd(), newInstallAppCmd(), newVersionCmd(), newUpdateCmd())

	return rootCmd
}

func completeMarkdownArg(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return []string{"md", "markdown"}, cobra.ShellCompDirectiveFilterFileExt
}

// The root command has subcommands as well as a file argument. A file-extension
// directive would cause Cobra's shell scripts to interpret subcommand names as
// extensions, hiding them. Let the shell provide file completion at the root.
func completeRootArg(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return nil, cobra.ShellCompDirectiveDefault
}
