package convert

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func output(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := Render(&b, []byte(s), Options{FallbackTitle: "fallback"}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
func TestXMLExtraction(t *testing.T) {
	src := "# Test\n\n<ns:root a=\"&amp;\">\n <child><![CDATA[a < b]]></child><!-- ok -->\n</ns:root>\n\nInline <a x=\"1\"/> and <b>two</b>.\n\n`<code/>`\n\n```xml\n<example/>\n```\n\n<broken>\n"
	got := output(t, src)
	doc, err := html.Parse(strings.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for _, a := range n.Attr {
			if a.Key == "data-agent-xml" {
				var text func(*html.Node) string
				text = func(x *html.Node) string {
					if x.Type == html.TextNode {
						return x.Data
					}
					var b strings.Builder
					for c := x.FirstChild; c != nil; c = c.NextSibling {
						b.WriteString(text(c))
					}
					return b.String()
				}
				values = append(values, text(n))
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	want := []string{"<ns:root a=\"&amp;\">\n <child><![CDATA[a < b]]></child><!-- ok -->\n</ns:root>", "<a x=\"1\"/>", "<b>two</b>"}
	if len(values) != len(want) {
		t.Fatalf("got %#v\n%s", values, got)
	}
	for i := range want {
		if values[i] != want[i] {
			t.Errorf("got %q want %q", values[i], want[i])
		}
	}
}

func TestMarkdownXMLCallout(t *testing.T) {
	const wrapper = "<spec_meta key=\"value\">\n- **Architecture & scope** uses `<contract>`.\n\n~~~xml\n</spec_meta>\n~~~\n\n### Still inside\n\n```mermaid\nflowchart LR\nA --> B\n```\n</spec_meta>"
	got := output(t, "# Document\n\n"+wrapper+"\n\n## Outside\n")
	article, _, _ := strings.Cut(got, "</article>")
	for _, part := range []string{
		`<div class="xml-callout">`, `<strong>spec meta</strong>`,
		`<strong>Architecture &amp; scope</strong>`, `<code>&lt;contract&gt;</code>`,
		`<h3>Still inside</h3>`, `class="mermaid-source"`,
		`<details class="xml-source"><summary>XML source</summary>`,
		`</details></div>` + "\n" + `<h2 id="outside">Outside</h2>`,
	} {
		if !strings.Contains(article, part) {
			t.Errorf("missing %q", part)
		}
	}
	if strings.Count(article, "data-agent-xml") != 1 {
		t.Fatal("expected a single source node for the callout")
	}
	_, escaped, _ := strings.Cut(article, `<code data-agent-xml>`)
	escaped, _, _ = strings.Cut(escaped, `</code>`)
	tokens := html.NewTokenizer(strings.NewReader(escaped))
	if tokens.Next() != html.TextToken || string(tokens.Text()) != wrapper || tokens.Next() != html.ErrorToken {
		t.Fatalf("callout source did not round-trip: %q", escaped)
	}
}

func TestXMLCloseInUnclosedFence(t *testing.T) {
	got := output(t, "<note>\n\n```xml\n</note>\n")
	if strings.Contains(got, `<div class="xml-callout">`) || codeText(t, got, "xml") != "</note>\n" {
		t.Fatal("a closing tag inside fenced code must stay in the code block")
	}
}

func codeText(t *testing.T, page, language string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, `<code class="language-`+language+`">`)
	if !ok {
		t.Fatalf("no %s code block found", language)
	}
	code, _, _ := strings.Cut(rest, "</code>")
	tokens := html.NewTokenizer(strings.NewReader(code))
	var text strings.Builder
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		if kind == html.TextToken {
			text.Write(tokens.Text())
		}
	}
	return text.String()
}

func TestFencedSyntaxAndInlineHighlight(t *testing.T) {
	const goSource = "package main\n\n// Note\nvar name = \"<script>\"\n"
	source := "# ``Highlighted title``\n\n`` Literal <tag> & `tick` `` then `plain code` and ```triple code```.\n\n" +
		"```go\n" + goSource + "```\n\n```unrecognized-lang\n<b>raw</b>\n```\n\n" +
		"<note>\nUse ``highlight inside``.\n</note>\n"
	got := output(t, source)
	for _, part := range []string{
		`<title>Highlighted title</title>`, `<mark>Literal &lt;tag&gt; &amp; ` + "`tick`</mark>",
		`<code>plain code</code>`, `<code>triple code</code>`, `<mark>highlight inside</mark>`,
		`<span class="syntax-keyword">package</span>`, `<span class="syntax-comment">// Note`,
		`<code class="language-unrecognized-lang">&lt;b&gt;raw&lt;/b&gt;`,
	} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q", part)
		}
	}
	if actual := codeText(t, got, "go"); actual != goSource {
		t.Errorf("highlighted code changed: got %q, want %q", actual, goSource)
	}
}
func TestHeadingsAndMarkdown(t *testing.T) {
	s := output(t, "# Hello *World*\n\n## Same\n\n## Same\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n- [x] Done\n")
	for _, v := range []string{"<title>Hello World</title>", `id="same"`, `id="same-1"`, `href="#same-1"`, "<table>", "checkbox"} {
		if !strings.Contains(s, v) {
			t.Errorf("missing %s", v)
		}
	}
	if strings.Contains(s, "mdToHTMLMermaid") {
		t.Error("unexpected mermaid")
	}
}
func TestCodeCopy(t *testing.T) {
	got := output(t, "# Copy\n\n```go\nfmt.Println(1)\n```\n")
	for _, part := range []string{"const copyIcon", "navigator.clipboard", "document.execCommand", "button.className = 'code-copy'"} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q", part)
		}
	}
}
func TestInputValidation(t *testing.T) {
	for _, s := range [][]byte{{0xff}, {0}} {
		if err := Render(io.Discard, s, Options{}); err == nil {
			t.Fatal("expected error")
		}
	}
}

