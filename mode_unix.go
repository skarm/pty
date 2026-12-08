//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package pty

import (
	"errors"
	"os"

	"github.com/skarm/pty/internal/unixpty"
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

	return unixpty.SetMode(t.slave, mode.Echo, mode.Canonical)
}
