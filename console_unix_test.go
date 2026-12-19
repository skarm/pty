//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package pty_test

import (
	"testing"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

func TestConsoleRawAndSize(t *testing.T) {
	terminal := newTerminal(t)
	_, slave := pty.NativeFiles(terminal)
	configureInput(t, slave, func(s *unix.Termios) {
		s.Lflag |= unix.ISIG | unix.ICANON | unix.ECHO
		s.Iflag |= unix.ICRNL
		s.Oflag |= unix.OPOST
	})
	before := readTerminalSettings(t, slave)
	state, err := pty.MakeRaw(slave)
	if err != nil {
		t.Fatal(err)
	}
	raw := readTerminalSettings(t, slave)
	if raw.Lflag&(unix.ISIG|unix.ICANON|unix.ECHO) != 0 || raw.Iflag&unix.ICRNL != 0 || raw.Oflag&unix.OPOST != 0 || raw.Cc[unix.VMIN] != 1 || raw.Cc[unix.VTIME] != 0 {
		t.Fatalf("raw settings = %+v", raw)
	}
	size := pty.Winsize{Rows: 31, Cols: 98, X: 777, Y: 555}
	if err := pty.SetSize(slave, size); err != nil {
		t.Fatal(err)
	}
	if err := pty.SetSize(slave, pty.Winsize{}); err == nil {
		t.Fatal("accepted zero size")
	}
	if err := pty.Restore(slave, state); err != nil {
		t.Fatal(err)
	}
	after := readTerminalSettings(t, slave)
	before.Lflag &^= unix.PENDIN
	after.Lflag &^= unix.PENDIN
	if after != before {
		t.Errorf("restored %+v, want %+v", after, before)
	}
	if got, err := terminal.Size(); err != nil || got != size {
		t.Fatalf("size = %+v, %v", got, err)
	}
}
