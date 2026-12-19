package pty

import "os"

// State is an opaque snapshot of terminal settings, excluding window size.
// Obtain it with GetState or MakeRaw and restore it on the same terminal.
type State struct {
	settings consoleSettings
	valid    bool
}

// IsTerminal reports whether file refers to a terminal.
func IsTerminal(file *os.File) bool {
	return file != nil && isTerminal(file)
}

// GetSize reads the current terminal dimensions. On Windows use a console
// output handle to query the visible window. The OS may report zero dimensions.
func GetSize(file *os.File) (Winsize, error) {
	if file == nil {
		return Winsize{}, os.ErrInvalid
	}

	return readSize(file)
}

// SetSize changes the window size of an existing Unix terminal.
func SetSize(file *os.File, size Winsize) error {
	if file == nil {
		return os.ErrInvalid
	}

	if err := validateTerminalSize(size); err != nil {
		return err
	}

	return writeSize(file, size)
}

// GetMode reads echo and canonical input settings. On Windows use a console input handle.
func GetMode(file *os.File) (Mode, error) {
	if file == nil {
		return Mode{}, os.ErrInvalid
	}

	return readMode(file)
}

// SetMode changes echo and canonical input processing, preserving other flags.
// On Windows use a console input handle. Echo requires canonical input there.
// On Solaris and illumos, re-enabling canonical input resets EOF to Ctrl+D
// and disables the alternate line delimiter. Use Restore for custom settings.
func SetMode(file *os.File, mode Mode) error {
	if file == nil {
		return os.ErrInvalid
	}

	return writeMode(file, mode)
}

// GetState saves the current terminal settings without changing them.
// On Windows use a console input handle.
func GetState(file *os.File) (*State, error) {
	if file == nil {
		return nil, os.ErrInvalid
	}

	settings, err := readSettings(file)
	if err != nil {
		return nil, err
	}

	return &State{settings: settings, valid: true}, nil
}

// Restore applies a snapshot returned by GetState or MakeRaw to the same terminal.
func Restore(file *os.File, state *State) error {
	if file == nil || state == nil || !state.valid {
		return os.ErrInvalid
	}

	return writeSettings(file, state.settings)
}

// MakeRaw switches the terminal to raw mode and returns its previous settings
// for Restore. On Windows use a console input handle. Callers must coordinate
// changes to the same terminal and restore nested snapshots in reverse order.
func MakeRaw(file *os.File) (*State, error) {
	return applySettings(file, rawSettings)
}

func applySettings(file *os.File, change func(consoleSettings) consoleSettings) (*State, error) {
	state, err := GetState(file)
	if err != nil {
		return nil, err
	}

	if err := writeSettings(file, change(state.settings)); err != nil {
		return nil, err
	}

	return state, nil
}
