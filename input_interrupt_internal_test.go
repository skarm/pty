//go:build darwin || linux

package pty

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

type signalObservedContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

func (ctx *signalObservedContext) Err() error {
	err := ctx.Context.Err()
	ctx.once.Do(func() { close(ctx.observed) })
	return err
}

func TestInterruptCanceledWhileWaitingForTerminal(t *testing.T) {
	terminal, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	process, err := terminal.Start(t.Context(), Command{Path: "/bin/sh", Args: []string{"-c", "printf READY; exec /bin/sleep 30"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
	ready := make([]byte, len("READY"))
	if _, err := io.ReadFull(terminal, ready); err != nil || string(ready) != "READY" {
		t.Fatalf("ready = %q, %v", ready, err)
	}
	driver := terminal.driver.(*unixTerminal)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observed := &signalObservedContext{Context: ctx, observed: make(chan struct{})}
	result := make(chan error, 1)
	driver.mu.Lock()
	go func() { result <- terminal.Interrupt(observed) }()
	select {
	case <-observed.observed:
	case <-time.After(5 * time.Second):
		driver.mu.Unlock()
		t.Fatal("Interrupt did not check its context")
	}
	cancel()
	driver.mu.Unlock()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Interrupt = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Interrupt did not return")
	}
}
