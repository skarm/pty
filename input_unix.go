//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly || solaris

package pty

import (
	"context"
	"errors"
	"os"
	"slices"
	"unsafe"

	"golang.org/x/sys/unix"
)

func (t *unixTerminal) interrupt(ctx context.Context) error {
	return t.controlInput(func(fd int) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		if !t.started {
			return os.ErrInvalid
		}

		// TIOCGPGRP writes a 32-bit pid_t even on 64-bit kernels.
		var group int32
		if err := ioctlInner(uintptr(fd), unix.TIOCGPGRP, unsafe.Pointer(&group)); err != nil { // #nosec G103 -- Live pid_t storage and a descriptor held by controlInput.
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

func (t *unixTerminal) eofByte() (byte, error) {
	var value byte

	err := t.controlInput(func(fd int) error {
		if err := t.checkEOFLineDiscipline(fd); err != nil {
			return err
		}

		settings, err := unix.IoctlGetTermios(fd, inputTermiosGet)
		if err != nil {
			return err
		}

		eof := settings.Cc[unix.VEOF]
		if settings.Lflag&unix.ICANON == 0 || eof == inputEOFDisabled {
			return ErrUnsupported
		}

		const highBit = 0x80

		if (settings.Iflag&unix.ISTRIP != 0 && eof&highBit != 0) || inputInterceptsEOF(settings, eof) {
			return ErrUnsupported
		}

		value = eof

		return nil
	})

	return value, err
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

func (t *unixTerminal) controlInput(operation func(int) error) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return os.ErrClosed
	}

	// RawConn holds the descriptor for the entire ioctl/signal operation.
	raw, err := t.master.SyscallConn()
	if err != nil {
		return err
	}

	var operationErr error

	err = raw.Control(func(fd uintptr) { operationErr = operation(int(fd)) })

	return errors.Join(err, operationErr)
}
