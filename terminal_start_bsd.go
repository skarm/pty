//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package pty

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/skarm/pty/internal/unixpty"
)

type unixSlaveRecovery struct {
	pendingSlave     *bsdSlaveSettings
	readRecoverySize func(*os.File, *Winsize) error // Defaults to getsize.
}

type bsdSlaveSettings struct {
	termios  unixpty.Termios
	size     Winsize
	captured bool
}

// recoverFailedStart runs with mu held. A child can attach the slave before
// exec fails. BSD kernels can revoke the slave when that session leader exits.
func (t *unixTerminal) recoverFailedStart(startErr error) error {
	var termios unixpty.Termios

	err := unixpty.ReadTermios(t.slave, &termios)
	if !errors.Is(err, syscall.ENOTTY) && !errors.Is(err, syscall.EBADF) && !errors.Is(err, syscall.EIO) && !errors.Is(err, syscall.ENXIO) {
		return startErr
	}

	// Retain the need to recover even if reading the settings fails.
	t.pendingSlave = &bsdSlaveSettings{}
	if err := t.restoreSlave(); err != nil {
		return errors.Join(startErr, err)
	}

	return startErr
}

// restoreSlave publishes the replacement only once both settings are restored.
// The caller must hold t.mu for writing.
// On failure another Start or SetMode retries recovery.
func (t *unixTerminal) restoreSlave() error {
	settings := t.pendingSlave
	if settings == nil {
		return nil
	}

	if !settings.captured {
		// The master retains the settings until the slave is opened again.
		if err := unixpty.ReadTermios(t.master, &settings.termios); err != nil {
			return fmt.Errorf("pty: read mode before reopening slave: %w", err)
		}
	}

	readSize := t.readRecoverySize
	if readSize == nil {
		readSize = getsize
	}

	var current Winsize
	if err := readSize(t.master, &current); err != nil {
		return fmt.Errorf("pty: read size before reopening slave: %w", err)
	}

	// Honor resizes made during recovery unless a previous unsuccessful
	// reopen cleared the kernel's size.
	if !settings.captured || current != (Winsize{}) {
		settings.size = current
	}

	settings.captured = true

	slave, err := unixpty.ReopenSlave(t.slave)
	if err != nil {
		return fmt.Errorf("pty: reopen slave after failed Start: %w", err)
	}

	modeErr := unixpty.SetTermios(slave, &settings.termios)
	if err := errors.Join(modeErr, setsize(t.master, &settings.size)); err != nil {
		_ = slave.Close()
		return fmt.Errorf("pty: restore slave settings after failed Start: %w", err)
	}

	_ = t.slave.Close()
	t.slave = slave
	t.pendingSlave = nil

	return nil
}
