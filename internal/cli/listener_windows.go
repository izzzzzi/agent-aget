//go:build windows

package cli

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
)

func detachListener(cmd *exec.Cmd) {}

func removeConsoleListener(base, sid string, pid int) {
	_ = removeListenerOwned(base, sid, pid)
}

func isZombie(int) bool { return false }

func processExists(pid int) bool {
	if pid <= 0 || uint64(pid) > uint64(^uint32(0)) {
		return false
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(handle)
	status, err := windows.WaitForSingleObject(handle, 0)
	return err == nil && status == uint32(windows.WAIT_TIMEOUT)
}
func killListener(pid int) {
	if pid <= 0 {
		return
	}
	p, err := os.FindProcess(pid)
	if err == nil {
		_ = p.Kill()
	}
}

// listenerProcessOwned on Windows currently cannot verify process identity
// cheaply and returns true to preserve existing behavior. The unix build
// verifies the command line before signaling; tighten this when a reliable
// command-line lookup is wired up.
func listenerProcessOwned(pid int, sid, kind string) bool {
	return pid > 0 && sid != "" && kind != ""
}

func killListenerOwned(pid int, sid, kind string) bool {
	if !listenerProcessOwned(pid, sid, kind) {
		return false
	}
	killListener(pid)
	return true
}
