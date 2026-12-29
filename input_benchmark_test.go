//go:build darwin || linux

package pty_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skarm/pty"
)

func BenchmarkPTYWriteContext(b *testing.B) {
	for _, size := range []int{64, 4096} {
		for _, mode := range []string{"background", "cancel", "deadline"} {
			b.Run(fmt.Sprintf("bytes=%d/context=%s", size, mode), func(b *testing.B) {
				benchmarkPTYWriteContext(b, size, mode)
			})
		}
	}
}

func benchmarkPTYWriteContext(b *testing.B, size int, mode string) {
	terminal := openEchoTerminal(b)
	ctx := context.Background()
	switch mode {
	case "cancel":
		ctx = b.Context()
	case "deadline":
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(b.Context(), time.Minute)
		b.Cleanup(cancel)
	}

	payload := make([]byte, size)
	b.SetBytes(int64(size))
	b.ReportAllocs()
	for b.Loop() {
		if n, err := terminal.WriteContext(ctx, payload); n != size || err != nil {
			b.Fatalf("write = %d, %v", n, err)
		}
	}
}

func BenchmarkPTYWriteContextConcurrent(b *testing.B) {
	for _, shared := range []bool{true, false} {
		b.Run(fmt.Sprintf("shared=%t", shared), func(b *testing.B) {
			workers := runtime.GOMAXPROCS(0)
			terminals := make([]*pty.Terminal, workers)
			contexts := make([]context.Context, workers)
			for i := range terminals {
				if shared && i > 0 {
					terminals[i] = terminals[0]
				} else {
					terminals[i] = openEchoTerminal(b)
				}
				ctx, cancel := context.WithCancel(b.Context())
				contexts[i] = ctx
				b.Cleanup(cancel)
			}

			payload := make([]byte, 64)
			var next atomic.Int32
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := next.Add(1) - 1
				for pb.Next() {
					if n, err := terminals[i].WriteContext(contexts[i], payload); n != len(payload) || err != nil {
						b.Errorf("write = %d, %v", n, err)
						return
					}
				}
			})
		})
	}
}

func openEchoTerminal(b *testing.B) *pty.Terminal {
	b.Helper()

	terminal, err := pty.Open()
	if err != nil {
		b.Fatal(err)
	}
	process, err := terminal.Start(b.Context(), pty.Command{
		Path: "sh",
		Args: []string{"-c", "stty raw -echo && printf READY && exec cat"},
	})
	if err != nil {
		_ = terminal.Close()
		b.Fatal(err)
	}
	var drained chan struct{}
	b.Cleanup(func() {
		_ = process.Kill()
		_, _ = process.Wait()
		_ = terminal.Close()
		if drained != nil {
			<-drained
		}
	})

	ready := make([]byte, len("READY"))
	if _, err := io.ReadFull(terminal, ready); err != nil || string(ready) != "READY" {
		b.Fatalf("ready = %q, %v", ready, err)
	}
	drained = make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, terminal)
		close(drained)
	}()

	return terminal
}

// BenchmarkSendEOF includes consumption by the slave, so successive iterations
// always start with an empty canonical input buffer.
func BenchmarkSendEOF(b *testing.B) {
	term, err := pty.Open()
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = term.Close() })
	if err := term.SetMode(pty.Mode{Canonical: true}); err != nil {
		b.Fatal(err)
	}
	_, slave := pty.NativeFiles(term)
	var buf [1]byte
	b.ReportAllocs()
	for b.Loop() {
		if n, err := term.SendEOF(context.Background()); n != 1 || err != nil {
			b.Fatalf("SendEOF = %d, %v", n, err)
		}
		if n, err := slave.Read(buf[:]); n != 0 || !errors.Is(err, io.EOF) {
			b.Fatalf("slave read = %d, %v", n, err)
		}
	}
}
