//go:build linux

package shell

import "golang.org/x/sys/unix"

// queuedBytesRequest is FIONREAD, which Linux spells TIOCINQ and numbers
// differently on some architectures.
const queuedBytesRequest = unix.TIOCINQ
