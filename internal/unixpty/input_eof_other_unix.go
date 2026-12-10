//go:build darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package unixpty

import (
	"os"

	"golang.org/x/sys/unix"
)

func readFileTermios(file *os.File) (*unix.Termios, error) {
	var settings *unix.Termios

	err := control(file, func(fd int) (err error) {
		settings, err = unix.IoctlGetTermios(fd, inputTermiosGet)
		return err
	})

	return settings, err
}
