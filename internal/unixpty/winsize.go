//go:build !windows && !plan9 && !aix

package unixpty

import (
	"os"
	"syscall"
	"unsafe"
)

// Winsize has the native window-size layout.
type Winsize struct {
	Rows uint16
	Cols uint16
	X    uint16
	Y    uint16
}

// SetSize sets the terminal window size.
func SetSize(file *os.File, size *Winsize) error {
	return ioctl(file, syscall.TIOCSWINSZ, unsafe.Pointer(size)) // #nosec G103 -- Live typed winsize passed synchronously to ioctl.
}

// ReadSize reads the terminal window size.
func ReadSize(file *os.File, size *Winsize) error {
	return ioctl(file, syscall.TIOCGWINSZ, unsafe.Pointer(size)) // #nosec G103 -- Live typed winsize passed synchronously to ioctl.
}
