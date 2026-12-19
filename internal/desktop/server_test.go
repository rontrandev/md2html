package desktop

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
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

func TestLinkedMarkdownDocuments(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subDir, 0700); err != nil {
		t.Fatal(err)
	}
	rootPath := filepath.Join(dir, "root.md")
	childPath := filepath.Join(dir, "child.md")
	nestedPath := filepath.Join(subDir, "nested.md")

	rootMD := strings.Join([]string{
		"# Root Doc",
		"- [Child](child.md)",
		"- [Child Details](child.md#details)",
		"- [Nested](sub/nested.md)",
		"- [Missing](missing.md)",
		"- [External](https://example.com/doc.md)",
	}, "\n")
	childMD := "# Child Doc\n\n## Details\n\nSee [Nested](sub/nested.md) or [Back](root.md).\n"
	nestedMD := "# Nested Doc\n\nBack to [Root](../root.md) and [Child](../child.md).\n"

	for p, content := range map[string]string{
		rootPath:   rootMD,
		childPath:  childMD,
		nestedPath: nestedMD,
	} {
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := NewServer()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	tab, err := srv.Store.OpenFile(rootPath)
	if err != nil {
		t.Fatalf("OpenFile root failed: %v", err)
	}

	// Render root view HTML and verify links are rewritten.
	req := httptest.NewRequest(http.MethodGet, srv.URL()+"api/tabs/"+tab.ID+"/html", nil)
	req.Host = srv.host
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET root html failed: %d %s", rec.Code, rec.Body.String())
	}
	rootHTML := rec.Body.String()

	reChildLink := regexp.MustCompile(`href="(/api/tabs/` + regexp.QuoteMeta(tab.ID) + `/linked/[^"#]+)"`)
	reChildHash := regexp.MustCompile(`href="(/api/tabs/` + regexp.QuoteMeta(tab.ID) + `/linked/[^"#]+)#details"`)

	childMatches := reChildLink.FindAllStringSubmatch(rootHTML, -1)
	if len(childMatches) < 2 {
		t.Fatalf("expected at least 2 rewritten linked URLs in root HTML, got %d:\n%s", len(childMatches), rootHTML)
	}
	childURL := childMatches[0][1]
	nestedURL := childMatches[1][1]

	if !reChildHash.MatchString(rootHTML) {
		t.Fatalf("expected fragment #details to be preserved in rewritten link:\n%s", rootHTML)
	}
	if !strings.Contains(rootHTML, `href="missing.md"`) {
		t.Fatalf("expected missing.md link to remain unchanged")
	}
	if !strings.Contains(rootHTML, `href="https://example.com/doc.md"`) {
		t.Fatalf("expected external link to remain unchanged")
	}

	// Fetch linked child document HTML and verify transitive rewrite + link back to root.
	req = httptest.NewRequest(http.MethodGet, srv.URL()+strings.TrimPrefix(childURL, "/"), nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET child html failed: %d %s", rec.Code, rec.Body.String())
	}
	childHTML := rec.Body.String()
	if !strings.Contains(childHTML, "Child Doc") {
		t.Fatalf("expected child HTML content")
	}
	if !strings.Contains(childHTML, `href="/api/tabs/`+tab.ID+`/html"`) {
		t.Fatalf("expected back-link to root tab html in child HTML:\n%s", childHTML)
	}
	if !strings.Contains(childHTML, `href="`+nestedURL+`"`) {
		t.Fatalf("expected transitive link to nested doc in child HTML:\n%s", childHTML)
	}

	// Fetch nested document HTML and verify ../ links resolve cleanly.
	req = httptest.NewRequest(http.MethodGet, srv.URL()+strings.TrimPrefix(nestedURL, "/"), nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET nested html failed: %d %s", rec.Code, rec.Body.String())
	}
	nestedHTML := rec.Body.String()
	if !strings.Contains(nestedHTML, `href="/api/tabs/`+tab.ID+`/html"`) {
		t.Fatalf("expected ../root.md link to resolve to root tab html:\n%s", nestedHTML)
	}
	if !strings.Contains(nestedHTML, `href="`+childURL+`"`) {
		t.Fatalf("expected ../child.md link to resolve to same child docID:\n%s", nestedHTML)
	}

	// Fetch metadata for child document.
	req = httptest.NewRequest(http.MethodGet, srv.URL()+strings.TrimPrefix(childURL, "/")+"?meta=1", nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET child meta failed: %d %s", rec.Code, rec.Body.String())
	}
	var meta struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Name != "child.md" || !strings.HasSuffix(meta.Path, "child.md") {
		t.Fatalf("unexpected child meta: %+v", meta)
	}

	// Download standalone HTML for child document (no /api/tabs/ links).
	req = httptest.NewRequest(http.MethodGet, srv.URL()+strings.TrimPrefix(childURL, "/")+"?download=1", nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="child.html"`) {
		t.Fatalf("unexpected child download response: %d %v", rec.Code, rec.Header())
	}
	if strings.Contains(rec.Body.String(), "/api/tabs/") {
		t.Fatalf("expected standalone child download not to contain /api/tabs/ URLs")
	}

	// Root standalone download also must not contain /api/tabs/ links.
	_, rootDownload, err := srv.Store.RenderDownloadHTML(tab.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rootDownload, []byte("/api/tabs/")) {
		t.Fatalf("expected standalone root download not to contain /api/tabs/ URLs")
	}

	// Unknown docID returns 404.
	req = httptest.NewRequest(http.MethodGet, srv.URL()+"api/tabs/"+tab.ID+"/linked/nonexistent", nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown docID, got %d", rec.Code)
	}

	// Closing tab removes its linked documents.
	srv.Store.Close(tab.ID)
	req = httptest.NewRequest(http.MethodGet, srv.URL()+strings.TrimPrefix(childURL, "/"), nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after tab close, got %d", rec.Code)
	}
}

func TestFinalReportExampleLinks(t *testing.T) {
	const reportPath = "/Users/long/Downloads/archive/final-report.md"
	if _, err := os.Stat(reportPath); os.IsNotExist(err) {
		t.Skip("example final-report.md not present")
	}

	srv, err := NewServer()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	tab, err := srv.Store.OpenFile(reportPath)
	if err != nil {
		t.Fatalf("OpenFile final-report.md failed: %v", err)
	}
	htmlBytes, err := srv.Store.RenderViewHTML(tab.ID)
	if err != nil {
		t.Fatalf("RenderViewHTML failed: %v", err)
	}

	reLinked := regexp.MustCompile(`href="/api/tabs/` + regexp.QuoteMeta(tab.ID) + `/linked/([^"#]+)"`)
	matches := reLinked.FindAllStringSubmatch(string(htmlBytes), -1)
	if len(matches) != 6 {
		t.Fatalf("expected 6 rewritten supporting inventory links, got %d", len(matches))
	}
	for _, m := range matches {
		docID := m[1]
		linkedHTML, err := srv.Store.RenderLinkedViewHTML(tab.ID, docID)
		if err != nil {
			t.Fatalf("RenderLinkedViewHTML(%s) failed: %v", docID, err)
		}
		if len(linkedHTML) == 0 {
			t.Fatalf("empty rendered HTML for linked doc %s", docID)
		}
	}
}

