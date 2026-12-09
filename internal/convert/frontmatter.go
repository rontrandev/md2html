package convert

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"strings"

	"gopkg.in/yaml.v3"
)

type frontMatter struct {
	title string
	html  template.HTML
}

func splitFrontMatter(source []byte) (yamlContent []byte, bodyStart int, ok bool) {
	firstEnd := bytes.IndexByte(source, '\n')
	if firstEnd < 0 {
		return nil, 0, false
	}
	if !bytes.Equal(bytes.TrimRight(source[:firstEnd], " \t"), []byte("---")) {
		return nil, 0, false
	}
	for pos := firstEnd + 1; pos < len(source); {
		rel := bytes.IndexByte(source[pos:], '\n')
		var line []byte
		var nextPos int
		if rel >= 0 {
			line = source[pos : pos+rel]
			nextPos = pos + rel + 1
		} else {
			line = source[pos:]
			nextPos = len(source)
		}
		trimmed := bytes.TrimRight(line, " \t")
		if bytes.Equal(trimmed, []byte("---")) || bytes.Equal(trimmed, []byte("...")) {
			return source[firstEnd+1 : pos], nextPos, true
		}
		if rel < 0 {
			break
		}
		pos = nextPos
	}
	return nil, 0, false
}

func parseFrontMatter(source []byte) (frontMatter, int, error) {
	yamlContent, bodyStart, ok := splitFrontMatter(source)
	if !ok {
		return frontMatter{}, 0, nil
	}
	if len(bytes.TrimSpace(yamlContent)) == 0 {
		return frontMatter{}, bodyStart, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(yamlContent, &doc); err != nil {
		return frontMatter{}, 0, fmt.Errorf("invalid YAML front matter: %w", err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return frontMatter{}, bodyStart, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return frontMatter{}, bodyStart, nil
	}
	if root.Kind != yaml.MappingNode {
		return frontMatter{}, 0, fmt.Errorf("invalid YAML front matter: top-level value must be a mapping")
	}
	if len(root.Content) == 0 {
		return frontMatter{}, bodyStart, nil
	}
	active := make(map[*yaml.Node]bool)
	var b strings.Builder
	b.WriteString(`<table class="front-matter" aria-label="Front matter"><tbody>`)
	if err := renderYAMLMappingRows(&b, root, active); err != nil {
		return frontMatter{}, 0, err
	}
	b.WriteString(`</tbody></table>` + "\n")
	return frontMatter{
		title: extractFrontMatterTitle(root),
		html:  template.HTML(b.String()),
	}, bodyStart, nil
}

func resolveAlias(node *yaml.Node, active map[*yaml.Node]bool) (*yaml.Node, func(), error) {
	if node == nil || node.Kind != yaml.AliasNode {
		return node, func() {}, nil
	}
	var pushed []*yaml.Node
	cur := node
	for cur != nil && cur.Kind == yaml.AliasNode {
		if active[cur] {
			return nil, nil, fmt.Errorf("invalid YAML front matter: cyclic alias")
		}
		active[cur] = true
		pushed = append(pushed, cur)
		cur = cur.Alias
	}
	return cur, func() {
		for _, n := range pushed {
			delete(active, n)
		}
	}, nil
}

func extractFrontMatterTitle(root *yaml.Node) string {
	var exactTitle, foldTitle string
	active := make(map[*yaml.Node]bool)
	for i := 0; i+1 < len(root.Content); i += 2 {
		keyNode, valNode := root.Content[i], root.Content[i+1]
		if keyNode.Kind != yaml.ScalarNode {
			continue
		}
		resolved, cleanup, err := resolveAlias(valNode, active)
		if err != nil {
			continue
		}
		if resolved != nil && resolved.Kind == yaml.ScalarNode && resolved.Tag != "!!null" {
			val := strings.TrimSpace(resolved.Value)
			if keyNode.Value == "title" {
				exactTitle = val
			} else if foldTitle == "" && strings.EqualFold(keyNode.Value, "title") {
				foldTitle = val
			}
		}
		cleanup()
	}
	if exactTitle != "" {
		return exactTitle
	}
	return foldTitle
}

func renderYAMLMappingRows(b *strings.Builder, mapping *yaml.Node, active map[*yaml.Node]bool) error {
	if active[mapping] {
		return fmt.Errorf("invalid YAML front matter: cyclic alias")
	}
	active[mapping] = true
	defer delete(active, mapping)

	seen := make(map[string]bool, len(mapping.Content)/2)
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keyNode, valNode := mapping.Content[i], mapping.Content[i+1]
		if keyNode.Kind == yaml.ScalarNode {
			keyID := keyNode.Tag + "\x00" + keyNode.Value
			if seen[keyID] {
				return fmt.Errorf("invalid YAML front matter: duplicate key %q", keyNode.Value)
			}
			seen[keyID] = true
		}
		b.WriteString(`<tr><th scope="row">`)
		if err := renderYAMLNode(b, keyNode, active); err != nil {
			return err
		}
		b.WriteString(`</th><td>`)
		if err := renderYAMLNode(b, valNode, active); err != nil {
			return err
		}
		b.WriteString(`</td></tr>`)
	}
	return nil
}

func renderYAMLNode(b *strings.Builder, node *yaml.Node, active map[*yaml.Node]bool) error {
	resolved, cleanup, err := resolveAlias(node, active)
	if err != nil {
		return err
	}
	defer cleanup()
	if resolved == nil {
		return nil
	}
	switch resolved.Kind {
	case yaml.ScalarNode:
		if resolved.Tag != "!!null" {
			b.WriteString(html.EscapeString(resolved.Value))
		}
	case yaml.SequenceNode:
		if len(resolved.Content) == 0 {
			return nil
		}
		if active[resolved] {
			return fmt.Errorf("invalid YAML front matter: cyclic alias")
		}
		active[resolved] = true
		defer delete(active, resolved)
		b.WriteString(`<ul>`)
		for _, item := range resolved.Content {
			b.WriteString(`<li>`)
			if err := renderYAMLNode(b, item, active); err != nil {
				return err
			}
			b.WriteString(`</li>`)
		}
		b.WriteString(`</ul>`)
	case yaml.MappingNode:
		if len(resolved.Content) == 0 {
			return nil
		}
		b.WriteString(`<table class="front-matter-nested"><tbody>`)
		if err := renderYAMLMappingRows(b, resolved, active); err != nil {
			return err
		}
		b.WriteString(`</tbody></table>`)
	}
	return nil
}
