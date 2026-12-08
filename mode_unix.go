//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package pty

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

func (t *unixTerminal) SetMode(mode Mode) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return os.ErrClosed
	}

	if t.started {
		return errors.New("pty: mode must be set before start")
	}

	if err := t.restoreSlave(); err != nil {
		return err
	}

	var settings unix.Termios
	// ioctl synchronously reads into the live termios value.
	if err := ioctl(t.slave, inputTermiosGet, unsafe.Pointer(&settings)); err != nil { // #nosec G103 -- Typed termios storage remains live during ioctl.
		return err
	}

	if mode.Echo {
		settings.Lflag |= unix.ECHO
	} else {
		settings.Lflag &^= unix.ECHO
	}

	if mode.Canonical {
		settings.Lflag |= unix.ICANON
	} else {
		settings.Lflag &^= unix.ICANON
		settings.Cc[unix.VMIN] = 1
		settings.Cc[unix.VTIME] = 0
	}

	return ioctl(t.slave, inputTermiosSet, unsafe.Pointer(&settings)) // #nosec G103 -- Typed termios storage remains live during ioctl.
}
