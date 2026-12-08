package pty

import "sync"

// Darwin size ioctls can share the lifecycle lock with each other.
type unixTerminalMutex = sync.RWMutex
