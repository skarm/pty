package pty_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skarm/pty"
)

func TestTerminalWindowsStopUnsupported(t *testing.T) {
	term := newTerminal(t)
	process, err := term.Start(t.Context(), terminalFixture(t, "hold"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })

	if err := process.Stop(t.Context()); !errors.Is(err, pty.ErrUnsupported) {
		t.Fatalf("Stop while running = %v", err)
	}
	if err := process.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := process.Wait(); err == nil {
		t.Fatal("killed process reported success")
	}
	if err := process.Stop(t.Context()); !errors.Is(err, pty.ErrUnsupported) {
		t.Fatalf("Stop after Wait = %v", err)
	}
}

// TestTerminalWindowsExecutableLookup checks PATHEXT resolution against os/exec.
func TestTerminalWindowsExecutableLookup(t *testing.T) {
	t.Setenv("PATHEXT", ".EXE")
	source := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	input, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	path := filepath.Join(t.TempDir(), "pty child.exe")
	output, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(output, input)
	closeErr := output.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatal(copyErr, closeErr)
	}
	withoutExtension := strings.TrimSuffix(path, ".exe")
	resolved, err := exec.LookPath(withoutExtension)
	if err != nil || !strings.EqualFold(resolved, path) {
		t.Fatalf("os/exec oracle: path=%q error=%v", resolved, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := pty.Command{Path: withoutExtension, Args: []string{"/d", "/c", "exit", "23"}}
	process, err := newTerminal(t).Start(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	state, err := process.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || state == nil || state.ExitCode() != 23 {
		t.Fatalf("state=%v error=%v context=%v", state, err, ctx.Err())
	}
}

func TestTerminalWindowsRejectsBatchTargets(t *testing.T) {
	t.Setenv("PATHEXT", ".EXE;.BAT;.CMD")
	for _, tc := range []struct {
		name   string
		target string
		lookup string
	}{
		{name: "explicit batch", target: "child.bat", lookup: "child.bat"},
		{name: "mixed case", target: "child.CmD", lookup: "child.CmD"},
		{name: "extension lookup", target: "child.cmd", lookup: "child"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := newTerminal(t)
			dir := t.TempDir()
			// Lookup only needs an existing file. Keep the fixture inert.
			if err := os.WriteFile(filepath.Join(dir, tc.target), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			process, err := term.Start(t.Context(), pty.Command{Path: filepath.Join(dir, tc.lookup)})
			if process != nil {
				_ = process.Kill()
				_, _ = process.Wait()
				t.Fatal("Start launched a batch target")
			}
			if !errors.Is(err, pty.ErrUnsupported) {
				t.Fatalf("Start returned %v, want ErrUnsupported", err)
			}
		})
	}
}

// TestTerminalWindowsRedirectedParent keeps child I/O inside its ConPTY when
// the hosting process has pipe-backed standard handles, as in services and CI.
func TestTerminalWindowsRedirectedParent(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, "-test.run=^TestTerminalRoundTrip$", "-test.v")
	command.Stdin = strings.NewReader("")
	if output, err := command.CombinedOutput(); err != nil || !bytes.Contains(output, []byte("--- PASS: TestTerminalRoundTrip (")) {
		t.Fatalf("round trip from redirected parent: %v\n%s", err, output)
	}
}

func TestTerminalWindowsExplicitExtension(t *testing.T) {
	t.Setenv("PATHEXT", ".EXE;.CMD")
	path := filepath.Join(t.TempDir(), "missing.ExE")
	if err := os.WriteFile(path+".cmd", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	process, err := newTerminal(t).Start(t.Context(), pty.Command{Path: path})
	if process != nil {
		_ = process.Kill()
		_, _ = process.Wait()
		t.Fatal("unexpected process")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing explicit executable = %v, want file not found", err)
	}
}
