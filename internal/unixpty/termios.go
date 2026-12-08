//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package unixpty

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Termios holds a snapshot of the native terminal settings.
type Termios struct {
	native unix.Termios
}

// ReadTermios reads the native settings for file.
func ReadTermios(file *os.File, settings *Termios) error {
	return ioctl(file, inputTermiosGet, unsafe.Pointer(&settings.native)) // #nosec G103 -- Live typed termios storage passed synchronously to ioctl.
}

// SetTermios applies the native settings to file.
func SetTermios(file *os.File, settings *Termios) error {
	return ioctl(file, inputTermiosSet, unsafe.Pointer(&settings.native)) // #nosec G103 -- Live typed termios storage passed synchronously to ioctl.
}

// SetMode updates echo and canonical input processing, preserving other flags.
func SetMode(slave *os.File, echo, canonical bool) error {
	var settings Termios
	if err := ReadTermios(slave, &settings); err != nil {
		return err
	}

	if echo {
		settings.native.Lflag |= unix.ECHO
	} else {
		settings.native.Lflag &^= unix.ECHO
	}

	if canonical {
		settings.native.Lflag |= unix.ICANON
	} else {
		settings.native.Lflag &^= unix.ICANON
		settings.native.Cc[unix.VMIN] = 1
		settings.native.Cc[unix.VTIME] = 0
	}

	return SetTermios(slave, &settings)
}