func TestNormalizationAndDiagramFallback(t *testing.T) {
	s := output(t, "\xef\xbb\xbf# Title\r\n\r\n<x>\r\n  text\r\n</x>\r\n\r\n```MeRmAiD extra\r\nflowchart TD\r\n A-->B\r\n```\r\n")
	for _, part := range []string{"<title>Title</title>", "&lt;x&gt;\n  text\n&lt;/x&gt;", `<details open><summary>Diagram source</summary>`, "flowchart TD\n A--&gt;B\n", "mdToHTMLMermaid"} {
		if !strings.Contains(s, part) {
			t.Errorf("missing %q", part)
		}
	}
}

func TestReservedIDsAndTabInfo(t *testing.T) {
	s := output(t, "# md-to-html-content\n\n# md-to-html-diagram-0\n\n```mermaid\tignored\nflowchart TD\nA-->B\n```\n")
	for _, part := range []string{`id="md-to-html-content-1"`, `id="md-to-html-diagram-0-1"`, `class="mermaid-source"`} {
		if !strings.Contains(s, part) {
			t.Errorf("missing %q", part)
		}
	}
}

func TestExternalMermaidURL(t *testing.T) {
	src := []byte("# Diagram\n\n```mermaid\ngraph TD;\n  A-->B;\n```\n")
	var external bytes.Buffer
	if err := Render(&external, src, Options{MermaidURL: "/assets/mermaid.min.js"}); err != nil {
		t.Fatal(err)
	}
	extHTML := external.String()
	if !strings.Contains(extHTML, `<script src="/assets/mermaid.min.js"></script>`) {
		t.Fatalf("expected external Mermaid script tag")
	}
	if !strings.Contains(extHTML, "script-src") || (!strings.Contains(extHTML, "'self'") && !strings.Contains(extHTML, "&#39;self&#39;")) {
		t.Fatalf("expected 'self' in script-src CSP")
	}
	if len(extHTML) > 200_000 {
		t.Fatalf("expected lightweight HTML with external Mermaid, got %d bytes", len(extHTML))
	}

	var inline bytes.Buffer
	if err := Render(&inline, src, Options{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(inline.String(), `<script src="/assets/mermaid.min.js"></script>`) {
		t.Fatalf("standalone HTML should not reference external Mermaid URL")
	}
	if inline.Len() < 1_000_000 {
		t.Fatalf("expected inline Mermaid bundle in standalone HTML, got %d bytes", inline.Len())
	}
}
