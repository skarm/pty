package pty

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

type unixSlaveRecovery struct {
	pendingSlave *darwinSlaveSettings
}

type darwinSlaveSettings struct {
	termios syscall.Termios
	size    Winsize
}

// recoverFailedStart runs with mu held. A child can attach the slave before
// exec fails. Darwin revokes the slave when that session leader exits.
func (t *unixTerminal) recoverFailedStart(startErr error) error {
	var settings darwinSlaveSettings

	err := ioctl(t.slave, syscall.TIOCGETA, unsafe.Pointer(&settings.termios)) // #nosec G103 -- The ioctl writes to live Termios storage.
	if !errors.Is(err, syscall.ENOTTY) {
		return startErr
	}

	// The master retains the settings until the slave is opened again.
	if err := ioctl(t.master, syscall.TIOCGETA, unsafe.Pointer(&settings.termios)); err != nil { // #nosec G103 -- Live Termios output buffer.
		return errors.Join(startErr, fmt.Errorf("pty: read mode after failed Start: %w", err))
	}

	if err := getsize(t.master, &settings.size); err != nil {
		return errors.Join(startErr, fmt.Errorf("pty: read size after failed Start: %w", err))
	}

	t.pendingSlave = &settings
	if err := t.restoreSlave(); err != nil {
		return errors.Join(startErr, err)
	}

	return startErr
}

// restoreSlave publishes the replacement only once both settings are restored.
// On failure the snapshot stays available for another Start or SetMode.
func (t *unixTerminal) restoreSlave() error {
	settings := t.pendingSlave
	if settings == nil {
		return nil
	}

	// Resize may have changed the master while recovery was pending. A
	// previous unsuccessful reopen can leave the kernel's size at zero.
	var current Winsize
	if err := getsize(t.master, &current); err != nil {
		return fmt.Errorf("pty: read size before reopening slave: %w", err)
	}

	if current != (Winsize{}) {
		settings.size = current
	}

	// #nosec G304 -- The name comes from the kernel for this still-open PTY.
	slave, err := os.OpenFile(t.slave.Name(), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return fmt.Errorf("pty: reopen slave after failed Start: %w", err)
	}

	modeErr := ioctl(slave, syscall.TIOCSETA, unsafe.Pointer(&settings.termios)) // #nosec G103 -- Saved Termios stays live across the synchronous ioctl.
	if err := errors.Join(modeErr, setsize(t.master, &settings.size)); err != nil {
		_ = slave.Close()
		return fmt.Errorf("pty: restore slave settings after failed Start: %w", err)
	}

	_ = t.slave.Close()
	t.slave = slave
	t.pendingSlave = nil

	return nil
}
