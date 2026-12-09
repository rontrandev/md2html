package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rontrandev/md2html/internal/convert"
	"github.com/spf13/cobra"
)

func newServeCmd(common *commonOptions, browser func(string) error) *cobra.Command {
	return &cobra.Command{
		Use:               "serve [flags] INPUT",
		Short:             "Serve a local page that saves checkbox changes to the Markdown file",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeMarkdownArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			input := args[0]
			stem := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
			options := convert.Options{Title: common.title, FallbackTitle: stem}
			activeBrowser := browser
			if common.noOpen {
				activeBrowser = nil
			}
			if err := serveMarkdown(input, options, cmd.OutOrStdout(), cmd.ErrOrStderr(), activeBrowser); err != nil {
				return runtimeError{err: err}
			}
			return nil
		},
	}
}

func serveMarkdown(input string, options convert.Options, stdout, stderr io.Writer, browser func(string) error) error {
	path, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if _, _, err := readMarkdown(path); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()

	host := listener.Addr().String()
	server := &http.Server{
		Handler:           &markdownEditor{path: path, host: host, token: rand.Text(), options: options},
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	pageURL := "http://" + host + "/"
	fmt.Fprintf(stdout, "Editing at %s (Ctrl+C to stop).\n", pageURL)
	if browser != nil {
		if err := browser(pageURL); err != nil {
			fmt.Fprintf(stderr, "Could not open the browser. Open %s manually: %v\n", pageURL, err)
		}
	}
	select {
	case err := <-finished:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

type markdownEditor struct {
	path, host, token string
	options           convert.Options
	mu                sync.Mutex
	revision          string
	offsets           map[int]struct{}
}

func (e *markdownEditor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Host != e.host {
		http.Error(w, "Invalid host", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case "/":
		if r.Method == http.MethodGet {
			e.show(w)
			return
		}
		w.Header().Set("Allow", http.MethodGet)
	case "/tasks":
		if r.Method == http.MethodPost {
			e.save(w, r)
			return
		}
		w.Header().Set("Allow", http.MethodPost)
	default:
		http.NotFound(w, r)
		return
	}
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func (e *markdownEditor) show(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	source, _, err := readMarkdown(e.path)
	if err != nil {
		http.Error(w, "Unable to read the Markdown file", http.StatusInternalServerError)
		return
	}
	revision := documentRevision(source)
	var page bytes.Buffer
	offsets, err := convert.RenderEditable(&page, source, e.options, e.token, revision)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	e.offsets, e.revision = offsets, revision
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page.Bytes())
}

func (e *markdownEditor) save(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+e.host || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Task-Token")), []byte(e.token)) != 1 {
		http.Error(w, "Invalid editing session", http.StatusForbidden)
		return
	}
	if r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var change struct {
		Offset   int    `json:"offset"`
		Checked  *bool  `json:"checked"`
		Revision string `json:"revision"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&change); err != nil || change.Checked == nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid checkbox change", http.StatusBadRequest)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if change.Revision == "" || change.Revision != e.revision {
		http.Error(w, "The Markdown has changed. Reload the page and try again.", http.StatusConflict)
		return
	}
	if _, ok := e.offsets[change.Offset]; !ok {
		http.Error(w, "Unknown checkbox", http.StatusBadRequest)
		return
	}
	source, info, err := readMarkdown(e.path)
	if err != nil {
		http.Error(w, "Unable to read the Markdown file", http.StatusInternalServerError)
		return
	}
	if documentRevision(source) != e.revision {
		http.Error(w, "The Markdown has changed. Reload the page and try again.", http.StatusConflict)
		return
	}
	marker := source[change.Offset]
	wasChecked := marker == 'x' || marker == 'X'
	if wasChecked != *change.Checked {
		if *change.Checked {
			source[change.Offset] = 'x'
		} else {
			source[change.Offset] = ' '
		}
		if err := replaceMarkdown(e.path, source, info, e.revision); err != nil {
			if errors.Is(err, errMarkdownChanged) {
				http.Error(w, "The Markdown has changed. Reload the page and try again.", http.StatusConflict)
			} else {
				http.Error(w, "Unable to save the Markdown file", http.StatusInternalServerError)
			}
			return
		}
		e.revision = documentRevision(source)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"revision": e.revision, "marker": string(source[change.Offset])})
}

var errMarkdownChanged = errors.New("Markdown changed while saving")

func documentRevision(source []byte) string {
	digest := sha256.Sum256(source)
	return hex.EncodeToString(digest[:])
}

func readMarkdown(path string) ([]byte, os.FileInfo, error) {
	entry, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !entry.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("input must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(entry, info) {
		return nil, nil, errMarkdownChanged
	}
	data, err := io.ReadAll(f)
	return data, info, err
}

func replaceMarkdown(path string, source []byte, info os.FileInfo, prior string) error {
	// Opening without truncation also checks permission to edit the original.
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	file.Close()
	temp, err := os.CreateTemp(filepath.Dir(path), ".md-to-html-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if err := temp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if _, err := temp.Write(source); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	current, currentInfo, err := readMarkdown(path)
	if err != nil || !os.SameFile(info, currentInfo) || documentRevision(current) != prior {
		return errMarkdownChanged
	}
	return os.Rename(temp.Name(), path)
}
