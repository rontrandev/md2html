//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework UniformTypeIdentifiers

#include <stdlib.h>

extern void runDesktopApp(const char* url, const char* initialActiveID);
*/
import "C"

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

var (
	activeSrvMu sync.RWMutex
	activeSrv   *Server
)

// Run launches the native macOS WKWebView desktop application and blocks until it quits.
func Run(initialFiles []string) error {
	runtime.LockOSThread()

	srv, err := NewServer()
	if err != nil {
		return err
	}
	srv.Start()
	defer srv.Close()

	activeSrvMu.Lock()
	activeSrv = srv
	activeSrvMu.Unlock()
	defer func() {
		activeSrvMu.Lock()
		activeSrv = nil
		activeSrvMu.Unlock()
	}()

	for _, f := range initialFiles {
		if strings.TrimSpace(f) != "" {
			_, _ = srv.Store.OpenFile(f)
		}
	}

	cURL := C.CString(srv.URL())
	defer C.free(unsafe.Pointer(cURL))
	cActive := C.CString(srv.Store.ActiveID())
	defer C.free(unsafe.Pointer(cActive))

	C.runDesktopApp(cURL, cActive)
	return nil
}

//export goOpenFile
func goOpenFile(cPath *C.char) *C.char {
	if cPath == nil {
		return C.CString("")
	}
	path := C.GoString(cPath)
	activeSrvMu.RLock()
	srv := activeSrv
	activeSrvMu.RUnlock()
	if srv == nil {
		return C.CString("")
	}
	tab, err := srv.Store.OpenFile(path)
	if err != nil {
		return C.CString("")
	}
	return C.CString(tab.ID)
}

//export goOpenLinkedTab
func goOpenLinkedTab(cTabID *C.char, cDocID *C.char) *C.char {
	if cTabID == nil {
		return C.CString("")
	}
	tabID := C.GoString(cTabID)
	if tabID == "" {
		return C.CString("")
	}
	docID := ""
	if cDocID != nil {
		docID = C.GoString(cDocID)
	}
	activeSrvMu.RLock()
	srv := activeSrv
	activeSrvMu.RUnlock()
	if srv == nil {
		return C.CString("")
	}
	tab, err := srv.Store.OpenLinkedTab(tabID, docID)
	if err != nil {
		return C.CString("")
	}
	return C.CString(tab.ID)
}

//export goSaveTabHTML
func goSaveTabHTML(cTabID *C.char, cDocID *C.char, cDestPath *C.char) *C.char {
	if cTabID == nil || cDestPath == nil {
		return C.CString("invalid save arguments")
	}
	tabID := C.GoString(cTabID)
	docID := ""
	if cDocID != nil {
		docID = C.GoString(cDocID)
	}
	destPath := C.GoString(cDestPath)
	activeSrvMu.RLock()
	srv := activeSrv
	activeSrvMu.RUnlock()
	if srv == nil {
		return C.CString("desktop server is not running")
	}
	var (
		htmlBytes []byte
		err       error
	)
	if docID != "" {
		_, htmlBytes, err = srv.Store.RenderLinkedDownloadHTML(tabID, docID)
	} else {
		_, htmlBytes, err = srv.Store.RenderDownloadHTML(tabID)
	}
	if err != nil {
		return C.CString(err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return C.CString(err.Error())
	}
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".md2html-save-*")
	if err != nil {
		return C.CString(err.Error())
	}
	tmpName := tmp.Name()
	_, err = tmp.Write(htmlBytes)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpName, destPath)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return C.CString(err.Error())
	}
	return C.CString("")
}
