package updater

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsStableVersion(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"v1.2.3", true},
		{"1.2.3", true},
		{"v0.0.1", true},
		{"dev", false},
		{"v1.2.3-rc1", false},
		{"v1.2", false},
		{"", false},
	} {
		if got := IsStableVersion(tc.v); got != tc.want {
			t.Errorf("IsStableVersion(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

func TestNewerVersion(t *testing.T) {
	for _, tc := range []struct {
		latest, current string
		want            bool
	}{
		{"v1.10.0", "v1.9.0", true},
		{"v1.0.0", "v1.0.0", false},
		{"v1.0.0", "v2.0.0", false},
		{"v1.1.0", "dev", false},
		{"v1.1.0-rc1", "v1.0.0", false},
	} {
		if got := NewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("NewerVersion(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDownloadAndInstallRelease(t *testing.T) {
	binary := []byte("new executable")
	sum := sha256.Sum256(binary)
	valid := true
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/latest":
			body = `{"tag_name":"v1.2.3"}`
		case "/v1.2.3/SHA256SUMS":
			if valid {
				body = fmt.Sprintf("%x  md2html_linux_amd64\n", sum)
			} else {
				body = fmt.Sprintf("%064d  md2html_linux_amd64\n", 0)
			}
		case "/v1.2.3/md2html_linux_amd64":
			body = string(binary)
		default:
			return &http.Response{
				StatusCode: 404,
				Status:     "404 Not Found",
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     make(http.Header),
			}, nil
		}
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}

	version, err := LatestRelease(client, "https://example.test/latest")
	if err != nil || version != "v1.2.3" {
		t.Fatalf("LatestRelease: %q %v", version, err)
	}

	path := filepath.Join(t.TempDir(), "md2html")
	if err := os.WriteFile(path, []byte("old executable"), 0755); err != nil {
		t.Fatal(err)
	}

	valid = false
	if _, err := DownloadRelease(client, "https://example.test", version, "linux", "amd64"); err == nil {
		t.Fatal("DownloadRelease accepted bad checksum")
	}
	if err := InstallRelease(client, "https://example.test", version, path, "linux", "amd64"); err == nil {
		t.Fatal("InstallRelease accepted bad checksum")
	}
	old, _ := os.ReadFile(path)
	if string(old) != "old executable" {
		t.Fatal("failed update changed executable")
	}

	valid = true
	gotBytes, err := DownloadRelease(client, "https://example.test", version, "linux", "amd64")
	if err != nil || string(gotBytes) != string(binary) {
		t.Fatalf("DownloadRelease: %q %v", gotBytes, err)
	}
	if err := InstallRelease(client, "https://example.test", version, path, "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(binary) {
		t.Fatalf("updated executable: %q %v", got, err)
	}
}
