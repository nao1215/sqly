//go:build windows

package shell

import (
	"errors"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// peekNamedPipe is looked up lazily because x/sys/windows does not wrap it.
var peekNamedPipe = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekNamedPipe")

// stdinDrained reports whether f is a pipe whose writer has closed it without
// writing anything, waiting up to wait for the writer to finish. PeekNamedPipe
// looks without taking bytes, and fails with ERROR_BROKEN_PIPE once the
// writer is gone and nothing is left. Any doubt answers false, which keeps the
// warning.
func stdinDrained(f *os.File, wait time.Duration) bool {
	if err := peekNamedPipe.Find(); err != nil {
		return false
	}
	deadline := time.Now().Add(wait)
	for {
		var avail uint32
		ok, _, callErr := peekNamedPipe.Call(f.Fd(), 0, 0, 0, uintptr(unsafe.Pointer(&avail)), 0) //nolint:gosec // PeekNamedPipe writes the count through this pointer during the call
		switch {
		case ok == 0 && errors.Is(callErr, windows.ERROR_BROKEN_PIPE):
			return true
		case ok == 0 || avail > 0:
			return false
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}
