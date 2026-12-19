//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package unixpty

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Termios holds a snapshot of the native terminal settings.
type Termios struct {
	native unix.Termios
}

// ReadTermios reads the native settings for file.
func ReadTermios(file *os.File, settings *Termios) error {
	return ioctl(file, inputTermiosGet, unsafe.Pointer(&settings.native)) // #nosec G103 -- Live typed termios storage passed synchronously to ioctl.
}

// SetTermios applies the native settings to file.
func SetTermios(file *os.File, settings *Termios) error {
	return ioctl(file, inputTermiosSet, unsafe.Pointer(&settings.native)) // #nosec G103 -- Live typed termios storage passed synchronously to ioctl.
}

// SetMode updates echo and canonical input processing, preserving other flags.
func SetMode(slave *os.File, echo, canonical bool) error {
	var settings Termios
	if err := ReadTermios(slave, &settings); err != nil {
		return err
	}

	if echo {
		settings.native.Lflag |= unix.ECHO
	} else {
		settings.native.Lflag &^= unix.ECHO
	}

	if canonical {
		settings.enableCanonical()
	} else {
		settings.native.Lflag &^= unix.ICANON
		settings.native.Cc[unix.VMIN] = 1
		settings.native.Cc[unix.VTIME] = 0
	}

	return SetTermios(slave, &settings)
}

// Mode reports echo and canonical input processing.
func (s Termios) Mode() (echo, canonical bool) {
	return s.native.Lflag&unix.ECHO != 0, s.native.Lflag&unix.ICANON != 0
}

// MakeRaw applies cfmakeraw semantics to the snapshot.
func (s *Termios) MakeRaw() {
	t := &s.native
	t.Iflag &^= unix.IXON | unix.ICRNL | unix.IGNCR | unix.INLCR |
		unix.ISTRIP | unix.PARMRK | unix.BRKINT | unix.IGNBRK
	t.Lflag &^= unix.ISIG | unix.IEXTEN | unix.ICANON | unix.ECHO | unix.ECHONL
	t.Oflag &^= unix.OPOST
	t.Cflag = (t.Cflag &^ (unix.PARENB | unix.CSIZE)) | unix.CS8
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
}

// PasswordMode enables canonical input and maps Enter to newline without echo.
func (s *Termios) PasswordMode() {
	s.enableCanonical()

	t := &s.native
	t.Lflag &^= unix.ECHO | unix.ECHONL
	t.Lflag |= unix.ISIG
	t.Iflag &^= unix.IGNCR | unix.INLCR
	t.Iflag |= unix.ICRNL
}

func (s *Termios) enableCanonical() {
	t := &s.native
	// Solaris and illumos reuse the EOF and EOL slots for raw read timing.
	if unix.VMIN == unix.VEOF && t.Lflag&unix.ICANON == 0 {
		t.Cc[unix.VEOF] = 4 // Ctrl+D
		t.Cc[unix.VEOL] = 0
	}

	t.Lflag |= unix.ICANON
}
