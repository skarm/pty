//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package pty_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

func TestReadPassword(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		err               error
	}{
		{"text", "пароль 42\r", "пароль 42", nil},
		{"two lines", "first\nsecond\n", "first", nil},
		{"empty", "\n", "", nil},
		{"erase", "ab\bcd\n", "acd", nil},
		{"erase UTF-8", "я\bX\n", "X", nil},
		{"eof", "\x04", "", io.EOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			terminal := newTerminal(t)
			probe := newTerminalProbe(t, terminal)
			_, slave := pty.NativeFiles(terminal)
			configureInput(t, slave, func(s *unix.Termios) {
				s.Lflag |= unix.ECHO | unix.ECHONL | unix.ICANON
				s.Cc[unix.VEOF] = 4
				s.Cc[unix.VERASE] = 127
			})
			before := readTerminalSettings(t, slave)
			done := make(chan struct{})
			_, wantRemaining, _ := strings.Cut(tc.input, "\n")
			var remaining string
			var password []byte
			var readErr error
			go func() {
				defer close(done)
				password, readErr = pty.ReadPassword(slave)
				if readErr == nil && wantRemaining != "" {
					buf := make([]byte, len(wantRemaining))
					_, readErr = io.ReadFull(slave, buf)
					remaining = string(buf)
				}
			}()
			for readTerminalSettings(t, slave).Lflag&unix.ECHO != 0 {
				select {
				case <-done:
					t.Fatalf("returned before input: %v", readErr)
				case <-ctx.Done():
					t.Fatal("echo still enabled")
				case <-time.After(time.Millisecond):
				}
			}
			if _, err := terminal.WriteContext(ctx, []byte(tc.input)); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("ReadPassword blocked")
			}
			if string(password) != tc.want || !errors.Is(readErr, tc.err) {
				t.Fatalf("unexpected password or error: %v", readErr)
			}
			if remaining != wantRemaining {
				t.Fatalf("remaining input = %q, want %q", remaining, wantRemaining)
			}
			if after := readTerminalSettings(t, slave); after != before {
				t.Error("terminal settings changed")
			}
			if _, err := slave.WriteString("done"); err != nil {
				t.Fatal(err)
			}
			if err := probe.expect(ctx, 0, []byte("done")); err != nil {
				t.Fatal(err)
			}
			if probe.output() != "done" {
				t.Error("unexpected echo")
			}
		})
	}
}
