//go:build windows || plan9 || aix

package pty

import "context"

func (p *Process) stop(context.Context) error { return ErrUnsupported }
