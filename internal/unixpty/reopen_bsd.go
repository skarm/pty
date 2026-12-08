//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package unixpty

import (
	"os"
	"syscall"
)

// ReopenSlave opens a new descriptor for a slave whose master remains open.
func ReopenSlave(slave *os.File) (*os.File, error) {
	// #nosec G304 -- The name comes from the kernel for this still-open PTY.
	return os.OpenFile(slave.Name(), os.O_RDWR|syscall.O_NOCTTY, 0)
}
