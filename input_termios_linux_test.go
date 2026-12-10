package pty_test

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

const (
	testTermiosGet    = unix.TCGETS
	testTermiosSet    = unix.TCSETS
	testEOFDisabled   = 0
	exclusiveEOFReady = "EXCLUSIVE_EOF_READY"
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

func TestTerminalSendEOFExclusiveLinuxSlave(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"inherited-stdin", "redirected-stdin", "closed-stdin", "opath-stdin"} {
		t.Run(mode, func(t *testing.T) {
			checkSendEOFExclusiveLinuxSlave(t, pty.Command{
				Path: path,
				Args: fixtureArgs("TestExclusiveEOFChild"),
				Env:  append(os.Environ(), "PTY_EXCLUSIVE_EOF_CHILD="+mode),
			})
		})
	}
}

func checkSendEOFExclusiveLinuxSlave(t *testing.T, command pty.Command) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	terminal := newTerminal(t)
	master, _ := pty.NativeFiles(terminal)
	child, err := terminal.Start(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Kill(); _, _ = child.Wait() })
	probe := newTerminalProbe(t, terminal)
	if err := probe.expect(ctx, 0, []byte(exclusiveEOFReady)); err != nil {
		t.Fatalf("child setup: %v; output: %q", err, probe.output())
	}

	masterConn, err := master.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var reopenErr unix.Errno
	if err := masterConn.Control(func(fd uintptr) {
		peer, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, unix.TIOCGPTPEER, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC)
		reopenErr = errno
		if errno == 0 {
			_ = unix.Close(int(peer)) // #nosec G115 -- The ioctl returned a live file descriptor.
		}
	}); err != nil {
		t.Fatal(err)
	}
	if reopenErr == 0 {
		t.Skip("this process can reopen an exclusive slave")
	}
	if reopenErr != unix.EBUSY {
		t.Fatalf("reopen exclusive slave: %v, want EBUSY", reopenErr)
	}

	err = checkLinuxPidfdGetfd(child.PID(), 1)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
		t.Logf("pidfd_getfd unavailable (%v), checking preserved EBUSY", err)
		if n, err := terminal.SendEOF(ctx); n != 0 || !errors.Is(err, unix.EBUSY) {
			t.Fatalf("SendEOF on exclusive slave = %d, %v, want 0, EBUSY", n, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("check access to child stdout: %v", err)
	}

	if n, err := terminal.SendEOF(ctx); n != 1 || err != nil {
		t.Fatalf("SendEOF on exclusive slave = %d, %v, want 1, nil", n, err)
	}
	if _, err := child.Wait(); err != nil {
		t.Fatalf("child did not exit successfully after EOF: %v; output: %q", err, probe.output())
	}
	select {
	case <-probe.done:
		if !errors.Is(probe.err, io.EOF) {
			t.Fatalf("master read after child exited: %v, want EOF", probe.err)
		}
	case <-ctx.Done():
		t.Fatalf("master did not reach EOF after child exited: %v", ctx.Err())
	}
}

func checkLinuxPidfdGetfd(childPID, targetFD int) error {
	pidfd, err := unix.PidfdOpen(childPID, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(pidfd) }()

	fd, err := unix.PidfdGetfd(pidfd, targetFD, 0)
	if err != nil {
		return err
	}
	return unix.Close(fd)
}

func TestExclusiveEOFChild(t *testing.T) {
	mode := fixtureMode("PTY_EXCLUSIVE_EOF_CHILD")
	if mode == "" {
		return
	}
	if err := unix.IoctlSetInt(int(os.Stdout.Fd()), unix.TIOCEXCL, 0); err != nil {
		t.Fatalf("make slave exclusive: %v", err)
	}
	configureInput(t, os.Stdout, func(settings *unix.Termios) {
		settings.Lflag |= unix.ICANON
		settings.Cc[unix.VEOF] = 7 // Use Ctrl+G so hard-coding Ctrl+D fails.
	})

	input := os.Stdin
	if mode != "inherited-stdin" {
		redirectExclusiveEOFChildStdio(t, mode)
		// Start attaches the read/write slave to stdout.
		input = os.Stdout
	}
	if _, err := io.WriteString(os.Stdout, exclusiveEOFReady); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if n, err := input.Read(b[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("child read from PTY = %d, %v, want 0, EOF", n, err)
	}
}

func redirectExclusiveEOFChildStdio(t *testing.T, mode string) {
	t.Helper()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if err := unix.Dup3(int(null.Fd()), int(os.Stderr.Fd()), 0); err != nil {
		t.Fatalf("redirect stderr: %v", err)
	}

	switch mode {
	case "redirected-stdin":
		if err := unix.Dup3(int(null.Fd()), int(os.Stdin.Fd()), 0); err != nil {
			t.Fatalf("redirect stdin: %v", err)
		}
	case "closed-stdin":
		if err := os.Stdin.Close(); err != nil {
			t.Fatalf("close stdin: %v", err)
		}
	case "opath-stdin":
		// Resolve stdout's slave without reopening the exclusive tty.
		fd, err := unix.Open("/proc/self/fd/1", unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatalf("open slave with O_PATH: %v", err)
		}
		defer unix.Close(fd)
		if err := unix.Dup3(fd, int(os.Stdin.Fd()), 0); err != nil {
			t.Fatalf("replace stdin with O_PATH descriptor: %v", err)
		}
	default:
		t.Fatalf("unknown EOF fixture mode %q", mode)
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
