package pty_test

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/skarm/pty"
)

const fixtureMarker = "pty-test-child"

func fixtureArgs(test string, args ...string) []string {
	return append([]string{"-test.run=^" + test + "$", "--", fixtureMarker}, args...)
}

func fixtureMode(key string) string {
	args := flag.Args()
	if len(args) == 0 || args[0] != fixtureMarker {
		return ""
	}
	return os.Getenv(key)
}

func newTerminal(t *testing.T) *pty.Terminal {
	t.Helper()
	terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := terminal.Close(); err != nil {
			t.Error(err)
		}
	})
	return terminal
}

func terminalFixture(t *testing.T, mode string, extra ...string) pty.Command {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return pty.Command{Path: path, Args: fixtureArgs("TestTerminalHelperProcess", extra...), Env: append(os.Environ(), "PTY_TERMINAL_CHILD="+mode, "PTY_TERMINAL_ENV=значение")}
}

// terminalProbe is a raw byte test driver. A mark prevents a previous turn
// from satisfying an expectation in the current turn.
type terminalProbe struct {
	mu      sync.Mutex
	data    []byte
	err     error
	changed chan struct{}
	done    chan struct{}
}

func newTerminalProbe(t *testing.T, term *pty.Terminal) *terminalProbe {
	t.Helper()
	p := &terminalProbe{changed: make(chan struct{}), done: make(chan struct{})}
	t.Cleanup(func() {
		if err := term.Close(); err != nil {
			t.Errorf("Close during probe cleanup: %v", err)
		}
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			t.Error("terminal reader remained active during cleanup")
		}
	})
	go func() {
		defer close(p.done)
		buf := make([]byte, 4096)
		for {
			n, err := term.Read(buf)
			p.mu.Lock()
			p.data = append(p.data, buf[:n]...)
			p.err = err
			close(p.changed)
			p.changed = make(chan struct{})
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return p
}

func (p *terminalProbe) mark() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.data)
}

func (p *terminalProbe) expect(ctx context.Context, after int, pattern []byte) error {
	for {
		p.mu.Lock()
		if bytes.Contains(p.data[after:], pattern) {
			p.mu.Unlock()
			return nil
		}
		err, changed := p.err, p.changed
		p.mu.Unlock()
		if err != nil {
			return fmt.Errorf("terminal ended before %q: %w", pattern, err)
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return fmt.Errorf("waiting for %q: %w", pattern, ctx.Err())
		}
	}
}

func (p *terminalProbe) output() string {
	p.mu.Lock()
	v := string(p.data)
	p.mu.Unlock()

	return v
}
