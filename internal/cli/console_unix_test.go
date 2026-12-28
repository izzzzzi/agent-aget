//go:build unix

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/izzzzzi/agent-aget/internal/state"
)

func TestConsoleExitYieldsToStoppingParent(t *testing.T) {
	base := t.TempDir()
	t.Setenv("AGET_STATE_DIR", base)
	const sid = "1234abcd"
	pid := os.Getpid()
	pidPath := filepath.Join(base, sid+".pid")
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(pid)), 0600); err != nil {
		t.Fatal(err)
	}
	release, err := lockListenerTransition(sid)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		removeConsoleListener(base, sid, pid)
		close(done)
	}()
	select {
	case <-done:
		defer release()
	case <-time.After(time.Second):
		release()
		<-done
		t.Fatal("listener blocked on the stopping parent")
	}
	if data, err := os.ReadFile(pidPath); err != nil || string(data) != strconv.Itoa(pid) {
		t.Fatal("listener changed the marker during stop")
	}
	if err := removeListenerOwnedLocked(base, sid, pid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("parent left stale PID: %v", err)
	}
}

func TestConsoleClearReclaimsUnreapedListener(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps required to observe an exited, unreaped process")
	}
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	const sid = "1234abcd"
	if err := os.MkdirAll(state.ConsoleDir(), 0700); err != nil {
		t.Fatal(err)
	}
	child := exec.Command("true")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	pid := strconv.Itoa(child.Process.Pid)
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, err := exec.Command("ps", "-p", pid, "-o", "stat=").Output()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(strings.TrimSpace(string(status)), "Z") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not exit")
		}
	}
	pidPath := filepath.Join(state.ConsoleDir(), sid+".pid")
	if err := os.WriteFile(pidPath, []byte(pid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := executeForTest("page", "console", "clear", "-s", sid); err != nil {
		t.Fatalf("could not clear unreaped listener: %v, %s", err, stderr)
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("left stale PID: %v", err)
	}
}
