//go:build !plan9 && !aix

package pty

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type fileInputDriver struct {
	terminalDriver
	input   *os.File
	entered chan struct{}
	once    sync.Once
	calls   atomic.Int32
}

func (d *fileInputDriver) Write(buf []byte) (int, error) {
	d.calls.Add(1)
	d.once.Do(func() { close(d.entered) })
	return d.input.Write(buf)
}

func (d *fileInputDriver) SetWriteDeadline(deadline time.Time) error {
	return d.input.SetWriteDeadline(deadline)
}

func newInputPipe(t *testing.T) (*Terminal, *fileInputDriver, *os.File) {
	t.Helper()
	writer, reader := inputPipe(t)
	t.Cleanup(func() { _ = writer.Close(); _ = reader.Close() })
	driver := &fileInputDriver{input: writer, entered: make(chan struct{})}
	return newTerminal(driver), driver, reader
}

type cancelWhenArmingDriver struct {
	terminalDriver
	cancel context.CancelFunc
}

func (d cancelWhenArmingDriver) SetWriteDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		d.cancel()
	}
	return d.terminalDriver.SetWriteDeadline(deadline)
}

func TestWriteContextCanceledWhileArmingDeadline(t *testing.T) {
	terminal, driver, reader := newInputPipe(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	terminal.driver = cancelWhenArmingDriver{terminalDriver: driver, cancel: cancel}
	n, err := terminal.WriteContext(ctx, []byte("discard"))
	if n != 0 || !errors.Is(err, context.Canceled) || driver.calls.Load() != 0 {
		t.Fatalf("canceled writer reached input: n=%d err=%v calls=%d", n, err, driver.calls.Load())
	}
	const marker = "AFTER_CANCEL"
	if n, err := terminal.Write([]byte(marker)); n != len(marker) || err != nil {
		t.Fatalf("write after cancellation: %d, %v", n, err)
	}
	if err := driver.input.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if string(data) != marker || err != nil {
		t.Fatalf("read after cancellation: %q, %v", data, err)
	}
}

func TestWriteContextCancelsAfterCopy(t *testing.T) {
	terminal, driver, _ := newInputPipe(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	terminal.driver = cancelWhenArmingDriver{terminalDriver: driver, cancel: cancel}
	if n, err := terminal.WriteContext(t.Context(), nil); n != 0 || err != nil {
		t.Fatalf("initial write = %d, %v", n, err)
	}

	copied := *terminal
	*terminal = Terminal{}
	if n, err := copied.WriteContext(ctx, []byte("discard")); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("write on copy = %d, %v, want 0 and context.Canceled", n, err)
	}
	if calls := driver.calls.Load(); calls != 1 {
		t.Fatalf("driver writes = %d, want only the initial write", calls)
	}
}

type cancelOnEOFDriver struct {
	terminalDriver
	cancel context.CancelFunc
	writes int
}

func (d *cancelOnEOFDriver) eofByte() (byte, error) {
	d.cancel()
	return 4, nil
}

func (d *cancelOnEOFDriver) SetWriteDeadline(time.Time) error { return nil }

func (d *cancelOnEOFDriver) Write(buf []byte) (int, error) {
	d.writes++
	return len(buf), nil
}

func TestSendEOFCancellationDuringModeCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	driver := &cancelOnEOFDriver{cancel: cancel}
	term := newTerminal(driver)
	if n, err := term.SendEOF(ctx); n != 0 || !errors.Is(err, context.Canceled) || driver.writes != 0 {
		t.Fatalf("SendEOF = %d, %v, write calls=%d, want 0, context.Canceled, and no writes", n, err, driver.writes)
	}
}

