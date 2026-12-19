package desktop

import (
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

// Tab holds a loaded Markdown document and its rendered HTML.
type Tab struct {
	ID          string
	Path        string
	DefaultName string
	Name        string
	Preview     string
	HTML        []byte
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

// Store manages the open desktop viewer tabs.
type Store struct {
	mu     sync.RWMutex
	tabs   []*Tab
	byID   map[string]*Tab
	byPath map[string]*Tab
	active string
}

// NewStore creates an empty tab store.
func NewStore() *Store {
	return &Store{
		byID:   make(map[string]*Tab),
		byPath: make(map[string]*Tab),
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

// OpenFile reads a Markdown file from disk, renders it, and adds or refreshes its tab.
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
	var htmlBuf bytes.Buffer
	if err := convert.Render(&htmlBuf, data, convert.Options{FallbackTitle: stem}); err != nil {
		return nil, err
	}
	preview := extractPreview(data)
	now := time.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.byPath[resolved]; ok {
		existing.Source = append([]byte(nil), data...)
		existing.Preview = preview
		existing.UpdatedAt = now
		if existing.Name != existing.DefaultName {
			if reRendered, err := renderWithTitle(data, existing.Name, stem); err == nil {
				existing.HTML = reRendered
			} else {
				existing.HTML = htmlBuf.Bytes()
			}
		} else {
			existing.HTML = htmlBuf.Bytes()
		}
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
		HTML:        htmlBuf.Bytes(),
		Source:      append([]byte(nil), data...),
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
	var htmlBuf bytes.Buffer
	if err := convert.Render(&htmlBuf, data, convert.Options{FallbackTitle: stem}); err != nil {
		return nil, err
	}
	tab := &Tab{
		ID:          rand.Text(),
		DefaultName: name,
		Name:        name,
		Preview:     extractPreview(data),
		HTML:        htmlBuf.Bytes(),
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

// Close removes a tab by ID. Returns true if it existed.
func (s *Store) Close(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	tab, ok := s.byID[id]
	if !ok {
		return false
	}
	delete(s.byID, id)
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

// RenderDownloadHTML returns a sanitized .html filename and standalone HTML bytes for download.
func (s *Store) RenderDownloadHTML(id string) (string, []byte, error) {
	tab, ok := s.Get(id)
	if !ok {
		return "", nil, errors.New("tab not found")
	}
	filename := downloadFilename(tab.Name)
	if tab.Name != tab.DefaultName && len(tab.Source) > 0 {
		customTitle := stripMarkdownExt(tab.Name)
		fallback := stripMarkdownExt(tab.DefaultName)
		if rendered, err := renderWithTitle(tab.Source, customTitle, fallback); err == nil {
			return filename, rendered, nil
		}
	}
	return filename, append([]byte(nil), tab.HTML...), nil
}

func renderWithTitle(source []byte, title, fallback string) ([]byte, error) {
	var buf bytes.Buffer
	err := convert.Render(&buf, source, convert.Options{
		Title:         title,
		FallbackTitle: fallback,
	})
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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

// Server serves the desktop app UI and API over loopback HTTP.
type Server struct {
	Store    *Store
	host     string
	token    string
	listener net.Listener
	httpSrv  *http.Server
	indexTpl *template.Template
}

// NewServer binds a loopback HTTP server and prepares the desktop UI routes.
func NewServer() (*Server, error) {
	tpl, err := template.ParseFS(uiAssets, "assets/index.html")
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{
		Store:    NewStore(),
		host:     listener.Addr().String(),
		token:    rand.Text(),
		listener: listener,
		indexTpl: tpl,
	}
	s.httpSrv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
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
		_ = s.indexTpl.Execute(w, struct{ Token string }{Token: s.token})
		return
	case "/assets/app.css":
		s.serveAsset(w, r, "assets/app.css", "text/css; charset=utf-8")
		return
	case "/assets/app.js":
		s.serveAsset(w, r, "assets/app.js", "application/javascript; charset=utf-8")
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
		if r.URL.Query().Get("download") == "1" {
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
		tab, ok := s.Store.Get(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(tab.HTML)
	default:
		http.NotFound(w, r)
	}
}
