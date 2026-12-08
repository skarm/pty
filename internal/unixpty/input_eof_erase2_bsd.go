//go:build freebsd || dragonfly

package unixpty

import (
	"runtime"

	"golang.org/x/sys/unix"
)

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	if eof == settings.Cc[unix.VERASE2] && (runtime.GOOS == "freebsd" || settings.Lflag&unix.EXTPROC == 0) {
		return true
	}

	return bsdInputInterceptsEOF(settings, eof)
}
