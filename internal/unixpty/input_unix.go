//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly || solaris

package unixpty

import (
	"context"
	"errors"
	"os"
	"slices"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Interrupt sends SIGINT to the terminal's foreground process group.
func Interrupt(ctx context.Context, master *os.File) error {
	return control(master, func(fd int) error {
		// TIOCGPGRP writes a 32-bit pid_t even on 64-bit kernels.
		var group int32
		if err := ioctlInner(uintptr(fd), unix.TIOCGPGRP, unsafe.Pointer(&group)); err != nil { // #nosec G103 -- Live pid_t storage and a descriptor held by control.
			return err
		}

		caller, err := unix.Getpgid(0)
		if err != nil {
			return err
		}

		if group <= 0 || int(group) == caller {
			return os.ErrInvalid
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		return unix.Kill(-int(group), unix.SIGINT)
	})
}

// EOFByte reports the canonical EOF byte if the line discipline can interpret it.
// A nil slave means the caller has released its descriptor after starting a child.
func EOFByte(master, slave *os.File) (byte, bool, error) {
	var (
		value     byte
		supported bool
	)

	err := control(master, func(fd int) error {
		canonical, err := hasCanonicalDiscipline(master, fd, slave)
		if err != nil || !canonical {
			return err
		}

		settings, err := unix.IoctlGetTermios(fd, inputTermiosGet)
		if err != nil {
			return err
		}

		eof := settings.Cc[unix.VEOF]
		if settings.Lflag&unix.ICANON == 0 || eof == inputEOFDisabled {
			return nil
		}

		const highBit = 0x80

		if (settings.Iflag&unix.ISTRIP != 0 && eof&highBit != 0) || inputInterceptsEOF(settings, eof) {
			return nil
		}

		value = eof
		supported = true

		return nil
	})

	return value, supported, err
}

// These actions take precedence over EOF in the ordinary canonical discipline.
func canonicalInputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	cc := settings.Cc

	switch {
	case eof == '\r' && settings.Iflag&(unix.IGNCR|unix.ICRNL) != 0:
		return true
	case eof == '\n' && settings.Iflag&unix.INLCR != 0:
		return true
	case eof == cc[unix.VERASE] || eof == cc[unix.VKILL]:
		return true
	case settings.Iflag&unix.IXON != 0 && slices.Contains([]byte{cc[unix.VSTART], cc[unix.VSTOP]}, eof):
		return true
	case settings.Lflag&unix.ISIG != 0 && slices.Contains([]byte{cc[unix.VINTR], cc[unix.VQUIT], cc[unix.VSUSP]}, eof):
		return true
	case settings.Lflag&unix.IEXTEN != 0 && slices.Contains([]byte{cc[unix.VLNEXT], cc[unix.VWERASE]}, eof):
		return true
	}

	return false
}

func control(file *os.File, operation func(int) error) error {
	// RawConn holds the descriptor for the entire ioctl/signal operation.
	raw, err := file.SyscallConn()
	if err != nil {
		return err
	}

	var operationErr error

	err = raw.Control(func(fd uintptr) { operationErr = operation(int(fd)) })

	return errors.Join(err, operationErr)
}
