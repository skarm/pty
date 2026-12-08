//go:build darwin || freebsd || openbsd || netbsd || dragonfly || solaris

package unixpty

import "os"

func hasCanonicalDiscipline(*os.File, int, *os.File) (bool, error) { return true, nil }
