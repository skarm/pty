//go:build linux
// +build linux

package unixpty_test

// Regression from https://github.com/creack/pty/pull/216, commit
// 2a5bd5891816b21e813e728bd00d12f84afbd70f, under the repository MIT license.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty/internal/unixpty"
)

func TestOpenBindsSlaveToMaster(t *testing.T) {
	if err := checkOpen(); err != nil {
		t.Fatal(err)
	}
}

// TestOpenUnderGCStackShrink checks that Open unlocks the slave and returns the
// paired descriptor even while the runtime shrinks worker stacks.
func TestOpenUnderGCStackShrink(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping GC stress in short mode.")
	}
	var stop atomic.Bool
	var gcs sync.WaitGroup
	gcs.Add(1)
	go func() {
		defer gcs.Done()
		for !stop.Load() {
			runtime.GC()
		}
	}()

	const workerCount = 8
	failures := make(chan error, workerCount)
	var iterations atomic.Int64
	deadline := time.Now().Add(3 * time.Second)
	var workers sync.WaitGroup
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for !stop.Load() {
				// Grow the stack well past what Open() needs and return, so the
				// goroutine is a shrink candidate while Open() runs.
				atDepth(2000, func() {})
				iterations.Add(1)
				if err := checkOpen(); err != nil {
					failures <- err
					stop.Store(true)
					return
				}
				if !time.Now().Before(deadline) {
					return
				}
			}
		}()
	}
	workers.Wait()
	stop.Store(true)
	gcs.Wait()
	close(failures)

	for err := range failures {
		t.Error(err)
	}
	t.Logf("%d Open calls under GC pressure", iterations.Load())
}

// checkOpen compares Open's slave with an independent kernel query when available.
func checkOpen() error {
	p, tty, err := unixpty.Open()
	if err != nil {
		return fmt.Errorf("Open: %w", err)
	}
	defer func() {
		_ = tty.Close()
		_ = p.Close()
	}()

	// Slave metadata is a descriptor label and does not assume a devpts path.
	if filepath.IsAbs(tty.Name()) {
		return fmt.Errorf("slave uses a filesystem path as its label: %q", tty.Name())
	}
	const flags = unix.O_RDWR | unix.O_NOCTTY | unix.O_CLOEXEC
	ref, _, errno := unix.Syscall(unix.SYS_IOCTL, p.Fd(), unix.TIOCGPTPEER, flags)
	if errors.Is(errno, unix.ENOTTY) || errors.Is(errno, unix.EINVAL) {
		return checkLegacyPeerIO(p, tty)
	}
	if errno != 0 {
		return fmt.Errorf("open reference PTY peer: %w", errno)
	}
	defer func() { _ = unix.Close(int(ref)) }()

	var slave, peer syscall.Stat_t
	if err := syscall.Fstat(int(tty.Fd()), &slave); err != nil {
		return fmt.Errorf("stat returned slave: %w", err)
	}
	if err := syscall.Fstat(int(ref), &peer); err != nil {
		return fmt.Errorf("stat reference peer: %w", err)
	}
	if slave.Dev != peer.Dev || slave.Ino != peer.Ino || slave.Rdev != peer.Rdev {
		return fmt.Errorf("slave device/inode %d/%d does not match peer %d/%d", slave.Dev, slave.Ino, peer.Dev, peer.Ino)
	}
	return nil
}

func checkLegacyPeerIO(master, slave *os.File) error {
	if err := unixpty.SetMode(slave, false, false); err != nil {
		return fmt.Errorf("set slave mode: %w", err)
	}
	if _, err := master.Write([]byte("X")); err != nil {
		return fmt.Errorf("write master: %w", err)
	}
	fds := []unix.PollFd{{Fd: int32(slave.Fd()), Events: unix.POLLIN}}
	ready, err := unix.Poll(fds, 1000)
	if err != nil {
		return fmt.Errorf("poll for master input on slave: %w", err)
	}
	if ready != 1 || fds[0].Revents&unix.POLLIN == 0 {
		return fmt.Errorf("master input not readable on slave: ready=%d revents=%#x", ready, fds[0].Revents)
	}
	var b [1]byte
	n, err := slave.Read(b[:])
	if err != nil {
		return fmt.Errorf("read master input on slave: %w", err)
	}
	if n != 1 || b[0] != 'X' {
		return fmt.Errorf("read master input on slave: got %d bytes %q, want X", n, b)
	}
	return nil
}

// atDepth calls fn with about depth extra frames on the stack.
//
//go:noinline
func atDepth(depth int, fn func()) byte {
	var pad [8]byte
	pad[depth&7] = byte(depth)
	if depth > 0 {
		pad[0] += atDepth(depth-1, fn)
	} else {
		fn()
	}
	return pad[depth&7]
}
