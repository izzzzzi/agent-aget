package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/izzzzzi/agent-aget/internal/browser"
)

func TestOpenRequiresURL(t *testing.T) {
	stdout, stderr, err := executeForTest("open")
	if err == nil {
		t.Fatal("expected error")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	assertInvalidArgsJSON(t, stderr)
}

func TestOpenRejectsExtraURL(t *testing.T) {
	stdout, stderr, err := executeForTest("open", "https://example.com", "https://example.org")
	if err == nil {
		t.Fatal("expected error")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	assertInvalidArgsJSON(t, stderr)
}

func TestOpenMissingBrowserPathReturnsBrowserNotFound(t *testing.T) {
	stdout, stderr, err := executeForTest("open", "https://example.com", "--browser-path", "/missing/browser")
	if err == nil {
		t.Fatal("expected error")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	assertErrorCodeJSON(t, stderr, "browser_not_found")
}

func TestOpenReturnsCommandMapAndSessionName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake executable is not portable to windows")
	}
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	browserPath := writeFakeBrowser(t)
	restore := replaceOpenPageWaiterForTest(t, func(ctx context.Context, debugURL, url string) error {
		return nil
	})
	defer restore()

	stdout, stderr, err := executeForTest("open", "https://example.com", "--browser-path", browserPath, "-n", "research")
	if err != nil {
		t.Fatalf("open failed: %v stderr=%s", err, stderr)
	}

	var got struct {
		OK      bool   `json:"ok"`
		SID     string `json:"sid"`
		Session string `json:"session"`
		Record  struct {
			TargetID string `json:"target_id"`
		} `json:"record"`
		Browser struct {
			Path     string `json:"path"`
			PID      int    `json:"pid"`
			DebugURL string `json:"debug_url"`
			Headless bool   `json:"headless"`
		} `json:"browser"`
		Page struct {
			URL string `json:"url"`
		} `json:"page"`
		NextCommands map[string]string `json:"next_commands"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killFakeBrowser(t, got.Browser.PID) })

	if !got.OK {
		t.Fatalf("ok = false")
	}
	if got.Record.TargetID != "test-page-target" {
		t.Fatalf("open did not pin its browser target: %q", got.Record.TargetID)
	}
	if got.SID == "" {
		t.Fatalf("sid missing in %#v", got)
	}
	if got.Session != "research" {
		t.Fatalf("session = %q, want research", got.Session)
	}
	if got.Browser.Path != browserPath || got.Browser.PID <= 0 || got.Browser.DebugURL == "" || !got.Browser.Headless {
		t.Fatalf("browser = %#v", got.Browser)
	}
	if got.Page.URL != "https://example.com" {
		t.Fatalf("page.url = %q", got.Page.URL)
	}

	scopedSID := got.SID + " --tab test-page-target --frame main"
	want := map[string]string{
		"snapshot":   "aget page snapshot -s " + scopedSID,
		"read":       "aget page read -s " + scopedSID,
		"click_ref":  "aget page click -s " + scopedSID + " --ref REF",
		"fill_ref":   "aget page fill -s " + scopedSID + " --ref REF --text TEXT",
		"wait":       "aget page wait -s " + scopedSID + " --text TEXT",
		"get":        "aget page get -s " + scopedSID + " text --ref REF",
		"batch":      "aget batch -s " + scopedSID + " --stdin",
		"screenshot": "aget page screenshot -s " + scopedSID,
		"close":      "aget session close -s " + got.SID,
	}
	for key, value := range want {
		if got.NextCommands[key] != value {
			t.Fatalf("next_commands[%q] = %q, want %q", key, got.NextCommands[key], value)
		}
	}
}

func TestOpenWaitsForPageBeforeReturning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake executable is not portable to windows")
	}
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	browserPath := writeFakeBrowser(t)
	var gotDebugURL string
	var gotURL string
	restore := replaceOpenPageWaiterForTest(t, func(ctx context.Context, debugURL, url string) error {
		gotDebugURL = debugURL
		gotURL = url
		return nil
	})
	defer restore()

	stdout, stderr, err := executeForTest("open", "https://example.com/docs", "--browser-path", browserPath)
	if err != nil {
		t.Fatalf("open failed: %v stderr=%s", err, stderr)
	}
	var got struct {
		Browser struct {
			PID int `json:"pid"`
		} `json:"browser"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killFakeBrowser(t, got.Browser.PID) })

	if gotDebugURL == "" {
		t.Fatal("open did not wait for browser page readiness")
	}
	if gotURL != "https://example.com/docs" {
		t.Fatalf("wait URL = %q, want https://example.com/docs", gotURL)
	}
}

