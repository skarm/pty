//go:build linux
// +build linux

package unixpty_test

// Regression from https://github.com/creack/pty/pull/216, commit
// 2a5bd5891816b21e813e728bd00d12f84afbd70f, under the repository MIT license.

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/skarm/pty/internal/unixpty"
)

// TestOpenUnderGCStackShrink checks that ioctl writes reach live stack storage.
// The ioctl argument must remain a typed pointer until syscall.Syscall's argument
// list. Converting it to uintptr earlier lets GC stack shrinking move the buffer
// before the kernel writes to it. A lost TIOCGPTN result leaves index zero and can
// pair the master with another terminal's slave.
//
// Deep recursion makes worker stacks eligible for shrinking. Concurrent GC
// exercises the conversion window; an independent ioctl and fstat check that
// each master is paired with its own slave.
func TestOpenUnderGCStackShrink(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping GC stress in short mode.")
	}
	reservePTYBeforeStress(t)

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

// reservePTYBeforeStress keeps the first PTY open. In a fresh devpts mount
// this occupies index zero, so a dropped TIOCGPTN result cannot match by chance.
func reservePTYBeforeStress(t *testing.T) {
	t.Helper()
	master, slave, err := unixpty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = slave.Close()
		_ = master.Close()
	})
}

// checkOpen compares Open's slave with an independent kernel query.
func checkOpen() error {
	p, tty, err := unixpty.Open()
	if err != nil {
		return fmt.Errorf("Open: %w", err)
	}
	defer func() {
		_ = tty.Close()
		_ = p.Close()
	}()

	ref, err := refPtsIndex(p)
	if err != nil {
		return fmt.Errorf("read reference TIOCGPTN: %w", err)
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(int(tty.Fd()), &st); err != nil {
		return fmt.Errorf("fstat slave: %w", err)
	}
	slave := int(uint32(st.Rdev&0xff) | uint32((uint64(st.Rdev)&0x00000ffffff00000)>>12)) //nolint:unconvert // Rdev width varies by arch.
	want := "/dev/pts/" + strconv.Itoa(ref)
	if tty.Name() != want || slave != ref {
		return fmt.Errorf("master index %d, tty named %s, slave is /dev/pts/%d", ref, tty.Name(), slave)
	}
	return nil
}

// refPtsIndex reads TIOCGPTN with the conversion in the Syscall argument list.
func refPtsIndex(master *os.File) (int, error) {
	var n uint32
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n)))
	if e != 0 {
		return 0, e
	}
	return int(n), nil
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
