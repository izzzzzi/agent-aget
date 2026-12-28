package cli

import (
	"fmt"
	"github.com/izzzzzi/agent-aget/internal/ids"
	profilestore "github.com/izzzzzi/agent-aget/internal/profile"
	"github.com/izzzzzi/agent-aget/internal/state"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func listenerLockPath(sid string) string {
	return filepath.Join(state.SessionsDir(), sid+".listeners")
}

// Serialize lifecycle transitions across processes and both diagnostic kinds.
func lockListenerTransition(sid string) (func(), error) {
	if !ids.ValidSessionID(sid) {
		return nil, fmt.Errorf("invalid session id")
	}
	return profilestore.LockState(listenerLockPath(sid))
}
func removeListenerOwned(base, sid string, pid int) error {
	release, err := lockListenerTransition(sid)
	if err != nil {
		return err
	}
	defer release()
	return removeListenerOwnedLocked(base, sid, pid)
}
func removeListenerOwnedLocked(base, sid string, pid int) error {
	path := filepath.Join(base, sid+".pid")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(data)) != strconv.Itoa(pid) {
		return nil
	}
	if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(filepath.Join(base, sid+".ready"))
	return nil
}

// The CLI can exit once the listener is ready. Until then, Wait owns the child.
func registerListener(child *exec.Cmd, pidPath, pidText, readyPath string) (bool, error) {
	exited := make(chan struct{})
	go func() {
		_ = child.Wait()
		close(exited)
	}()
	defer os.Remove(readyPath)
	err := os.WriteFile(pidPath, []byte(pidText), 0600)
	if err == nil {
		if waitForListenerReady(readyPath, child.Process.Pid, exited, 5*time.Second) {
			return true, nil
		}
		defer os.Remove(pidPath)
	}

	// Use the original process handle even if its PID has been recycled.
	select {
	case <-exited:
		return false, err
	default:
	}
	if child.Process.Signal(syscall.SIGTERM) == nil {
		select {
		case <-exited:
			return false, err
		case <-time.After(time.Second):
		}
	}
	_ = child.Process.Kill()
	<-exited
	return false, err
}

func waitForListenerReady(path string, pid int, exited <-chan struct{}, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		data, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(data)) == strconv.Itoa(pid) {
			select {
			case <-exited:
				return false
			default:
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-exited:
			return false
		case <-tick.C:
		}
	}
}
