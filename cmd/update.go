package cmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/rontrandev/md2html/internal/desktop"
	"github.com/rontrandev/md2html/internal/updater"
	"github.com/spf13/cobra"
)

const releaseAPI = updater.ReleaseAPI
const downloadBase = updater.DownloadBase

var updateClient = &http.Client{Timeout: 10 * time.Second}

func newerVersion(latest, current string) bool {
	return updater.NewerVersion(latest, current)
}

func latestRelease(client *http.Client, endpoint string) (string, error) {
	return updater.LatestRelease(client, endpoint)
}

func notifyUpdate(w io.Writer) {
	current := resolveVersion()
	if !updater.IsStableVersion(current) {
		return
	}
	client := &http.Client{Timeout: time.Second}
	latest, err := latestRelease(client, releaseAPI)
	if err == nil && newerVersion(latest, current) {
		fmt.Fprintf(w, "A new md2html version is available (%s → %s). Run 'md2html update' to upgrade.\n", current, latest)
	}
}

func installRelease(client *http.Client, base, version, executable, goos, arch string) error {
	return updater.InstallRelease(client, base, version, executable, goos, arch)
}

func newUpdateCmd() *cobra.Command {
	return &cobra.Command{Use: "update", Short: "Update md2html to the latest release", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		latest, err := latestRelease(updateClient, releaseAPI)
		if err != nil {
			return runtimeError{fmt.Errorf("check for updates: %w", err)}
		}
		current := resolveVersion()
		if updater.IsStableVersion(current) && !newerVersion(latest, current) {
			fmt.Fprintln(cmd.OutOrStdout(), "md2html is up to date ("+current+").")
			return nil
		}
		executable, err := os.Executable()
		if err != nil {
			return runtimeError{err}
		}
		if err := installRelease(updateClient, downloadBase, latest, executable, runtime.GOOS, runtime.GOARCH); err != nil {
			return runtimeError{fmt.Errorf("update failed: %w", err)}
		}
		if runtime.GOOS == "darwin" {
			syncInstalledDesktopApp(executable, cmd.OutOrStdout(), cmd.ErrOrStderr())
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Updated md2html to "+latest+".")
		return nil
	}}
}

func syncInstalledDesktopApp(executable string, stdout, stderr io.Writer) {
	if len(desktop.FindInstalledApps()) == 0 {
		return
	}
	c := exec.Command(executable, "__install-app", "--if-exists")
	c.Stdout = stdout
	c.Stderr = stderr
	if err := c.Run(); err != nil {
		fmt.Fprintf(stderr, "Warning: failed to update desktop app: %v\n", err)
	}
}
