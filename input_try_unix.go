//go:build darwin || linux

package pty

import (
	"errors"
	"os"
	"syscall"
)

// tryWrite runs after SetWriteDeadline has verified poll support on the
// private, nonblocking master. Always return true from the RawConn callback:
// only the regular Write path may wait for readiness with cancellation armed.
func (t *unixTerminal) tryWrite(buf []byte) (int, error) {
	raw, err := t.master.SyscallConn()
	if err != nil {
		return 0, err
	}

	var (
		n        int
		writeErr error
	)

	err = raw.Write(func(fd uintptr) bool {
		// Leave standard descriptors (SIGPIPE) and very large writes to os.File.
		if fd > 2 && len(buf) <= 1<<30 {
			n, writeErr = syscall.Write(int(fd), buf) // #nosec G115 -- RawConn holds a live Unix descriptor.
		}

		return true
	})
	if err != nil {
		// RawConn failed before the callback. Use File.Write to translate
		// poller errors (including a concurrent Close) to the usual PathError.
		return 0, nil //nolint:nilerr // Request the regular write with cancellation armed.
	}

	if errors.Is(writeErr, syscall.EAGAIN) || errors.Is(writeErr, syscall.EINTR) {
		return 0, nil
	}

	if writeErr != nil {
		return 0, &os.PathError{Op: "write", Path: t.master.Name(), Err: writeErr}
	}

	return n, nil
}
