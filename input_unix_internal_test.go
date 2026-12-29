//go:build !windows && !plan9 && !aix

package pty

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

func inputPipe(t *testing.T) (writer, reader *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	return writer, reader
}

type interruptOnlyDriver struct{ terminalDriver }

func (interruptOnlyDriver) interrupt(context.Context) error { return os.ErrPermission }

func TestInterruptBypassesWriteGate(t *testing.T) {
	terminal := newTerminal(interruptOnlyDriver{})
	terminal.input.gate <- struct{}{}
	defer func() { <-terminal.input.gate }()

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := terminal.Interrupt(ctx); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Interrupt with an occupied write gate = %v, want driver error", err)
	}
}

func TestWriteContextReportsAcceptedBytesOnCancellation(t *testing.T) {
	terminal, driver, reader := newInputPipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	payload := bytes.Repeat([]byte("x"), 1<<20)
	type result struct {
		n   int
		err error
	}
	written := make(chan result, 1)
	go func() { n, err := terminal.WriteContext(ctx, payload); written <- result{n, err} }()
	first := make(chan result, 1)
	var started [1]byte
	go func() { n, err := io.ReadFull(reader, started[:]); first <- result{n, err} }()
	select {
	case got := <-first:
		if got.err != nil || started[0] != payload[0] {
			t.Fatalf("first byte from active write = %q, %v", started[:got.n], got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("active write did not deliver any bytes")
	}
	cancel()
	var partial int
	select {
	case got := <-written:
		if got.n <= 0 || got.n >= len(payload) || !errors.Is(got.err, context.Canceled) {
			t.Fatalf("blocked WriteContext = %d, %v, want partial write and context.Canceled", got.n, got.err)
		}
		partial = got.n
	case <-time.After(5 * time.Second):
		t.Fatal("active write remained blocked after cancellation")
	}
	type drainResult struct {
		data []byte
		err  error
	}
	drained := make(chan drainResult, 1)
	go func() { data, err := io.ReadAll(reader); drained <- drainResult{data, err} }()
	const marker = "AFTER_CANCEL"
	followup, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	if n, err := terminal.WriteContext(followup, []byte(marker)); n != len(marker) || err != nil {
		t.Fatalf("write after cancellation = %d, %v", n, err)
	}
	if err := driver.input.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-drained:
		want := append(bytes.Clone(payload[1:partial]), marker...)
		if got.err != nil || !bytes.Equal(got.data, want) {
			t.Fatalf("input after cancellation = %d bytes, %v, want %d bytes ending in %q", len(got.data), got.err, len(want), marker)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("input did not drain after cancellation")
	}
}

// Exercise the actual Unix driver with a bounded nonblocking pipe. The first
// write can accept only a prefix, and no reader frees space until cancellation.
func TestUnixWriteContextPartialDeadline(t *testing.T) {
	writer, reader := inputPipe(t)
	t.Cleanup(func() { _ = writer.Close(); _ = reader.Close() })
	term := newTerminal(&unixTerminal{master: writer})
	payload := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	n, err := term.WriteContext(ctx, payload)
	if n <= 0 || n >= len(payload) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked write = %d, %v, want a partial write and DeadlineExceeded", n, err)
	}

	// A wrong byte count must fail the test instead of leaving ReadFull
	// waiting for bytes that the writer never sent.
	if err := reader.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, n)
	if _, err := io.ReadFull(reader, got); err != nil || !bytes.Equal(got, payload[:n]) {
		t.Fatalf("accepted prefix differs, read error = %v", err)
	}
	// A cancelable context would reset the deadline before the next write,
	// hiding a stale deadline left by the timed-out operation.
	const marker = "after"
	if k, err := term.Write([]byte(marker)); k != len(marker) || err != nil {
		t.Fatalf("follow-up = %d, %v", k, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	tail, err := io.ReadAll(reader)
	if err != nil || string(tail) != marker {
		t.Fatalf("unexpected trailing data (%d bytes), error = %v", len(tail), err)
	}
}

func TestUnixWriteContextReadOnlyPipe(t *testing.T) {
	writer, reader := inputPipe(t)
	t.Cleanup(func() { _ = writer.Close(); _ = reader.Close() })
	term := newTerminal(&unixTerminal{master: reader})
	n, err := term.WriteContext(t.Context(), []byte("x"))
	var pathErr *os.PathError
	if n != 0 || !errors.As(err, &pathErr) || pathErr.Op != "write" || pathErr.Path != reader.Name() {
		t.Fatalf("write to read-only pipe = %d, %v", n, err)
	}
}
