//go:build !plan9 && !aix

package pty_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/skarm/pty"
)

func testOpenWithSizeSetsChildTerminalSize(t *testing.T, want pty.Winsize) {
	t.Helper()
	term, err := pty.OpenWithSize(want)
	if err != nil {
		t.Fatalf("OpenWithSize(%+v): %v", want, err)
	}
	t.Cleanup(func() { _ = term.Close() })
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := pty.Command{
		Path: path,
		Args: fixtureArgs("TestOpenWithSizeChild"),
		Env:  append(os.Environ(), "PTY_INITIAL_SIZE_CHILD=1"),
	}
	process, err := term.Start(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
	probe := newTerminalProbe(t, term)
	marker := fmt.Appendf(nil, "PTY_INITIAL_SIZE:%d:%d:%d:%d;", want.Rows, want.Cols, want.X, want.Y)
	if err := probe.expect(ctx, 0, marker); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(term, "done\r"); err != nil {
		t.Fatal(err)
	}
	if _, err := process.Wait(); err != nil {
		t.Fatal(err)
	}
}

func reportInitialTerminalSize(t *testing.T, size pty.Winsize) {
	t.Helper()
	fmt.Printf("PTY_INITIAL_SIZE:%d:%d:%d:%d;\n", size.Rows, size.Cols, size.X, size.Y)
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
}
