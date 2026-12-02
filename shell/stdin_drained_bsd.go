//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package shell

// queuedBytesRequest is FIONREAD, _IOR('f', 127, int) on every BSD. x/sys/unix
// does not export it for these systems.
const queuedBytesRequest = 0x4004667f
