//go:build !windows && !plan9 && !aix && !darwin

package pty

import "sync"

// Keep size ioctls serialized on other Unix systems. On Linux, letting
// competing resizes reach the kernel concurrently takes longer.
type unixTerminalMutex struct{ sync.Mutex }

func (m *unixTerminalMutex) RLock()   { m.Lock() }
func (m *unixTerminalMutex) RUnlock() { m.Unlock() }
