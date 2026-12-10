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
	testTermiosGet  = unix.TCGETS
	testTermiosSet  = unix.TCSETS
	testEOFDisabled = 0
)

func TestTerminalSendEOFLinuxLineDiscipline(t *testing.T) {
	for _, test := range []struct {
		name      string
		configure func(*unix.Termios)
	}{
		{"newline", func(settings *unix.Termios) {
			settings.Iflag &^= unix.INLCR
			settings.Cc[unix.VEOF] = '\n'
		}},
		{"uppercase mapping", func(settings *unix.Termios) {
			settings.Iflag |= unix.IUCLC
			settings.Lflag |= unix.IEXTEN
			settings.Cc[unix.VEOF] = 'A'
		}},
		{"external processing", func(settings *unix.Termios) {
			settings.Lflag |= unix.EXTPROC
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTerminal(t)
			_, slave := pty.NativeFiles(terminal)
			configureInput(t, slave, func(settings *unix.Termios) {
				settings.Lflag |= unix.ICANON
				test.configure(settings)
			})
			if n, err := terminal.SendEOF(t.Context()); n != 0 || !errors.Is(err, pty.ErrUnsupported) {
				t.Fatalf("SendEOF = %d, %v; want no write and ErrUnsupported", n, err)
			}
		})
	}
}

func TestTerminalSendEOFRejectsLinuxNoncanonicalDiscipline(t *testing.T) {
	term := newTerminal(t)
	_, slave := pty.NativeFiles(term)
	raw, err := slave.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	const nNull = 27 // Linux UAPI N_NULL.
	var setErr error
	if err := raw.Control(func(fd uintptr) {
		setErr = unix.IoctlSetPointerInt(int(fd), unix.TIOCSETD, nNull)
	}); err != nil {
		t.Fatal(err)
	}
	if errors.Is(setErr, unix.EINVAL) || errors.Is(setErr, unix.EPERM) || errors.Is(setErr, unix.ENODEV) {
		t.Skipf("N_NULL line discipline unavailable: %v", setErr)
	}
	if setErr != nil {
		t.Fatalf("set N_NULL on slave: %v", setErr)
	}
	if n, err := term.SendEOF(t.Context()); n != 0 || !errors.Is(err, pty.ErrUnsupported) {
		t.Fatalf("SendEOF with N_NULL = %d, %v, want 0 and ErrUnsupported", n, err)
	}

	child, err := term.Start(t.Context(), pty.Command{Path: "/bin/sleep", Args: []string{"30"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Kill(); _, _ = child.Wait() })

	if n, err := term.SendEOF(t.Context()); n != 0 || !errors.Is(err, pty.ErrUnsupported) {
		t.Fatalf("SendEOF with N_NULL after Start = %d, %v, want 0 and ErrUnsupported", n, err)
	}
}

func TestTerminalSendEOFAfterStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	terminal := newTerminal(t)
	if err := terminal.SetMode(pty.Mode{Canonical: true, Echo: false}); err != nil {
		t.Fatal(err)
	}
	child, err := terminal.Start(ctx, pty.Command{Path: "/bin/cat"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Kill(); _, _ = child.Wait() })
	probe := newTerminalProbe(t, terminal)

	pending := []byte("pending input without a newline")
	if n, err := terminal.WriteContext(ctx, pending); n != len(pending) || err != nil {
		t.Fatalf("write pending line = %d, %v; want %d, nil", n, err, len(pending))
	}
	if n, err := terminal.SendEOF(ctx); n != 1 || err != nil {
		t.Fatalf("SendEOF with pending line = %d, %v; want 1, nil", n, err)
	}
	if err := probe.expect(ctx, 0, pending); err != nil {
		t.Fatalf("cat did not receive the pending line: %v", err)
	}
	if n, err := terminal.SendEOF(ctx); n != 1 || err != nil {
		t.Fatalf("SendEOF with empty line = %d, %v; want 1, nil", n, err)
	}
	if _, err := child.Wait(); err != nil {
		t.Fatalf("cat did not exit successfully after EOF: %v", err)
	}
}

func TestTerminalSendEOFUsesDisciplineInsteadOfTermiosLine(t *testing.T) {
	term := newTerminal(t)
	_, slave := pty.NativeFiles(term)
	configureInput(t, slave, func(settings *unix.Termios) {
		settings.Lflag |= unix.ICANON
		settings.Line = 27 // Merely changing c_line leaves the slave in N_TTY.
	})
	if n, err := term.SendEOF(t.Context()); n != 1 || err != nil {
		t.Fatalf("SendEOF with default line discipline = %d, %v, want 1 and nil", n, err)
	}
	expectInputEOF(t, slave)
}
