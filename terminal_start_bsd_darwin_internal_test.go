//go:build darwin

package pty

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Darwin revokes the slave when the failed exec's session leader exits.
func TestStartRetriesAfterRecoverySizeError(t *testing.T) {
	terminal, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })

	wantSize := Winsize{Rows: 37, Cols: 93, X: 640, Y: 480}
	if err := terminal.Resize(wantSize); err != nil {
		t.Fatal(err)
	}

	driver := terminal.driver.(*unixTerminal)
	sizeErr := errors.New("temporary error reading terminal size")
	driver.readRecoverySize = func(*os.File, *Winsize) error {
		driver.readRecoverySize = nil
		return sizeErr
	}

	invalid := filepath.Join(t.TempDir(), "invalid")
	if err := os.WriteFile(invalid, []byte("not an executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if child, err := terminal.Start(ctx, Command{Path: invalid}); child != nil || !errors.Is(err, sizeErr) {
		t.Fatalf("first Start = %v, %v; want the size error during recovery", child, err)
	}

	child, err := terminal.Start(ctx, Command{
		Path: "/bin/sh", Args: []string{"-c", `test "$(/bin/stty size)" = '37 93'`},
	})
	if err != nil {
		t.Fatalf("retry Start after recovery error: %v", err)
	}
	t.Cleanup(func() { _ = child.Kill() })
	result := make(chan error, 1)
	go func() { _, err := child.Wait(); result <- err }()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("retry child did not see size %d %d: %v", wantSize.Rows, wantSize.Cols, err)
		}
	case <-ctx.Done():
		t.Fatal("retry child did not exit:", ctx.Err())
	}
}
