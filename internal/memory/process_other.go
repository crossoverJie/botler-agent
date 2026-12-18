//go:build !unix

package memory

import "time"

const (
	stalePendingGrace  = time.Hour
	stalePendingMaxAge = 24 * time.Hour
)

// processAlive is conservative on platforms without signal 0 probing: treat every positive pid
// as alive and rely on the age fallback in CleanupStalePending.
func processAlive(pid int) bool { return pid > 0 }
