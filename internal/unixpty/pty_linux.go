//go:build linux
// +build linux

package unixpty

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Open allocates a native pseudoterminal master and slave.
func Open() (pty, tty *os.File, err error) {
	p, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}

	defer func() {
		if err != nil {
			_ = p.Close()
		}
	}()

	if err := unlockpt(p); err != nil {
		return nil, nil, err
	}

	var peer int
	if err := control(p, func(fd int) error {
		var openErr error
		peer, openErr = openPeer(fd, 0)
		return openErr
	}); err != nil {
		return nil, nil, fmt.Errorf("pty: open Linux PTY peer: %w", err)
	}

	return p, os.NewFile(uintptr(peer), "pty slave"), nil // #nosec G115 -- A successful ioctl returned the descriptor.
}

// openPeer keeps slave selection in the master's devpts instance.
func openPeer(masterFD int, flags uintptr) (int, error) {
	flags |= unix.O_RDWR | unix.O_NOCTTY | unix.O_CLOEXEC
	peer, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(masterFD), unix.TIOCGPTPEER, flags) // #nosec G115 -- masterFD is a live file descriptor.
	if errno != 0 {
		return -1, errno
	}

	return int(peer), nil // #nosec G115 -- The ioctl returns a nonnegative file descriptor on success.
}

func unlockpt(f *os.File) error {
	var u _C_int
	// TIOCSPTLCK reads an int; passing zero unlocks the slave.
	return ioctl(f, syscall.TIOCSPTLCK, unsafe.Pointer(&u)) // #nosec G103 -- Live typed lock flag passed synchronously to ioctl.
}
