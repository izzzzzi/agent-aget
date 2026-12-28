//go:build unix

package browser

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Reuse the test executable. On macOS starting a freshly written script
// can exceed the readiness deadline before it even creates the child.
func TestMain(m *testing.M) {
	path := os.Getenv("AGET_CHILD_PID_PATH")
	if path == "" || len(os.Args) < 2 || !strings.HasPrefix(os.Args[1], "--remote-debugging-address=") {
		os.Exit(m.Run())
	}
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, []byte(strconv.Itoa(child.Process.Pid)), 0600); err != nil {
		_ = child.Process.Kill()
		panic(err)
	}
	_ = child.Wait()
}

func TestStopKillsSpawnedChildProcess(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	childPIDPath := filepath.Join(dir, "child.pid")
	helperLogPath := filepath.Join(dir, "helper.log")
	t.Setenv("AGET_CHILD_PID_PATH", childPIDPath)

	process, err := Launch(LaunchOptions{
		BinaryPath:  exe,
		UserDataDir: filepath.Join(dir, "profile"),
		Port:        9335,
		StderrPath:  helperLogPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = process.Stop() })
	childPID := readChildPID(t, childPIDPath, helperLogPath)
	if !processExists(childPID) {
		t.Fatal("child was not alive before Stop")
	}

	if err := process.Stop(); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !processExists(childPID) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("child process %d still exists after Stop", childPID)
}

func TestBrowserGracefulHelper(t *testing.T) {
	if os.Getenv("AGET_GRACEFUL_HELPER") != "1" {
		return
	}
	// Runs as a detached fake browser: signal readiness, then exit cleanly on
	// SIGTERM with a marker file. SIGKILL cannot produce the marker, so the
	// parent test proves graceful termination happened first.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM)
	if err := os.WriteFile(os.Getenv("AGET_HELPER_READY"), []byte("ok"), 0o600); err != nil {
		os.Exit(2)
	}
	<-sig
	_ = os.WriteFile(os.Getenv("AGET_HELPER_MARKER"), []byte("term"), 0o600)
	os.Exit(0)
}

func readChildPID(t *testing.T, path, logPath string) int {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		body, err := os.ReadFile(path)
		if err == nil {
			pidText := strings.TrimSpace(string(body))
			if pidText == "" {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			pid, err := strconv.Atoi(pidText)
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if body, err := os.ReadFile(logPath); err == nil && len(body) > 0 {
		t.Logf("helper log:\n%s", body)
	}
	t.Fatalf("timed out waiting for child pid file %s", path)
	return 0
}

func processExists(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func TestStopPIDTerminatesGracefullyFirst(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "term-received")
	ready := filepath.Join(dir, "ready")
	pidFile := filepath.Join(dir, "pid")
	testExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	// Spawn the helper detached (not as our child) so it reparents like a
	// real browser: production StopPID always operates on foreign processes,
	// and a child would linger as a zombie until reaped, blinding the wait.
	spawn := exec.Command("sh", "-c",
		"AGET_GRACEFUL_HELPER=1 AGET_HELPER_READY="+strconv.Quote(ready)+" AGET_HELPER_MARKER="+strconv.Quote(marker)+
			" nohup "+strconv.Quote(testExe)+" -test.run=TestBrowserGracefulHelper -- >/dev/null 2>&1 & echo $! > "+strconv.Quote(pidFile))
	if err := spawn.Run(); err != nil {
		t.Fatal(err)
	}

	var pid int
	readyDeadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(readyDeadline) {
		if _, err := os.Stat(ready); err == nil {
			body, err := os.ReadFile(pidFile)
			if err == nil {
				pid, _ = strconv.Atoi(strings.TrimSpace(string(body)))
			}
			if pid > 0 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("fake browser did not start")
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	start := time.Now()
	if err := StopPID(pid); err != nil {
		t.Fatalf("StopPID: %v", err)
	}
	elapsed := time.Since(start)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("SIGTERM marker missing: process was hard-killed instead of terminated gracefully")
	}
	if elapsed > gracefulStopTimeout {
		t.Fatalf("graceful stop took %v, want well under %v", elapsed, gracefulStopTimeout)
	}
}

func TestStopPIDReportsGoneProcess(t *testing.T) {
	if err := StopPID(4194303); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("StopPID for missing process = %v, want ErrProcessDone or nil", err)
	}
}

func TestStopBrowserPIDRefusesUnrelatedProcess(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})

	err := StopBrowserPID(pid, "http://127.0.0.1:9335")
	if !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("StopBrowserPID = %v, want ErrProcessDone for reused PID", err)
	}
	if !processExists(pid) {
		t.Fatal("unrelated process was killed")
	}
}

func TestStopBrowserPIDGoneProcess(t *testing.T) {
	if err := StopBrowserPID(4194303, "http://127.0.0.1:9335"); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("StopBrowserPID for missing process = %v, want ErrProcessDone", err)
	}
}
