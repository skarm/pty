//go:build darwin || linux

package unixpty

import (
	"fmt"
	"os"
	"time"
)

// os.OpenFile may silently fall back to blocking I/O if poll registration fails.
// An empty deadline checks poll support without imposing an I/O timeout.
func requirePollableMaster(master *os.File) error {
	if err := master.SetDeadline(time.Time{}); err != nil {
		return fmt.Errorf("pty: master is not pollable: %w", err)
	}

	return nil
}
