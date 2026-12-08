package pty

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"time"
)

// WriteContext sends input, returning the number of bytes accepted by the
// terminal. Cancellation interrupts this operation without closing the terminal
// or killing its process. A partial write is not rolled back and must not be
// replayed automatically. Writes and SendEOF are serialized, along with
// Interrupt on Windows. Waiting for another writer also observes ctx. Output
// reads remain independent.
// A completed write may succeed concurrently with context cancellation.
func (t *Terminal) WriteContext(ctx context.Context, buf []byte) (int, error) {
	return t.withWriteContext(ctx, func() (int, error) { return t.driver.Write(buf) })
}

// Interrupt requests a foreground application interrupt. Unix sends SIGINT to
// the terminal's current foreground process group without waiting for input
// writes. Windows queues Ctrl+C alongside writes to ConPTY. Applications with
// processed input disabled receive Ctrl+C as input. On Windows, cancellation
// also stops waiting for or writing input. Success does not guarantee exit.
func (t *Terminal) Interrupt(ctx context.Context) error {
	if runtime.GOOS == "windows" {
		_, err := t.withWriteContext(ctx, func() (int, error) { return 0, t.driver.interrupt(ctx) })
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
	return t.withWriteContext(ctx, func() (int, error) {
		value, err := t.driver.eofByte()
		if err != nil {
			return 0, err
		}

		if err := ctx.Err(); err != nil {
			return 0, err
		}

		return t.driver.Write([]byte{value})
	})
}

func (t *Terminal) withWriteContext(ctx context.Context, operation func() (int, error)) (int, error) {
	if t == nil || t.driver == nil || ctx == nil {
		return 0, os.ErrInvalid
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	select {
	case t.writeGate <- struct{}{}:
		defer func() { <-t.writeGate }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	if ctx.Done() == nil {
		return operation()
	}

	return t.writeWithDeadline(ctx, operation)
}

func (t *Terminal) writeWithDeadline(ctx context.Context, operation func() (int, error)) (int, error) {
	deadline, _ := ctx.Deadline()
	if err := t.driver.SetWriteDeadline(deadline); err != nil {
		return 0, err
	}

	var expire sync.Once

	stop := context.AfterFunc(ctx, func() {
		expire.Do(func() {
			// Closing the terminal also aborts the write.
			_ = t.driver.SetWriteDeadline(time.Now())
		})
	})

	var n int

	err := ctx.Err()
	if err == nil {
		n, err = operation()
	}

	if !stop() {
		// Suppress an unstarted deadline update or wait for it to finish
		// before clearing the deadline and admitting the next writer.
		expire.Do(func() {})
	}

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
