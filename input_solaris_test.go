package pty_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

const (
	testTermiosGet = unix.TCGETS
	testTermiosSet = unix.TCSETS
)

func TestTerminalSendEOFSolaris(t *testing.T) {
	for _, test := range []struct {
		name      string
		started   bool
		configure func(*unix.Termios)
		wantErr   error
	}{
		{name: "before Start"},
		{name: "after Start", started: true},
		{name: "inactive delayed suspend", started: true, configure: func(settings *unix.Termios) {
			settings.Lflag |= unix.ISIG
			settings.Lflag &^= unix.IEXTEN
			settings.Cc[unix.VDSUSP] = 7
		}},
		{name: "active delayed suspend", started: true, configure: func(settings *unix.Termios) {
			settings.Lflag |= unix.ISIG | unix.IEXTEN
			settings.Cc[unix.VDSUSP] = 7
		}, wantErr: pty.ErrUnsupported},
		{name: "backslash EOF with XCASE", started: true, configure: func(settings *unix.Termios) {
			settings.Lflag |= unix.XCASE | unix.IEXTEN
			settings.Cc[unix.VEOF] = '\\'
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			term := newTerminal(t)
			_, slave := pty.NativeFiles(term)
			configureInput(t, slave, func(settings *unix.Termios) {
				settings.Lflag |= unix.ICANON
				settings.Lflag &^= unix.ECHO
				settings.Cc[unix.VEOF] = 7
				if test.configure != nil {
					test.configure(settings)
				}
			})

			start := func() *pty.Process {
				child, err := term.Start(ctx, pty.Command{Path: "/usr/bin/cat"})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = child.Kill(); _, _ = child.Wait() })
				return child
			}
			var child *pty.Process
			if test.started {
				child = start()
			}
			n, err := term.SendEOF(ctx)
			if test.wantErr != nil {
				if n != 0 || !errors.Is(err, test.wantErr) {
					t.Fatalf("SendEOF = %d, %v; want 0, %v", n, err, test.wantErr)
				}
				return
			}
			if n != 1 || err != nil {
				t.Fatalf("SendEOF = %d, %v; want 1, nil", n, err)
			}
			if child == nil {
				child = start()
			}
			if _, err := child.Wait(); err != nil {
				t.Fatalf("cat did not exit successfully after EOF: %v", err)
			}
		})
	}
}
