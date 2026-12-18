package filelock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLockIsExclusiveAcrossHandles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "memory.lock")

	release, err := Lock(path, time.Second)
	if err != nil {
		t.Fatalf("first lock failed: %v", err)
	}

	// A second lock attempt from the same process via a separate file descriptor must time out
	// while the first lock is held (flock locks are per open file description).
	start := time.Now()
	if release2, err := Lock(path, 50*time.Millisecond); err == nil {
		release2()
		t.Fatal("second lock must not succeed while the first is held")
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Fatalf("lock did not wait for the timeout: %s", elapsed)
	}

	release()
	release2, err := Lock(path, time.Second)
	if err != nil {
		t.Fatalf("lock after release failed: %v", err)
	}
	release2()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("lock file should exist: %v", err)
	}
}

func TestLockCreatesParentDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "x.lock")
	release, err := Lock(path, time.Second)
	if err != nil {
		t.Fatalf("lock failed: %v", err)
	}
	release()
}
