package convert

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestFrontMatterTableAndStripping(t *testing.T) {
	src := "\xef\xbb\xbf---  \r\n" +
		"title: Front <Matter> & Title\r\n" +
		"draft: false\r\n" +
		"count: 42\r\n" +
		"empty:\r\n" +
		"tags:\r\n" +
		"  - go\r\n" +
		"  - \"<markdown>\"\r\n" +
		"meta:\r\n" +
		"  author: Alice\r\n" +
		"  notes: |\r\n" +
		"    ---\r\n" +
		"    kept\r\n" +
		"--- \r\n\r\n" +
		"# Body Heading\r\n\r\nParagraph text.\r\n"

	got := output(t, src)
	if _, err := html.Parse(strings.NewReader(got)); err != nil {
		t.Fatalf("invalid HTML: %v", err)
	}
	if !strings.Contains(got, "<title>Front &lt;Matter&gt; &amp; Title</title>") {
		t.Fatalf("expected escaped front matter title, got:\n%s", got)
	}

	bodyStart := strings.Index(got, "<body>")
	tableStart := strings.Index(got, `<table class="front-matter"`)
	articleStart := strings.Index(got, "<article>")
	if bodyStart < 0 || tableStart <= bodyStart || articleStart <= tableStart {
		t.Fatalf("expected front-matter table in body before article (body=%d table=%d article=%d)", bodyStart, tableStart, articleStart)
	}

	article := got[articleStart:]
	if strings.Contains(article, "draft") || strings.Contains(article, "<hr") {
		t.Fatalf("front matter leaked into article:\n%s", article)
	}

	tableHTML := got[tableStart:articleStart]
	for _, want := range []string{
		`<th scope="row">title</th><td>Front &lt;Matter&gt; &amp; Title</td>`,
		`<th scope="row">draft</th><td>false</td>`,
		`<th scope="row">count</th><td>42</td>`,
		`<th scope="row">empty</th><td></td>`,
		`<th scope="row">tags</th><td><ul><li>go</li><li>&lt;markdown&gt;</li></ul></td>`,
		`<table class="front-matter-nested"><tbody><tr><th scope="row">author</th><td>Alice</td></tr><tr><th scope="row">notes</th><td>---`,
	} {
		if !strings.Contains(tableHTML, want) {
			t.Errorf("table missing %q\ngot:\n%s", want, tableHTML)
		}
	}

	// Verify key order is preserved as written in YAML.
	posTitle := strings.Index(tableHTML, `>title<`)
	posDraft := strings.Index(tableHTML, `>draft<`)
	posCount := strings.Index(tableHTML, `>count<`)
	posTags := strings.Index(tableHTML, `>tags<`)
	posMeta := strings.Index(tableHTML, `>meta<`)
	if !(posTitle < posDraft && posDraft < posCount && posCount < posTags && posTags < posMeta) {
		t.Fatalf("key order not preserved: %s", tableHTML)
	}
}

func TestFrontMatterTitlePrecedence(t *testing.T) {
	tests := []struct {
		name string
		src  string
		opts Options
		want string
	}{
		{
			name: "flag beats front matter and h1",
			src:  "---\ntitle: FM Title\n---\n\n# H1 Title\n",
			opts: Options{Title: "CLI Title", FallbackTitle: "file-stem"},
			want: "<title>CLI Title</title>",
		},
		{
			name: "front matter beats h1 and fallback",
			src:  "---\ntitle: FM Title\n---\n\n# H1 Title\n",
			opts: Options{FallbackTitle: "file-stem"},
			want: "<title>FM Title</title>",
		},
		{
			name: "empty front matter title falls back to h1",
			src:  "---\ntitle: \"   \"\nauthor: Bob\n---\n\n# H1 Title\n",
			opts: Options{FallbackTitle: "file-stem"},
			want: "<title>H1 Title</title>",
		},
		{
			name: "non-scalar front matter title falls back to fallback",
			src:  "---\ntitle:\n  - nested\n---\n\nBody without heading.\n",
			opts: Options{FallbackTitle: "file-stem"},
			want: "<title>file-stem</title>",
		},
		{
			name: "alias front matter title works",
			src:  "---\nbase: &t Shared Title\ntitle: *t\n---\n\n# H1 Title\n",
			opts: Options{FallbackTitle: "file-stem"},
			want: "<title>Shared Title</title>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := Render(&b, []byte(tc.src), tc.opts); err != nil {
				t.Fatalf("Render failed: %v", err)
			}
			if !strings.Contains(b.String(), tc.want) {
				t.Fatalf("missing %q in output:\n%s", tc.want, b.String())
			}
		})
	}
}

func TestFrontMatterDelimitersAndFallbacks(t *testing.T) {
	t.Run("dots closing delimiter at EOF", func(t *testing.T) {
		got := output(t, "---\ntitle: Closed with dots\n...")
		if !strings.Contains(got, "<title>Closed with dots</title>") {
			t.Fatalf("expected title from ...-closed front matter:\n%s", got)
		}
		if !strings.Contains(got, `<table class="front-matter"`) {
			t.Fatalf("expected front-matter table:\n%s", got)
		}
	})

	t.Run("empty and comment-only front matter renders no table", func(t *testing.T) {
		for _, src := range []string{
			"---\n---\n\n# Heading\n",
			"---\n# just a comment\n---\n\n# Heading\n",
			"---\n{}\n---\n\n# Heading\n",
			"---\nnull\n---\n\n# Heading\n",
		} {
			got := output(t, src)
			if strings.Contains(got, `class="front-matter"`) {
				t.Errorf("unexpected front-matter table for %q", src)
			}
			if !strings.Contains(got, `<h1 id="heading">Heading</h1>`) {
				t.Errorf("missing heading for %q:\n%s", src, got)
			}
		}
	})

	t.Run("unclosed front matter falls back to markdown", func(t *testing.T) {
		got := output(t, "---\n\n# Still Markdown\n")
		if strings.Contains(got, `class="front-matter"`) {
			t.Fatalf("unclosed --- should not be parsed as front matter:\n%s", got)
		}
		if !strings.Contains(got, "<hr>") || !strings.Contains(got, `<h1 id="still-markdown">Still Markdown</h1>`) {
			t.Fatalf("expected markdown <hr> and heading:\n%s", got)
		}
	})

	t.Run("leading blank line prevents front matter parsing", func(t *testing.T) {
		got := output(t, "\n---\ntitle: Not Front Matter\n---\n")
		if strings.Contains(got, `class="front-matter"`) || strings.Contains(got, "<title>Not Front Matter</title>") {
			t.Fatalf("leading blank line should disable front matter:\n%s", got)
		}
	})
}

func TestFrontMatterErrors(t *testing.T) {
	invalid := []struct {
		name string
		src  string
	}{
		{name: "invalid yaml syntax", src: "---\ntitle: [unclosed\n---\n# Hi\n"},
		{name: "top-level sequence", src: "---\n- one\n- two\n---\n"},
		{name: "top-level scalar", src: "---\njust plain text\n---\n"},
		{name: "duplicate key", src: "---\ntitle: First\ntitle: Second\n---\n"},
		{name: "cyclic alias", src: "---\na: &a\n  self: *a\n---\n"},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := Render(io.Discard, []byte(tc.src), Options{FallbackTitle: "doc"})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
