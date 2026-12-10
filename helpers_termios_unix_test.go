//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package pty_test

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func configureInput(t *testing.T, slave *os.File, configure func(*unix.Termios)) {
	t.Helper()
	raw, err := slave.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		settings, err := unix.IoctlGetTermios(int(fd), testTermiosGet)
		if err != nil {
			ioctlErr = err
			return
		}
		configure(settings)
		ioctlErr = unix.IoctlSetTermios(int(fd), testTermiosSet, settings)
	}); err != nil {
		t.Fatal(err)
	}
	if ioctlErr != nil {
		t.Fatal(ioctlErr)
	}
}
