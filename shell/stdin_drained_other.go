//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package shell

import (
	"os"
	"time"
)

// stdinDrained cannot look into a pipe on this platform without reading it,
// so it answers false and the warning stays.
func stdinDrained(*os.File, time.Duration) bool { return false }
