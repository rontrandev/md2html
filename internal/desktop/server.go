package desktop

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rontrandev/md2html/internal/convert"
)

//go:embed assets/index.html assets/app.css assets/app.js
var uiAssets embed.FS

const viewerMermaidURL = "/assets/mermaid.min.js"

// Tab holds metadata for an open Markdown document.
// For file-backed tabs, content is read and rendered on demand to keep memory low.
type Tab struct {
	ID          string
	Path        string
	DefaultName string
	Name        string
	Preview     string
	Source      []byte
	UpdatedAt   time.Time
}

// TabSummary is the JSON representation sent to the sidebar UI.
type TabSummary struct {
	ID          string    `json:"id"`
	Path        string    `json:"path"`
	DefaultName string    `json:"defaultName"`
	Name        string    `json:"name"`
	Preview     string    `json:"preview"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (t *Tab) summary() TabSummary {
	return TabSummary{
		ID:          t.ID,
		Path:        t.Path,
		DefaultName: t.DefaultName,
		Name:        t.Name,
		Preview:     t.Preview,
		UpdatedAt:   t.UpdatedAt,
	}
}

type tabLinks struct {
	byID   map[string]string
	byPath map[string]string
}

// Store manages the open desktop viewer tabs.
type Store struct {
	mu     sync.RWMutex
	tabs   []*Tab
	byID   map[string]*Tab
	byPath map[string]*Tab
	links  map[string]*tabLinks
	active string
}

// NewStore creates an empty tab store.
func NewStore() *Store {
	return &Store{
		byID:   make(map[string]*Tab),
		byPath: make(map[string]*Tab),
		links:  make(map[string]*tabLinks),
	}
}

// ActiveID returns the currently active tab ID.
func (s *Store) ActiveID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.active
}

// SetActive updates the active tab ID if the tab exists.
func (s *Store) SetActive(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[id]; ok {
		s.active = id
	}
}

// List returns summaries for all open tabs in display order.
func (s *Store) List() []TabSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TabSummary, 0, len(s.tabs))
	for _, t := range s.tabs {
		out = append(out, t.summary())
	}
	return out
}

// Get returns a shallow copy of the tab with the given ID.
func (s *Store) Get(id string) (*Tab, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.byID[id]
	if !ok {
		return nil, false
	}
	cp := *t
	return &cp, true
}

// OpenFile reads a Markdown file from disk, validates it, and adds or refreshes its tab metadata.
func (s *Store) OpenFile(path string) (*Tab, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, err
	}

	baseName := filepath.Base(resolved)
	stem := strings.TrimSuffix(baseName, filepath.Ext(baseName))
	if err := convert.Render(io.Discard, data, convert.Options{
		FallbackTitle: stem,
		MermaidURL:    viewerMermaidURL,
	}); err != nil {
		return nil, err
	}
	preview := extractPreview(data)
	now := time.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.byPath[resolved]; ok {
		existing.Source = nil
		existing.Preview = preview
		existing.UpdatedAt = now
		s.active = existing.ID
		cp := *existing
		return &cp, nil
	}

	id := rand.Text()
	tab := &Tab{
		ID:          id,
		Path:        resolved,
		DefaultName: baseName,
		Name:        baseName,
		Preview:     preview,
		UpdatedAt:   now,
	}
	s.tabs = append(s.tabs, tab)
	s.byID[id] = tab
	s.byPath[resolved] = tab
	s.active = id
	cp := *tab
	return &cp, nil
}

// OpenContent adds a new tab from in-memory Markdown bytes (used by web drag-and-drop fallback).
func (s *Store) OpenContent(name string, data []byte) (*Tab, error) {
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "untitled.md"
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	if err := convert.Render(io.Discard, data, convert.Options{
		FallbackTitle: stem,
		MermaidURL:    viewerMermaidURL,
	}); err != nil {
		return nil, err
	}
	tab := &Tab{
		ID:          rand.Text(),
		DefaultName: name,
		Name:        name,
		Preview:     extractPreview(data),
		Source:      append([]byte(nil), data...),
		UpdatedAt:   time.Now().UTC(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tabs = append(s.tabs, tab)
	s.byID[tab.ID] = tab
	s.active = tab.ID
	cp := *tab
	return &cp, nil
}

// Rename updates a tab's display name.
func (s *Store) Rename(id, newName string) (*Tab, error) {
	trimmed := strings.TrimSpace(newName)
	if trimmed == "" {
		return nil, errors.New("tab name cannot be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tab, ok := s.byID[id]
	if !ok {
		return nil, errors.New("tab not found")
	}
	tab.Name = trimmed
	tab.UpdatedAt = time.Now().UTC()
	cp := *tab
	return &cp, nil
}

// Reload re-reads a file-backed tab from disk and re-renders it.
func (s *Store) Reload(id string) (*Tab, error) {
	s.mu.RLock()
	tab, ok := s.byID[id]
	if !ok {
		s.mu.RUnlock()
		return nil, errors.New("tab not found")
	}
	path := tab.Path
	s.mu.RUnlock()
	if path == "" {
		return nil, errors.New("tab is not backed by a file")
	}
	return s.OpenFile(path)
}

// OpenLinkedTab opens a linked document as a top-level tab (or activates it if already open).
// When docID is empty, it activates the root tab identified by tabID.
func (s *Store) OpenLinkedTab(tabID, docID string) (*Tab, error) {
	if docID != "" {
		resolved, ok := s.resolveLinkedFile(tabID, docID)
		if !ok {
			return nil, errors.New("linked document not found")
		}
		return s.OpenFile(resolved)
	}
	tab, ok := s.Get(tabID)
	if !ok {
		return nil, errors.New("tab not found")
	}
	s.SetActive(tab.ID)
	return tab, nil
}

// Close removes a tab by ID. Returns true if it existed.
func (s *Store) Close(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	tab, ok := s.byID[id]
	if !ok {
		return false
	}
	delete(s.byID, id)
	delete(s.links, id)
	if tab.Path != "" {
		delete(s.byPath, tab.Path)
	}
	for i, item := range s.tabs {
		if item.ID == id {
			s.tabs = append(s.tabs[:i], s.tabs[i+1:]...)
			if s.active == id {
				switch {
				case len(s.tabs) == 0:
					s.active = ""
				case i < len(s.tabs):
					s.active = s.tabs[i].ID
				default:
					s.active = s.tabs[len(s.tabs)-1].ID
				}
			}
			break
		}
	}
	return true
}

func isMarkdownExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	default:
		return false
	}
}

func (s *Store) registerLinkedFile(tabID, resolvedPath string) (docID string, isRoot bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tab, ok := s.byID[tabID]
	if !ok {
		return "", false
	}
	if tab.Path != "" && resolvedPath == tab.Path {
		return "", true
	}
	tl := s.links[tabID]
	if tl == nil {
		tl = &tabLinks{
			byID:   make(map[string]string),
			byPath: make(map[string]string),
		}
		s.links[tabID] = tl
	}
	if id, ok := tl.byPath[resolvedPath]; ok {
		return id, false
	}
	id := rand.Text()
	tl.byID[id] = resolvedPath
	tl.byPath[resolvedPath] = id
	return id, false
}

func (s *Store) resolveLinkedFile(tabID, docID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tl := s.links[tabID]
	if tl == nil {
		return "", false
	}
	p, ok := tl.byID[docID]
	return p, ok
}

func (s *Store) makeLinkRewriter(tabID, currentFilePath string) func(string) (string, error) {
	if currentFilePath == "" {
		return nil
	}
	return func(destination string) (string, error) {
		u, err := url.Parse(destination)
		if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") {
			return destination, nil
		}
		if !isMarkdownExt(filepath.Ext(u.Path)) {
			return destination, nil
		}
		target := filepath.Clean(filepath.Join(filepath.Dir(currentFilePath), filepath.FromSlash(u.Path)))
		info, err := os.Stat(target)
		if err != nil || !info.Mode().IsRegular() {
			return destination, nil
		}
		resolved, err := filepath.EvalSymlinks(target)
		if err != nil {
			resolved = target
		}
		docID, isRoot := s.registerLinkedFile(tabID, resolved)
		switch {
		case isRoot:
			u.Path = "/api/tabs/" + url.PathEscape(tabID) + "/html"
		case docID != "":
			u.Path = "/api/tabs/" + url.PathEscape(tabID) + "/linked/" + url.PathEscape(docID)
		default:
			return destination, nil
		}
		u.RawPath = ""
		return u.String(), nil
	}
}

func (s *Store) readTabSource(tab *Tab) ([]byte, error) {
	if tab.Path != "" {
		return os.ReadFile(tab.Path)
	}
	return tab.Source, nil
}

func (s *Store) renderTab(tab *Tab, mermaidURL string, rewriteLinks bool) ([]byte, error) {
	source, err := s.readTabSource(tab)
	if err != nil {
		return nil, err
	}
	opts := convert.Options{
		FallbackTitle: stripMarkdownExt(tab.DefaultName),
		MermaidURL:    mermaidURL,
	}
	if rewriteLinks && tab.Path != "" {
		opts.RewriteLink = s.makeLinkRewriter(tab.ID, tab.Path)
	}
	if tab.Name != tab.DefaultName {
		opts.Title = stripMarkdownExt(tab.Name)
	}
	var buf bytes.Buffer
	if err := convert.Render(&buf, source, opts); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderViewHTML renders a tab on demand for the desktop viewer, referencing the shared Mermaid asset URL.
func (s *Store) RenderViewHTML(id string) ([]byte, error) {
	tab, ok := s.Get(id)
	if !ok {
		return nil, errors.New("tab not found")
	}
	return s.renderTab(tab, viewerMermaidURL, true)
}

// RenderDownloadHTML returns a sanitized .html filename and standalone HTML bytes for download.
func (s *Store) RenderDownloadHTML(id string) (string, []byte, error) {
	tab, ok := s.Get(id)
	if !ok {
		return "", nil, errors.New("tab not found")
	}
	htmlBytes, err := s.renderTab(tab, "", false)
	if err != nil {
		return "", nil, err
	}
	return downloadFilename(tab.Name), htmlBytes, nil
}

// LinkedDocMeta returns the display filename and absolute path of a linked document registered under tabID.
func (s *Store) LinkedDocMeta(tabID, docID string) (name, path string, ok bool) {
	resolved, ok := s.resolveLinkedFile(tabID, docID)
	if !ok {
		return "", "", false
	}
	return filepath.Base(resolved), resolved, true
}

// RenderLinkedViewHTML renders a linked Markdown file on demand for the desktop viewer.
func (s *Store) RenderLinkedViewHTML(tabID, docID string) ([]byte, error) {
	resolved, ok := s.resolveLinkedFile(tabID, docID)
	if !ok {
		return nil, errors.New("linked document not found")
	}
	source, err := os.ReadFile(resolved)
	if err != nil {
		return nil, err
	}
	opts := convert.Options{
		FallbackTitle: stripMarkdownExt(filepath.Base(resolved)),
		MermaidURL:    viewerMermaidURL,
		RewriteLink:   s.makeLinkRewriter(tabID, resolved),
	}
	var buf bytes.Buffer
	if err := convert.Render(&buf, source, opts); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportedPage represents a rendered standalone HTML page within a multi-page export.
type ExportedPage struct {
	RelPath string // slash-separated relative path from the output directory
	HTML    []byte
}

func (s *Store) resolveDownloadSource(tabID, docID string) (filePath, customTitle, downloadName string, err error) {
	if docID != "" {
		resolved, ok := s.resolveLinkedFile(tabID, docID)
		if !ok {
			return "", "", "", errors.New("linked document not found")
		}
		return resolved, "", downloadFilename(filepath.Base(resolved)), nil
	}
	tab, ok := s.Get(tabID)
	if !ok {
		return "", "", "", errors.New("tab not found")
	}
	if tab.Name != tab.DefaultName {
		customTitle = stripMarkdownExt(tab.Name)
	}
	return tab.Path, customTitle, downloadFilename(tab.Name), nil
}

func resolveLocalMarkdownTarget(currentFilePath, destination string) (string, *url.URL, bool) {
	u, err := url.Parse(destination)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") {
		return "", nil, false
	}
	if !isMarkdownExt(filepath.Ext(u.Path)) {
		return "", nil, false
	}
	target := filepath.Clean(filepath.Join(filepath.Dir(currentFilePath), filepath.FromSlash(u.Path)))
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, false
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		resolved = target
	}
	return resolved, u, true
}

// CountLinkedDocs returns the number of distinct reachable local Markdown files
// linked from the given tab or linked document (excluding the starting document itself).
func (s *Store) CountLinkedDocs(tabID, docID string) (int, error) {
	filePath, _, _, err := s.resolveDownloadSource(tabID, docID)
	if err != nil {
		return 0, err
	}
	if filePath == "" {
		return 0, nil
	}
	if resolved, err := filepath.EvalSymlinks(filePath); err == nil {
		filePath = resolved
	}
	queue := []string{filePath}
	visited := map[string]bool{filePath: true}
	for i := 0; i < len(queue); i++ {
		cur := queue[i]
		data, err := os.ReadFile(cur)
		if err != nil {
			continue
		}
		opts := convert.Options{
			FallbackTitle: stripMarkdownExt(filepath.Base(cur)),
			MermaidURL:    viewerMermaidURL,
			RewriteLink: func(destination string) (string, error) {
				target, _, ok := resolveLocalMarkdownTarget(cur, destination)
				if !ok {
					return destination, nil
				}
				if !visited[target] {
					visited[target] = true
					queue = append(queue, target)
				}
				return destination, nil
			},
		}
		_ = convert.Render(io.Discard, data, opts)
	}
	return len(visited) - 1, nil
}

// RenderDownloadBundle renders the starting document and all transitively linked
// local Markdown files as standalone HTML pages with relative .html links.
func (s *Store) RenderDownloadBundle(tabID, docID, rootFilename string) ([]ExportedPage, error) {
	filePath, customTitle, downloadName, err := s.resolveDownloadSource(tabID, docID)
	if err != nil {
		return nil, err
	}
	if filePath == "" {
		name, htmlBytes, err := s.RenderDownloadHTML(tabID)
		if err != nil {
			return nil, err
		}
		if rootFilename != "" {
			name = filepath.Base(rootFilename)
		}
		return []ExportedPage{{RelPath: filepath.ToSlash(name), HTML: htmlBytes}}, nil
	}
	if resolved, err := filepath.EvalSymlinks(filePath); err == nil {
		filePath = resolved
	}
	rootName := downloadName
	if strings.TrimSpace(rootFilename) != "" {
		rootName = filepath.Base(rootFilename)
	}

	type bundlePage struct {
		input   string
		relPath string
		html    []byte
	}
	inputDir := filepath.Dir(filePath)
	pages := []*bundlePage{{input: filePath, relPath: filepath.ToSlash(rootName)}}
	byInput := map[string]*bundlePage{filePath: pages[0]}
	byOutput := map[string]string{filepath.ToSlash(rootName): filePath}

	for i := 0; i < len(pages); i++ {
		page := pages[i]
		data, err := os.ReadFile(page.input)
		if err != nil {
			return nil, err
		}
		opts := convert.Options{
			FallbackTitle: stripMarkdownExt(filepath.Base(page.input)),
		}
		if i == 0 && customTitle != "" {
			opts.Title = customTitle
		}
		opts.RewriteLink = func(destination string) (string, error) {
			target, u, ok := resolveLocalMarkdownTarget(page.input, destination)
			if !ok {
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
				targetRel := filepath.ToSlash(strings.TrimSuffix(rel, filepath.Ext(rel)) + ".html")
				if other, exists := byOutput[targetRel]; exists && other != target {
					return "", fmt.Errorf("inputs %q and %q map to the same output %q", other, target, targetRel)
				}
				next = &bundlePage{input: target, relPath: targetRel}
				pages = append(pages, next)
				byInput[target] = next
				byOutput[targetRel] = target
			}
			rel, err := filepath.Rel(filepath.Dir(filepath.FromSlash(page.relPath)), filepath.FromSlash(next.relPath))
			if err != nil {
				return "", err
			}
			u.Path = filepath.ToSlash(rel)
			u.RawPath = ""
			return u.String(), nil
		}
		var buf bytes.Buffer
		if err := convert.Render(&buf, data, opts); err != nil {
			return nil, fmt.Errorf("%s: %w", page.input, err)
		}
		page.html = buf.Bytes()
	}

	out := make([]ExportedPage, len(pages))
	for i, page := range pages {
		out[i] = ExportedPage{RelPath: page.relPath, HTML: page.html}
	}
	return out, nil
}

func writeFileAtomic(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".md2html-save-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpName, destPath)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// SaveDownloadHTML writes either a single standalone HTML file or the root page
// plus all transitively linked Markdown pages to disk relative to destPath.
func (s *Store) SaveDownloadHTML(tabID, docID, destPath string, includeLinked bool) (int, error) {
	if !includeLinked {
		var (
			htmlBytes []byte
			err       error
		)
		if docID != "" {
			_, htmlBytes, err = s.RenderLinkedDownloadHTML(tabID, docID)
		} else {
			_, htmlBytes, err = s.RenderDownloadHTML(tabID)
		}
		if err != nil {
			return 0, err
		}
		if err := writeFileAtomic(destPath, htmlBytes); err != nil {
			return 0, err
		}
		return 1, nil
	}

	pages, err := s.RenderDownloadBundle(tabID, docID, filepath.Base(destPath))
	if err != nil {
		return 0, err
	}
	outDir := filepath.Dir(destPath)
	for _, page := range pages {
		outPath := filepath.Join(outDir, filepath.FromSlash(page.RelPath))
		if err := writeFileAtomic(outPath, page.HTML); err != nil {
			return 0, err
		}
	}
	return len(pages), nil
}

// RenderLinkedDownloadHTML returns a sanitized .html filename and standalone HTML bytes for a linked document.
func (s *Store) RenderLinkedDownloadHTML(tabID, docID string) (string, []byte, error) {
	resolved, ok := s.resolveLinkedFile(tabID, docID)
	if !ok {
		return "", nil, errors.New("linked document not found")
	}
	source, err := os.ReadFile(resolved)
	if err != nil {
		return "", nil, err
	}
	base := filepath.Base(resolved)
	opts := convert.Options{
		FallbackTitle: stripMarkdownExt(base),
	}
	var buf bytes.Buffer
	if err := convert.Render(&buf, source, opts); err != nil {
		return "", nil, err
	}
	return downloadFilename(base), buf.Bytes(), nil
}

func stripMarkdownExt(name string) string {
	ext := filepath.Ext(name)
	switch strings.ToLower(ext) {
	case ".md", ".markdown", ".mdown", ".mkd", ".html", ".htm":
		return strings.TrimSuffix(name, ext)
	default:
		return name
	}
}

var unsafeFilenameChars = regexp.MustCompile(`[/\\:\x00-\x1f]+`)

func downloadFilename(tabName string) string {
	base := stripMarkdownExt(strings.TrimSpace(tabName))
	base = unsafeFilenameChars.ReplaceAllString(base, "-")
	base = strings.Trim(base, " .-")
	if base == "" {
		base = "document"
	}
	return base + ".html"
}

var (
	reCodeFence  = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")
	reImage      = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reLink       = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	reInlineCode = regexp.MustCompile("`([^`]+)`")
	reMDMarkers  = regexp.MustCompile(`(^|\s)(#{1,6}\s+|>\s*|[-*+]\s+\[[ xX]\]\s+|[-*+]\s+|\d+\.\s+)`)
	reFormatting = regexp.MustCompile(`[*_~]+`)
	reSpaces     = regexp.MustCompile(`\s+`)
)

func extractPreview(data []byte) string {
	text := string(data)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.HasPrefix(text, "---\n") {
		if end := strings.Index(text[4:], "\n---"); end >= 0 {
			rest := text[4+end+4:]
			if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
				text = rest[nl+1:]
			} else {
				text = ""
			}
		}
	}
	text = reCodeFence.ReplaceAllString(text, " ")
	text = reImage.ReplaceAllString(text, "$1")
	text = reLink.ReplaceAllString(text, "$1")
	text = reInlineCode.ReplaceAllString(text, "$1")

	lines := strings.Split(text, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || line == "---" || line == "***" || line == "___" {
			continue
		}
		if strings.HasPrefix(line, "<") && strings.HasSuffix(line, ">") {
			continue
		}
		line = reMDMarkers.ReplaceAllString(line, "$1")
		line = reFormatting.ReplaceAllString(line, "")
		line = strings.TrimSpace(line)
		if line != "" {
			parts = append(parts, line)
		}
		if len(parts) >= 6 {
			break
		}
	}
	snippet := reSpaces.ReplaceAllString(strings.Join(parts, " "), " ")
	snippet = strings.TrimSpace(snippet)
	const maxRunes = 140
	runes := []rune(snippet)
	if len(runes) > maxRunes {
		snippet = strings.TrimSpace(string(runes[:maxRunes])) + "…"
	}
	return snippet
}

// ServerOptions configures optional desktop server settings.
type ServerOptions struct {
	Version      string
	SettingsPath string
	NativeApp    bool
}

// Server serves the desktop app UI and API over loopback HTTP.
type Server struct {
	Store     *Store
	Settings  *SettingsStore
	Updater   *UpdateService
	Version   string
	NativeApp bool
	host      string
	token     string
	listener  net.Listener
	httpSrv   *http.Server
	indexTpl  *template.Template
}

// NewServer binds a loopback HTTP server and prepares the desktop UI routes.
func NewServer() (*Server, error) {
	return NewServerWithOptions(ServerOptions{})
}

// NewServerWithOptions binds a loopback HTTP server with explicit version, settings, and runtime options.
func NewServerWithOptions(opts ServerOptions) (*Server, error) {
	tpl, err := template.ParseFS(uiAssets, "assets/index.html")
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	version := strings.TrimSpace(opts.Version)
	if version == "" {
		version = "dev"
	}
	s := &Server{
		Store:     NewStore(),
		Settings:  NewSettingsStore(opts.SettingsPath),
		Updater:   NewUpdateService(version, opts.NativeApp),
		Version:   version,
		NativeApp: opts.NativeApp,
		host:      listener.Addr().String(),
		token:     rand.Text(),
		listener:  listener,
		indexTpl:  tpl,
	}
	s.httpSrv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}
	return s, nil
}