func TestOpenReportsBrowserExitBeforeReadinessDeadline(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	// The test executable rejects Chromium flags and exits with status 2.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, stderr, err := executeForTest("open", "https://example.test/", "--browser-path", exe)
	if err == nil || out != "" {
		t.Fatal("expected browser launch failure")
	}
	assertErrorCodeJSON(t, stderr, "browser_launch_failed")
	if !strings.Contains(stderr, "exit status 2") || !strings.Contains(stderr, "browser_log_tail") {
		t.Fatalf("missing browser exit or diagnostics: %s", stderr)
	}
}

func TestOpenGivesManagedBrowserEnoughTimeToBecomeReady(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake executable is not portable to windows")
	}
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	browserPath := writeFakeBrowser(t)
	var gotTimeout bool
	restore := replaceOpenPageWaiterForTest(t, func(ctx context.Context, debugURL, url string) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("open readiness context has no deadline")
		}
		gotTimeout = time.Until(deadline) >= 25*time.Second
		return nil
	})
	defer restore()

	stdout, stderr, err := executeForTest("open", "https://example.com/docs", "--browser-path", browserPath)
	if err != nil {
		t.Fatalf("open failed: %v stderr=%s", err, stderr)
	}
	var got struct {
		Browser struct {
			PID int `json:"pid"`
		} `json:"browser"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killFakeBrowser(t, got.Browser.PID) })

	if !gotTimeout {
		t.Fatal("open readiness timeout is too short for managed browser cold starts")
	}
}

func writeFakeBrowser(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "fake-browser")
	script := "#!/bin/sh\nsleep 60\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func killFakeBrowser(t *testing.T, pid int) {
	t.Helper()
	if pid <= 0 {
		t.Fatal("missing fake browser PID")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Release() // The launcher owns Wait.
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
}

func testProfileOpen(t *testing.T, launch func(browser.LaunchOptions) (*browser.Process, error)) (string, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cloakbrowser")
	if err := os.WriteFile(path, nil, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := newRootCommand(launch)
	var out, stderr bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"open", "https://example.com", "--browser-path", path, "--profile", "research"})
	err := cmd.Execute()
	return out.String(), stderr.String(), err
}

func TestOpenPersistsProfileFingerprint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake executable is not portable to windows")
	}
	t.Setenv("AGET_STATE_DIR", t.TempDir())

	restore := replaceOpenPageWaiterForTest(t, func(ctx context.Context, debugURL, url string) error {
		return nil
	})
	defer restore()

	if _, stderr, err := executeForTest("profile", "create", "research"); err != nil {
		t.Fatalf("profile create failed: %v stderr=%s", err, stderr)
	}

	openOnce := func() (string, string) {
		var fingerprint string
		stdout, stderr, err := testProfileOpen(t, func(opts browser.LaunchOptions) (*browser.Process, error) {
			fingerprint = opts.Fingerprint
			return &browser.Process{}, nil
		})
		if err != nil || fingerprint == "" {
			t.Fatalf("missing launch fingerprint: %v %s", err, stderr)
		}
		var got struct{ SID string }
		if err = json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatal(err)
		}
		if _, stderr, err := executeForTest("session", "close", "-s", got.SID); err != nil {
			t.Fatalf("session close failed: %v stderr=%s", err, stderr)
		}
		return got.SID, fingerprint
	}

	_, first := openOnce()
	_, second := openOnce()

	if first != second {
		t.Fatalf("fingerprint changed between profile opens: %q != %q", first, second)
	}
}

func replaceOpenPageWaiterForTest(t *testing.T, waiter func(context.Context, string, string) error) func() {
	t.Helper()
	old := waitForOpenPage
	oldTarget := resolveOpenTarget
	waitForOpenPage = waiter
	resolveOpenTarget = func(context.Context, string, string) (string, error) { return "test-page-target", nil }
	return func() {
		waitForOpenPage = old
		resolveOpenTarget = oldTarget
	}
}

func TestOpenRejectsLegacyStorageBeforeLaunching(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake browser is not portable to Windows")
	}
	t.Setenv("AGET_STATE_DIR", t.TempDir())

	if _, stderr, err := executeForTest("profile", "create", "research"); err != nil {
		t.Fatalf("create profile: %v %s", err, stderr)
	}
	writeProfileStorageFixture(t, `{"token":"synthetic"}`)
	stdout, stderr, err := testProfileOpen(t, func(browser.LaunchOptions) (*browser.Process, error) {
		t.Fatal("browser launched before validation")
		return nil, nil
	})
	if err == nil || stdout != "" || !strings.Contains(stderr, "profile_storage_failed") || !strings.Contains(stderr, "profile save") {
		t.Fatalf("legacy storage accepted: stdout=%s stderr=%s error=%v", stdout, stderr, err)
	}

}

func TestOpenCleansUpAndRecovers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix fixture")
	}
	dir := t.TempDir()
	t.Setenv("AGET_STATE_DIR", dir)
	path := writeFakeBrowser(t)
	fail := true
	defer replaceOpenPageWaiterForTest(t, func(context.Context, string, string) error {
		if fail {
			return context.DeadlineExceeded
		}
		return nil
	})()
	open := func() (string, string, error) {
		return executeForTest("open", "https://example.com", "--browser-path", path)
	}
	if _, _, err := open(); err == nil {
		t.Fatal("launch succeeded")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "profiles")); err != nil || len(entries) != 0 {
		t.Fatalf("cleanup: %v %v", entries, err)
	}
	fail = false
	out, stderr, err := open()
	if err != nil {
		t.Fatal(stderr)
	}
	var rec struct{ SID string }
	if err = json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatal(err)
	}
	if _, err := closeSession(rec.SID); err != nil {
		t.Fatal(err)
	}
}

func TestProfileCrashGCAndReopen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix fixture")
	}
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	path := writeFakeBrowser(t)
	defer replaceOpenPageWaiterForTest(t, func(context.Context, string, string) error { return nil })()
	if _, stderr, err := executeForTest("profile", "create", "research"); err != nil {
		t.Fatal(stderr)
	}
	exited := make(chan struct{})
	out, stderr, err := testProfileOpen(t, func(opts browser.LaunchOptions) (*browser.Process, error) {
		opts.BinaryPath = path
		notify := opts.OnExitError
		opts.OnExitError = func(err error) {
			notify(err)
			close(exited)
		}
		return browser.Launch(opts)
	})
	if err != nil {
		t.Fatal(stderr)
	}
	var rec struct {
		SID     string
		Browser struct{ PID int }
	}
	if err = json.Unmarshal([]byte(out), &rec); err != nil || rec.Browser.PID <= 0 {
		t.Fatal("invalid fixture")
	}
	killFakeBrowser(t, rec.Browser.PID)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("launcher did not report browser exit")
	}
	if _, stderr, err = executeForTest("session", "gc"); err != nil {
		t.Fatal(stderr)
	}
	out, stderr, err = executeForTest("open", "https://example.com", "--browser-path", path, "--profile", "research")
	if err != nil {
		t.Fatal(stderr)
	}
	if err = json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatal(err)
	}
	if _, err = closeSession(rec.SID); err != nil {
		t.Fatal(err)
	}
}
