package unixpty

import "golang.org/x/sys/unix"

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	if settings.Lflag&unix.EXTPROC == 0 && settings.Iflag&unix.IUCLC != 0 {
		if ('A' <= eof && eof <= 'Z') || (settings.Lflag&unix.XCASE != 0 && eof == '\\') {
			return true
		}
	}

	return bsdInputInterceptsEOF(settings, eof)
}
