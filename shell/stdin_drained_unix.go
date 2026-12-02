//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package shell

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// stdinDrained reports whether f is a pipe whose writer has closed it without
// writing anything, waiting up to wait for the writer to finish.
//
// It never reads: a pipe that does carry bytes may belong to a caller that
// reads the rest after sqly exits (`while read f; do sqly --sql ... "$f";
// done`), and taking even one byte would corrupt that stream. poll answers
// "closed" through POLLHUP, and the queued byte count answers "empty". Both are
// needed: macOS reports POLLHUP for a closed pipe that still holds data.
//
// Any doubt answers false, which keeps the warning.
func stdinDrained(f *os.File, wait time.Duration) bool {
	conn, err := f.SyscallConn()
	if err != nil {
		return false
	}
	drained := false
	ctrlErr := conn.Control(func(fd uintptr) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}} // #nosec G115 -- a descriptor number fits in int32
		n, err := unix.Poll(fds, int(wait.Milliseconds()))
		if err != nil || n == 0 || fds[0].Revents&unix.POLLHUP == 0 {
			return
		}
		queued, err := unix.IoctlGetInt(int(fd), queuedBytesRequest)
		drained = err == nil && queued == 0
	})
	return ctrlErr == nil && drained
}
