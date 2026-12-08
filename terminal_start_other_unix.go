//go:build !windows && !plan9 && !aix && !darwin

package pty

type unixSlaveRecovery struct{}

func (*unixTerminal) recoverFailedStart(err error) error { return err }
func (*unixTerminal) restoreSlave() error                { return nil }
