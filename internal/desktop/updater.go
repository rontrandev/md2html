package desktop

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rontrandev/md2html/internal/updater"
)

// ErrUpdateInProgress is returned when an update is already running.
var ErrUpdateInProgress = errors.New("an update is already in progress")

// UpdateCheckResult describes the result of checking for a newer md2html release.
type UpdateCheckResult struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	IsDev           bool   `json:"isDev"`
}

// UpdateApplyResult describes the outcome of applying an update.
type UpdateApplyResult struct {
	Updated          bool   `json:"updated"`
	AlreadyUpToDate  bool   `json:"alreadyUpToDate"`
	Version          string `json:"version"`
	RestartAvailable bool   `json:"restartAvailable"`
	Message          string `json:"message"`
}

// UpdateService checks for and installs md2html updates for the desktop app.
type UpdateService struct {
	mu                   sync.Mutex
	updating             bool
	version              string
	nativeApp            bool
	checkClient          *http.Client
	downloadClient       *http.Client
	releaseAPI           string
	downloadBase         string
	goos                 string
	goarch               string
	executablePath       func() (string, error)
	installAppFromBinary func(newBin, targetApp string) error
	findInstalledApps    func() []string
	findCLIBinaries      func(excludeApp string) []string
}

// NewUpdateService creates an UpdateService configured for the running version and platform.
func NewUpdateService(version string, nativeApp bool) *UpdateService {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	return &UpdateService{
		version:        version,
		nativeApp:      nativeApp,
		checkClient:    &http.Client{Timeout: 10 * time.Second},
		downloadClient: &http.Client{Timeout: 2 * time.Minute},
		releaseAPI:     updater.ReleaseAPI,
		downloadBase:   updater.DownloadBase,
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		executablePath: os.Executable,
		installAppFromBinary: func(newBin, targetApp string) error {
			cmd := exec.Command(newBin, "__install-app", "--target", targetApp)
			if out, err := cmd.CombinedOutput(); err != nil {
				msg := strings.TrimSpace(string(out))
				if msg != "" {
					return fmt.Errorf("install app %s: %s (%w)", targetApp, msg, err)
				}
				return fmt.Errorf("install app %s: %w", targetApp, err)
			}
			return nil
		},
		findInstalledApps: FindInstalledApps,
		findCLIBinaries:   defaultFindCLIBinaries,
	}
}

// Check queries the release endpoint and reports whether a newer version is available.
func (u *UpdateService) Check() (UpdateCheckResult, error) {
	latest, err := updater.LatestRelease(u.checkClient, u.releaseAPI)
	if err != nil {
		return UpdateCheckResult{}, fmt.Errorf("check for updates: %w", err)
	}
	isDev := !updater.IsStableVersion(u.version)
	available := isDev || updater.NewerVersion(latest, u.version)
	return UpdateCheckResult{
		CurrentVersion:  u.version,
		LatestVersion:   latest,
		UpdateAvailable: available,
		IsDev:           isDev,
	}, nil
}

