//go:build !windows && !plan9 && !aix

package pty_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/skarm/pty"
)

func TestStopHelper(t *testing.T) {
	mode := fixtureMode("PTY_STOP_HELPER")
	if mode == "" {
		return
	}
	signals := make(chan os.Signal, 1)
	switch mode {
	case "default":
		signal.Reset(syscall.SIGTERM)
	case "handle":
		signal.Notify(signals, syscall.SIGTERM)
	case "ignore":
		signal.Ignore(syscall.SIGTERM)
	default:
		os.Exit(2)
	}
	fmt.Println("STOP_READY")
	if mode == "handle" {
		<-signals
		os.Exit(0)
	}
	// Keep passive children alive in a real read until the parent signals them.
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(3)
}

func TestProcessStop(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mode       string
		wantSignal syscall.Signal
	}{
		{"terminates_with_sigterm", "default", syscall.SIGTERM},
		{"allows_graceful_exit", "handle", 0},
		{"kills_after_deadline", "ignore", syscall.SIGKILL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forced := tc.mode == "ignore"
			if forced && testing.Short() {
				t.Skip("forced termination waits for the Stop deadline")
			}
			term := newTerminal(t)
			path, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := pty.Command{Path: path, Args: fixtureArgs("TestStopHelper"), Env: append(os.Environ(), "PTY_STOP_HELPER="+tc.mode)}
			p, err := term.Start(t.Context(), command)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Kill(); _, _ = p.Wait() })
			probe := newTerminalProbe(t, term)
			ready, stopReady := context.WithTimeout(t.Context(), 5*time.Second)
			defer stopReady()
			if err := probe.expect(ready, 0, []byte("STOP_READY")); err != nil {
				t.Fatal(err)
			}
			if err := p.Stop(canceledContext(t)); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled Stop = %v, want context.Canceled", err)
			}
			budget := 5 * time.Second
			if forced {
				budget = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			defer cancel()
			stopErr := p.Stop(ctx)
			if forced && !errors.Is(stopErr, context.DeadlineExceeded) {
				t.Fatalf("Stop = %v, want context.DeadlineExceeded", stopErr)
			}
			state, waitErr := p.Wait()
			if state == nil {
				t.Fatalf("Wait = nil, %v, want an exit state", waitErr)
			}
			if tc.wantSignal == 0 {
				if !state.Success() || waitErr != nil || stopErr != nil {
					t.Fatalf("graceful exit = %v, Wait error=%v, Stop error=%v, want success", state, waitErr, stopErr)
				}
			} else {
				status, ok := state.Sys().(syscall.WaitStatus)
				var exit *exec.ExitError
				if !ok || !status.Signaled() || status.Signal() != tc.wantSignal || !errors.As(waitErr, &exit) {
					t.Fatalf("Wait = %v, %v, want *exec.ExitError from signal %v", state, waitErr, tc.wantSignal)
				}
			}
			if !forced && !errors.Is(stopErr, waitErr) {
				t.Fatalf("Stop = %v, want cached Wait error %v", stopErr, waitErr)
			}
			if err := p.Stop(t.Context()); !errors.Is(err, waitErr) {
				t.Fatalf("Stop after Wait = %v, want cached Wait error %v", err, waitErr)
			}
		})
	}
}
