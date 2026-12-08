package pty

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	inputTermiosGet = unix.TCGETS
	inputTermiosSet = unix.TCSETS
)

// POSIX terminal disabled-character value from the platform unistd.h.
const inputEOFDisabled = 0

func (t *unixTerminal) checkEOFLineDiscipline(masterFD int) error {
	// TIOCGETD reports the discipline of the descriptor itself, while
	// TCGETS reports slave settings with a mutable c_line field.
	var discipline int32
	// #nosec G103 -- Both ioctls write to the live discipline buffer.
	buffer := unsafe.Pointer(&discipline)
	if t.slave != nil {
		if err := ioctl(t.slave, unix.TIOCGETD, buffer); err != nil {
			return err
		}
	} else if err := t.readPeerDiscipline(masterFD, buffer); err != nil {
		return err
	}

	const nTTY = 0 // Linux UAPI N_TTY, the canonical line discipline.
	if discipline != nTTY {
		return ErrUnsupported
	}

	return nil
}

// Start closes the parent's slave so the master can reach EOF when the last
// child closes it. Open a peer only for the duration of this query.
func (t *unixTerminal) readPeerDiscipline(masterFD int, buffer unsafe.Pointer) error {
	const flags = unix.O_RDWR | unix.O_NOCTTY | unix.O_NONBLOCK | unix.O_CLOEXEC

	peer, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(masterFD), unix.TIOCGPTPEER, flags) // #nosec G115 -- masterFD is a live file descriptor.
	if errno == 0 {
		defer func() { _ = unix.Close(int(peer)) }()
		return ioctlInner(peer, unix.TIOCGETD, buffer)
	}

	if !errors.Is(errno, unix.ENOTTY) && !errors.Is(errno, unix.EINVAL) {
		return errno
	}

	// Older kernels lack TIOCGPTPEER. Use the same slave path as open.
	name, err := ptsname(t.master)
	if err != nil {
		return err
	}

	fd, err := unix.Open(name, flags, 0) // #nosec G304 -- The name comes from the live PTY master.
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()

	return ioctlInner(uintptr(fd), unix.TIOCGETD, buffer) // #nosec G115 -- fd came from a successful open.
}

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	// N_TTY handles newline before VEOF. EXTPROC bypasses canonical input.
	if eof == '\n' || settings.Lflag&unix.EXTPROC != 0 {
		return true
	}

	if settings.Lflag&unix.IEXTEN != 0 {
		if settings.Lflag&unix.ECHO != 0 && eof == settings.Cc[unix.VREPRINT] {
			return true
		}

		// The kernel's case mapping operates on ASCII and Latin-1 bytes.
		upper := ('A' <= eof && eof <= 'Z') || ('À' <= eof && eof <= 'Ö') || ('Ø' <= eof && eof <= 'Þ')
		if settings.Iflag&unix.IUCLC != 0 && upper {
			return true
		}
	}

	return canonicalInputInterceptsEOF(settings, eof)
}
