//go:build darwin || netbsd

package unixpty

import "golang.org/x/sys/unix"

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	return bsdInputInterceptsEOF(settings, eof)
}
