//go:build !windows && !plan9 && !aix

package pty

import (
	"os"

	"github.com/skarm/pty/internal/unixpty"
)

func setsize(file *os.File, size *Winsize) error {
	return unixpty.SetSize(file, (*unixpty.Winsize)(size))
}

func getsize(file *os.File, size *Winsize) error {
	return unixpty.ReadSize(file, (*unixpty.Winsize)(size))
}