func TestWriteContextCancelsBlockedIOWithoutClosingInput(t *testing.T) {
	terminal, driver, reader := newInputPipe(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	payload := bytes.Repeat([]byte("x"), 1<<20)
	n, err := terminal.WriteContext(ctx, payload)
	if n < 0 || n >= len(payload) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked WriteContext = %d, %v", n, err)
	}
	type result struct {
		data []byte
		err  error
	}
	drained := make(chan result, 1)
	go func() { data, err := io.ReadAll(reader); drained <- result{data, err} }()
	const marker = "AFTER_CANCEL"
	followup, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	if n, err := terminal.WriteContext(followup, []byte(marker)); n != len(marker) || err != nil {
		t.Fatalf("write after cancellation = %d, %v", n, err)
	}
	if err := driver.input.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-drained:
		if got.err != nil || len(got.data) != n+len(marker) {
			t.Fatalf("drain after timeout: got %d bytes, %v, want %d accepted bytes and %d marker bytes", len(got.data), got.err, n, len(marker))
		}
		if !bytes.Equal(got.data[:n], payload[:n]) || string(got.data[n:]) != marker {
			t.Fatalf("drain after timeout: got suffix %q, want %d payload bytes followed by %q", got.data[n:], n, marker)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("input did not drain after cancellation")
	}
}

func TestWriteContextCancelsQueuedWriter(t *testing.T) {
	terminal, driver, _ := newInputPipe(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := terminal.WriteContext(ctx, bytes.Repeat([]byte("x"), 1<<20)); done <- err }()
	select {
	case <-driver.entered:
	case err := <-done:
		t.Fatalf("active writer did not reach pipe: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("active writer did not start")
	}
	queued, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	n, err := terminal.WriteContext(queued, []byte("MUST_NOT_WRITE"))
	if n != 0 || !errors.Is(err, context.DeadlineExceeded) || driver.calls.Load() != 1 {
		t.Fatalf("queued writer reached input: n=%d err=%v calls=%d", n, err, driver.calls.Load())
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first writer: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("active write did not cancel")
	}
}

type delayedDeadlineDriver struct {
	terminalDriver
	writing, expiring, resume chan struct{}
}

func (d *delayedDeadlineDriver) Write(buf []byte) (int, error) {
	close(d.writing)
	<-d.expiring

	return len(buf), nil
}

func (d *delayedDeadlineDriver) SetWriteDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		close(d.expiring)
		<-d.resume
	}

	return nil
}

func TestWriteContextWaitsForActiveDeadlineUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		driver := &delayedDeadlineDriver{
			writing:  make(chan struct{}),
			expiring: make(chan struct{}),
			resume:   make(chan struct{}),
		}
		terminal := newTerminal(driver)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		release := sync.OnceFunc(func() { close(driver.resume) })
		defer release()

		done := make(chan error, 1)
		go func() {
			_, err := terminal.WriteContext(ctx, []byte("x"))
			done <- err
		}()
		select {
		case <-driver.writing:
		case <-time.After(5 * time.Second):
			t.Fatal("write did not start")
		}
		cancel()
		select {
		case <-driver.expiring:
		case <-time.After(5 * time.Second):
			t.Fatal("cancellation did not update the deadline")
		}

		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("write returned during the deadline update: %v", err)
		default:
		}
		release()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("completed write: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("write did not return after the deadline update")
		}
	})
}

type shortInputDriver struct {
	terminalDriver
	output bytes.Buffer
	cancel context.CancelFunc
}

func (d *shortInputDriver) SetWriteDeadline(time.Time) error { return nil }

func (d *shortInputDriver) tryWrite(p []byte) (int, error) {
	n, err := d.output.Write(p[:3])
	if d.cancel != nil {
		d.cancel()
	}
	return n, err
}

func (d *shortInputDriver) Write(p []byte) (int, error) {
	return d.output.Write(p)
}

func TestWriteContextAfterShortWrite(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		err        error
	}{
		{"resume", "abcdef", nil},
		{"cancel", "abc", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			driver := &shortInputDriver{}
			if tc.err != nil {
				driver.cancel = cancel
			}
			n, err := newTerminal(driver).WriteContext(ctx, []byte("abcdef"))
			if !errors.Is(err, tc.err) || n != len(tc.want) || driver.output.String() != tc.want {
				t.Fatalf("write = %d, %v, output = %q", n, err, driver.output.String())
			}
		})
	}
}

type noDeadlineContext struct{ context.Context }

func (noDeadlineContext) Deadline() (time.Time, bool) { return time.Unix(1, 0), false }

func TestWriteContextIgnoresUnsetDeadline(t *testing.T) {
	terminal, _, _ := newInputPipe(t)
	ctx := noDeadlineContext{t.Context()}
	if n, err := terminal.WriteContext(ctx, []byte("x")); n != 1 || err != nil {
		t.Fatalf("write without deadline = %d, %v", n, err)
	}
}
