package pty

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"time"
)

type terminalInput struct {
	gate           chan struct{}
	deadlineUpdate sync.WaitGroup
	expireDeadline func()
	eof            [1]byte // Protected by gate, shared by copies of a Terminal.
}

// WriteContext sends input, returning the number of bytes accepted by the
// terminal. Cancellation interrupts this operation without closing the terminal
// or killing its process. A partial write is not rolled back and must not be
// replayed automatically. Writes and SendEOF are serialized, along with
// Interrupt on Windows. Waiting for another writer also observes ctx. Output
// reads remain independent.
// A completed write may succeed concurrently with context cancellation.
func (t *Terminal) WriteContext(ctx context.Context, buf []byte) (int, error) {
	return t.withWriteContext(ctx, buf, func(p []byte) (int, error) { return t.driver.Write(p) })
}

// Interrupt requests a foreground application interrupt. Unix sends SIGINT to
// the terminal's current foreground process group without waiting for input
// writes. Windows queues Ctrl+C alongside writes to ConPTY. Applications with
// processed input disabled receive Ctrl+C as input. On Windows, cancellation
// also stops waiting for or writing input. Success does not guarantee exit.
func (t *Terminal) Interrupt(ctx context.Context) error {
	if runtime.GOOS == "windows" {
		_, err := t.withWriteContext(ctx, nil, func([]byte) (int, error) { return 0, t.driver.interrupt(ctx) })
		return err
	}

	if t == nil || t.driver == nil || ctx == nil {
		return os.ErrInvalid
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	return t.driver.interrupt(ctx)
}

// SendEOF writes the terminal's configured EOF character on Unix in canonical
// mode. The byte count reports acceptance by the terminal. A nonempty line
// buffer may be delivered without ending input, and a pending literal-next
// character can cause the EOF byte to be treated as data.
// ErrUnsupported is returned before writing in noncanonical mode, on Windows
// ConPTY, or when the settings disable, transform, or repurpose the EOF
// character. SendEOF assumes the platform's usual line discipline. Neither
// stream is closed.
func (t *Terminal) SendEOF(ctx context.Context) (int, error) {
	return t.withWriteContext(ctx, nil, func([]byte) (int, error) {
		value, err := t.driver.eofByte()
		if err != nil {
			return 0, err
		}

		if err := ctx.Err(); err != nil {
			return 0, err
		}

		t.input.eof[0] = value

		return t.driver.Write(t.input.eof[:])
	})
}

func (t *Terminal) withWriteContext(ctx context.Context, buf []byte, operation func([]byte) (int, error)) (int, error) {
	if t == nil || t.driver == nil || ctx == nil {
		return 0, os.ErrInvalid
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	select {
	case t.input.gate <- struct{}{}:
		defer func() { <-t.input.gate }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	if ctx.Done() == nil {
		return operation(buf)
	}

	return t.writeWithDeadline(ctx, buf, operation)
}

func (t *Terminal) writeWithDeadline(ctx context.Context, buf []byte, operation func([]byte) (int, error)) (int, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Time{}
	}

	if err := t.driver.SetWriteDeadline(deadline); err != nil {
		return 0, err
	}

	n, err := t.writeCancelable(ctx, buf, operation)
	resetErr := t.driver.SetWriteDeadline(time.Time{})

	if errors.Is(err, os.ErrDeadlineExceeded) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		} else if !deadline.IsZero() && !time.Now().Before(deadline) {
			// The I/O deadline may fire before the context timer publishes Err.
			err = context.DeadlineExceeded
		}
	}

	return n, errors.Join(err, resetErr)
}

// A single nonblocking write often completes interactive input. Register a
// cancellation callback only if the operation may have to wait for space.
func (t *Terminal) writeCancelable(ctx context.Context, buf []byte, operation func([]byte) (int, error)) (int, error) {
	var accepted int

	if driver, ok := t.driver.(interface{ tryWrite([]byte) (int, error) }); ok && len(buf) > 0 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		n, err := driver.tryWrite(buf)
		if err != nil || n == len(buf) {
			return n, err
		}

		accepted = n
		buf = buf[n:]
	}

	// The write gate lets operations reuse the callback and its completion state.
	input := t.input
	if input.expireDeadline == nil {
		// Capture the shared state and driver because a Terminal value can be copied.
		driver := t.driver
		input.expireDeadline = func() {
			defer input.deadlineUpdate.Done()

			_ = driver.SetWriteDeadline(time.Now())
		}
	}

	input.deadlineUpdate.Add(1)
	stop := context.AfterFunc(ctx, input.expireDeadline)

	var n int

	err := ctx.Err()
	if err == nil {
		n, err = operation(buf)
	}

	if stop() {
		input.deadlineUpdate.Done()
	} else {
		// Clear the deadline only after the callback has finished updating it.
		input.deadlineUpdate.Wait()
	}

	return accepted + n, err
}
