//go:build !unix

package desktophelper

import (
	"os"
	"os/exec"
)

func detach(*exec.Cmd) {}

func terminateProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Kill()
}
