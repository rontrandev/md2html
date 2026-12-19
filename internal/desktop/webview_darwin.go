//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework UniformTypeIdentifiers

#include <stdlib.h>

extern void runDesktopApp(const char* url, const char* initialActiveID, const char* initialTheme);
*/
import "C"

import (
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
func Run(initialFiles []string, version string) error {
	runtime.LockOSThread()

	srv, err := NewServerWithOptions(ServerOptions{
		Version:      version,
		SettingsPath: DefaultSettingsPath(),
		NativeApp:    true,
	})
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
	cTheme := C.CString(srv.Settings.Get().Theme)
	defer C.free(unsafe.Pointer(cTheme))

	C.runDesktopApp(cURL, cActive, cTheme)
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

//export goCountLinkedDocs
func goCountLinkedDocs(cTabID *C.char, cDocID *C.char) C.int {
	if cTabID == nil {
		return 0
	}
	tabID := C.GoString(cTabID)
	if tabID == "" {
		return 0
	}
	docID := ""
	if cDocID != nil {
		docID = C.GoString(cDocID)
	}
	activeSrvMu.RLock()
	srv := activeSrv
	activeSrvMu.RUnlock()
	if srv == nil {
		return 0
	}
	count, err := srv.Store.CountLinkedDocs(tabID, docID)
	if err != nil {
		return 0
	}
	return C.int(count)
}

//export goSaveTabHTML
func goSaveTabHTML(cTabID *C.char, cDocID *C.char, cDestPath *C.char, cIncludeLinked C.int) *C.char {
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
	if _, err := srv.Store.SaveDownloadHTML(tabID, docID, destPath, cIncludeLinked != 0); err != nil {
		return C.CString(err.Error())
	}
	return C.CString("")
}

//export goPrepareRestart
func goPrepareRestart() C.int {
	activeSrvMu.RLock()
	srv := activeSrv
	activeSrvMu.RUnlock()
	if srv == nil || srv.Updater == nil {
		return 0
	}
	tabs := srv.Store.List()
	paths := make([]string, 0, len(tabs))
	for _, t := range tabs {
		if strings.TrimSpace(t.Path) != "" {
			paths = append(paths, t.Path)
		}
	}
	if err := srv.Updater.PrepareRestart(paths); err != nil {
		return 0
	}
	return 1
}
