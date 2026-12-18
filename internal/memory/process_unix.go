//go:build unix

package memory

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const (
	stalePendingGrace  = time.Hour
	stalePendingMaxAge = 24 * time.Hour
)

// processAlive reports whether pid refers to a live process (signal 0 probe).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}
