//go:build unix

package history

import (
	"errors"
	"os"
	"syscall"
)

func rootFileIdentity(info os.FileInfo) (int64, int64, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, errors.New("filesystem identity is unavailable")
	}
	return int64(stat.Dev), int64(stat.Ino), nil
}
