//go:build darwin || netbsd

package pty

import "golang.org/x/sys/unix"

func inputInterceptsEOF(settings *unix.Termios, eof byte) bool {
	return bsdInputInterceptsEOF(settings, eof)
}
