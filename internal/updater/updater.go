package updater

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
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// ReleaseAPI is the GitHub API endpoint for the latest md2html release.
	ReleaseAPI = "https://api.github.com/repos/rontrandev/md2html/releases/latest"
	// DownloadBase is the base URL for md2html GitHub release assets.
	DownloadBase = "https://github.com/rontrandev/md2html/releases/download/"
)

var stableVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)$`)

type releaseInfo struct {
	Tag string `json:"tag_name"`
}

// IsStableVersion reports whether v matches a stable semver version (e.g. "v1.2.3" or "1.2.3").
func IsStableVersion(v string) bool {
	return stableVersion.MatchString(v)
}

// NewerVersion reports whether latest is a strictly newer stable version than current.
func NewerVersion(latest, current string) bool {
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

// LatestRelease fetches and validates the latest release tag from endpoint.
func LatestRelease(client *http.Client, endpoint string) (string, error) {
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

// DownloadRelease downloads the release binary for goos/arch and verifies its SHA-256 checksum.
func DownloadRelease(client *http.Client, base, version, goos, arch string) ([]byte, error) {
	if !strings.HasPrefix(version, "v") || !stableVersion.MatchString(version) {
		return nil, fmt.Errorf("invalid release version")
	}
	if (goos != "darwin" && goos != "linux") || (arch != "amd64" && arch != "arm64") {
		return nil, fmt.Errorf("updates are not available for %s/%s", goos, arch)
	}
	asset := "md2html_" + goos + "_" + arch
	prefix := strings.TrimRight(base, "/") + "/" + version + "/"
	sums, err := fetchURL(client, prefix+"SHA256SUMS", 1<<20)
	if err != nil {
		return nil, err
	}
	var expected []byte
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == asset {
			expected, err = hex.DecodeString(fields[0])
			if err != nil || len(expected) != sha256.Size {
				return nil, fmt.Errorf("invalid checksum for %s", asset)
			}
			break
		}
	}
	if expected == nil {
		return nil, fmt.Errorf("checksum missing for %s", asset)
	}
	binary, err := fetchURL(client, prefix+asset, 100<<20)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(binary)
	if !bytes.Equal(expected, sum[:]) {
		return nil, fmt.Errorf("checksum verification failed")
	}
	return binary, nil
}

// ReplaceExecutable atomically replaces executable (resolving symlinks) with binary.
func ReplaceExecutable(executable string, binary []byte) error {
	executable, err := filepath.EvalSymlinks(executable)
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

// InstallRelease downloads, verifies, and atomically replaces executable with the given release.
func InstallRelease(client *http.Client, base, version, executable, goos, arch string) error {
	binary, err := DownloadRelease(client, base, version, goos, arch)
	if err != nil {
		return err
	}
	return ReplaceExecutable(executable, binary)
}
