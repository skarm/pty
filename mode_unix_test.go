//go:build linux || darwin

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
	probe.mu.Lock()
	data := string(probe.data)
	probe.mu.Unlock()
	if data != "RECEIVED:Q" {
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
	term := newTerminal(t)
	_, slave := pty.NativeFiles(term)
	var want unix.Termios
	configureInput(t, slave, func(settings *unix.Termios) {
		settings.Iflag |= unix.ICRNL
		settings.Oflag |= unix.OPOST
		settings.Lflag |= unix.ISIG | unix.ICANON | unix.ECHO
		settings.Cc[unix.VMIN] = 3
		settings.Cc[unix.VTIME] = 7
		want = *settings
	})
	want.Lflag &^= unix.ICANON | unix.ECHO
	want.Cc[unix.VMIN] = 1
	want.Cc[unix.VTIME] = 0
	if err := term.SetMode(pty.Mode{}); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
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
	if *got != want {
		t.Fatalf("slave settings after SetMode = %+v, want %+v", *got, want)
	}
}
