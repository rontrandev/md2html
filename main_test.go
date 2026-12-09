package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublish(t *testing.T) {
	d := t.TempDir()
	in := filepath.Join(d, "input.md")
	if err := os.WriteFile(in, []byte("# Hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errbuf bytes.Buffer
	call := func(args ...string) int { return run(args, &out, &errbuf, nil) }
	if call(in) != 0 {
		t.Fatal(errbuf.String())
	}
	if call(in) != 1 {
		t.Fatal("duplicate accepted")
	}
	if call("--force", in) != 0 {
		t.Fatal(errbuf.String())
	}
	if call("--force", "-o", in, in) != 1 {
		t.Fatal("input alias accepted")
	}
	b, _ := os.ReadFile(in)
	if string(b) != "# Hello\n" {
		t.Fatal("input changed")
	}
	link := filepath.Join(d, "alias")
	if err := os.Link(in, link); err != nil {
		t.Fatal(err)
	}
	if call("--force", "-o", link, in) != 1 {
		t.Fatal("hard link accepted")
	}
	sym := filepath.Join(d, "symlink")
	if err := os.Symlink(in, sym); err != nil {
		t.Fatal(err)
	}
	if call("--force", "-o", sym, in) != 1 {
		t.Fatal("symlink accepted")
	}
	if call() != 2 {
		t.Fatal("invalid args accepted")
	}
}

func TestOpensPublishedHTML(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.md")
	output := filepath.Join(dir, "preview #1.html")
	if err := os.WriteFile(input, []byte("# Preview\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	var targets []string
	open := func(target string) error {
		targets = append(targets, target)
		page, err := os.ReadFile(output)
		if err != nil || !bytes.Contains(page, []byte("<title>Preview</title>")) {
			t.Fatalf("browser called before completed output was published: %v", err)
		}
		return errors.New("browser unavailable")
	}
	args := []string{"-o", output, input}
	if code := run(args, &stdout, &stderr, open); code != 0 {
		t.Fatalf("conversion failed with exit code %d: %s", code, &stderr)
	}
	if len(targets) != 1 || !strings.HasPrefix(targets[0], "file://") || !strings.HasSuffix(targets[0], "/preview%20%231.html") {
		t.Fatalf("unexpected browser destinations: %v", targets)
	}
	if !strings.Contains(stderr.String(), "browser unavailable") {
		t.Fatalf("browser failure was not reported: %s", &stderr)
	}
	if code := run(args, &stdout, &stderr, open); code != 1 || len(targets) != 1 {
		t.Fatalf("duplicate conversion tried to open the browser: %v", targets)
	}
	if code := run(append([]string{"--force", "--no-open"}, args...), &stdout, &stderr, open); code != 0 || len(targets) != 1 {
		t.Fatalf("browser launched despite --no-open: %v", targets)
	}
}

func TestFrontMatterCLI(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "doc.md")
	out := filepath.Join(dir, "doc.html")
	if err := os.WriteFile(in, []byte("---\ntitle: From YAML\nauthor: Ron\n---\n\n# Heading\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--no-open", "-o", out, in}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("run failed (%d): %s", code, stderr.String())
	}
	page, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte("<title>From YAML</title>")) || !bytes.Contains(page, []byte(`class="front-matter"`)) {
		t.Fatalf("unexpected rendered HTML:\n%s", page)
	}

	if code := run([]string{"--no-open", "--force", "--title", "Override", "-o", out, in}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("override run failed (%d): %s", code, stderr.String())
	}
	page, err = os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte("<title>Override</title>")) {
		t.Fatalf("expected --title override:\n%s", page)
	}

	bad := filepath.Join(dir, "bad.md")
	if err := os.WriteFile(bad, []byte("---\ntitle: [broken\n---\n# Hi\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run([]string{"--no-open", bad}, &stdout, &stderr, nil); code != 1 {
		t.Fatalf("expected exit code 1 for malformed front matter, got %d", code)
	}
}
