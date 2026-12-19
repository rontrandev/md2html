package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/rontrandev/md2html/internal/desktop"
	"github.com/spf13/cobra"
)

const releaseAPI = "https://api.github.com/repos/rontrandev/md2html/releases/latest"
const downloadBase = "https://github.com/rontrandev/md2html/releases/download/"

var stableVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)$`)
var updateClient = &http.Client{Timeout: 10 * time.Second}

type releaseInfo struct {
	Tag string `json:"tag_name"`
}

func newerVersion(latest, current string) bool {
	a, b := stableVersion.FindStringSubmatch(latest), stableVersion.FindStringSubmatch(current)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := new(big.Int).SetString(a[i], 10)
		y, _ := new(big.Int).SetString(b[i], 10)
		if n := x.Cmp(y); n != 0 {
			return n > 0
		}
	}
	return false
}

func fetchURL(client *http.Client, address string, limit int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "md2html-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download exceeds size limit")
	}
	return data, nil
}

func latestRelease(client *http.Client, endpoint string) (string, error) {
	data, err := fetchURL(client, endpoint, 1<<20)
	if err != nil {
		return "", err
	}
	var release releaseInfo
	if err := json.Unmarshal(data, &release); err != nil {
		return "", err
	}
	if !strings.HasPrefix(release.Tag, "v") || !stableVersion.MatchString(release.Tag) {
		return "", fmt.Errorf("invalid release version %q", release.Tag)
	}
	return release.Tag, nil
}

func notifyUpdate(w io.Writer) {
	current := resolveVersion()
	if !stableVersion.MatchString(current) {
		return
	}
	client := &http.Client{Timeout: time.Second}
	latest, err := latestRelease(client, releaseAPI)
	if err == nil && newerVersion(latest, current) {
		fmt.Fprintf(w, "A new md2html version is available (%s → %s). Run 'md2html update' to upgrade.\n", current, latest)
	}
}

func installRelease(client *http.Client, base, version, executable, goos, arch string) error {
	if !strings.HasPrefix(version, "v") || !stableVersion.MatchString(version) {
		return fmt.Errorf("invalid release version")
	}
	if (goos != "darwin" && goos != "linux") || (arch != "amd64" && arch != "arm64") {
		return fmt.Errorf("updates are not available for %s/%s", goos, arch)
	}
	asset := "md2html_" + goos + "_" + arch
	prefix := strings.TrimRight(base, "/") + "/" + version + "/"
	sums, err := fetchURL(client, prefix+"SHA256SUMS", 1<<20)
	if err != nil {
		return err
	}
	var expected []byte
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == asset {
			expected, err = hex.DecodeString(fields[0])
			if err != nil || len(expected) != sha256.Size {
				return fmt.Errorf("invalid checksum for %s", asset)
			}
			break
		}
	}
	if expected == nil {
		return fmt.Errorf("checksum missing for %s", asset)
	}
	binary, err := fetchURL(client, prefix+asset, 100<<20)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(binary)
	if !bytes.Equal(expected, sum[:]) {
		return fmt.Errorf("checksum verification failed")
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(executable), ".md2html-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(binary)
	if err == nil {
		err = f.Chmod(0755)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), executable)
}

func newUpdateCmd() *cobra.Command {
	return &cobra.Command{Use: "update", Short: "Update md2html to the latest release", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		latest, err := latestRelease(updateClient, releaseAPI)
		if err != nil {
			return runtimeError{fmt.Errorf("check for updates: %w", err)}
		}
		current := resolveVersion()
		if stableVersion.MatchString(current) && !newerVersion(latest, current) {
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