// URL returns the loopback base URL for the server.
func (s *Server) URL() string {
	return "http://" + s.host + "/"
}

// Start begins serving HTTP requests in a background goroutine.
func (s *Server) Start() {
	go func() {
		_ = s.httpSrv.Serve(s.listener)
	}()
}

// Close stops the HTTP server.
func (s *Server) Close() error {
	return s.httpSrv.Close()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Host != s.host {
		http.Error(w, "Invalid host", http.StatusForbidden)
		return
	}

	switch r.URL.Path {
	case "/":
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = s.indexTpl.Execute(w, struct {
			Token string
			Theme string
		}{
			Token: s.token,
			Theme: s.Settings.Get().Theme,
		})
		return
	case "/api/settings":
		s.handleSettings(w, r)
		return
	case "/api/update/check":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.validToken(r) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		s.handleUpdateCheck(w)
		return
	case "/api/update/apply":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.validToken(r) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		s.handleUpdateApply(w)
		return
	case "/assets/app.css":
		s.serveAsset(w, r, "assets/app.css", "text/css; charset=utf-8")
		return
	case "/assets/app.js":
		s.serveAsset(w, r, "assets/app.js", "application/javascript; charset=utf-8")
		return
	case viewerMermaidURL:
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		bundle, err := convert.MermaidBundle()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = w.Write(bundle)
		return
	case "/api/tabs":
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{
			"tabs":     s.Store.List(),
			"activeId": s.Store.ActiveID(),
		})
		return
	case "/api/tabs/open":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.validToken(r) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		s.handleOpen(w, r)
		return
	case "/api/tabs/open-link":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.validToken(r) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		s.handleOpenLink(w, r)
		return
	case "/api/tabs/upload":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.validToken(r) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		s.handleUpload(w, r)
		return
	}

	if strings.HasPrefix(r.URL.Path, "/api/tabs/") {
		s.handleTabRoute(w, r)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request, name, contentType string) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := uiAssets.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}

