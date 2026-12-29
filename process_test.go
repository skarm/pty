package pty_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/skarm/pty"
)

func TestTerminalExitStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(ctx, terminalFixture(t, "exit"))
	if err != nil {
		t.Fatal(err)
	}
	state, err := process.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || state == nil || state.ExitCode() != 23 {
		t.Fatalf("state=%v error=%v", state, err)
	}
}

func TestProcessCopyWaitReportsExitStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(ctx, terminalFixture(t, "hold-exit"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
	probe := newTerminalProbe(t, term)
	if err := probe.expect(ctx, 0, []byte("PTY_READY")); err != nil {
		t.Fatal(err)
	}

	copied := *process
	if _, err := term.WriteContext(ctx, []byte("done\r")); err != nil {
		t.Fatal(err)
	}
	for _, handle := range []*pty.Process{&copied, process} {
		state, err := handle.Wait()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || state == nil || state.ExitCode() != 23 {
			t.Fatalf("Wait = %v, %v; want exit 23", state, err)
		}
	}
}

type cancelAfterStartCheck struct {
	context.Context
	cancel context.CancelFunc
}

func (ctx cancelAfterStartCheck) Err() error {
	err := ctx.Context.Err()
	ctx.cancel()
	return err
}

func TestTerminalStartCanceledBeforeLaunch(t *testing.T) {
	term := newTerminal(t)
	ctx, cancel := context.WithCancel(context.Background())
	command := terminalFixture(t, "exit")
	process, err := term.Start(cancelAfterStartCheck{Context: ctx, cancel: cancel}, command)
	if process != nil {
		_, _ = process.Wait()
	}
	if process != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Start: process=%v err=%v", process, err)
	}
	process, err = term.Start(t.Context(), command)
	if err != nil {
		t.Fatalf("retry after cancellation: %v", err)
	}
	state, err := process.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || state == nil || state.ExitCode() != 23 {
		t.Fatalf("retry result: state=%v err=%v", state, err)
	}
}

func TestTerminalCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(ctx, terminalFixture(t, "hold"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
	probe := newTerminalProbe(t, term)
	readyCtx, stopReady := context.WithTimeout(t.Context(), 5*time.Second)
	defer stopReady()
	if err := probe.expect(readyCtx, 0, []byte("PTY_READY")); err != nil {
		t.Fatal(err)
	}
	cancel()
	done := make(chan error, 1)
	go func() { _, err := process.Wait(); done <- err }()
	select {
	case err := <-done:
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatalf("Wait after cancellation = %v, want *exec.ExitError", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not stop child")
	}
	// Wait can return before the cancellation callback closes the terminal.
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for {
		_, err := term.Size()
		if errors.Is(err, os.ErrClosed) {
			return
		}
		if err != nil {
			t.Fatalf("terminal size after cancellation: %v", err)
		}
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatal("cancellation did not close the terminal")
		}
	}
}

func BenchmarkStartWait(b *testing.B) {
	path, err := exec.LookPath("true")
	if err != nil {
		b.Skip(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		terminal, err := pty.Open()
		if err != nil {
			b.Fatal(err)
		}
		process, err := terminal.Start(b.Context(), pty.Command{Path: path})
		if err != nil {
			_ = terminal.Close()
			b.Fatal(err)
		}
		_, waitErr := process.Wait()
		closeErr := terminal.Close()
		if waitErr != nil || closeErr != nil {
			b.Fatal(waitErr, closeErr)
		}
	}
}

// BenchmarkStartWaitContexts includes terminal ownership and child reaping.
func BenchmarkStartWaitContexts(b *testing.B) {
	path, err := exec.LookPath("true")
	if err != nil {
		b.Skip(err)
	}
	for _, cancelable := range []bool{false, true} {
		b.Run(fmt.Sprintf("cancelable=%t", cancelable), func(b *testing.B) {
			ctx := context.Background()
			if cancelable {
				ctx = b.Context()
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				terminal, err := pty.Open()
				if err != nil {
					b.Fatal(err)
				}
				process, err := terminal.Start(ctx, pty.Command{Path: path})
				if err != nil {
					_ = terminal.Close()
					b.Fatal(err)
				}
				_, waitErr := process.Wait()
				closeErr := terminal.Close()
				if waitErr != nil || closeErr != nil {
					b.Fatal(waitErr, closeErr)
				}
			}
		})
	}
}

func TestInvalidProcess(t *testing.T) {
	for _, p := range []*pty.Process{nil, {}} {
		if pid := p.PID(); pid != 0 {
			t.Errorf("PID = %d", pid)
		}
		if err := p.Kill(); !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Kill = %v", err)
		}
		if err := p.Stop(t.Context()); !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Stop = %v", err)
		}
		if state, err := p.Wait(); state != nil || !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Wait = %v, %v", state, err)
		}
	}
}
