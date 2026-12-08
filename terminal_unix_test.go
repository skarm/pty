//go:build !windows && !plan9 && !aix

package pty_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

func TestOpenWithSizeSetsChildTerminalSize(t *testing.T) {
	testOpenWithSizeSetsChildTerminalSize(t, pty.Winsize{Rows: 37, Cols: 97, X: 640, Y: 480})
}

func TestOpenWithSizeChild(t *testing.T) {
	if fixtureMode("PTY_INITIAL_SIZE_CHILD") != "1" {
		return
	}
	size, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		t.Fatal(err)
	}
	reportInitialTerminalSize(t, pty.Winsize{Rows: size.Row, Cols: size.Col, X: size.Xpixel, Y: size.Ypixel})
}

func TestOpenWithSizeAcceptsUnixBounds(t *testing.T) {
	for _, want := range []pty.Winsize{{Rows: 1, Cols: 32767}, {Rows: 32767, Cols: 1}} {
		term, err := pty.OpenWithSize(want)
		if err != nil {
			t.Fatalf("OpenWithSize(%+v): %v", want, err)
		}
		got, err := pty.NativeSlaveSize(term)
		closeErr := term.Close()
		if err != nil || got != want || closeErr != nil {
			t.Errorf("slave size = %+v, %v, want %+v, Close error=%v", got, err, want, closeErr)
		}
	}
}

func TestReadDeadline(t *testing.T) {
	term, master := openPollableTerminal(t)
	read := startPendingRead(t, term)
	if err := master.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	assertReadResult(t, read, os.ErrDeadlineExceeded)
}

func TestReadClose(t *testing.T) {
	term, _ := openPollableTerminal(t)
	read := startPendingRead(t, term)
	if err := term.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertReadResult(t, read, os.ErrClosed, io.EOF)
}

func TestTerminalCloseReleasesNativeFiles(t *testing.T) {
	term := newTerminal(t)
	master, slave := pty.NativeFiles(term)
	if err := term.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, file := range []struct {
		name string
		fd   *os.File
	}{{"master", master}, {"slave", slave}} {
		if _, err := file.fd.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s descriptor Stat after Close = %v, want os.ErrClosed", file.name, err)
		}
	}
}

func TestTerminalResizeAcceptsBounds(t *testing.T) {
	term := newTerminal(t)
	for _, want := range []pty.Winsize{{Rows: 1, Cols: 32767}, {Rows: 32767, Cols: 1}} {
		if err := term.Resize(want); err != nil {
			t.Fatalf("Resize(%+v): %v", want, err)
		}
		if got, err := pty.NativeSlaveSize(term); err != nil || got != want {
			t.Fatalf("slave size after Resize(%+v) = %+v, %v", want, got, err)
		}
	}
}

func openPollableTerminal(t *testing.T) (*pty.Terminal, *os.File) {
	t.Helper()
	if testing.Short() {
		t.Skip("poller regression observes an idle read before interrupting it")
	}
	term := newTerminal(t)
	master, _ := pty.NativeFiles(term)
	if err := master.SetReadDeadline(time.Time{}); err != nil {
		if errors.Is(err, os.ErrNoDeadline) && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			t.Skipf("PTY master does not support deadlines on %s/%s", runtime.GOOS, runtime.GOARCH)
		}
		t.Fatalf("PTY master does not support read deadlines: %v", err)
	}
	return term, master
}

type terminalReadResult struct {
	n   int
	err error
}

