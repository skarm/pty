//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly || solaris

package pty

import (
	"context"
	"os"

	"github.com/skarm/pty/internal/unixpty"
)

func (t *unixTerminal) interrupt(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return os.ErrClosed
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if !t.started {
		return os.ErrInvalid
	}

	return unixpty.Interrupt(ctx, t.master)
}

func (t *unixTerminal) eofByte() (byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return 0, os.ErrClosed
	}

	value, supported, err := unixpty.EOFByte(t.master, t.slave, t.process)
	if err != nil {
		return 0, err
	}

	if !supported {
		return 0, ErrUnsupported
	}

	return value, nil
}
