package unixpty

import (
	"context"
	"os"
	"slices"

	"golang.org/x/sys/unix"
)

const inputTermiosGet = unix.TCGETS
const inputTermiosSet = unix.TCSETS

// POSIX terminal disabled-character value from the platform unistd.h.
const inputEOFDisabled = 0

// Interrupt passes SIGINT to the slave STREAMS terminal's foreground group.
// The master itself has no controlling session to query with TIOCGPGRP.
func Interrupt(ctx context.Context, master *os.File) error {
	return control(master, func(fd int) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		return unix.IoctlSetInt(fd, unix.TIOCSIGNAL, int(unix.SIGINT))
	})
}

func readInputTermios(master, slave *os.File, _ *os.Process) (unix.Termios, error) {
	// TCGETS is served by the slave's line discipline. After Start, reopen
	// the slave only for this query so it does not keep the terminal alive.
	if slave == nil {
		name, err := ptsname(master)
		if err != nil {
			return unix.Termios{}, err
		}

		slave, err = os.OpenFile(name, os.O_RDONLY|unix.O_NOCTTY|unix.O_NONBLOCK, 0) // #nosec G304 -- ptsname derives the slave path from the kernel device number.
		if err != nil {
			return unix.Termios{}, err
		}

		defer func() { _ = slave.Close() }()
	}

	return readFileTermios(slave)
}

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	cc := settings.Cc

	switch {
	case settings.Iflag&unix.IUCLC != 0 && 'A' <= eof && eof <= 'Z':
		return true
	case eof == cc[unix.VERASE2]:
		return true
	case settings.Lflag&(unix.ISIG|unix.IEXTEN) == unix.ISIG|unix.IEXTEN && eof == cc[unix.VDSUSP]:
		return true
	case settings.Lflag&unix.ISIG != 0 && slices.Contains([]byte{cc[unix.VSTATUS], cc[unix.VSWTCH]}, eof):
		return true
	case settings.Lflag&unix.IEXTEN != 0 && slices.Contains([]byte{cc[unix.VREPRINT], cc[unix.VDISCARD]}, eof):
		return true
	}

	return canonicalInputInterceptsEOF(settings, eof)
}
