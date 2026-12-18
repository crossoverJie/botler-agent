//go:build !unix

package history

import (
	"errors"
	"os"
)

func rootFileIdentity(os.FileInfo) (int64, int64, error) {
	return 0, 0, errors.New("filesystem identity is unsupported on this platform")
}
