//go:build unix

package browser

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// gracefulStopTimeout is how long the browser gets to shut down after SIGTERM
// before the process group is force-killed. CloakBrowser releases its license
// session (the free-tier seat) from a shutdown handler, so a hard kill leaks
// the seat server-side and blocks the next launch.
const gracefulStopTimeout = 4 * time.Second

// groupSweepTimeout is the short grace period for browser child processes to
// exit after the main process is gone before the group is swept.
const groupSweepTimeout = 1 * time.Second

func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func processGroupAlive(pid int) bool {
	return syscall.Kill(-pid, 0) == nil
}

func waitForExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return !processAlive(pid)
}

// sweepProcessGroup force-kills any straggler children left in the browser
// process group. A missing group is not an error.
func sweepProcessGroup(pid int) {
	deadline := time.Now().Add(groupSweepTimeout)
	for time.Now().Before(deadline) {
		if !processGroupAlive(pid) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

func stopCommand(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	termErr := syscall.Kill(pid, syscall.SIGTERM)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(gracefulStopTimeout):
		_ = syscall.Kill(pid, syscall.SIGKILL)
		<-done
	}
	sweepProcessGroup(pid)
	if errors.Is(termErr, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return termErr
}

func stopPID(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	if !waitForExit(pid, gracefulStopTimeout) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	sweepProcessGroup(pid)
	return nil
}

// StopBrowserPID terminates a browser process by PID, but only after verifying
// the process still looks like the browser launched for this session: its
// command line must contain the --remote-debugging-port flag matching the
// session debug URL. PIDs get reused, so signaling without the check can kill
// an unrelated process. If the process is gone or is not the expected browser,
// os.ErrProcessDone is returned. Without a parseable debug URL it falls back
// to stopPID.
func StopBrowserPID(pid int, debugURL string) error {
	if pid <= 0 {
		return nil
	}
	port := debugURLPort(debugURL)
	if port == "" {
		return stopPID(pid)
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	if err != nil {
		// The process is gone (or ps cannot see it): nothing to stop.
		return os.ErrProcessDone
	}
	if !strings.Contains(string(out), "--remote-debugging-port="+port) {
		// The PID was reused by an unrelated process: do not kill it.
		return os.ErrProcessDone
	}
	return stopPID(pid)
}

func debugURLPort(debugURL string) string {
	if debugURL == "" {
		return ""
	}
	u, err := url.Parse(debugURL)
	if err != nil {
		return ""
	}
	return u.Port()
}
