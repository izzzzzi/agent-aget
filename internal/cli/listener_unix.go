//go:build !windows

package cli

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/izzzzzi/agent-aget/internal/profile"
)

func detachListener(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func removeConsoleListener(base, sid string, pid int) {
	// A stopping parent already owns this lock and removes the marker.
	release, err := profile.TryLockState(listenerLockPath(sid))
	if err != nil {
		return
	}
	defer release()
	_ = removeListenerOwnedLocked(base, sid, pid)
}

func isZombie(pid int) bool {
	status, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "stat=").Output()
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(status)), "Z")
}

func processExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
func killListener(pid int) {
	if pid <= 0 {
		return
	}
	if syscall.Kill(pid, syscall.SIGTERM) != nil {
		return
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// listenerProcessOwned verifies that a PID read from a pid file still belongs
// to this session's aget listener before anyone signals it. PID files can go
// stale (crashed listener, lost cleanup) and PIDs are reused by the OS, so an
// unverified kill can hit an unrelated process. The check fails closed: when
// ownership cannot be confirmed, the process is left alone.
func listenerProcessOwned(pid int, sid, kind string) bool {
	if pid <= 0 || sid == "" {
		return false
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	if err != nil {
		return false
	}
	args := string(out)
	// Listener command lines look like: aget page network listen --sid SID ...
	// or aget page console listen -s SID ...
	return strings.Contains(args, "listen") && strings.Contains(args, kind) && strings.Contains(args, sid)
}

// killListenerOwned signals the listener only when ownership is confirmed.
// It reports whether a signal was sent.
func killListenerOwned(pid int, sid, kind string) bool {
	if !listenerProcessOwned(pid, sid, kind) {
		return false
	}
	killListener(pid)
	return true
}
