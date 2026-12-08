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
	terminal := &Terminal{driver: interruptOnlyDriver{}, writeGate: make(chan struct{}, 1)}
	terminal.writeGate <- struct{}{}
	defer func() { <-terminal.writeGate }()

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
