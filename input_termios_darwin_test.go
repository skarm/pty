package pty_test

import (
	"testing"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

const (
	testTermiosGet = unix.TIOCGETA
	testTermiosSet = unix.TIOCSETA
)

const testEOFDisabled = 255

func TestTerminalSendEOFDarwinExternalProcessing(t *testing.T) {
	terminal := newTerminal(t)
	master, slave := pty.NativeFiles(terminal)
	raw, err := master.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		ioctlErr = unix.IoctlSetPointerInt(int(fd), unix.TIOCEXT, 1)
	}); err != nil {
		t.Fatal(err)
	}
	if ioctlErr != nil {
		t.Fatal(ioctlErr)
	}
	configureInput(t, slave, func(settings *unix.Termios) {
		if settings.Lflag&unix.EXTPROC == 0 {
			t.Error("TIOCEXT did not enable external processing")
		}
		settings.Lflag |= unix.ICANON
		settings.Iflag &^= unix.IGNCR
		settings.Iflag |= unix.ICRNL
		settings.Cc[unix.VEOF] = '\r'
	})
	if n, err := terminal.SendEOF(t.Context()); n != 1 || err != nil {
		t.Fatalf("SendEOF with external processing = %d, %v", n, err)
	}
	expectInputEOF(t, slave)
}
