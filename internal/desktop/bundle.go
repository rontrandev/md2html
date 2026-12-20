package desktop

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed assets/AppIcon.icns
var appIconICNS []byte

const (
	// AppBundleName is the name of the macOS desktop application bundle.
	AppBundleName = "MD2HTML.app"
	// AppExecutableName is the binary name inside Contents/MacOS.
	AppExecutableName = "md2html-desktop"
	sha256Resource    = "md2html.sha256"
)

// ResolveAppPath returns the preferred installation path for MD2HTML.app.
// It respects MD2HTML_APP_DIR if set; otherwise it prefers /Applications/MD2HTML.app
// when writable, falling back to ~/Applications/MD2HTML.app.
func ResolveAppPath() (string, error) {
	if customDir := strings.TrimSpace(os.Getenv("MD2HTML_APP_DIR")); customDir != "" {
		return filepath.Join(customDir, AppBundleName), nil
	}
	sysApp := filepath.Join("/Applications", AppBundleName)
	if _, err := os.Stat(sysApp); err == nil {
		return sysApp, nil
	}
	home, err := os.UserHomeDir()
	userApp := ""
	if err == nil && home != "" {
		userApp = filepath.Join(home, "Applications", AppBundleName)
		if _, err := os.Stat(userApp); err == nil {
			return userApp, nil
		}
	}
	if isDirWritable("/Applications") {
		return sysApp, nil
	}
	if userApp != "" {
		return userApp, nil
	}
	return sysApp, nil
}

// FindInstalledApps returns all existing MD2HTML.app installations in standard locations.
func FindInstalledApps() []string {
	candidates := make([]string, 0, 3)
	if customDir := strings.TrimSpace(os.Getenv("MD2HTML_APP_DIR")); customDir != "" {
		candidates = append(candidates, filepath.Join(customDir, AppBundleName))
	}
	candidates = append(candidates, filepath.Join("/Applications", AppBundleName))
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, "Applications", AppBundleName))
	}
	seen := make(map[string]bool, len(candidates))
	var found []string
	for _, p := range candidates {
		clean := filepath.Clean(p)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			found = append(found, clean)
		}
	}
	return found
}

// IsAppUpToDate reports whether appPath exists, contains its executable, and matches srcBinary's SHA-256.
func IsAppUpToDate(srcBinary, appPath string) (bool, error) {
	execPath := filepath.Join(appPath, "Contents", "MacOS", AppExecutableName)
	if info, err := os.Stat(execPath); err != nil || info.IsDir() {
		return false, nil
	}
	recordedBytes, err := os.ReadFile(filepath.Join(appPath, "Contents", "Resources", sha256Resource))
	if err != nil {
		return false, nil
	}
	recorded := strings.TrimSpace(string(recordedBytes))
	if recorded == "" {
		return false, nil
	}
	actual, err := fileSHA256(srcBinary)
	if err != nil {
		return false, err
	}
	return recorded == actual, nil
}

// InstallApp builds a staged MD2HTML.app bundle and atomically installs or replaces appPath.
func InstallApp(srcBinary, appPath, version string) error {
	srcBinary, err := filepath.EvalSymlinks(srcBinary)
	if err != nil {
		return err
	}
	parent := filepath.Dir(appPath)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}

	hash, err := fileSHA256(srcBinary)
	if err != nil {
		return err
	}

	stageRoot, err := os.MkdirTemp(parent, ".md2html-app-stage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageRoot)

	stagedApp := filepath.Join(stageRoot, AppBundleName)
	macOSDir := filepath.Join(stagedApp, "Contents", "MacOS")
	resDir := filepath.Join(stagedApp, "Contents", "Resources")
	if err := os.MkdirAll(macOSDir, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(resDir, 0755); err != nil {
		return err
	}

	if version == "" {
		version = "dev"
	}
	plist := infoPlistXML(version)
	if err := os.WriteFile(filepath.Join(stagedApp, "Contents", "Info.plist"), []byte(plist), 0644); err != nil {
		return err
	}
	if err := copyExecutable(srcBinary, filepath.Join(macOSDir, AppExecutableName)); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(resDir, "AppIcon.icns"), appIconICNS, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(resDir, sha256Resource), []byte(hash+"\n"), 0644); err != nil {
		return err
	}

	if runtime.GOOS == "darwin" {
		_ = exec.Command("/usr/bin/codesign", "--force", "--deep", "--sign", "-", stagedApp).Run()
	}

	var backup string
	if _, err := os.Stat(appPath); err == nil {
		backupDir, err := os.MkdirTemp(parent, ".md2html-app-backup-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(backupDir)
		backup = filepath.Join(backupDir, AppBundleName)
		if err := os.Rename(appPath, backup); err != nil {
			return fmt.Errorf("replace existing app %s: %w", appPath, err)
		}
	}

	if err := os.Rename(stagedApp, appPath); err != nil {
		if backup != "" {
			_ = os.Rename(backup, appPath)
		}
		return fmt.Errorf("install app %s: %w", appPath, err)
	}

	now := time.Now()
	_ = os.Chtimes(appPath, now, now)
	return nil
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".md2html-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func infoPlistXML(version string) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;").Replace
	v := esc(version)
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>en</string>
  <key>CFBundleExecutable</key>
  <string>%s</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>CFBundleIdentifier</key>
  <string>com.rontrandev.md2html</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>MD2HTML</string>
  <key>CFBundleDisplayName</key>
  <string>MD2HTML</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>%s</string>
  <key>CFBundleVersion</key>
  <string>%s</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>CFBundleDocumentTypes</key>
  <array>
    <dict>
      <key>CFBundleTypeName</key>
      <string>Markdown Document</string>
      <key>CFBundleTypeRole</key>
      <string>Viewer</string>
      <key>LSHandlerRank</key>
      <string>Alternate</string>
      <key>CFBundleTypeExtensions</key>
      <array>
        <string>md</string>
        <string>markdown</string>
        <string>mdown</string>
        <string>mkd</string>
      </array>
    </dict>
  </array>
</dict>
</plist>
`, AppExecutableName, v, v)
}
