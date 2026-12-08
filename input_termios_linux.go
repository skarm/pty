package pty

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	inputTermiosGet = unix.TCGETS
	inputTermiosSet = unix.TCSETS
)

// POSIX terminal disabled-character value from the platform unistd.h.
const inputEOFDisabled = 0

func checkEOFLineDiscipline(slave *os.File) error {
	if slave == nil {
		return nil
	}

	// TIOCGETD reports the discipline of the descriptor itself, while
	// TCGETS reports slave settings with a mutable c_line field.
	var discipline int32
	if err := ioctl(slave, unix.TIOCGETD, unsafe.Pointer(&discipline)); err != nil { // #nosec G103 -- The ioctl writes to the live discipline buffer.
		return err
	}

	const nTTY = 0 // Linux UAPI N_TTY, the canonical line discipline.
	if discipline != nTTY {
		return ErrUnsupported
	}

	return nil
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
