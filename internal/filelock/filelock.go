// Package filelock provides a small cross-process advisory file lock (flock) used by the
// conversation and memory stores so the background service and a one-shot CLI process never
// interleave a read-modify-write.
package filelock

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// ErrTimeout is returned when the lock could not be acquired within the timeout.
var ErrTimeout = errors.New("file lock timeout")

// Lock acquires an exclusive lock on path, creating parent directories and the lock file as
// needed. The returned release function unlocks and closes the descriptor.
func Lock(path string, timeout time.Duration) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN && err != syscall.EINTR {
			_ = f.Close()
			return nil, err
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, ErrTimeout
		}
		time.Sleep(10 * time.Millisecond)
	}
}
