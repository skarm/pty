//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package unixpty

import (
	"context"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Interrupt sends SIGINT to the terminal's foreground process group.
func Interrupt(ctx context.Context, master *os.File) error {
	return control(master, func(fd int) error {
		// TIOCGPGRP writes a 32-bit pid_t even on 64-bit kernels.
		var group int32
		if err := ioctlInner(uintptr(fd), unix.TIOCGPGRP, unsafe.Pointer(&group)); err != nil { // #nosec G103 -- Live pid_t storage and a descriptor held by control.
			return err
		}

		caller, err := unix.Getpgid(0)
		if err != nil {
			return err
		}

		if group <= 0 || int(group) == caller {
			return os.ErrInvalid
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		return unix.Kill(-int(group), unix.SIGINT)
	})
}
