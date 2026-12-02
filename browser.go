package main

import (
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func browserFileURL(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	target := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute)}
	if runtime.GOOS == "windows" {
		if unc, ok := strings.CutPrefix(target.Path, "//"); ok {
			host, path, _ := strings.Cut(unc, "/")
			target.Host, target.Path = host, "/"+path
		} else {
			target.Path = "/" + target.Path
		}
	}
	return target.String(), nil
}

func openBrowser(target string) error {
	switch runtime.GOOS {
	case "darwin":
		if strings.HasPrefix(target, "file:") {
			// The HTML file association can differ from the default web browser.
			const lookup = `ObjC.import("AppKit");
const app = $.NSWorkspace.sharedWorkspace.URLForApplicationToOpenURL($.NSURL.URLWithString("https://localhost/"));
if (app.isNil()) throw Error("No default browser");
ObjC.unwrap(app.path);`
			app, err := exec.Command("/usr/bin/osascript", "-l", "JavaScript", "-e", lookup).Output()
			if err != nil {
				return fmt.Errorf("find the default browser: %w", err)
			}
			return exec.Command("/usr/bin/open", "-a", strings.TrimSpace(string(app)), "-u", target).Run()
		}
		return exec.Command("/usr/bin/open", "-u", target).Run()
	case "windows":
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target).Run()
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly":
		command := exec.Command("xdg-open", target)
		if err := command.Start(); err != nil {
			return err
		}
		// Some desktop launchers stay running for the lifetime of the browser.
		done := make(chan error, 1)
		go func() { done <- command.Wait() }()
		select {
		case err := <-done:
			return err
		case <-time.After(500 * time.Millisecond):
			return nil
		}
	default:
		return fmt.Errorf("no browser launcher for %s", runtime.GOOS)
	}
}
