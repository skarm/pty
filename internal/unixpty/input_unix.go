//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly || solaris

package unixpty

import (
	"errors"
	"os"
	"slices"
	"unsafe"

	"golang.org/x/sys/unix"
)

// EOFByte reports the canonical EOF byte if the line discipline can interpret it.
// A nil slave means the caller has released its descriptor after starting a child.
func EOFByte(master, slave *os.File, child *os.Process) (byte, bool, error) {
	settings, err := readInputTermios(master, slave, child)
	if err != nil {
		return 0, false, err
	}

	eof := settings.Cc[unix.VEOF]
	if settings.Lflag&unix.ICANON == 0 || eof == inputEOFDisabled {
		return 0, false, nil
	}

	const highBit = 0x80

	if (settings.Iflag&unix.ISTRIP != 0 && eof&highBit != 0) || inputInterceptsEOF(&settings, eof) {
		return 0, false, nil
	}

	return eof, true, nil
}

// These actions take precedence over EOF in the ordinary canonical discipline.
func canonicalInputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	cc := settings.Cc

	switch {
	case eof == '\r' && settings.Iflag&(unix.IGNCR|unix.ICRNL) != 0:
		return true
	case eof == '\n' && settings.Iflag&unix.INLCR != 0:
		return true
	case eof == cc[unix.VERASE] || eof == cc[unix.VKILL]:
		return true
	case settings.Iflag&unix.IXON != 0 && slices.Contains([]byte{cc[unix.VSTART], cc[unix.VSTOP]}, eof):
		return true
	case settings.Lflag&unix.ISIG != 0 && slices.Contains([]byte{cc[unix.VINTR], cc[unix.VQUIT], cc[unix.VSUSP]}, eof):
		return true
	case settings.Lflag&unix.IEXTEN != 0 && slices.Contains([]byte{cc[unix.VLNEXT], cc[unix.VWERASE]}, eof):
		return true
	}

	return false
}

func control(file *os.File, operation func(int) error) error {
	// RawConn holds the descriptor for the entire ioctl/signal operation.
	raw, err := file.SyscallConn()
	if err != nil {
		return err
	}

	var operationErr error

	err = raw.Control(func(fd uintptr) { operationErr = operation(int(fd)) })

	return errors.Join(err, operationErr)
}

// readInputSettings runs inside control, while fd is held by the caller.
func readInputSettings(fd int, settings *unix.Termios) error {
	return ioctlInner(uintptr(fd), inputTermiosGet, unsafe.Pointer(settings)) // #nosec G103 G115 -- Live termios buffer and a descriptor held by control.
}
