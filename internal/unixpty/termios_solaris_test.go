package unixpty

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestPasswordModeCanonicalCharacters(t *testing.T) {
	var settings Termios
	settings.MakeRaw()
	settings.PasswordMode()
	if settings.native.Cc[unix.VEOF] != 4 || settings.native.Cc[unix.VEOL] != 0 {
		t.Fatal("raw timing values carried into canonical input")
	}
	settings.native.Cc[unix.VEOF] = 7
	settings.native.Cc[unix.VEOL] = ';'
	settings.PasswordMode()
	if settings.native.Cc[unix.VEOF] != 7 || settings.native.Cc[unix.VEOL] != ';' {
		t.Fatal("custom canonical characters overwritten")
	}
}