func TestOpenLinkedTabAndAPI(t *testing.T) {
	dir := t.TempDir()
	rootPath := filepath.Join(dir, "root.md")
	childPath := filepath.Join(dir, "child.md")
	if err := os.WriteFile(rootPath, []byte("# Root\n\n[Child](child.md)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(childPath, []byte("# Child\n\nContent.\n"), 0600); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	rootTab, err := srv.Store.OpenFile(rootPath)
	if err != nil {
		t.Fatalf("OpenFile root failed: %v", err)
	}
	rootHTML, err := srv.Store.RenderViewHTML(rootTab.ID)
	if err != nil {
		t.Fatalf("RenderViewHTML failed: %v", err)
	}
	reLinked := regexp.MustCompile(`href="/api/tabs/` + regexp.QuoteMeta(rootTab.ID) + `/linked/([^"#]+)"`)
	match := reLinked.FindSubmatch(rootHTML)
	if match == nil {
		t.Fatalf("expected rewritten link to child.md in:\n%s", rootHTML)
	}
	docID := string(match[1])

	// OpenLinkedTab opens child as a new tab while keeping root tab.
	childTab, err := srv.Store.OpenLinkedTab(rootTab.ID, docID)
	if err != nil {
		t.Fatalf("OpenLinkedTab failed: %v", err)
	}
	if childTab.ID == rootTab.ID || len(srv.Store.List()) != 2 {
		t.Fatalf("expected 2 distinct tabs, got %d (childID=%s rootID=%s)", len(srv.Store.List()), childTab.ID, rootTab.ID)
	}
	if srv.Store.ActiveID() != childTab.ID {
		t.Fatalf("expected child tab to be active")
	}

	// Opening the same linked doc again activates existing tab without duplicating.
	childTabAgain, err := srv.Store.OpenLinkedTab(rootTab.ID, docID)
	if err != nil {
		t.Fatalf("second OpenLinkedTab failed: %v", err)
	}
	if childTabAgain.ID != childTab.ID || len(srv.Store.List()) != 2 {
		t.Fatalf("expected existing child tab to be reused, got %d tabs", len(srv.Store.List()))
	}

	// Empty docID activates root tab.
	activatedRoot, err := srv.Store.OpenLinkedTab(rootTab.ID, "")
	if err != nil {
		t.Fatalf("OpenLinkedTab empty docID failed: %v", err)
	}
	if activatedRoot.ID != rootTab.ID || srv.Store.ActiveID() != rootTab.ID {
		t.Fatalf("expected root tab to be activated")
	}

	// Unknown tabID/docID returns error.
	if _, err := srv.Store.OpenLinkedTab(rootTab.ID, "missing"); err == nil {
		t.Fatalf("expected error for unknown docID")
	}
	if _, err := srv.Store.OpenLinkedTab("missing", ""); err == nil {
		t.Fatalf("expected error for unknown tabID")
	}

	// HTTP endpoint enforces method (405).
	req := httptest.NewRequest(http.MethodGet, srv.URL()+"api/tabs/open-link", nil)
	req.Host = srv.host
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /api/tabs/open-link, got %d", rec.Code)
	}

	// HTTP endpoint enforces token (403).
	payload := `{"tabId":"` + rootTab.ID + `","docId":"` + docID + `"}`
	req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/tabs/open-link", strings.NewReader(payload))
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing token, got %d", rec.Code)
	}

	// Valid POST opens/activates the linked doc tab.
	req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/tabs/open-link", strings.NewReader(payload))
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/tabs/open-link failed: %d %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Tab      TabSummary   `json:"tab"`
		Tabs     []TabSummary `json:"tabs"`
		ActiveID string       `json:"activeId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.ActiveID != childTab.ID || res.Tab.ID != childTab.ID || len(res.Tabs) != 2 {
		t.Fatalf("unexpected open-link response: %+v", res)
	}

	// Unknown docId / tabId returns 404.
	for _, body := range []string{
		`{"tabId":"` + rootTab.ID + `","docId":"nonexistent"}`,
		`{"tabId":"nonexistent","docId":""}`,
	} {
		req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/tabs/open-link", strings.NewReader(body))
		req.Host = srv.host
		req.Header.Set("X-Desktop-Token", srv.token)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s, got %d", body, rec.Code)
		}
	}
}

func TestDownloadLinkedHTML(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subDir, 0700); err != nil {
		t.Fatal(err)
	}
	rootPath := filepath.Join(dir, "root.md")
	childPath := filepath.Join(dir, "child.md")
	nestedPath := filepath.Join(subDir, "nested.md")

	rootMD := "# Root\n\n- [Child](child.md#details)\n- [Missing](missing.md)\n- [Ext](https://example.com/a.md)\n"
	childMD := "# Child\n\n## Details\n\nSee [Nested](sub/nested.md) and [Root](root.md).\n"
	nestedMD := "# Nested\n\nBack to [Root](../root.md) and [Child](../child.md).\n"
	for p, content := range map[string]string{
		rootPath:   rootMD,
		childPath:  childMD,
		nestedPath: nestedMD,
	} {
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := NewServer()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	tab, err := srv.Store.OpenFile(rootPath)
	if err != nil {
		t.Fatal(err)
	}

	// CountLinkedDocs includes transitive links and handles cycles.
	count, err := srv.Store.CountLinkedDocs(tab.ID, "")
	if err != nil {
		t.Fatalf("CountLinkedDocs failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 linked docs from root, got %d", count)
	}

	// Render view HTML to register child docID.
	viewHTML, err := srv.Store.RenderViewHTML(tab.ID)
	if err != nil {
		t.Fatal(err)
	}
	reLinked := regexp.MustCompile(`href="/api/tabs/` + regexp.QuoteMeta(tab.ID) + `/linked/([^"#]+)`)
	match := reLinked.FindSubmatch(viewHTML)
	if match == nil {
		t.Fatalf("expected linked child URL in view HTML")
	}
	childDocID := string(match[1])

	childCount, err := srv.Store.CountLinkedDocs(tab.ID, childDocID)
	if err != nil {
		t.Fatalf("CountLinkedDocs(child) failed: %v", err)
	}
	if childCount != 2 {
		t.Fatalf("expected 2 linked docs from child (root + nested), got %d", childCount)
	}

	// SaveDownloadHTML with includeLinked=false writes only the single page.
	outSingle := filepath.Join(t.TempDir(), "single.html")
	written, err := srv.Store.SaveDownloadHTML(tab.ID, "", outSingle, false)
	if err != nil {
		t.Fatalf("SaveDownloadHTML(single) failed: %v", err)
	}
	if written != 1 {
		t.Fatalf("expected 1 written file, got %d", written)
	}
	singleBytes, err := os.ReadFile(outSingle)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(singleBytes, []byte("/api/tabs/")) {
		t.Fatalf("expected single download not to contain /api/tabs/ URLs")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(outSingle), "child.html")); !os.IsNotExist(err) {
		t.Fatalf("expected child.html not to be written when includeLinked=false")
	}

	// SaveDownloadHTML with includeLinked=true writes root + child + sub/nested with rewritten links.
	outDir := t.TempDir()
	outBundle := filepath.Join(outDir, "report.html")
	written, err = srv.Store.SaveDownloadHTML(tab.ID, "", outBundle, true)
	if err != nil {
		t.Fatalf("SaveDownloadHTML(bundle) failed: %v", err)
	}
	if written != 3 {
		t.Fatalf("expected 3 written files, got %d", written)
	}
	rootOutBytes, err := os.ReadFile(outBundle)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(rootOutBytes, []byte(`href="child.html#details"`)) {
		t.Fatalf("expected root report.html to link to child.html#details")
	}
	if !bytes.Contains(rootOutBytes, []byte(`href="missing.md"`)) || !bytes.Contains(rootOutBytes, []byte(`href="https://example.com/a.md"`)) {
		t.Fatalf("expected missing and external links to remain unchanged")
	}
	childOutBytes, err := os.ReadFile(filepath.Join(outDir, "child.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(childOutBytes, []byte(`href="sub/nested.html"`)) || !bytes.Contains(childOutBytes, []byte(`href="report.html"`)) {
		t.Fatalf("expected child.html to link to sub/nested.html and report.html")
	}
	nestedOutBytes, err := os.ReadFile(filepath.Join(outDir, "sub", "nested.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(nestedOutBytes, []byte(`href="../report.html"`)) || !bytes.Contains(nestedOutBytes, []byte(`href="../child.html"`)) {
		t.Fatalf("expected sub/nested.html to link to ../report.html and ../child.html")
	}

	// HTTP ?download-info=1 returns linkedCount.
	req := httptest.NewRequest(http.MethodGet, srv.URL()+"api/tabs/"+tab.ID+"/html?download-info=1", nil)
	req.Host = srv.host
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("download-info failed: %d %s", rec.Code, rec.Body.String())
	}
	var info struct {
		LinkedCount int `json:"linkedCount"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.LinkedCount != 2 {
		t.Fatalf("expected linkedCount=2, got %d", info.LinkedCount)
	}

	// HTTP ?download=1&linked=1 returns a valid ZIP archive with all 3 HTML pages.
	req = httptest.NewRequest(http.MethodGet, srv.URL()+"api/tabs/"+tab.ID+"/html?download=1&linked=1", nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/zip") {
		t.Fatalf("expected zip response, got %d %v", rec.Code, rec.Header())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="root.zip"`) {
		t.Fatalf("unexpected Content-Disposition: %q", rec.Header().Get("Content-Disposition"))
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip archive: %v", err)
	}
	entries := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[f.Name] = string(b)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 zip entries, got %d: %v", len(entries), entries)
	}
	if !strings.Contains(entries["root.html"], `href="child.html#details"`) {
		t.Fatalf("expected root.html in zip to link to child.html#details")
	}
	if !strings.Contains(entries["sub/nested.html"], `href="../root.html"`) {
		t.Fatalf("expected sub/nested.html in zip to link to ../root.html")
	}
}

