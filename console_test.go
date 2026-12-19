package pty_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/skarm/pty"
)

func TestConsoleInvalidFiles(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	check := func(f *os.File) {
		t.Helper()
		if pty.IsTerminal(f) {
			t.Error("unexpected terminal")
		}
		if _, err := pty.GetSize(f); err == nil {
			t.Error("GetSize succeeded")
		}
		if err := pty.SetSize(f, pty.Winsize{Rows: 24, Cols: 80}); err == nil {
			t.Error("SetSize succeeded")
		}
		if _, err := pty.GetMode(f); err == nil {
			t.Error("GetMode succeeded")
		}
		if err := pty.SetMode(f, pty.Mode{}); err == nil {
			t.Error("SetMode succeeded")
		}
		if password, err := pty.ReadPassword(f); password != nil || err == nil {
			t.Error("ReadPassword accepted invalid file")
		}
		if state, err := pty.MakeRaw(f); state != nil || err == nil {
			t.Error("MakeRaw accepted invalid file")
		}
	}
	check(nil)
	check(r)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	check(r)
	for _, s := range []*pty.State{nil, {}} {
		if err := pty.Restore(w, s); !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Restore = %v", err)
		}
	}
}

func TestInheritedConsole(t *testing.T) {
	if fixtureMode("PTY_CONSOLE_CHILD") == "1" {
		checkInheritedConsole(t)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	terminal := newTerminal(t)
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	process, err := terminal.Start(ctx, pty.Command{
		Path: path, Args: fixtureArgs("TestInheritedConsole"),
		Env: append(os.Environ(), "PTY_CONSOLE_CHILD=1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	probe := newTerminalProbe(t, terminal)
	if _, err := process.Wait(); err != nil {
		t.Fatalf("child: %v, output: %q", err, probe.output())
	}
}

func checkInheritedConsole(t *testing.T) {
	t.Helper()
	if !pty.IsTerminal(os.Stdin) || !pty.IsTerminal(os.Stdout) {
		t.Fatal("missing terminal")
	}
	size, err := pty.GetSize(os.Stdout)
	if err != nil || size.Rows != 24 || size.Cols != 80 {
		t.Fatalf("size = %+v, %v", size, err)
	}
	original, err := pty.GetState(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	want := pty.Mode{Canonical: true}
	if err := pty.SetMode(os.Stdin, want); err != nil {
		t.Fatal(err)
	}
	saved, err := pty.MakeRaw(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	if mode, err := pty.GetMode(os.Stdin); err != nil || mode != (pty.Mode{}) {
		t.Fatalf("raw mode = %+v, %v", mode, err)
	}
	if err := pty.Restore(os.Stdin, saved); err != nil {
		t.Fatal(err)
	}
	if mode, err := pty.GetMode(os.Stdin); err != nil || mode != want {
		t.Fatalf("restored mode = %+v, %v", mode, err)
	}
	if err := pty.Restore(os.Stdin, original); err != nil {
		t.Fatal(err)
	}
}
