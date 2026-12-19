package pty

import (
	"os"

	"golang.org/x/sys/windows"
)

type consoleSettings = uint32

func withConsoleHandle(file *os.File, operation func(windows.Handle) error) error {
	conn, err := file.SyscallConn()
	if err != nil {
		return err
	}

	var opErr error

	if err := conn.Control(func(fd uintptr) { opErr = operation(windows.Handle(fd)) }); err != nil {
		return err
	}

	return opErr
}

func isTerminal(file *os.File) bool {
	return withConsoleHandle(file, func(h windows.Handle) error {
		var flags uint32
		return windows.GetConsoleMode(h, &flags)
	}) == nil
}

func readSize(file *os.File) (Winsize, error) {
	var info windows.ConsoleScreenBufferInfo

	err := withConsoleHandle(file, func(h windows.Handle) error {
		return windows.GetConsoleScreenBufferInfo(h, &info)
	})
	if err != nil {
		return Winsize{}, err
	}

	w := info.Window
	rows := int(w.Bottom) - int(w.Top) + 1
	cols := int(w.Right) - int(w.Left) + 1

	if rows < 1 || rows > 32767 || cols < 1 || cols > 32767 {
		return Winsize{}, os.ErrInvalid
	}

	return Winsize{Rows: uint16(rows), Cols: uint16(cols)}, nil
}

func writeSize(*os.File, Winsize) error { return ErrUnsupported }

// Input and output flags overlap. Check the handle before interpreting them.
func withConsoleInput(file *os.File, operation func(windows.Handle) error) error {
	return withConsoleHandle(file, func(h windows.Handle) error {
		var count uint32
		if err := windows.GetNumberOfConsoleInputEvents(h, &count); err != nil {
			return err
		}

		return operation(h)
	})
}

func readSettings(file *os.File) (consoleSettings, error) {
	var flags uint32

	err := withConsoleInput(file, func(h windows.Handle) error {
		return windows.GetConsoleMode(h, &flags)
	})

	return flags, err
}

func writeSettings(file *os.File, flags consoleSettings) error {
	return withConsoleInput(file, func(h windows.Handle) error {
		return windows.SetConsoleMode(h, flags)
	})
}

func readMode(file *os.File) (Mode, error) {
	flags, err := readSettings(file)
	if err != nil {
		return Mode{}, err
	}

	return Mode{
		Echo:      flags&windows.ENABLE_ECHO_INPUT != 0,
		Canonical: flags&windows.ENABLE_LINE_INPUT != 0,
	}, nil
}

func writeMode(file *os.File, mode Mode) error {
	if mode.Echo && !mode.Canonical {
		return ErrUnsupported
	}

	flags, err := readSettings(file)
	if err != nil {
		return err
	}

	flags &^= windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT
	if mode.Echo {
		flags |= windows.ENABLE_ECHO_INPUT
	}

	if mode.Canonical {
		flags |= windows.ENABLE_LINE_INPUT
	}

	return writeSettings(file, flags)
}

func rawSettings(flags consoleSettings) consoleSettings {
	flags &^= windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT
	return flags | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
}

func passwordSettings(flags consoleSettings) consoleSettings {
	flags &^= windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT
	return flags | windows.ENABLE_PROCESSED_INPUT
}
