package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAndReplaceApp(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "md2html")
	if err := os.WriteFile(bin, []byte("binary-v1"), 0755); err != nil {
		t.Fatal(err)
	}
	appsDir := filepath.Join(dir, "Applications")
	appPath := filepath.Join(appsDir, AppBundleName)

	upToDate, err := IsAppUpToDate(bin, appPath)
	if err != nil || upToDate {
		t.Fatalf("expected missing app to be outdated: %v %v", upToDate, err)
	}

	if err := InstallApp(bin, appPath, "v1.5.0"); err != nil {
		t.Fatalf("InstallApp failed: %v", err)
	}
	upToDate, err = IsAppUpToDate(bin, appPath)
	if err != nil || !upToDate {
		t.Fatalf("expected installed app to be up to date: %v %v", upToDate, err)
	}

	plist, err := os.ReadFile(filepath.Join(appPath, "Contents", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plist), "<string>v1.5.0</string>") || !strings.Contains(string(plist), "<string>md2html-desktop</string>") {
		t.Fatalf("unexpected Info.plist:\n%s", plist)
	}
	if _, err := os.Stat(filepath.Join(appPath, "Contents", "Resources", "AppIcon.icns")); err != nil {
		t.Fatalf("AppIcon.icns missing: %v", err)
	}

	// Update binary and replace existing bundle.
	if err := os.WriteFile(bin, []byte("binary-v2"), 0755); err != nil {
		t.Fatal(err)
	}
	upToDate, err = IsAppUpToDate(bin, appPath)
	if err != nil || upToDate {
		t.Fatalf("expected modified binary to mark app outdated: %v %v", upToDate, err)
	}

	if err := InstallApp(bin, appPath, "v1.6.0"); err != nil {
		t.Fatalf("InstallApp replacement failed: %v", err)
	}
	gotExec, err := os.ReadFile(filepath.Join(appPath, "Contents", "MacOS", AppExecutableName))
	if err != nil || string(gotExec) != "binary-v2" {
		t.Fatalf("unexpected replaced executable: %q %v", gotExec, err)
	}
	plist, _ = os.ReadFile(filepath.Join(appPath, "Contents", "Info.plist"))
	if !strings.Contains(string(plist), "<string>v1.6.0</string>") {
		t.Fatalf("expected replaced version in Info.plist:\n%s", plist)
	}
}

func TestResolveAndFindInstalledAppsWithEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MD2HTML_APP_DIR", dir)

	resolved, err := ResolveAppPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, AppBundleName)
	if resolved != want {
		t.Fatalf("ResolveAppPath() = %q, want %q", resolved, want)
	}
	if err := os.MkdirAll(want, 0755); err != nil {
		t.Fatal(err)
	}
	found := FindInstalledApps()
	if len(found) == 0 || found[0] != want {
		t.Fatalf("FindInstalledApps() = %v, want first entry %q", found, want)
	}
}
