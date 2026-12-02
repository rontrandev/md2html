package convert

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	taskast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type taskEditor struct {
	Token, Revision string
	offsets         map[int]struct{}
}

// RenderEditable returns the byte offsets of rendered tasks in the original file.
func RenderEditable(dst io.Writer, source []byte, opts Options, token, revision string) (map[int]struct{}, error) {
	editor := &taskEditor{Token: token, Revision: revision, offsets: make(map[int]struct{})}
	return editor.offsets, render(dst, source, opts, editor)
}

// Normalize for Goldmark and retain each byte's original position in edit mode.
func normalizeMarkdown(source []byte, edit bool) ([]byte, []int) {
	bom := len(source) - len(bytes.TrimPrefix(source, []byte("\xef\xbb\xbf")))
	if !edit {
		source = bytes.ReplaceAll(source[bom:], []byte("\r\n"), []byte("\n"))
		return bytes.ReplaceAll(source, []byte("\r"), []byte("\n")), nil
	}
	normalized := make([]byte, 0, len(source)-bom)
	positions := make([]int, 0, len(source)-bom)
	for i := bom; i < len(source); i++ {
		value := source[i]
		positions = append(positions, i)
		if value == '\r' {
			value = '\n'
			if i+1 < len(source) && source[i+1] == '\n' {
				i++
			}
		}
		normalized = append(normalized, value)
	}
	return normalized, positions
}

type sourceTask struct {
	*taskast.TaskCheckBox
	offset, rawOffset, xmlOffset int
}

var sourceTaskKind = ast.NewNodeKind("SourceTask")

func (*sourceTask) Kind() ast.NodeKind { return sourceTaskKind }

type sourceTaskParser struct{}

func (sourceTaskParser) Trigger() []byte { return []byte{'['} }

func (sourceTaskParser) Parse(parent ast.Node, reader text.Reader, context parser.Context) ast.Node {
	_, segment := reader.PeekLine()
	node := extension.NewTaskCheckBoxParser().Parse(parent, reader, context)
	if task, ok := node.(*taskast.TaskCheckBox); ok {
		return &sourceTask{TaskCheckBox: task, offset: segment.Start + 1, rawOffset: -1, xmlOffset: -1}
	}
	return node
}

func renderSourceTask(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	task := node.(*sourceTask)
	w.WriteString(`<input disabled type="checkbox"`)
	if task.IsChecked {
		w.WriteString(` checked`)
	}
	if task.rawOffset >= 0 {
		label := headingText(task.Parent(), source)
		if label == "" {
			label = "Task"
		}
		fmt.Fprintf(w, ` data-task-offset="%d" aria-label="%s"`, task.rawOffset, html.EscapeString(label))
		if task.xmlOffset >= 0 {
			fmt.Fprintf(w, ` data-xml-offset="%d"`, task.xmlOffset)
		}
	}
	w.WriteString(`> `)
	return ast.WalkContinue, nil
}

func utf16Length(source []byte) int {
	count := 0
	for len(source) > 0 {
		r, width := utf8.DecodeRune(source)
		count++
		if r > 0xffff {
			count++
		}
		source = source[width:]
	}
	return count
}
