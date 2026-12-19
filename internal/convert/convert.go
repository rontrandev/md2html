package convert

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"html"
	"html/template"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

//go:embed assets/*
var assets embed.FS

type Options struct {
	Title, FallbackTitle string
	MermaidURL           string
	RewriteLink          func(string) (string, error)
}

// MermaidBundle returns the embedded Mermaid JavaScript bundle.
func MermaidBundle() ([]byte, error) {
	return assets.ReadFile("assets/mermaid.min.js")
}
type fragment struct {
	ast.BaseBlock
	start, end int
	root       string
	body       []byte
	bodyStart  int
	document   ast.Node
}

var fragmentKind = ast.NewNodeKind("XMLBlock")

func (n *fragment) Kind() ast.NodeKind            { return fragmentKind }
func (n *fragment) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

type inlineXML struct {
	ast.BaseInline
	start, end int
}

var inlineKind = ast.NewNodeKind("XMLInline")

func (n *inlineXML) Kind() ast.NodeKind            { return inlineKind }
func (n *inlineXML) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// xmlFragment preserves the original spelling while using the strict XML tokenizer.
func xmlFragment(src []byte) (int, string, bool) {
	if len(src) < 3 || src[0] != '<' || src[1] == '!' || src[1] == '?' || src[1] == '/' {
		return 0, "", false
	}
	d := xml.NewDecoder(bytes.NewReader(src))
	d.Strict = true
	depth := 0
	root := ""
	names := []xml.Name{}
	for {
		tok, err := d.RawToken()
		if err != nil {
			return 0, "", false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				root = t.Name.Local
				if t.Name.Space != "" {
					root = t.Name.Space + ":" + root
				}
			}
			names = append(names, t.Name)
			depth++
		case xml.EndElement:
			if depth == 0 || names[len(names)-1] != t.Name {
				return 0, "", false
			}
			names = names[:len(names)-1]
			depth--
			if depth == 0 {
				return int(d.InputOffset()), root, true
			}
		case xml.Directive, xml.ProcInst:
			return 0, "", false
		case xml.CharData:
			if depth == 0 {
				return 0, "", false
			}
		case xml.Comment:
			if depth == 0 {
				return 0, "", false
			}
		}
	}
}

type blockParser struct{}

func (blockParser) Trigger() []byte { return []byte{'<'} }

// Opening and closing lines delimit a Markdown body. Only the opening tag
// itself needs to be XML, since Markdown may use & and < as literal text.
func wrapperName(line []byte) string {
	line = bytes.TrimSpace(line)
	if len(line) < 3 || line[0] != '<' || line[len(line)-1] != '>' || bytes.HasSuffix(line, []byte("/>")) {
		return ""
	}
	d := xml.NewDecoder(bytes.NewReader(line))
	token, err := d.RawToken()
	start, ok := token.(xml.StartElement)
	if err != nil || !ok || int(d.InputOffset()) != len(line) {
		return ""
	}
	if start.Name.Space != "" {
		return start.Name.Space + ":" + start.Name.Local
	}
	return start.Name.Local
}

func fenceMarker(line []byte) (byte, int) {
	if len(line) == 0 || (line[0] != '`' && line[0] != '~') {
		return 0, 0
	}
	marker := line[0]
	count := 1
	for count < len(line) && line[count] == marker {
		count++
	}
	return marker, count
}

func isWrapperClose(line, closingPrefix []byte) bool {
	rest, ok := bytes.CutPrefix(line, closingPrefix)
	return ok && bytes.Equal(bytes.TrimLeft(rest, " \t"), []byte{'>'})
}

func wrapperEnd(source []byte, bodyStart int, root string) (int, int, bool) {
	closingPrefix := []byte("</" + root)
	depth := 1
	var marker byte
	var length int
	for offset := bodyStart; offset < len(source); {
		line, _, _ := bytes.Cut(source[offset:], []byte{'\n'})
		next := offset + len(line) + 1
		trimmed := bytes.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if indent <= 3 {
			mark, count := fenceMarker(trimmed)
			switch {
			case marker != 0:
				if mark == marker && count >= length && len(bytes.TrimSpace(trimmed[count:])) == 0 {
					marker = 0
				}
			case count >= 3 && (mark == '~' || !bytes.ContainsRune(trimmed[count:], '`')):
				marker, length = mark, count
			case isWrapperClose(bytes.TrimRight(trimmed, " \t"), closingPrefix):
				depth--
				if depth == 0 {
					return offset, offset + len(bytes.TrimRight(line, " \t")), true
				}
			case len(trimmed) > 0 && trimmed[0] == '<' && wrapperName(trimmed) == root:
				depth++
			}
		}
		offset = next
	}
	return 0, 0, false
}

