//go:build darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package pty

func (*unixTerminal) checkEOFLineDiscipline(int) error { return nil }
