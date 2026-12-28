package cli

import (
	"fmt"
	"github.com/izzzzzi/agent-aget/internal/ids"
	profilestore "github.com/izzzzzi/agent-aget/internal/profile"
	"github.com/izzzzzi/agent-aget/internal/state"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
func waitForListenerReady(path string, pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		data, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(data)) == strconv.Itoa(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