// Apply downloads, verifies, and installs the latest release when newer (or when running a dev build).
func (u *UpdateService) Apply() (UpdateApplyResult, error) {
	u.mu.Lock()
	if u.updating {
		u.mu.Unlock()
		return UpdateApplyResult{}, ErrUpdateInProgress
	}
	u.updating = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.updating = false
		u.mu.Unlock()
	}()

	latest, err := updater.LatestRelease(u.checkClient, u.releaseAPI)
	if err != nil {
		return UpdateApplyResult{}, fmt.Errorf("check for updates: %w", err)
	}
	if updater.IsStableVersion(u.version) && !updater.NewerVersion(latest, u.version) {
		return UpdateApplyResult{
			Updated:         false,
			AlreadyUpToDate: true,
			Version:         u.version,
			Message:         fmt.Sprintf("md2html is up to date (%s).", u.version),
		}, nil
	}

	binary, err := updater.DownloadRelease(u.downloadClient, u.downloadBase, latest, u.goos, u.goarch)
	if err != nil {
		return UpdateApplyResult{}, fmt.Errorf("download update: %w", err)
	}

	tmp, err := os.CreateTemp("", ".md2html-desktop-update-*")
	if err != nil {
		return UpdateApplyResult{}, err
	}
	tmpBin := tmp.Name()
	defer os.Remove(tmpBin)
	_, err = tmp.Write(binary)
	if err == nil {
		err = tmp.Chmod(0755)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return UpdateApplyResult{}, err
	}

	exe, err := u.executablePath()
	if err != nil {
		return UpdateApplyResult{}, err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	enclosingApp := enclosingAppBundle(exe)
	installedApps := u.findInstalledApps()

	if enclosingApp != "" || (u.goos == "darwin" && len(installedApps) > 0) {
		seen := make(map[string]bool)
		var targets []string
		addTarget := func(p string) {
			if p == "" {
				return
			}
			clean := filepath.Clean(p)
			if resolved, err := filepath.EvalSymlinks(clean); err == nil {
				clean = resolved
			}
			if seen[clean] {
				return
			}
			seen[clean] = true
			targets = append(targets, clean)
		}
		addTarget(enclosingApp)
		for _, appPath := range installedApps {
			addTarget(appPath)
		}

		for _, appPath := range targets {
			if err := u.installAppFromBinary(tmpBin, appPath); err != nil {
				return UpdateApplyResult{}, err
			}
		}

		// Best-effort sync of existing CLI binaries so `md2html start` doesn't downgrade the .app.
		if u.findCLIBinaries != nil {
			for _, cliPath := range u.findCLIBinaries(enclosingApp) {
				_ = updater.ReplaceExecutable(cliPath, binary)
			}
		}
	} else {
		if err := updater.ReplaceExecutable(exe, binary); err != nil {
			return UpdateApplyResult{}, fmt.Errorf("replace executable: %w", err)
		}
		if u.goos == "darwin" {
			for _, appPath := range installedApps {
				if err := u.installAppFromBinary(tmpBin, appPath); err != nil {
					return UpdateApplyResult{}, err
				}
			}
		}
	}

	return UpdateApplyResult{
		Updated:          true,
		AlreadyUpToDate:  false,
		Version:          latest,
		RestartAvailable: u.nativeApp,
		Message:          fmt.Sprintf("Updated md2html to %s.", latest),
	}, nil
}

// PrepareRestart spawns a detached helper that waits for this process to exit and reopens MD2HTML.app.
func (u *UpdateService) PrepareRestart(openFiles []string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("restart is only supported on macOS")
	}
	exe, err := u.executablePath()
	if err != nil {
		return err
	}
	appPath := enclosingAppBundle(exe)
	if appPath == "" {
		appPath, err = ResolveAppPath()
		if err != nil {
			return err
		}
	}

	args := []string{
		"-c",
		`pid="$1"; app="$2"; shift 2; while kill -0 "$pid" 2>/dev/null; do sleep 0.1; done; exec /usr/bin/open -a "$app" "$@"`,
		"md2html-restart",
		strconv.Itoa(os.Getpid()),
		appPath,
	}
	for _, f := range openFiles {
		if strings.TrimSpace(f) == "" {
			continue
		}
		if info, err := os.Stat(f); err == nil && info.Mode().IsRegular() {
			args = append(args, f)
		}
	}

	cmd := exec.Command("/bin/sh", args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}

func enclosingAppBundle(executable string) string {
	clean := filepath.Clean(executable)
	macOSDir := filepath.Dir(clean)
	if filepath.Base(macOSDir) != "MacOS" {
		return ""
	}
	contentsDir := filepath.Dir(macOSDir)
	if filepath.Base(contentsDir) != "Contents" {
		return ""
	}
	appDir := filepath.Dir(contentsDir)
	if !strings.HasSuffix(appDir, ".app") {
		return ""
	}
	return appDir
}

func defaultFindCLIBinaries(excludeApp string) []string {
	var candidates []string
	if dir := strings.TrimSpace(os.Getenv("MD2HTML_INSTALL_DIR")); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "md2html"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "md2html"))
	}
	if p, err := exec.LookPath("md2html"); err == nil && p != "" {
		candidates = append(candidates, p)
	}

	excludePrefix := ""
	if excludeApp != "" {
		excludePrefix = filepath.Clean(excludeApp) + string(filepath.Separator)
	}

	seen := make(map[string]bool)
	var out []string
	for _, c := range candidates {
		resolved, err := filepath.EvalSymlinks(c)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if excludePrefix != "" && strings.HasPrefix(resolved, excludePrefix) {
			continue
		}
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		out = append(out, resolved)
	}
	return out
}
