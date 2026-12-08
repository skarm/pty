//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package pty

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestStartRetriesAfterExecFailure(t *testing.T) {
	for _, invalidFormat := range []bool{false, true} {
		name := "missing executable"
		if invalidFormat {
			name = "invalid executable format"
		}
		t.Run(name, func(t *testing.T) {
			testStartRetriesAfterExecFailure(t, invalidFormat)
		})
	}
}

func testStartRetriesAfterExecFailure(t *testing.T, invalidFormat bool) {
	t.Helper()
	terminal, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })

	wantSize := Winsize{Rows: 37, Cols: 93, X: 640, Y: 480}
	if err := terminal.Resize(wantSize); err != nil {
		t.Fatal(err)
	}
	if err := terminal.SetMode(Mode{Echo: false, Canonical: false}); err != nil {
		t.Fatal(err)
	}
	_, slave := NativeFiles(terminal)
	var wantMode unix.Termios
	if err := ioctl(slave, inputTermiosGet, unsafe.Pointer(&wantMode)); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "program")
	if invalidFormat {
		if err := os.WriteFile(path, []byte("not an executable"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if child, err := terminal.Start(ctx, Command{Path: path}); err == nil || child != nil {
		t.Fatalf("failed Start: process=%v err=%v", child, err)
	}

	_, slave = NativeFiles(terminal)
	var gotMode unix.Termios
	if err := ioctl(slave, inputTermiosGet, unsafe.Pointer(&gotMode)); err != nil || gotMode != wantMode {
		t.Fatalf("slave mode after failed Start = %+v, %v; want %+v", gotMode, err, wantMode)
	}
	var gotSize Winsize
	if err := getsize(slave, &gotSize); err != nil || gotSize != wantSize {
		t.Fatalf("slave size after failed Start = %+v, %v; want %+v", gotSize, err, wantSize)
	}

	child, err := terminal.Start(ctx, Command{Path: "/bin/sh", Args: []string{"-c", "printf READY; read done"}})
	if err != nil {
		t.Fatalf("retry Start: %v", err)
	}
	t.Cleanup(func() { _ = child.Kill(); _, _ = child.Wait() })
	ready := make([]byte, len("READY"))
	if _, err := io.ReadFull(terminal, ready); err != nil || string(ready) != "READY" {
		t.Fatalf("retry output = %q, %v", ready, err)
	}
	if _, err := terminal.WriteContext(ctx, []byte("done\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := child.Wait(); err != nil {
		t.Fatal(err)
	}
}
