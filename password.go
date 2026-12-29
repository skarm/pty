package pty

import (
	"errors"
	"io"
	"os"
	"runtime"
	"unicode/utf8"
)

// ReadPassword reads one line from a terminal without echoing it and returns
// the bytes without the line ending. It writes no prompt or trailing newline.
// Input ends at LF on Unix (Enter maps to LF) or CR on Windows. Alternate
// Unix line delimiters do not end the password.
// The caller must keep file open and avoid concurrent reads and mode changes.
// ReadPassword restores the previous settings before returning and reports
// any failure to restore them. On Windows use a console input handle.
func ReadPassword(file *os.File) (password []byte, err error) {
	state, err := applySettings(file, passwordSettings)
	if err != nil {
		return nil, err
	}

	defer func() {
		if restoreErr := Restore(file, state); restoreErr != nil {
			err = errors.Join(err, restoreErr)
		}
	}()

	return readPasswordLine(file)
}

// Read one byte at a time so a second line stays available to the caller.
func readPasswordLine(file *os.File) ([]byte, error) {
	end := byte('\n')
	if runtime.GOOS == "windows" {
		end = '\r'
	}

	var (
		line []byte
		b    [1]byte
	)

	for {
		n, err := file.Read(b[:])
		if n > 0 {
			switch b[0] {
			case '\r', '\n':
				if b[0] == end {
					return line, nil
				}
			case '\b':
				if len(line) > 0 {
					_, width := utf8.DecodeLastRune(line)
					clear(line[len(line)-width:])
					line = line[:len(line)-width]
				}
			default:
				line = append(line, b[0])
			}
		}

		if err != nil {
			if errors.Is(err, io.EOF) && len(line) > 0 {
				return line, nil
			}

			return line, err
		}
	}
}