func TestServerSettingsAndUpdateRoutes(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	srv, err := NewServerWithOptions(ServerOptions{
		Version:      "v1.0.0",
		SettingsPath: settingsPath,
		NativeApp:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Default GET /api/settings
	req := httptest.NewRequest(http.MethodGet, srv.URL()+"api/settings", nil)
	req.Host = srv.host
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings status = %d", rec.Code)
	}
	var cfg struct {
		Theme     string `json:"theme"`
		Version   string `json:"version"`
		NativeApp bool   `json:"nativeApp"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != ThemeSystem || cfg.Version != "v1.0.0" || !cfg.NativeApp {
		t.Fatalf("unexpected settings response: %+v", cfg)
	}

	// PATCH without token is forbidden
	req = httptest.NewRequest(http.MethodPatch, srv.URL()+"api/settings", strings.NewReader(`{"theme":"dark"}`))
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without token, got %d", rec.Code)
	}

	// PATCH with invalid theme returns 400
	req = httptest.NewRequest(http.MethodPatch, srv.URL()+"api/settings", strings.NewReader(`{"theme":"invalid"}`))
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid theme, got %d", rec.Code)
	}

	// PATCH dark succeeds and updates rendered index.html
	req = httptest.NewRequest(http.MethodPatch, srv.URL()+"api/settings", strings.NewReader(`{"theme":"dark"}`))
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for PATCH dark, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, srv.URL(), nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<html lang="en" data-theme="dark">`) {
		t.Fatalf("expected index.html to carry data-theme=\"dark\", got %d", rec.Code)
	}

	// Update routes require token
	req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/update/check", nil)
	req.Host = srv.host
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for update check without token, got %d", rec.Code)
	}

	mockClient := newMockUpdateClient("v1.0.0", []byte("bin"), true)
	srv.Updater.checkClient = mockClient
	srv.Updater.downloadClient = mockClient
	srv.Updater.releaseAPI = "https://example.test/latest"
	srv.Updater.downloadBase = "https://example.test"

	req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/update/check", nil)
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for update check, got %d: %s", rec.Code, rec.Body.String())
	}
	var checkRes UpdateCheckResult
	if err := json.Unmarshal(rec.Body.Bytes(), &checkRes); err != nil {
		t.Fatal(err)
	}
	if checkRes.UpdateAvailable || checkRes.LatestVersion != "v1.0.0" {
		t.Fatalf("unexpected check result: %+v", checkRes)
	}

	req = httptest.NewRequest(http.MethodPost, srv.URL()+"api/update/apply", nil)
	req.Host = srv.host
	req.Header.Set("X-Desktop-Token", srv.token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for update apply up-to-date, got %d: %s", rec.Code, rec.Body.String())
	}
	var applyRes UpdateApplyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &applyRes); err != nil {
		t.Fatal(err)
	}
	if applyRes.Updated || !applyRes.AlreadyUpToDate {
		t.Fatalf("unexpected apply result: %+v", applyRes)
	}
}
