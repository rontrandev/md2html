package convert

import (
	"bytes"
	"html"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

func syntaxHTML(language, source string) string {
	if language == "" {
		return html.EscapeString(source)
	}
	lexer := lexers.Get(strings.ToLower(language))
	if lexer == nil || strings.EqualFold(language, "text") || strings.EqualFold(language, "plain") {
		return html.EscapeString(source)
	}
	tokens, err := chroma.Coalesce(lexer).Tokenise(nil, source)
	if err != nil {
		return html.EscapeString(source)
	}
	var result strings.Builder
	remaining := source
	for token := tokens(); token != chroma.EOF; token = tokens() {
		var found bool
		remaining, found = strings.CutPrefix(remaining, token.Value)
		if !found {
			return html.EscapeString(source)
		}
		value := html.EscapeString(token.Value)
		if class := syntaxClass(token.Type); class != "" {
			result.WriteString(`<span class="syntax-` + class + `">` + value + `</span>`)
		} else {
			result.WriteString(value)
		}
	}
	if remaining != "" {
		return html.EscapeString(source)
	}
	return result.String()
}

func syntaxClass(token chroma.TokenType) string {
	switch {
	case token.InCategory(chroma.Keyword), token == chroma.NameTag:
		return "keyword"
	case token.InCategory(chroma.Comment):
		return "comment"
	case token.InSubCategory(chroma.LiteralString):
		return "string"
	case token.InSubCategory(chroma.LiteralNumber), token == chroma.NameConstant:
		return "number"
	case token == chroma.NameFunction, token == chroma.NameClass, token == chroma.NameBuiltin, token == chroma.NameAttribute:
		return "name"
	case token.InCategory(chroma.Operator):
		return "operator"
	default:
		return ""
	}
}

type highlightSpan struct{ *ast.CodeSpan }

var highlightKind = ast.NewNodeKind("HighlightSpan")

func (*highlightSpan) Kind() ast.NodeKind { return highlightKind }

type highlightParser struct{}

func (highlightParser) Trigger() []byte { return []byte{'`'} }

func (highlightParser) Parse(parent ast.Node, reader text.Reader, context parser.Context) ast.Node {
	line, _ := reader.PeekLine()
	if !bytes.HasPrefix(line, []byte("``")) || bytes.HasPrefix(line, []byte("```")) {
		return nil
	}
	node := parser.NewCodeSpanParser().Parse(parent, reader, context)
	if span, ok := node.(*ast.CodeSpan); ok {
		return &highlightSpan{span}
	}
	return node
}

func renderHighlight(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		w.WriteString("<mark>")
		for child := node.FirstChild(); child != nil; child = child.NextSibling() {
			segment := child.(*ast.Text).Segment
			value := string(segment.Value(source))
			if trimmed, ok := strings.CutSuffix(value, "\n"); ok {
				value = trimmed + " "
			}
			w.WriteString(html.EscapeString(value))
		}
		w.WriteString("</mark>")
	}
	return ast.WalkSkipChildren, nil
}