func (s *Server) validToken(r *http.Request) bool {
	got := r.Header.Get("X-Desktop-Token")
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.Settings.Get()
		s.writeJSON(w, http.StatusOK, map[string]any{
			"theme":     cfg.Theme,
			"version":   s.Version,
			"nativeApp": s.NativeApp,
		})
	case http.MethodPatch:
		if !s.validToken(r) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		var body struct {
			Theme string `json:"theme"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		if err := dec.Decode(&body); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		updated, err := s.Settings.SetTheme(body.Theme)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{
			"theme":     updated.Theme,
			"version":   s.Version,
			"nativeApp": s.NativeApp,
		})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter) {
	res, err := s.Updater.Check()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateApply(w http.ResponseWriter) {
	res, err := s.Updater.Apply()
	if err != nil {
		if errors.Is(err, ErrUpdateInProgress) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paths []string `json:"paths"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&body); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	var errs []string
	for _, p := range body.Paths {
		if _, err := s.Store.OpenFile(p); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", filepath.Base(p), err))
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"tabs":     s.Store.List(),
		"activeId": s.Store.ActiveID(),
		"errors":   errs,
	})
}

func (s *Server) handleOpenLink(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TabID string `json:"tabId"`
		DocID string `json:"docId"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := dec.Decode(&body); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if body.TabID == "" {
		http.Error(w, "Missing tabId", http.StatusBadRequest)
		return
	}
	tab, err := s.Store.OpenLinkedTab(body.TabID, body.DocID)
	if err != nil {
		if err.Error() == "linked document not found" || err.Error() == "tab not found" {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"tab":      tab.summary(),
		"tabs":     s.Store.List(),
		"activeId": tab.ID,
	})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 20<<20))
	if err := dec.Decode(&body); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	tab, err := s.Store.OpenContent(body.Name, []byte(body.Content))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"tab":      tab.summary(),
		"tabs":     s.Store.List(),
		"activeId": tab.ID,
	})
}

func (s *Server) handleTabRoute(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/tabs/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	action := ""
	if len(parts) == 2 {
		action = parts[1]
	} else if len(parts) == 3 && parts[1] == "linked" && parts[2] != "" {
		action = parts[1]
	} else if len(parts) > 2 {
		http.NotFound(w, r)
		return
	}

	switch action {
	case "":
		switch r.Method {
		case http.MethodPatch:
			if !s.validToken(r) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			var body struct {
				Name string `json:"name"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
			if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
				http.Error(w, "Invalid request body", http.StatusBadRequest)
				return
			}
			tab, err := s.Store.Rename(id, body.Name)
			if err != nil {
				status := http.StatusBadRequest
				if err.Error() == "tab not found" {
					status = http.StatusNotFound
				}
				http.Error(w, err.Error(), status)
				return
			}
			s.writeJSON(w, http.StatusOK, tab.summary())
		case http.MethodDelete:
			if !s.validToken(r) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			if !s.Store.Close(id) {
				http.NotFound(w, r)
				return
			}
			s.writeJSON(w, http.StatusOK, map[string]any{
				"tabs":     s.Store.List(),
				"activeId": s.Store.ActiveID(),
			})
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	case "reload":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.validToken(r) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		tab, err := s.Store.Reload(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.writeJSON(w, http.StatusOK, tab.summary())
	case "html":
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Query().Get("download-info") == "1" {
			count, err := s.Store.CountLinkedDocs(id, "")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			s.writeJSON(w, http.StatusOK, map[string]int{"linkedCount": count})
			return
		}
		if r.URL.Query().Get("download") == "1" {
			if r.URL.Query().Get("linked") == "1" {
				s.serveDownloadBundleZip(w, r, id, "")
				return
			}
			filename, htmlBytes, err := s.Store.RenderDownloadHTML(id)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
			_, _ = w.Write(htmlBytes)
			return
		}
		htmlBytes, err := s.Store.RenderViewHTML(id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(htmlBytes)
	case "linked":
		if len(parts) != 3 || parts[2] == "" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		docID := parts[2]
		if r.URL.Query().Get("meta") == "1" {
			name, path, ok := s.Store.LinkedDocMeta(id, docID)
			if !ok {
				http.NotFound(w, r)
				return
			}
			s.writeJSON(w, http.StatusOK, map[string]string{
				"id":   docID,
				"name": name,
				"path": path,
			})
			return
		}
		if r.URL.Query().Get("download-info") == "1" {
			count, err := s.Store.CountLinkedDocs(id, docID)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			s.writeJSON(w, http.StatusOK, map[string]int{"linkedCount": count})
			return
		}
		if r.URL.Query().Get("download") == "1" {
			if r.URL.Query().Get("linked") == "1" {
				s.serveDownloadBundleZip(w, r, id, docID)
				return
			}
			filename, htmlBytes, err := s.Store.RenderLinkedDownloadHTML(id, docID)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
			_, _ = w.Write(htmlBytes)
			return
		}
		htmlBytes, err := s.Store.RenderLinkedViewHTML(id, docID)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(htmlBytes)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveDownloadBundleZip(w http.ResponseWriter, r *http.Request, tabID, docID string) {
	_, _, rootFilename, err := s.Store.resolveDownloadSource(tabID, docID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pages, err := s.Store.RenderDownloadBundle(tabID, docID, rootFilename)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, page := range pages {
		fw, err := zw.Create(page.RelPath)
		if err != nil {
			_ = zw.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if _, err := fw.Write(page.HTML); err != nil {
			_ = zw.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if err := zw.Close(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stem := strings.TrimSuffix(rootFilename, filepath.Ext(rootFilename))
	if stem == "" {
		stem = "document"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", stem+".zip"))
	_, _ = w.Write(buf.Bytes())
}