func xmlBody(source []byte) []byte {
	decoder := xml.NewDecoder(bytes.NewReader(source))
	var body bytes.Buffer
	for {
		token, err := decoder.RawToken()
		if err != nil {
			return body.Bytes()
		}
		if text, ok := token.(xml.CharData); ok {
			body.WriteString(html.EscapeString(string(text)))
		}
	}
}

func (blockParser) Open(parent ast.Node, r text.Reader, pc parser.Context) (ast.Node, parser.State) {
	if parent.Kind() != ast.KindDocument {
		return nil, parser.NoChildren
	}
	line, seg := r.PeekLine()
	pos := pc.BlockOffset()
	if pos < 0 || pos > 3 || pos >= len(line) || line[pos] != '<' {
		return nil, parser.NoChildren
	}
	start := seg.Start + pos
	src := r.Source()
	wrapper := wrapperName(line[pos:])
	if wrapper != "" {
		if closeStart, end, ok := wrapperEnd(src, seg.Stop, wrapper); ok {
			return &fragment{start: start, end: end, root: wrapper, body: src[seg.Stop:closeStart], bodyStart: seg.Stop}, parser.NoChildren
		}
	}
	n, root, ok := xmlFragment(src[start:])
	if !ok {
		return nil, parser.NoChildren
	}
	end := start + n
	if wrapper != "" {
		// A standalone close belongs to the wrapper grammar. In particular,
		// an XML-looking close inside an unclosed Markdown fence is code.
		lastLine := bytes.LastIndexByte(src[start:end], '\n') + start + 1
		if isWrapperClose(bytes.TrimSpace(src[lastLine:end]), []byte("</"+wrapper)) {
			return nil, parser.NoChildren
		}
	}
	rest := src[end:]
	if i := bytes.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, parser.NoChildren
	}
	return &fragment{start: start, end: end, root: root, body: xmlBody(src[start:end]), bodyStart: -1}, parser.NoChildren
}
func (blockParser) Continue(n ast.Node, r text.Reader, pc parser.Context) parser.State {
	_, seg := r.PeekLine()
	if seg.Start >= n.(*fragment).end {
		return parser.Close
	}
	return parser.Continue | parser.NoChildren
}
func (blockParser) Close(ast.Node, text.Reader, parser.Context) {}
func (blockParser) CanInterruptParagraph() bool                 { return true }
func (blockParser) CanAcceptIndentedLine() bool                 { return false }

type inlineParser struct{}

func (inlineParser) Trigger() []byte { return []byte{'<'} }
func (inlineParser) Parse(parent ast.Node, r text.Reader, pc parser.Context) ast.Node {
	line, seg := r.PeekLine()
	n, _, ok := xmlFragment(line)
	if !ok {
		return nil
	}
	r.Advance(n)
	return &inlineXML{start: seg.Start, end: seg.Start + n}
}

