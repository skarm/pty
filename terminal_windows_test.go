package pty_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/skarm/pty"
)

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

func TestTerminalCloseWithUnreadOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
