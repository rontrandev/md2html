//go:build !darwin || !cgo

package desktop

import "errors"

// Run returns an error on platforms without the native macOS desktop host.
func Run(_ []string, _ string) error {
	return errors.New("desktop app is only supported on macOS")
}
