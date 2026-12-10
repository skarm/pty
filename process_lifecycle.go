//go:build !plan9 && !aix

package pty

import (
	"context"
	"os"
	"os/exec"
)

func manageProcess(ctx context.Context, process *os.Process, wait func() (*os.ProcessState, error), closeTerminal func() error, finish func()) *Process {
	// Allocate the handle and the result shared by its copies together.
	var storage struct {
		handle Process
		result processResult
	}

	result := &storage.result
	result.done = make(chan struct{})
	storage.handle = Process{process: process, result: result}

	var stop func() bool

	if ctx.Done() != nil {
		stop = context.AfterFunc(ctx, func() {
			// Kill is asynchronous. Reap first so PTY teardown cannot wake the
			// child with EOF and let it exit successfully before the signal acts.
			// A failed kill must not prevent terminal I/O from being closed.
			if err := process.Kill(); err == nil {
				<-result.done
			}

			_ = closeTerminal()
		})
	}

	go func() {
		result.state, result.err = wait()
		if result.err == nil && !result.state.Success() {
			result.err = &exec.ExitError{ProcessState: result.state}
		}

		if stop != nil {
			stop()
		}
		// Publish the exit result before teardown, which may wait for output to drain.
		close(result.done)

		if finish != nil {
			finish()
		}
	}()

	return &storage.handle
}