func startPendingRead(t *testing.T, term *pty.Terminal) <-chan terminalReadResult {
	t.Helper()
	started := make(chan struct{})
	done := make(chan struct{})
	result := make(chan terminalReadResult, 1)
	t.Cleanup(func() {
		if err := term.Close(); err != nil {
			t.Errorf("Close during read cleanup: %v", err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Read remained blocked during cleanup")
		}
	})
	go func() {
		defer close(done)
		var buf [1]byte
		close(started)
		n, err := term.Read(buf[:])
		result <- terminalReadResult{n, err}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Read goroutine did not start")
	}
	// An idle native PTY has no readiness event to signal that the read is pending.
	select {
	case got := <-result:
		t.Fatalf("idle Read returned early: n=%d err=%v", got.n, got.err)
	case <-time.After(50 * time.Millisecond):
	}
	return result
}

func assertReadResult(t *testing.T, result <-chan terminalReadResult, wantErrs ...error) {
	t.Helper()
	select {
	case got := <-result:
		if got.n != 0 || !slices.ContainsFunc(wantErrs, func(want error) bool { return errors.Is(got.err, want) }) {
			t.Fatalf("Read = %d, %v, want 0 bytes and one of %v", got.n, got.err, wantErrs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Read stayed blocked after it was interrupted")
	}
}

func BenchmarkPTYRoundTrip(b *testing.B) {
	for _, size := range []int{256, 4096, 65536} {
		b.Run(fmt.Sprintf("bytes=%d", size), func(b *testing.B) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			p, err := pty.Open()
			if err != nil {
				b.Fatal(err)
			}
			process, err := p.Start(ctx, pty.Command{Path: "sh", Args: []string{"-c", "stty raw -echo && printf pty-ready && exec cat"}})
			if err != nil {
				_ = p.Close()
				b.Fatal(err)
			}
			var writerDone chan struct{}
			b.Cleanup(func() {
				cancel()
				_ = process.Kill()
				_, _ = process.Wait()
				_ = p.Close()
				if writerDone != nil {
					<-writerDone
				}
			})
			ready := make([]byte, len("pty-ready"))
			if _, err := io.ReadFull(p, ready); err != nil || string(ready) != "pty-ready" {
				b.Fatal(string(ready), err)
			}
			payload, reply := bytes.Repeat([]byte{'x'}, size), make([]byte, size)
			writerDone = make(chan struct{})
			requests := make(chan struct{})
			written := make(chan error, 1)
			// Read concurrently with Write: a PTY has bounded buffers in both
			// directions, so write-all-then-read can deadlock on larger blocks.
			go func() {
				defer close(writerDone)
				for {
					select {
					case <-ctx.Done():
						return
					case <-requests:
					}
					n, err := p.Write(payload)
					if err == nil && n != size {
						err = io.ErrShortWrite
					}
					select {
					case written <- err:
					case <-ctx.Done():
						return
					}
					if err != nil {
						return
					}
				}
			}()
			latency := make([]time.Duration, b.N)
			b.SetBytes(int64(size))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				select {
				case requests <- struct{}{}:
				case <-ctx.Done():
					b.Fatal(ctx.Err())
				}
				if n, err := io.ReadFull(p, reply); err != nil {
					b.Fatalf("read reply: n=%d, want %d, error=%v", n, size, err)
				}
				if !bytes.Equal(payload, reply) {
					b.Fatalf("reply differs from %d-byte payload", size)
				}
				if err := <-written; err != nil {
					b.Fatal(err)
				}
				latency[i] = time.Since(start)
			}
			b.StopTimer()
			slices.Sort(latency)
			for _, percentile := range []int{50, 95, 99} {
				index := b.N * percentile / 100
				if index >= b.N {
					index = b.N - 1
				}
				b.ReportMetric(float64(latency[index]), fmt.Sprintf("p%d-ns", percentile))
			}
		})
	}
}

// Drain while the child is alive: some Unix kernels can discard unread bytes
// during session teardown, so reading only after Wait cannot guarantee delivery.
func TestTerminalDrainsOutputBeforeExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(ctx, terminalFixture(t, "burst"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("x", 64<<10)
	got := make([]byte, len(want))
	if _, err := io.ReadFull(term, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatal("output changed or lost while draining")
	}
	if _, err := term.Write([]byte("done\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, term); err != nil {
		t.Fatal(err)
	}
	if _, err := process.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentOpenClose(t *testing.T) {
	iterations := 256
	if testing.Short() {
		iterations = 8
	}
	var workers sync.WaitGroup
	start := make(chan struct{})
	failures := make(chan error, 4)
	for w := range 4 {
		workers.Add(1)
		go func(worker int) {
			defer workers.Done()
			<-start
			for i := 0; i < iterations; i++ {
				p, err := pty.Open()
				if err != nil {
					failures <- err
					return
				}
				want := pty.Winsize{Rows: uint16(100 + worker), Cols: uint16(80 + i%2)}
				err = p.Resize(want)
				if err == nil {
					got, e := pty.NativeSlaveSize(p)
					if e != nil {
						err = e
					} else if got != want {
						err = fmt.Errorf("master/slave identity mismatch: got %+v want %+v", got, want)
					}
				}
				err = errors.Join(err, p.Close())
				if err != nil {
					failures <- err
					return
				}
			}
		}(w)
	}
	close(start)
	workers.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}
