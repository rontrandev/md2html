package desktop

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreOpenRenameReloadClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	content := "---\ntitle: Spec Doc\nauthor: AI\n---\n\n# Architecture Overview\n\nThis is a **sample** document with [a link](https://example.com) and `inline code`.\n\n```go\nfmt.Println(\"ignored\")\n```\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	store := NewStore()
	tab, err := store.OpenFile(path)
	if err != nil {
		t.Fatalf("OpenFile failed: %v", err)
	}
	if tab.Source != nil {
		t.Fatalf("expected file-backed tab not to retain Source bytes in memory")
	}
	if tab.Name != "notes.md" || tab.DefaultName != "notes.md" {
		t.Fatalf("unexpected names: %q / %q", tab.Name, tab.DefaultName)
	}
	if strings.Contains(tab.Preview, "author:") || strings.Contains(tab.Preview, "fmt.Println") {
		t.Fatalf("preview leaked frontmatter or code fence: %q", tab.Preview)
	}
	if !strings.Contains(tab.Preview, "Architecture Overview") || !strings.Contains(tab.Preview, "sample") {
		t.Fatalf("unexpected preview: %q", tab.Preview)
	}

	// Opening same file again refreshes in place rather than duplicating.
	updated := "# Updated Title\n\nNew content here.\n\n```mermaid\ngraph TD;\n  A-->B;\n```\n"
	if err := os.WriteFile(path, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	tab2, err := store.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if tab2.ID != tab.ID || len(store.List()) != 1 {
		t.Fatalf("expected in-place refresh, got %d tabs", len(store.List()))
	}
	viewHTML, err := store.RenderViewHTML(tab2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(viewHTML, []byte("Updated Title")) || !bytes.Contains(viewHTML, []byte(`<script src="/assets/mermaid.min.js"></script>`)) {
		t.Fatalf("expected refreshed view HTML with external Mermaid script")
	}
	if len(viewHTML) > 200_000 {
		t.Fatalf("expected lightweight view HTML, got %d bytes", len(viewHTML))
	}

	// Rename validation
	if _, err := store.Rename(tab.ID, "   "); err == nil {
		t.Fatal("expected error for empty rename")
	}
	renamed, err := store.Rename(tab.ID, "Release Notes/v2: Draft")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Name != "Release Notes/v2: Draft" {
		t.Fatalf("unexpected renamed tab name: %q", renamed.Name)
	}

	filename, htmlBytes, err := store.RenderDownloadHTML(tab.ID)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "Release Notes-v2- Draft.html" {
		t.Fatalf("unexpected sanitized download filename: %q", filename)
	}
	if !bytes.Contains(htmlBytes, []byte("<title>Release Notes/v2: Draft</title>")) {
		t.Fatalf("expected custom title in downloaded HTML")
	}
	if bytes.Contains(htmlBytes, []byte(`<script src="/assets/mermaid.min.js"></script>`)) || len(htmlBytes) < 1_000_000 {
		t.Fatalf("expected standalone downloaded HTML to inline Mermaid bundle, got %d bytes", len(htmlBytes))
	}

	// Reload keeps custom name
	reloaded, err := store.Reload(tab.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Name != "Release Notes/v2: Draft" {
		t.Fatalf("reload dropped custom name: %q", reloaded.Name)
	}

	if !store.Close(tab.ID) {
		t.Fatal("expected Close to return true")
	}
	if store.Close(tab.ID) {
		t.Fatal("expected second Close to return false")
	}
	if len(store.List()) != 0 || store.ActiveID() != "" {
		t.Fatalf("expected empty store after close")
	}
}

func TestServerSecurityAndAPI(t *testing.T) {
	srv, err := NewServer()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Invalid Host rejected.
	req := httptest.NewRequest(http.MethodGet, srv.URL()+"api/tabs", nil)
	req.Host = "evil.example"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid host, got %d", rec.Code)
	}

	// Missing token rejected on mutating endpoint.
	req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/tabs/upload", strings.NewReader(`{"name":"a.md","content":"# Hi"}`))
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing token, got %d", rec.Code)
	}

	// Valid upload + patch + download + delete flow.
	req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/tabs/upload", strings.NewReader(`{"name":"a.md","content":"# Hello"}`))
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload failed: %d %s", rec.Code, rec.Body.String())
	}
	var uploaded struct {
		ActiveID string       `json:"activeId"`
		Tabs     []TabSummary `json:"tabs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	if uploaded.ActiveID == "" || len(uploaded.Tabs) != 1 {
		t.Fatalf("unexpected upload response: %+v", uploaded)
	}

	// Download endpoint returns attachment header.
	req = httptest.NewRequest(http.MethodGet, srv.URL()+"api/tabs/"+uploaded.ActiveID+"/html?download=1", nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="a.html"`) {
		t.Fatalf("unexpected download response: %d %v", rec.Code, rec.Header())
	}

	// Patch rename
	req = httptest.NewRequest(http.MethodPatch, srv.URL()+"api/tabs/"+uploaded.ActiveID, strings.NewReader(`{"name":"Custom"}`))
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"Custom"`) {
		t.Fatalf("unexpected patch response: %d %s", rec.Code, rec.Body.String())
	}

	// Delete
	req = httptest.NewRequest(http.MethodDelete, srv.URL()+"api/tabs/"+uploaded.ActiveID, nil)
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected delete response: %d %s", rec.Code, rec.Body.String())
	}

	// Shared Mermaid asset is served with immutable cache header.
	req = httptest.NewRequest(http.MethodGet, srv.URL()+"assets/mermaid.min.js", nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("unexpected mermaid asset response: %d %v", rec.Code, rec.Header())
	}
}
