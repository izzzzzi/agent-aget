package cli

import (
	"github.com/izzzzzi/agent-aget/internal/state"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestListenerTransitionsSerializeAndCleanupChecksOwner(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	sid := "1234abcd"
	release, err := lockListenerTransition(sid)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan func(), 1)
	go func() {
		unlock, e := lockListenerTransition(sid)
		if e != nil {
			t.Error(e)
			done <- func() {}
			return
		}
		done <- unlock
	}()
	select {
	case unlock := <-done:
		unlock()
		release()
		t.Fatal("second transition did not wait")
	case <-time.After(40 * time.Millisecond):
	}
	release()
	unlock := <-done
	unlock()
	base := state.ConsoleDir()
	os.MkdirAll(base, 0700)
	pidPath := filepath.Join(base, sid+".pid")
	os.WriteFile(pidPath, []byte("222"), 0600)
	if err := removeListenerOwned(base, sid, 111); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(pidPath)
	if string(data) != "222" {
		t.Fatal("old listener deleted new owner")
	}
	if err := removeListenerOwned(base, sid, 222); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatal("owner cleanup left PID")
	}
}
func TestListenerReadinessMatchesPID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready")
	os.WriteFile(path, []byte("222"), 0600)
	if waitForListenerReady(path, 111, 10*time.Millisecond) {
		t.Fatal("accepted another listener's readiness")
	}
	if !waitForListenerReady(path, 222, 10*time.Millisecond) {
		t.Fatal("rejected matching readiness")
	}
}
