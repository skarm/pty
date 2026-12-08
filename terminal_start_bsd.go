//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package pty

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

type unixSlaveRecovery struct {
	pendingSlave     *bsdSlaveSettings
	readRecoverySize func(*os.File, *Winsize) error // Defaults to getsize.
}

type bsdSlaveSettings struct {
	termios  unix.Termios
	size     Winsize
	captured bool
}

// recoverFailedStart runs with mu held. A child can attach the slave before
// exec fails. BSD kernels can revoke the slave when that session leader exits.
func (t *unixTerminal) recoverFailedStart(startErr error) error {
	var termios unix.Termios

	err := ioctl(t.slave, inputTermiosGet, unsafe.Pointer(&termios)) // #nosec G103 -- The ioctl writes to live Termios storage.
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
		if err := ioctl(t.master, inputTermiosGet, unsafe.Pointer(&settings.termios)); err != nil { // #nosec G103 -- Live Termios output buffer.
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

	// #nosec G304 -- The name comes from the kernel for this still-open PTY.
	slave, err := os.OpenFile(t.slave.Name(), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return fmt.Errorf("pty: reopen slave after failed Start: %w", err)
	}

	modeErr := ioctl(slave, inputTermiosSet, unsafe.Pointer(&settings.termios)) // #nosec G103 -- Saved Termios stays live across the synchronous ioctl.
	if err := errors.Join(modeErr, setsize(t.master, &settings.size)); err != nil {
		_ = slave.Close()
		return fmt.Errorf("pty: restore slave settings after failed Start: %w", err)
	}

	_ = t.slave.Close()
	t.slave = slave
	t.pendingSlave = nil

	return nil
}
