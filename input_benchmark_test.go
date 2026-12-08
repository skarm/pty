//go:build darwin || linux

package pty_test

import (
	"context"
	"fmt"
	"io"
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
