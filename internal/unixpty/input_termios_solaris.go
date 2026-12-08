package unixpty

import (
	"slices"

	"golang.org/x/sys/unix"
)

const inputTermiosGet = unix.TCGETS

// POSIX terminal disabled-character value from the platform unistd.h.
const inputEOFDisabled = 0

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	cc := settings.Cc

	switch {
	case settings.Iflag&unix.IUCLC != 0 && 'A' <= eof && eof <= 'Z':
		return true
	case settings.Lflag&unix.XCASE != 0 && eof == '\\':
		return true
	case eof == cc[unix.VERASE2]:
		return true
	case settings.Lflag&unix.ISIG != 0 && slices.Contains([]byte{cc[unix.VDSUSP], cc[unix.VSTATUS], cc[unix.VSWTCH]}, eof):
		return true
	case settings.Lflag&unix.IEXTEN != 0 && slices.Contains([]byte{cc[unix.VREPRINT], cc[unix.VDISCARD]}, eof):
		return true
	}

	return canonicalInputInterceptsEOF(settings, eof)
}
