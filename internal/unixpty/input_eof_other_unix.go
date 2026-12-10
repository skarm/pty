//go:build darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package unixpty

import "os"

func hasCanonicalDiscipline(int, *os.File) (bool, error) { return true, nil }
