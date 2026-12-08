package pty_test

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/skarm/pty"
)

func TestOpenWithSizeSetsChildTerminalSize(t *testing.T) {
	testOpenWithSizeSetsChildTerminalSize(t, pty.Winsize{Rows: 37, Cols: 97})
}

func TestOpenWithSizeChild(t *testing.T) {
	if fixtureMode("PTY_INITIAL_SIZE_CHILD") != "1" {
		return
	}
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info); err != nil {
		t.Fatal(err)
	}
	reportInitialTerminalSize(t, pty.Winsize{
		Rows: uint16(info.Window.Bottom - info.Window.Top + 1),
		Cols: uint16(info.Window.Right - info.Window.Left + 1),
	})
}

func TestOpenWithSizeRejectsWindowsPixelSize(t *testing.T) {
	for _, size := range []pty.Winsize{{Rows: 37, Cols: 97, X: 1}, {Rows: 37, Cols: 97, Y: 1}} {
		term, err := pty.OpenWithSize(size)
		if term != nil {
			_ = term.Close()
		}
		if term != nil || !errors.Is(err, pty.ErrUnsupported) {
			t.Errorf("OpenWithSize(%+v) = %v, %v, want nil terminal and ErrUnsupported", size, term, err)
		}
	}
}

func TestTerminalResizeRejectsPixels(t *testing.T) {
	for _, tc := range []struct {
		name string
		size pty.Winsize
	}{
		{"nonzero_x", pty.Winsize{Rows: 30, Cols: 90, X: 10}},
		{"nonzero_y", pty.Winsize{Rows: 30, Cols: 90, Y: 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := newTerminal(t)
			if err := term.Resize(tc.size); !errors.Is(err, pty.ErrUnsupported) {
				t.Fatalf("Resize(%+v) = %v, want ErrUnsupported", tc.size, err)
			}
			want := pty.Winsize{Rows: 24, Cols: 80}
			if got, err := term.Size(); err != nil || got != want {
				t.Fatalf("Size after Resize(%+v) = %+v, %v, want %+v", tc.size, got, err, want)
			}
		})
	}
}

func TestTerminalCloseImmediatelyAfterStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(t.Context(), terminalFixture(t, "hold"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill() })

	closed := make(chan error, 1)
	go func() { closed <- term.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close immediately after Start: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Close blocked while the child was starting")
	}

	exited := make(chan *os.ProcessState, 1)
	go func() {
		state, _ := process.Wait()
		exited <- state
	}()
	select {
	case state := <-exited:
		if state == nil || uint32(state.ExitCode()) == uint32(windows.STATUS_DLL_INIT_FAILED) {
			t.Fatalf("Wait after Close = %v, want a reaped child without a DLL initialization failure", state)
		}
	case <-ctx.Done():
		t.Fatal("child did not exit after Close")
	}
}

func TestTerminalCloseWithUnreadOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(ctx, terminalFixture(t, "flood"))
	if err != nil {
		t.Fatal(err)
	}
	// Begin receiving output once so teardown occurs with an attached client.
	buf := make([]byte, 1)
	if _, err := term.Read(buf); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- term.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Close blocked without output reader")
	}
	_, _ = process.Wait()
}

// ConPTY emits screen updates rather than a byte-for-byte copy of writes.
// Drain while the child emits enough output to exercise the bounded pipes.
func TestTerminalDrainsConPTYBeforeExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(ctx, terminalFixture(t, "conpty-burst"))
	if err != nil {
		t.Fatal(err)
	}
	probe := newTerminalProbe(t, term)
	if err := probe.expect(ctx, 0, []byte("CONPTY_BURST_DONE")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(term, "done\r"); err != nil {
		t.Fatal(err)
	}
	if _, err := process.Wait(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-probe.done:
		if !errors.Is(probe.err, io.EOF) {
			t.Fatalf("read after child exit = %v, want EOF", probe.err)
		}
	case <-ctx.Done():
		t.Fatalf("output did not reach EOF: %v", ctx.Err())
	}
}
