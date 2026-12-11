package cmd

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/rontrandev/md2html/internal/convert"
)

type exportPage struct {
	input, output string
	data          []byte
	info          os.FileInfo
	html          []byte
}

// exportDocuments discovers the graph before publishing, so conflicts and render
// errors do not leave a partially exported set of pages.
func exportDocuments(input, output, title string, force bool) error {
	input, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return err
	}
	inputDir, outputDir := filepath.Dir(input), filepath.Dir(output)
	pages := []*exportPage{{input: input, output: output}}
	byInput := map[string]*exportPage{input: pages[0]}
	byOutput := map[string]string{output: input}
	for i := 0; i < len(pages); i++ {
		page := pages[i]
		page.info, err = os.Stat(page.input)
		if err != nil {
			return err
		}
		if !page.info.Mode().IsRegular() {
			return fmt.Errorf("input must be a regular file: %s", page.input)
		}
		page.data, err = os.ReadFile(page.input)
		if err != nil {
			return err
		}
		opts := convert.Options{FallbackTitle: strings.TrimSuffix(filepath.Base(page.input), filepath.Ext(page.input))}
		if i == 0 {
			opts.Title = title
		}
		opts.RewriteLink = func(destination string) (string, error) {
			u, err := url.Parse(destination)
			if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") {
				return destination, nil
			}
			ext := filepath.Ext(u.Path)
			if !strings.EqualFold(ext, ".md") && !strings.EqualFold(ext, ".markdown") {
				return destination, nil
			}
			target := filepath.Clean(filepath.Join(filepath.Dir(page.input), filepath.FromSlash(u.Path)))
			info, err := os.Stat(target)
			if os.IsNotExist(err) {
				return destination, nil
			}
			if err != nil {
				return "", err
			}
			if !info.Mode().IsRegular() {
				return destination, nil
			}
			next := byInput[target]
			if next == nil {
				rel, err := filepath.Rel(inputDir, target)
				if err != nil {
					return "", err
				}
				if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					rel = filepath.Join("_external", strings.TrimLeft(strings.TrimPrefix(target, filepath.VolumeName(target)), string(filepath.Separator)))
				}
				targetOut := filepath.Join(outputDir, strings.TrimSuffix(rel, filepath.Ext(rel))+".html")
				if other, exists := byOutput[targetOut]; exists && other != target {
					return "", fmt.Errorf("inputs %q and %q map to the same output %q", other, target, targetOut)
				}
				next = &exportPage{input: target, output: targetOut}
				pages = append(pages, next)
				byInput[target] = next
				byOutput[targetOut] = target
			}
			rel, err := filepath.Rel(filepath.Dir(page.output), next.output)
			if err != nil {
				return "", err
			}
			u.Path = filepath.ToSlash(rel)
			u.RawPath = ""
			return u.String(), nil
		}
		var buf bytes.Buffer
		if err := convert.Render(&buf, page.data, opts); err != nil {
			return fmt.Errorf("%s: %w", page.input, err)
		}
		page.html = buf.Bytes()
	}
	// Check all outputs against all inputs, including hard links.
	for _, page := range pages {
		existing, err := os.Lstat(page.output)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil {
			if !existing.Mode().IsRegular() {
				return fmt.Errorf("output must not be a symlink or non-regular file: %s", page.output)
			}
			for _, source := range pages {
				if os.SameFile(source.info, existing) {
					return fmt.Errorf("output aliases input: %s", page.output)
				}
			}
			if !force {
				return fmt.Errorf("output already exists (use --force to replace it): %s", page.output)
			}
		}
	}
	for _, page := range pages {
		if err := os.MkdirAll(filepath.Dir(page.output), 0755); err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(page.output), ".md-to-html-*")
		if err != nil {
			return err
		}
		name := f.Name()
		_, err = f.Write(page.html)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil && force {
			current, e := os.Lstat(page.output)
			if e == nil {
				if !current.Mode().IsRegular() {
					err = fmt.Errorf("output must be a regular file: %s", page.output)
				}
				for _, source := range pages {
					if os.SameFile(source.info, current) {
						err = fmt.Errorf("output aliases input: %s", page.output)
					}
				}
			} else if !os.IsNotExist(e) {
				err = e
			}
			if err == nil {
				err = os.Rename(name, page.output)
			}
		} else if err == nil {
			err = os.Link(name, page.output)
		}
		os.Remove(name)
		if err != nil {
			return err
		}
	}
	return nil
}
