package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rontrandev/md2html/internal/desktop"
)

func TestStartInstallsAndLaunchesDetached(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop app install test runs on darwin")
	}
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "md2html")
	if err := os.WriteFile(fakeBin, []byte("fake-bin-v1"), 0755); err != nil {
		t.Fatal(err)
	}
	appsDir := filepath.Join(dir, "Applications")
	t.Setenv("MD2HTML_APP_DIR", appsDir)

	origResolve := resolveExecutable
	origLaunch := launchDesktopApp
	t.Cleanup(func() {
		resolveExecutable = origResolve
		launchDesktopApp = origLaunch
	})
	resolveExecutable = func() (string, error) { return fakeBin, nil }

	var launchedApp string
	var launchedFiles []string
	launchDesktopApp = func(appPath string, files []string) error {
		launchedApp = appPath
		launchedFiles = files
		return nil
	}

	mdFile := filepath.Join(dir, "hello.md")
	if err := os.WriteFile(mdFile, []byte("# Hi\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"start", mdFile}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("start failed (%d): %s", code, stderr.String())
	}
	wantApp := filepath.Join(appsDir, desktop.AppBundleName)
	if launchedApp != wantApp {
		t.Fatalf("launched app = %q, want %q", launchedApp, wantApp)
	}
	if len(launchedFiles) != 1 || launchedFiles[0] != mdFile {
		t.Fatalf("launched files = %v, want [%s]", launchedFiles, mdFile)
	}
	if !strings.Contains(stdout.String(), "Installed desktop app to "+wantApp) {
		t.Fatalf("expected first-install message, got: %q", stdout.String())
	}

	// Second run should not re-install or print install message.
	stdout.Reset()
	if code := run([]string{"start"}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("second start failed (%d): %s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "Installed desktop app") {
		t.Fatalf("unexpected reinstall message on second start: %q", stdout.String())
	}

	// Update binary and run __install-app --if-exists to replace existing app.
	if err := os.WriteFile(fakeBin, []byte("fake-bin-v2"), 0755); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := run([]string{"__install-app", "--if-exists", "--target", wantApp}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("__install-app failed (%d): %s", code, stderr.String())
	}
	gotExec, err := os.ReadFile(filepath.Join(wantApp, "Contents", "MacOS", desktop.AppExecutableName))
	if err != nil || string(gotExec) != "fake-bin-v2" {
		t.Fatalf("expected replaced app binary, got %q (%v)", gotExec, err)
	}
}