func fenceLanguage(f *ast.FencedCodeBlock, source []byte) string {
	if f.Info == nil {
		return ""
	}
	fields := strings.Fields(string(f.Info.Segment.Value(source)))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

type nodeRenderer struct {
	diagrams *bool
	body     renderer.Renderer
}

func (n nodeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(fragmentKind, n.block)
	reg.Register(inlineKind, n.inline)
	reg.Register(highlightKind, renderHighlight)
	reg.Register(sourceTaskKind, renderSourceTask)
	reg.Register(ast.KindFencedCodeBlock, n.fence)
}
func (n nodeRenderer) block(w util.BufWriter, src []byte, node ast.Node, enter bool) (ast.WalkStatus, error) {
	if enter {
		f := node.(*fragment)
		label := strings.NewReplacer("_", " ", "-", " ").Replace(f.root)
		fmt.Fprintf(w, "<div class=\"xml-callout\"><header class=\"xml-heading\"><span class=\"xml-icon\" aria-hidden=\"true\">i</span><strong>%s</strong></header>\n", html.EscapeString(label))
		if f.document != nil && f.document.HasChildren() {
			fmt.Fprint(w, `<div class="xml-body">`)
			if err := n.body.Render(w, f.body, f.document); err != nil {
				return ast.WalkStop, err
			}
			fmt.Fprint(w, "</div>\n")
		}
		fmt.Fprintf(w, "<details class=\"xml-source\"><summary>XML source</summary><pre><code data-agent-xml>%s</code></pre></details></div>\n", html.EscapeString(string(src[f.start:f.end])))
	}
	return ast.WalkSkipChildren, nil
}
func (n nodeRenderer) inline(w util.BufWriter, src []byte, node ast.Node, enter bool) (ast.WalkStatus, error) {
	if enter {
		f := node.(*inlineXML)
		fmt.Fprintf(w, "<code data-agent-xml>%s</code>", html.EscapeString(string(src[f.start:f.end])))
	}
	return ast.WalkSkipChildren, nil
}
func (n nodeRenderer) fence(w util.BufWriter, src []byte, node ast.Node, enter bool) (ast.WalkStatus, error) {
	if !enter {
		return ast.WalkContinue, nil
	}
	f := node.(*ast.FencedCodeBlock)
	lang := fenceLanguage(f, src)
	var b bytes.Buffer
	for i := 0; i < f.Lines().Len(); i++ {
		s := f.Lines().At(i)
		b.Write(s.Value(src))
	}
	if strings.EqualFold(lang, "mermaid") {
		*n.diagrams = true
		w.WriteString(`<figure class="diagram">
<div class="diagram-tools" role="group" aria-label="Diagram zoom" hidden>
<span class="diagram-help">Drag to pan · Ctrl/⌘ + scroll to zoom</span>
<button type="button" data-zoom="out" aria-label="Zoom out">−</button>
<output aria-live="polite">100%</output>
<button type="button" data-zoom="in" aria-label="Zoom in">+</button>
<button type="button" data-zoom="fit">Fit</button>
</div>
<div class="diagram-output"></div>
<p class="diagram-status" role="status" hidden></p>
`)
		fmt.Fprintf(w, "<details open><summary>Diagram source</summary><pre><code class=\"mermaid-source\">%s</code></pre></details></figure>\n", html.EscapeString(b.String()))
	} else {
		class := ""
		if lang != "" {
			class = " class=\"language-" + html.EscapeString(lang) + "\""
		}
		fmt.Fprintf(w, "<pre><code%s>%s</code></pre>\n", class, syntaxHTML(lang, b.String()))
	}
	return ast.WalkSkipChildren, nil
}

type entry struct {
	ID, Label string
	Level     int
}

var punctuation = regexp.MustCompile(`[^\pL\pN_\- ]+`)

func headingText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.Text:
			b.Write(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(t.Segment.Value(src)))))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(t.Value)
		case *ast.AutoLink:
			b.Write(t.Label(src))
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}
func slug(s string) string {
	s = strings.ToLower(s)
	s = punctuation.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, " ", "-")
	if strings.Trim(s, "-") == "" {
		return "section"
	}
	return s
}
func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
}
func Render(dst io.Writer, source []byte, opts Options) error {
	return render(dst, source, opts, nil)
}

