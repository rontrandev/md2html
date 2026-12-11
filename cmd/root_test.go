package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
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

func TestHelpOutput(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"serve", "--help"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, nil); code != 0 {
			t.Fatalf("%v exited with %d: %s", args, code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "Usage:") {
			t.Fatalf("%v did not write usage to stdout: %q", args, stdout.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("%v wrote unexpected stderr: %q", args, stderr.String())
		}
	}
}

func TestFlagAliasesAndPlacement(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "notes.md")
	out := filepath.Join(dir, "custom.html")
	if err := os.WriteFile(in, []byte("# Title\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"--output", out, in, "--no-open"}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("--output failed (%d): %s", code, stderr.String())
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("expected output at %s: %v", out, err)
	}

	if code := run([]string{in, "-o", out, "-f", "--title", "After"}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("short flags after INPUT failed (%d): %s", code, stderr.String())
	}
	page, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte("<title>After</title>")) {
		t.Fatalf("expected --title After in output:\n%s", page)
	}
}

func TestServeSubcommandErrorsAndRemovedServeFlag(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		{name: "serve missing arg", args: []string{"serve"}, want: 2},
		{name: "serve rejects -o", args: []string{"serve", "-o", "out.html", "notes.md"}, want: 2},
		{name: "serve rejects --force", args: []string{"serve", "--force", "notes.md"}, want: 2},
		{name: "serve nonexistent input", args: []string{"serve", filepath.Join(t.TempDir(), "missing.md")}, want: 1},
		{name: "removed --serve flag", args: []string{"--serve", "notes.md"}, want: 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(tc.args, &stdout, &stderr, nil)
			if got != tc.want {
				t.Fatalf("run(%v) = %d, want %d (stdout=%q stderr=%q)", tc.args, got, tc.want, stdout.String(), stderr.String())
			}
			if stderr.Len() == 0 {
				t.Fatalf("run(%v) expected error message on stderr", tc.args)
			}
		})
	}
}

func TestVersion(t *testing.T) {
	origVersion := Version
	origReadBuildInfo := readBuildInfo
	t.Cleanup(func() {
		Version = origVersion
		readBuildInfo = origReadBuildInfo
	})

	Version = "1.2.3"
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "v9.9.9"}}, true
	}
	if got := resolveVersion(); got != "1.2.3" {
		t.Fatalf("resolveVersion() = %q, want %q", got, "1.2.3")
	}

	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, nil); code != 0 {
			t.Fatalf("run(%v) exited with %d: %s", args, code, stderr.String())
		}
		if got, want := stdout.String(), "md2html version 1.2.3\n"; got != want {
			t.Fatalf("run(%v) stdout = %q, want %q", args, got, want)
		}
		if stderr.Len() != 0 {
			t.Fatalf("run(%v) stderr = %q, want empty", args, stderr.String())
		}
	}

	Version = "dev"
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "v1.0.1"}}, true
	}
	if got := resolveVersion(); got != "v1.0.1" {
		t.Fatalf("resolveVersion() = %q, want %q", got, "v1.0.1")
	}

	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true
	}
	if got := resolveVersion(); got != "dev" {
		t.Fatalf("resolveVersion() = %q, want %q", got, "dev")
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"version", "extra"}, &stdout, &stderr, nil); code != 2 {
		t.Fatalf("run([version extra]) = %d, want 2 (stderr=%q)", code, stderr.String())
	}
}

func TestCompletion(t *testing.T) {
	var helpOut, helpErr bytes.Buffer
	if code := run([]string{"--help"}, &helpOut, &helpErr, nil); code != 0 {
		t.Fatalf("--help exited with %d: %s", code, helpErr.String())
	}
	for _, want := range []string{"completion", "version", "--version"} {
		if !strings.Contains(helpOut.String(), want) {
			t.Fatalf("--help missing %q:\n%s", want, helpOut.String())
		}
	}

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"completion", shell}, &stdout, &stderr, nil); code != 0 {
			t.Fatalf("completion %s exited with %d: %s", shell, code, stderr.String())
		}
		if stdout.Len() == 0 {
			t.Fatalf("completion %s produced empty stdout", shell)
		}
		if stderr.Len() != 0 {
			t.Fatalf("completion %s wrote unexpected stderr: %q", shell, stderr.String())
		}
	}

	for _, args := range [][]string{{"__complete", "serve", ""}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, nil); code != 0 {
			t.Fatalf("run(%v) exited with %d: %s", args, code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "md\n") || !strings.Contains(out, "markdown\n") || !strings.Contains(out, ":8\n") {
			t.Fatalf("run(%v) unexpected completion output:\n%s", args, out)
		}
	}

	{
		var stdout, stderr bytes.Buffer
		if code := run([]string{"__complete", ""}, &stdout, &stderr, nil); code != 0 {
			t.Fatalf("root completion failed: %s", &stderr)
		}
		for _, want := range []string{"serve\t", "update\t", "version\t", ":0\n"} {
			if !strings.Contains(stdout.String(), want) {
				t.Fatalf("root completion missing %q:\n%s", want, &stdout)
			}
		}
	}

	for _, args := range [][]string{{"__complete", "notes.md", ""}, {"__complete", "serve", "notes.md", ""}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, nil); code != 0 {
			t.Fatalf("run(%v) exited with %d: %s", args, code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, ":4\n") {
			t.Fatalf("run(%v) expected directive :4 in output:\n%s", args, out)
		}
	}
}

func TestLinkedMarkdownExport(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	output := filepath.Join(dir, "export", "index.html")
	if err := os.MkdirAll(filepath.Join(source, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"root.md":              "# Root\n\n[child](nested/child%20file.md?view=1#part) [missing](missing.md) [web](https://example.com/a.md)\n\n```\n[code](no.md)\n```\n",
		"nested/child file.md": "# Child\n\n[back](../root.md)\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	args := []string{"--no-open", "-o", output, filepath.Join(source, "root.md")}
	if code := run(args, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("export failed: %s", &stderr)
	}
	root, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="nested/child%20file.html?view=1#part"`, `href="missing.md"`, `href="https://example.com/a.md"`} {
		if !strings.Contains(string(root), want) {
			t.Errorf("missing %s", want)
		}
	}
	child, err := os.ReadFile(filepath.Join(dir, "export", "nested", "child file.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(child), `href="../index.html"`) {
		t.Error("back link did not target custom output")
	}
	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(args, &stdout, &stderr, nil); code != 1 {
		t.Fatalf("expected linked output conflict: %d", code)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("root output published despite linked conflict")
	}
}

func TestOutputDirectory(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	dest := filepath.Join(dir, "output")
	for _, d := range []string{source, dest} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"source/report.md": "# Report\n\n[child](child.md) [outside](../outside.md)\n",
		"source/child.md":  "# Child\n\n[report](report.md)\n",
		"outside.md":       "# Outside\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	var opened string
	code := run([]string{filepath.Join(source, "report.md"), "-o", dest}, &stdout, &stderr, func(url string) error { opened = url; return nil })
	if code != 0 {
		t.Fatalf("export failed: %s", &stderr)
	}
	if !strings.HasSuffix(opened, "/output/report.html") {
		t.Fatalf("browser opened %q", opened)
	}
	page, err := os.ReadFile(filepath.Join(dest, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="child.html"`, `href="_external/`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("missing %s", want)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "child.html")); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(dest, "_external", strings.TrimLeft(filepath.Join(dir, "outside.html"), string(filepath.Separator)))
	if _, err := os.Stat(external); err != nil {
		t.Fatal(err)
	}
}
