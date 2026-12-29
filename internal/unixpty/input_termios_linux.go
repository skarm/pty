package unixpty

import (
	"errors"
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

func readInputTermios(master, slave *os.File, child *os.Process) (unix.Termios, error) {
	var settings unix.Termios

	err := control(master, func(fd int) error {
		// A zero result leaves ICANON clear for unsupported disciplines.
		canonical, err := hasCanonicalDiscipline(fd, slave, child)
		if err != nil || !canonical {
			return err
		}

		return readInputSettings(fd, &settings)
	})

	return settings, err
}

func hasCanonicalDiscipline(masterFD int, slave *os.File, child *os.Process) (bool, error) {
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
		err = readPeerDiscipline(masterFD, child, buffer)
	}

	const nTTY = 0 // Linux UAPI N_TTY, the canonical line discipline.

	return discipline == nTTY, err
}

// Hold the peer only for the duration of the query so it does not hold up EOF.
func readPeerDiscipline(masterFD int, child *os.Process, buffer unsafe.Pointer) error {
	fd, err := openPeer(masterFD, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK)
	if errors.Is(err, unix.EBUSY) && child != nil {
		return readExclusivePeerDiscipline(masterFD, child, buffer)
	}

	if err != nil {
		return err
	}

	defer func() { _ = unix.Close(fd) }()

	return ioctlInner(uintptr(fd), unix.TIOCGETD, buffer) // #nosec G115 -- fd is a live peer descriptor.
}

func readExclusivePeerDiscipline(masterFD int, child *os.Process, buffer unsafe.Pointer) error {
	// O_PATH identifies the slave in this devpts instance without opening the tty.
	pathFD, err := openPeer(masterFD, unix.O_PATH)
	if err != nil {
		return unix.EBUSY
	}
	defer func() { _ = unix.Close(pathFD) }()

	var peer unix.Stat_t
	if err := unix.Fstat(pathFD, &peer); err != nil {
		return unix.EBUSY
	}

	// If there is no process handle or usable descriptor, preserve the reopen error.
	queried := false
	_ = child.WithHandle(func(handle uintptr) {
		// The child may have redirected any of the stdio descriptors it inherited.
		for stdio := range 3 {
			fd, err := unix.PidfdGetfd(int(handle), stdio, 0) // #nosec G115 -- On Linux the handle is a live pidfd.
			if err != nil {
				continue
			}

			var stat unix.Stat_t
			if unix.Fstat(fd, &stat) == nil && stat.Dev == peer.Dev && stat.Ino == peer.Ino {
				queried = ioctlInner(uintptr(fd), unix.TIOCGETD, buffer) == nil // #nosec G115 -- pidfd_getfd returned the descriptor.
			}

			_ = unix.Close(fd)

			if queried {
				return
			}
		}
	})

	if !queried {
		return unix.EBUSY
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
