package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMarkdownEditor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.md")
	const original = "\xef\xbb\xbf# Notes\r\n\r\n- [ ] First\r\n  - [X] Nested\r\n\r\n> 1. [ ] Quoted\r\n\r\n<note>\r\n🌼 Intro\r\n\r\n- [ ] Hidden in callout source\r\n</note>\r\n\r\n```md\r\n- [ ] Example\r\n```\r\n"
	if err := os.WriteFile(path, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	editor := &markdownEditor{path: path, host: "127.0.0.1:1234", token: "session-token"}
	url := "http://" + editor.host
	page := httptest.NewRecorder()
	editor.ServeHTTP(page, httptest.NewRequest(http.MethodGet, url+"/", nil))
	if page.Code != http.StatusOK {
		t.Fatalf("GET returned %d: %s", page.Code, page.Body)
	}
	offsets := make(map[string]int)
	for _, label := range []string{"First", "Nested", "Quoted", "Hidden in callout source"} {
		marker := strings.Index(original, "] "+label) - 1
		offsets[label] = marker
		if !strings.Contains(page.Body.String(), `data-task-offset="`+strconv.Itoa(marker)+`" aria-label="`+label+`"`) {
			t.Errorf("missing mapped checkbox for %q at %d", label, marker)
		}
	}
	if len(editor.offsets) != len(offsets) {
		t.Fatalf("mapped %d tasks, expected %d", len(editor.offsets), len(offsets))
	}
	post := func(offset int, checked bool, revision, origin, token string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{"offset": offset, "checked": checked, "revision": revision})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, url+"/tasks", bytes.NewReader(body))
		request.Header.Set("Origin", origin)
		request.Header.Set("X-Task-Token", token)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		editor.ServeHTTP(response, request)
		return response
	}
	initialRevision := editor.revision
	for _, response := range []*httptest.ResponseRecorder{
		post(offsets["First"], true, initialRevision, "http://other.example", editor.token),
		post(offsets["First"], true, initialRevision, url, "wrong-token"),
	} {
		if response.Code != http.StatusForbidden {
			t.Fatalf("unauthorized save returned %d", response.Code)
		}
	}
	example := strings.Index(original, "] Example") - 1
	if response := post(example, true, initialRevision, url, editor.token); response.Code != http.StatusBadRequest {
		t.Fatalf("editing a code example returned %d", response.Code)
	}
	if response := post(offsets["First"], true, initialRevision, url, editor.token); response.Code != http.StatusOK {
		t.Fatalf("checking a task returned %d: %s", response.Code, response.Body)
	}
	if response := post(offsets["Nested"], false, initialRevision, url, editor.token); response.Code != http.StatusConflict {
		t.Fatalf("a stale tab returned %d", response.Code)
	}
	if response := post(offsets["Nested"], false, editor.revision, url, editor.token); response.Code != http.StatusOK {
		t.Fatalf("unchecking a task returned %d: %s", response.Code, response.Body)
	}
	source, info, err := readMarkdown(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("[ ] First", "[x] First", "[X] Nested", "[ ] Nested").Replace(original)
	if string(source) != want || info.Mode().Perm() != 0640 {
		t.Fatalf("saved file should preserve all other bytes and permissions: %q, %v", source, info.Mode())
	}
	if err := os.WriteFile(path, []byte(want+"\r\nExternal edit.\r\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if response := post(offsets["Quoted"], true, editor.revision, url, editor.token); response.Code != http.StatusConflict {
		t.Fatalf("an external edit returned %d", response.Code)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != want+"\r\nExternal edit.\r\n" {
		t.Fatalf("external edit was changed: %q, %v", data, err)
	}
}

func TestMarkdownEditorWithFrontMatter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.md")
	const original = "\xef\xbb\xbf---\r\ntitle: Task Board\r\nowner: Alice\r\n---\r\n\r\n- [ ] First task\r\n- [x] Second task\r\n"
	if err := os.WriteFile(path, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	editor := &markdownEditor{path: path, host: "127.0.0.1:1234", token: "session-token"}
	url := "http://" + editor.host
	page := httptest.NewRecorder()
	editor.ServeHTTP(page, httptest.NewRequest(http.MethodGet, url+"/", nil))
	if page.Code != http.StatusOK {
		t.Fatalf("GET returned %d: %s", page.Code, page.Body)
	}
	if !strings.Contains(page.Body.String(), "<title>Task Board</title>") {
		t.Fatalf("missing front matter title in served HTML")
	}
	if !strings.Contains(page.Body.String(), `<table class="front-matter"`) {
		t.Fatalf("missing front matter table in served HTML")
	}
	firstOffset := strings.Index(original, "] First task") - 1
	if !strings.Contains(page.Body.String(), `data-task-offset="`+strconv.Itoa(firstOffset)+`"`) {
		t.Fatalf("expected checkbox offset %d in:\n%s", firstOffset, page.Body.String())
	}
	body, err := json.Marshal(map[string]any{"offset": firstOffset, "checked": true, "revision": editor.revision})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, url+"/tasks", bytes.NewReader(body))
	req.Header.Set("Origin", url)
	req.Header.Set("X-Task-Token", editor.token)
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	editor.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("POST returned %d: %s", resp.Code, resp.Body)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(original, "[ ] First task", "[x] First task", 1)
	if string(updated) != want {
		t.Fatalf("got %q, want %q", string(updated), want)
	}
}
