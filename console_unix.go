//go:build !windows && !plan9 && !aix

package pty

import (
	"os"

	"github.com/skarm/pty/internal/unixpty"
)

type consoleSettings = unixpty.Termios

func isTerminal(file *os.File) bool {
	_, err := readSettings(file)
	return err == nil
}

func readSize(file *os.File) (Winsize, error) {
	var size Winsize

	err := getsize(file, &size)

	return size, err
}

func writeSize(file *os.File, size Winsize) error {
	return setsize(file, &size)
}

func readSettings(file *os.File) (consoleSettings, error) {
	var settings consoleSettings

	err := unixpty.ReadTermios(file, &settings)

	return settings, err
}

func writeSettings(file *os.File, settings consoleSettings) error {
	return unixpty.SetTermios(file, &settings)
}

func readMode(file *os.File) (Mode, error) {
	settings, err := readSettings(file)
	if err != nil {
		return Mode{}, err
	}

	echo, canonical := settings.Mode()

	return Mode{Echo: echo, Canonical: canonical}, nil
}

func writeMode(file *os.File, mode Mode) error {
	return unixpty.SetMode(file, mode.Echo, mode.Canonical)
}

func rawSettings(settings consoleSettings) consoleSettings {
	settings.MakeRaw()
	return settings
}

func passwordSettings(settings consoleSettings) consoleSettings {
	settings.PasswordMode()
	return settings
}
