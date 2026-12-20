package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/rontrandev/md2html/internal/desktop"
	"github.com/spf13/cobra"
)

var launchDesktopApp = func(appPath string, files []string) error {
	args := []string{"-a", appPath}
	if len(files) > 0 {
		args = append(args, files...)
	}
	return exec.Command("/usr/bin/open", args...).Run()
}

var resolveExecutable = os.Executable

func newStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "start [FILE...]",
		Short:             "Launch the md2html desktop app",
		ValidArgsFunction: completeMarkdownArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if runtime.GOOS != "darwin" {
				return runtimeError{err: fmt.Errorf("the desktop app is currently supported on macOS")}
			}
			executable, err := resolveExecutable()
			if err != nil {
				return runtimeError{err: err}
			}
			appPath, err := desktop.ResolveAppPath()
			if err != nil {
				return runtimeError{err: err}
			}
			installed, err := ensureDesktopApp(executable, appPath, resolveVersion(), cmd.OutOrStdout())
			if err != nil {
				return runtimeError{err: err}
			}
			if installed {
				fmt.Fprintf(cmd.OutOrStdout(), "Installed desktop app to %s\n", appPath)
			}
			var absFiles []string
			for _, f := range args {
				abs, err := filepath.Abs(f)
				if err != nil {
					return runtimeError{err: err}
				}
				absFiles = append(absFiles, abs)
			}
			if err := launchDesktopApp(appPath, absFiles); err != nil {
				return runtimeError{err: fmt.Errorf("launch desktop app: %w", err)}
			}
			return nil
		},
	}
}

func ensureDesktopApp(executable, appPath, version string, _ io.Writer) (bool, error) {
	_, statErr := os.Stat(appPath)
	firstInstall := os.IsNotExist(statErr)
	upToDate, err := desktop.IsAppUpToDate(executable, appPath)
	if err != nil {
		return false, err
	}
	if upToDate {
		return false, nil
	}
	if err := desktop.InstallApp(executable, appPath, version); err != nil {
		return false, err
	}
	return firstInstall, nil
}

func newDesktopCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "__desktop [FILE...]",
		Short:  "Run the md2html desktop app process",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := desktop.Run(args, resolveVersion()); err != nil {
				return runtimeError{err: err}
			}
			return nil
		},
	}
}

func newInstallAppCmd() *cobra.Command {
	var ifExists bool
	var target string
	c := &cobra.Command{
		Use:    "__install-app",
		Short:  "Install or replace the MD2HTML.app bundle from this executable",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runtime.GOOS != "darwin" {
				return nil
			}
			executable, err := resolveExecutable()
			if err != nil {
				return runtimeError{err: err}
			}
			var targets []string
			if target != "" {
				if ifExists {
					if info, err := os.Stat(target); err == nil && info.IsDir() {
						targets = []string{target}
					}
				} else {
					targets = []string{target}
				}
			} else if ifExists {
				targets = desktop.FindInstalledApps()
			} else {
				p, err := desktop.ResolveAppPath()
				if err != nil {
					return runtimeError{err: err}
				}
				targets = []string{p}
			}
			for _, appPath := range targets {
				if err := desktop.InstallApp(executable, appPath, resolveVersion()); err != nil {
					return runtimeError{err: err}
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Updated desktop app at %s\n", appPath)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&ifExists, "if-exists", false, "only replace existing desktop app bundles")
	c.Flags().StringVar(&target, "target", "", "explicit destination .app path")
	return c
}
