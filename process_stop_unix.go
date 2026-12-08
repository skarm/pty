//go:build !windows && !plan9 && !aix

package pty

import (
	"context"
	"errors"
	"os"
	"syscall"
)

func (p *Process) stop(ctx context.Context) error {
	select {
	case <-p.done:
		return p.err
	default:
	}

	if err := p.process.Signal(syscall.SIGTERM); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			<-p.done
			return p.err
		}

		return err
	}

	select {
	case <-p.done:
		return p.err
	case <-ctx.Done():
		select {
		case <-p.done:
			return p.err
		default:
		}

		if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return errors.Join(ctx.Err(), err)
		}

		<-p.done

		return ctx.Err()
	}
}
