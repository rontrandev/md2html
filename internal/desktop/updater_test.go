package desktop

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type updaterRoundTripFunc func(*http.Request) (*http.Response, error)

func (f updaterRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newMockUpdateClient(latest string, binary []byte, validSum bool) *http.Client {
	sum := sha256.Sum256(binary)
	return &http.Client{Transport: updaterRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/latest":
			body = fmt.Sprintf(`{"tag_name":%q}`, latest)
		case "/" + latest + "/SHA256SUMS":
			if validSum {
				body = fmt.Sprintf("%x  md2html_darwin_arm64\n%x  md2html_linux_amd64\n", sum, sum)
			} else {
				body = fmt.Sprintf("%064d  md2html_darwin_arm64\n%064d  md2html_linux_amd64\n", 0, 0)
			}
		case "/" + latest + "/md2html_darwin_arm64", "/" + latest + "/md2html_linux_amd64":
			body = string(binary)
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Status:     "404 Not Found",
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     make(http.Header),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
}

func TestEnclosingAppBundle(t *testing.T) {
	if got := enclosingAppBundle("/Applications/MD2HTML.app/Contents/MacOS/md2html-desktop"); got != "/Applications/MD2HTML.app" {
		t.Fatalf("got %q, want /Applications/MD2HTML.app", got)
	}
	if got := enclosingAppBundle("/Users/me/.local/bin/md2html"); got != "" {
		t.Fatalf("expected empty for CLI binary, got %q", got)
	}
}

func TestUpdateServiceCheck(t *testing.T) {
	client := newMockUpdateClient("v1.5.0", []byte("bin"), true)

	svc := NewUpdateService("v1.4.0", true)
	svc.checkClient = client
	svc.releaseAPI = "https://example.test/latest"

	res, err := svc.Check()
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !res.UpdateAvailable || res.IsDev || res.LatestVersion != "v1.5.0" || res.CurrentVersion != "v1.4.0" {
		t.Fatalf("unexpected check result: %+v", res)
	}

	svc.version = "v1.5.0"
	res, err = svc.Check()
	if err != nil {
		t.Fatalf("Check up-to-date failed: %v", err)
	}
	if res.UpdateAvailable {
		t.Fatalf("expected UpdateAvailable=false, got %+v", res)
	}

	svc.version = "dev"
	res, err = svc.Check()
	if err != nil {
		t.Fatalf("Check dev failed: %v", err)
	}
	if !res.IsDev || !res.UpdateAvailable {
		t.Fatalf("expected dev build to report IsDev & UpdateAvailable, got %+v", res)
	}
}

func TestUpdateServiceApplyAppBundleAndCLI(t *testing.T) {
	dir := t.TempDir()
	appPath := filepath.Join(dir, "MD2HTML.app")
	appExe := filepath.Join(appPath, "Contents", "MacOS", AppExecutableName)
	if err := os.MkdirAll(filepath.Dir(appExe), 0755); err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(appPath); err == nil {
		appPath = resolved
		appExe = filepath.Join(appPath, "Contents", "MacOS", AppExecutableName)
	}
	if err := os.WriteFile(appExe, []byte("old-app"), 0755); err != nil {
		t.Fatal(err)
	}
	cliExe := filepath.Join(dir, "md2html")
	if err := os.WriteFile(cliExe, []byte("old-cli"), 0755); err != nil {
		t.Fatal(err)
	}

	newBin := []byte("new-release-binary")
	client := newMockUpdateClient("v2.0.0", newBin, true)

	var installedTo []string
	svc := NewUpdateService("v1.0.0", true)
	svc.checkClient = client
	svc.downloadClient = client
	svc.releaseAPI = "https://example.test/latest"
	svc.downloadBase = "https://example.test"
	svc.goos = "darwin"
	svc.goarch = "arm64"
	svc.executablePath = func() (string, error) { return appExe, nil }
	svc.findInstalledApps = func() []string { return []string{appPath} }
	svc.findCLIBinaries = func(exclude string) []string {
		if exclude != appPath {
			t.Errorf("exclude = %q, want %q", exclude, appPath)
		}
		return []string{cliExe}
	}
	svc.installAppFromBinary = func(binPath, targetApp string) error {
		installedTo = append(installedTo, targetApp)
		data, err := os.ReadFile(binPath)
		if err != nil {
			return err
		}
		return os.WriteFile(appExe, data, 0755)
	}

	res, err := svc.Apply()
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if !res.Updated || res.AlreadyUpToDate || res.Version != "v2.0.0" || !res.RestartAvailable {
		t.Fatalf("unexpected apply result: %+v", res)
	}
	if len(installedTo) != 1 || installedTo[0] != appPath {
		t.Fatalf("installedTo = %v, want [%s]", installedTo, appPath)
	}
	gotApp, _ := os.ReadFile(appExe)
	gotCLI, _ := os.ReadFile(cliExe)
	if string(gotApp) != string(newBin) || string(gotCLI) != string(newBin) {
		t.Fatalf("expected app and cli updated, got app=%q cli=%q", gotApp, gotCLI)
	}
}

func TestUpdateServiceApplyAlreadyUpToDateAndCLIOnly(t *testing.T) {
	dir := t.TempDir()
	cliExe := filepath.Join(dir, "md2html")
	if err := os.WriteFile(cliExe, []byte("old-cli"), 0755); err != nil {
		t.Fatal(err)
	}

	newBin := []byte("new-cli-binary")
	client := newMockUpdateClient("v1.2.0", newBin, true)

	svc := NewUpdateService("v1.2.0", false)
	svc.checkClient = client
	svc.downloadClient = client
	svc.releaseAPI = "https://example.test/latest"
	svc.downloadBase = "https://example.test"
	svc.goos = "linux"
	svc.goarch = "amd64"
	svc.executablePath = func() (string, error) { return cliExe, nil }
	svc.findInstalledApps = func() []string { return nil }

	res, err := svc.Apply()
	if err != nil {
		t.Fatalf("Apply up-to-date failed: %v", err)
	}
	if res.Updated || !res.AlreadyUpToDate {
		t.Fatalf("unexpected result: %+v", res)
	}

	svc.version = "v1.1.0"
	res, err = svc.Apply()
	if err != nil {
		t.Fatalf("Apply cli failed: %v", err)
	}
	if !res.Updated || res.RestartAvailable {
		t.Fatalf("unexpected cli result: %+v", res)
	}
	got, _ := os.ReadFile(cliExe)
	if string(got) != string(newBin) {
		t.Fatalf("got %q, want %q", got, newBin)
	}
}

func TestUpdateServiceApplyChecksumFailureAndConcurrency(t *testing.T) {
	svc := NewUpdateService("v1.0.0", true)
	svc.checkClient = newMockUpdateClient("v1.1.0", []byte("bad"), false)
	svc.downloadClient = svc.checkClient
	svc.releaseAPI = "https://example.test/latest"
	svc.downloadBase = "https://example.test"
	svc.goos = "linux"
	svc.goarch = "amd64"
	if _, err := svc.Apply(); err == nil {
		t.Fatal("expected checksum error")
	}

	// Simulate in-progress update.
	svc.mu.Lock()
	svc.updating = true
	svc.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(1)
	var gotErr error
	go func() {
		defer wg.Done()
		_, gotErr = svc.Apply()
	}()
	wg.Wait()
	if !errors.Is(gotErr, ErrUpdateInProgress) {
		t.Fatalf("got err %v, want ErrUpdateInProgress", gotErr)
	}
}
