//go:build darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package pty

import "os"

func checkEOFLineDiscipline(*os.File) error { return nil }
