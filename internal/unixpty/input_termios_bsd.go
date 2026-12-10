//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package unixpty

import (
	"os"
	"runtime"
	"slices"

	"golang.org/x/sys/unix"
)

const (
	inputTermiosGet = unix.TIOCGETA
	inputTermiosSet = unix.TIOCSETA
	isFreeBSD       = runtime.GOOS == "freebsd"
)

// POSIX terminal disabled-character value from the platform unistd.h.
const inputEOFDisabled = 255

func readInputTermios(master, _ *os.File, _ *os.Process) (*unix.Termios, error) {
	return readFileTermios(master)
}

func bsdInputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	cc := settings.Cc

	// FreeBSD's current line discipline uses neither EXTPROC nor delayed suspend.
	if !isFreeBSD {
		// The reader checks delayed suspend even with external processing.
		if settings.Lflag&(unix.IEXTEN|unix.ISIG) == unix.IEXTEN|unix.ISIG && eof == cc[unix.VDSUSP] {
			return true
		}

		if settings.Lflag&unix.EXTPROC != 0 {
			return false
		}
	}

	if settings.Lflag&unix.IEXTEN != 0 {
		if slices.Contains([]byte{cc[unix.VREPRINT], cc[unix.VDISCARD]}, eof) {
			return true
		}

		if eof == cc[unix.VSTATUS] && (!isFreeBSD || settings.Lflag&unix.ISIG != 0) {
			return true
		}
	}

	return canonicalInputInterceptsEOF(settings, eof)
}
