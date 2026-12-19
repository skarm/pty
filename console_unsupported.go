//go:build plan9 || aix

package pty

import "os"

type consoleSettings struct{}

func isTerminal(*os.File) bool                           { return false }
func readSize(*os.File) (Winsize, error)                 { return Winsize{}, ErrUnsupported }
func writeSize(*os.File, Winsize) error                  { return ErrUnsupported }
func readMode(*os.File) (Mode, error)                    { return Mode{}, ErrUnsupported }
func writeMode(*os.File, Mode) error                     { return ErrUnsupported }
func readSettings(*os.File) (consoleSettings, error)     { return consoleSettings{}, ErrUnsupported }
func writeSettings(*os.File, consoleSettings) error      { return ErrUnsupported }
func rawSettings(s consoleSettings) consoleSettings      { return s }
func passwordSettings(s consoleSettings) consoleSettings { return s }
