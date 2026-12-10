//go:build freebsd || dragonfly

package unixpty

import "golang.org/x/sys/unix"

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	if eof == settings.Cc[unix.VERASE2] && (isFreeBSD || settings.Lflag&unix.EXTPROC == 0) {
		return true
	}

	return bsdInputInterceptsEOF(settings, eof)
}
