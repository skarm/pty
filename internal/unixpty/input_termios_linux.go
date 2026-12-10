package unixpty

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

func hasCanonicalDiscipline(masterFD int, slave *os.File) (bool, error) {
	// TIOCGETD reports the discipline of the descriptor itself, while
	// TCGETS reports slave settings with a mutable c_line field.
	var (
		discipline int32
		err        error
	)
	// #nosec G103 -- Both ioctls write to the live discipline buffer.
	buffer := unsafe.Pointer(&discipline)
	if slave != nil {
		err = ioctl(slave, unix.TIOCGETD, buffer)
	} else {
		err = readPeerDiscipline(masterFD, buffer)
	}

	const nTTY = 0 // Linux UAPI N_TTY, the canonical line discipline.

	return discipline == nTTY, err
}

// Open a peer only for the duration of the query so it does not hold up EOF.
func readPeerDiscipline(masterFD int, buffer unsafe.Pointer) error {
	fd, err := openPeer(masterFD, unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()

	return ioctlInner(uintptr(fd), unix.TIOCGETD, buffer) // #nosec G115 -- fd came from a successful peer ioctl.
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
