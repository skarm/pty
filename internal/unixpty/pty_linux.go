//go:build linux
// +build linux

package unixpty

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Open allocates a native pseudoterminal master and slave.
func Open() (pty, tty *os.File, err error) {
	p, err := os.OpenFile(ptmxPath, os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}

	defer func() {
		if pty != p {
			_ = p.Close()
		}
	}()

	if err := requirePollableMaster(p); err != nil {
		return nil, nil, err
	}

	if err := unlockpt(p); err != nil {
		return nil, nil, err
	}

	var peer int

	if err := control(p, func(fd int) error {
		var openErr error

		peer, openErr = openPeer(fd, unix.O_RDWR|unix.O_NOCTTY)

		return openErr
	}); err != nil {
		if errors.Is(err, errStandalonePTMX) {
			return replaceStandalonePTY(p)
		}

		return nil, nil, fmt.Errorf("pty: open Linux PTY peer: %w", err)
	}

	return p, os.NewFile(uintptr(peer), "pty slave"), nil // #nosec G115 -- A successful ioctl returned the descriptor.
}

// openPeer opens the slave of the given master, even when the kernel lacks TIOCGPTPEER.
func openPeer(masterFD, flags int) (int, error) {
	peer, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(masterFD), unix.TIOCGPTPEER, uintptr(flags|unix.O_CLOEXEC)) // #nosec G115 -- The descriptor is live and the flags are nonnegative.
	switch errno {
	case 0:
		return int(peer), nil // #nosec G115 -- The ioctl returns a nonnegative file descriptor on success.
	case unix.ENOTTY, unix.EINVAL:
		return openLegacyPeer(masterFD, flags)
	default:
		return -1, errno
	}
}

func unlockpt(f *os.File) error {
	var u _C_int
	// TIOCSPTLCK reads an int; passing zero unlocks the slave.
	return ioctl(f, syscall.TIOCSPTLCK, unsafe.Pointer(&u)) // #nosec G103 -- Live typed lock flag passed synchronously to ioctl.
}
