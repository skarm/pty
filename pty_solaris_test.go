package pty_test

import (
	"errors"
	"syscall"
	"testing"

	"github.com/skarm/pty"
)

// TestSolarisDistinctSlaves catches truncation of the PTY minor number to 8 bits.
func TestSolarisDistinctSlaves(t *testing.T) {
	names := make(map[string]bool, 257)
	for range 257 {
		terminal, err := pty.Open()
		if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) {
			t.Skipf("257 live terminals require a higher open-file limit: %v", err)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = terminal.Close() })
		_, slave := pty.NativeFiles(terminal)
		if names[slave.Name()] {
			t.Fatalf("distinct terminals share slave %q", slave.Name())
		}
		names[slave.Name()] = true
	}
}