func render(dst io.Writer, source []byte, opts Options, editor *taskEditor) error {
	if !utf8.Valid(source) {
		return fmt.Errorf("input is not valid UTF-8")
	}
	if bytes.IndexByte(source, 0) >= 0 {
		return fmt.Errorf("input contains a NUL byte")
	}
	source, positions := normalizeMarkdown(source, editor != nil)
	fm, bodyStart, err := parseFrontMatter(source)
	if err != nil {
		return err
	}
	source = source[bodyStart:]
	if positions != nil {
		positions = positions[bodyStart:]
	}
	diagrams := false
	mark := util.Prioritized(highlightParser{}, 90)
	inlines := []util.PrioritizedValue{mark}
	if editor != nil {
		inlines = append(inlines, util.Prioritized(sourceTaskParser{}, -1))
	}
	body := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithInlineParsers(inlines...)), goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(nodeRenderer{diagrams: &diagrams}, 50))))
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithBlockParsers(util.Prioritized(blockParser{}, 50)), parser.WithInlineParsers(append(inlines, util.Prioritized(inlineParser{}, 50))...)), goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(nodeRenderer{diagrams: &diagrams, body: body.Renderer()}, 50))))
	doc := md.Parser().Parse(text.NewReader(source))
	entries := []entry{}
	used := map[string]bool{"md-to-html-content": true}
	diagramCount := 0
	var linkErr error
	var scan func(ast.Node, []byte, int, int)
	scan = func(document ast.Node, input []byte, base, fragmentStart int) {
		lastOffset, xmlOffset := fragmentStart, 0
		_ = ast.Walk(document, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch block := n.(type) {
			case *ast.Link:
				if opts.RewriteLink != nil && linkErr == nil {
					var destination string
					destination, linkErr = opts.RewriteLink(string(block.Destination))
					if linkErr == nil {
						block.Destination = []byte(destination)
					}
				}
			case *fragment:
				block.document = body.Parser().Parse(text.NewReader(block.body))
				scan(block.document, block.body, block.bodyStart, block.start)
			case *sourceTask:
				if base >= 0 {
					offset := base + block.offset
					if offset > 0 && offset+1 < len(positions) && source[offset-1] == '[' && source[offset+1] == ']' {
						block.rawOffset = positions[offset]
						editor.offsets[block.rawOffset] = struct{}{}
						if fragmentStart >= 0 {
							xmlOffset += utf16Length(source[lastOffset:offset])
							block.xmlOffset, lastOffset = xmlOffset, offset
						}
					}
				}
			case *ast.FencedCodeBlock:
				if strings.EqualFold(fenceLanguage(block, input), "mermaid") {
					used[fmt.Sprintf("md-to-html-diagram-%d", diagramCount)] = true
					diagramCount++
				}
			}
			return ast.WalkContinue, nil
		})
	}
	scan(doc, source, 0, -1)
	if linkErr != nil {
		return linkErr
	}
	firstTitle := ""
	firstTitleSeen := false
	_ = ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		if h, ok := n.(*ast.Heading); ok {
			label := headingText(h, source)
			if h.Level == 1 && !firstTitleSeen {
				firstTitle = label
				firstTitleSeen = true
			}
			base := slug(label)
			id := base
			for i := 1; used[id]; i++ {
				id = fmt.Sprintf("%s-%d", base, i)
			}
			used[id] = true
			h.SetAttributeString("id", []byte(id))
			if label == "" {
				label = "Section"
			}
			entries = append(entries, entry{id, label, h.Level})
		}
		return ast.WalkContinue, nil
	})
	var article bytes.Buffer
	if err := md.Renderer().Render(&article, source, doc); err != nil {
		return err
	}
	title := opts.Title
	if title == "" {
		title = fm.title
	}
	if title == "" {
		title = firstTitle
	}
	if title == "" {
		title = opts.FallbackTitle
	}
	if title == "" {
		title = "Document"
	}
	if len(entries) < 2 {
		entries = nil
	}
	css, _ := assets.ReadFile("assets/style.css")
	theme, _ := assets.ReadFile("assets/theme.js")
	codeCopy, _ := assets.ReadFile("assets/code-copy.js")
	var page, bundle []byte
	if diagrams {
		page, _ = assets.ReadFile("assets/page.js")
		if opts.MermaidURL == "" {
			bundle, _ = assets.ReadFile("assets/mermaid.min.js")
		}
	}
	csp := "default-src 'none'; img-src data: https: http: file:; style-src 'unsafe-inline'; script-src " + hash(string(theme)) + " " + hash(string(codeCopy))
	if diagrams {
		if opts.MermaidURL != "" {
			csp += " 'self' " + hash(string(page))
		} else {
			csp += " " + hash(string(bundle)) + " " + hash(string(page))
		}
	}
	var tasks []byte
	if editor != nil {
		tasks, _ = assets.ReadFile("assets/tasks.js")
		csp += " " + hash(string(tasks)) + "; connect-src 'self'"
	} else {
		csp += "; connect-src 'none'"
	}
	csp += "; object-src 'none'; frame-src 'none'; base-uri 'none'; form-action 'none'"
	tpl, err := template.ParseFS(assets, "assets/page.html")
	if err != nil {
		return err
	}
	return tpl.Execute(dst, struct {
		Title, CSP            string
		MermaidURL            string
		CSS                   template.CSS
		FrontMatter, Article  template.HTML
		Entries               []entry
		Diagrams              bool
		Editor                *taskEditor
		Theme, Bundle, Script template.JS
		CodeCopy, Tasks       template.JS
	}{title, csp, opts.MermaidURL, template.CSS(css), fm.html, template.HTML(article.String()), entries, diagrams, editor, template.JS(theme), template.JS(bundle), template.JS(page), template.JS(codeCopy), template.JS(tasks)})
}
