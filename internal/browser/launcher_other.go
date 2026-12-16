//go:build !unix && !windows

package browser

import (
	"os"
	"os/exec"
)

func configureCommand(cmd *exec.Cmd) {}

func stopCommand(cmd *exec.Cmd) error {
	err := cmd.Process.Kill()
	_ = cmd.Wait()
	return err
}

func stopPID(pid int) error {
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Kill()
}

func StopBrowserPID(pid int, debugURL string) error {
	return stopPID(pid)
}
