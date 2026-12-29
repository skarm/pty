//go:build darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package unixpty

import (
	"os"

	"golang.org/x/sys/unix"
)

func readFileTermios(file *os.File) (unix.Termios, error) {
	var settings unix.Termios

	err := control(file, func(fd int) error {
		return readInputSettings(fd, &settings)
	})

	return settings, err
}
