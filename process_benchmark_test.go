//go:build darwin || linux

package pty_test

import (
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/skarm/pty"
)

// BenchmarkLiveProcesses samples the parent's live heap while children wait
// for input. Timing includes GC and teardown of a batch, not just Start.
func BenchmarkLiveProcesses(b *testing.B) {
	const sessions = 8
	var retained float64
	for b.Loop() {
		retained += liveProcessHeap(b, sessions)
	}
	b.ReportMetric(retained/float64(b.N)/sessions, "live-B/process")
}

func liveProcessHeap(b *testing.B, sessions int) float64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range sessions {
		term, err := pty.Open()
		if err != nil {
			b.Fatal(err)
		}
		defer term.Close()
		// Each command has its own backing storage, as in independent sessions.
		child, err := term.Start(b.Context(), pty.Command{
			Path: "/bin/sh",
			Args: []string{"-c", `printf R; read -r line`, strings.Repeat("x", 16<<10)},
			Env:  []string{"DATA=" + strings.Repeat("y", 32<<10)},
		})
		if err != nil {
			b.Fatal(err)
		}
		defer func() {
			_ = child.Kill()
			_, _ = child.Wait()
		}()
		var ready [1]byte
		if _, err := io.ReadFull(term, ready[:]); err != nil || ready[0] != 'R' {
			b.Fatalf("child readiness = %q, %v", ready, err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	return float64(after.HeapAlloc) - float64(before.HeapAlloc)
}
