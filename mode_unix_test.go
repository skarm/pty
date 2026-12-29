//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package pty_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

func TestTerminalMode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	term := newTerminal(t)
	if err := term.SetMode(pty.Mode{Echo: false, Canonical: false}); err != nil {
		t.Fatal(err)
	}
	process, err := term.Start(ctx, terminalFixture(t, "single"))
	if err != nil {
		t.Fatal(err)
	}
	if err := term.SetMode(pty.Mode{Echo: true, Canonical: true}); err == nil {
		t.Fatal("mode changed after start")
	}
	probe := newTerminalProbe(t, term)
	if _, err := term.Write([]byte("Q")); err != nil {
		t.Fatal(err)
	}
	if err := probe.expect(ctx, 0, []byte("RECEIVED:Q")); err != nil {
		t.Fatal(err)
	}
	if data := probe.output(); data != "RECEIVED:Q" {
		t.Fatalf("unexpected echo or data: %q", data)
	}
	if _, err := term.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := process.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	if err := term.SetMode(pty.Mode{}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed SetMode: %v", err)
	}
}

func TestTerminalSetModePreservesOtherSettings(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode pty.Mode
	}{
		{"noncanonical_silent", pty.Mode{}},
		{"noncanonical_echo", pty.Mode{Echo: true}},
		{"canonical_silent", pty.Mode{Canonical: true}},
		{"canonical_echo", pty.Mode{Echo: true, Canonical: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := newTerminal(t)
			_, slave := pty.NativeFiles(term)
			configureInput(t, slave, func(settings *unix.Termios) {
				settings.Iflag |= unix.ICRNL
				settings.Oflag |= unix.OPOST
				settings.Lflag |= unix.ISIG
				settings.Lflag &^= unix.ICANON | unix.ECHO
				if !tc.mode.Canonical {
					settings.Lflag |= unix.ICANON
				}
				if !tc.mode.Echo {
					settings.Lflag |= unix.ECHO
				}
				settings.Cc[unix.VMIN] = 3
				settings.Cc[unix.VTIME] = 7
			})
			want := readTerminalSettings(t, slave)
			if !tc.mode.Canonical {
				want.Cc[unix.VMIN] = 1
				want.Cc[unix.VTIME] = 0
			}

			if err := term.SetMode(tc.mode); err != nil {
				t.Fatalf("SetMode(%+v): %v", tc.mode, err)
			}
			if got, err := pty.GetMode(slave); err != nil || got != tc.mode {
				t.Errorf("GetMode = %+v, %v, want %+v", got, err, tc.mode)
			}
			got := readTerminalSettings(t, slave)
			mode := pty.Mode{Echo: got.Lflag&unix.ECHO != 0, Canonical: got.Lflag&unix.ICANON != 0}
			if mode != tc.mode {
				t.Errorf("slave mode = %+v, want %+v", mode, tc.mode)
			}
			want.Lflag &^= unix.ICANON | unix.ECHO
			got.Lflag &^= unix.ICANON | unix.ECHO
			if tc.mode.Canonical {
				// The kernel may mark queued input for reprocessing when ICANON is enabled.
				want.Lflag &^= unix.PENDIN
				got.Lflag &^= unix.PENDIN
			}
			if got != want {
				t.Errorf("other slave settings = %+v, want %+v", got, want)
			}
		})
	}
}

func readTerminalSettings(t *testing.T, slave *os.File) unix.Termios {
	t.Helper()

	raw, err := slave.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var got *unix.Termios
	var readErr error
	if err := raw.Control(func(fd uintptr) {
		got, readErr = unix.IoctlGetTermios(int(fd), testTermiosGet)
	}); err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatalf("read slave settings: %v", readErr)
	}
	return *got
}
