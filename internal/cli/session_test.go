package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sessionstore "github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/state"
)

func TestSessionListEmpty(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())

	stdout, stderr, err := executeForTest("session", "list")
	if err != nil {
		t.Fatalf("session list failed: %v stderr=%s", err, stderr)
	}

	var got struct {
		OK       bool  `json:"ok"`
		Sessions []any `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if !got.OK {
		t.Fatalf("ok = false")
	}
	if got.Sessions == nil || len(got.Sessions) != 0 {
		t.Fatalf("sessions = %#v, want empty slice", got.Sessions)
	}
}

func TestSessionCloseRequiresSID(t *testing.T) {
	stdout, stderr, err := executeForTest("session", "close")
	if err == nil {
		t.Fatal("expected error")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	assertInvalidArgsJSON(t, stderr)
}

func TestSessionCloseMissingReturnsSessionNotFound(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())

	stdout, stderr, err := executeForTest("session", "close", "-s", "deadbeef")
	if err == nil {
		t.Fatal("expected error")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	assertErrorCodeJSON(t, stderr, "session_not_found")
}

func TestSessionCloseDeletesRecordAndSessionUserDataDir(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	sid := "deadbeef"
	now := time.Now().UTC()
	record := sessionstore.Record{SID: sid, URL: "https://example.com", BrowserPID: 0, CreatedAt: now, UpdatedAt: now}
	if err := sessionstore.NewRegistry(state.SessionsDir()).Save(record); err != nil {
		t.Fatal(err)
	}
	userDataDir := filepath.Join(state.ProfilesDir(), sid)
	if err := os.MkdirAll(userDataDir, 0o700); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := executeForTest("session", "close", "-s", sid)
	if err != nil {
		t.Fatalf("session close failed: %v stderr=%s", err, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != true {
		t.Fatalf("unexpected response: %#v", got)
	}
	if _, err := sessionstore.NewRegistry(state.SessionsDir()).Get(sid); err != sessionstore.ErrNotFound {
		t.Fatalf("session Get err = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(userDataDir); !os.IsNotExist(err) {
		t.Fatalf("user data dir still exists or unexpected stat err: %v", err)
	}
}

func TestSessionGCRemovesStaleRecordsAndUserData(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	sid := "cafebabe"
	now := time.Now().UTC()
	record := sessionstore.Record{SID: sid, URL: "https://example.com", BrowserPID: 0, CreatedAt: now, UpdatedAt: now}
	if err := sessionstore.NewRegistry(state.SessionsDir()).Save(record); err != nil {
		t.Fatal(err)
	}
	userDataDir := filepath.Join(state.ProfilesDir(), sid)
	if err := os.MkdirAll(userDataDir, 0o700); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := executeForTest("session", "gc")
	if err != nil {
		t.Fatalf("session gc failed: %v stderr=%s", err, stderr)
	}
	var got struct {
		OK      bool     `json:"ok"`
		Removed []string `json:"removed"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if !got.OK || len(got.Removed) != 1 || got.Removed[0] != sid {
		t.Fatalf("unexpected response: %#v", got)
	}
	if _, err := os.Stat(userDataDir); !os.IsNotExist(err) {
		t.Fatalf("user data dir still exists or unexpected stat err: %v", err)
	}
}

func writeSessionArtifacts(t *testing.T, sid string) []string {
	t.Helper()
	paths := []string{
		filepath.Join(state.SnapshotsDir(), sid+".json"),
		state.BrowserLogPath(sid),
		state.NetworkLogPath(sid),
		state.NetworkPIDPath(sid),
		state.NetworkErrPath(sid),
		state.NetworkReadyPath(sid),
		state.ConsoleLogPath(sid),
		filepath.Join(state.ConsoleDir(), sid+".pid"),
		filepath.Join(state.ConsoleDir(), sid+".mode"),
	}
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		content := "x"
		if filepath.Ext(path) == ".pid" {
			// Listener pid files must parse; use a pid that is not alive.
			content = "4194303"
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func assertArtifactsRemoved(t *testing.T, paths []string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("artifact %s still exists (stat err %v)", path, err)
		}
	}
}

func TestSessionCloseRemovesArtifacts(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	sid := "deadbeef"
	now := time.Now().UTC()
	record := sessionstore.Record{SID: sid, URL: "https://example.com", BrowserPID: 0, DebugURL: "http://127.0.0.1:9222", CreatedAt: now, UpdatedAt: now}
	if err := sessionstore.NewRegistry(state.SessionsDir()).Save(record); err != nil {
		t.Fatal(err)
	}
	artifacts := writeSessionArtifacts(t, sid)

	_, stderr, err := executeForTest("session", "close", "-s", sid)
	if err != nil {
		t.Fatalf("session close failed: %v stderr=%s", err, stderr)
	}
	housekeeping, evidence := splitArtifactKinds(artifacts)
	assertArtifactsRemoved(t, housekeeping)
	// Network/console evidence logs survive close for post-hoc analysis.
	assertArtifactsPresent(t, evidence)
}

func TestSessionGCRemovesArtifacts(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	sid := "cafebabe"
	now := time.Now().UTC()
	record := sessionstore.Record{SID: sid, URL: "https://example.com", BrowserPID: 0, CreatedAt: now, UpdatedAt: now}
	if err := sessionstore.NewRegistry(state.SessionsDir()).Save(record); err != nil {
		t.Fatal(err)
	}
	artifacts := writeSessionArtifacts(t, sid)

	_, stderr, err := executeForTest("session", "gc")
	if err != nil {
		t.Fatalf("session gc failed: %v stderr=%s", err, stderr)
	}
	housekeeping, evidence := splitArtifactKinds(artifacts)
	assertArtifactsRemoved(t, housekeeping)
	// Fresh evidence logs survive gc; the orphan reaper only takes them
	// after the TTL.
	assertArtifactsPresent(t, evidence)
}

func splitArtifactKinds(paths []string) (housekeeping, evidence []string) {
	for _, path := range paths {
		if strings.HasSuffix(path, ".jsonl") {
			evidence = append(evidence, path)
		} else {
			housekeeping = append(housekeeping, path)
		}
	}
	return housekeeping, evidence
}

func assertArtifactsPresent(t *testing.T, paths []string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("evidence artifact %s missing: %v", path, err)
		}
	}
}

func TestSessionGCReapsOrphanedArtifacts(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())

	writeArtifact := func(sid, dir, ext string, age time.Duration) string {
		t.Helper()
		path := filepath.Join(dir, sid+ext)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		mtime := time.Now().Add(-age)
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return path
	}

	old := orphanArtifactTTL + time.Hour
	fresh := time.Hour

	// Orphans without any session record: old ones reaped, fresh ones kept.
	document := writeArtifact("deadbeef", state.SnapshotsDir(), ".pdf", old)
	oldSnapshot := writeArtifact("abababab", state.SnapshotsDir(), ".json", old)
	oldNetwork := writeArtifact("abababab", state.NetworkDir(), ".jsonl", old)
	oldBrowserLog := writeArtifact("browser-abababab", state.LogsDir(), ".log", old)
	freshOrphan := writeArtifact("cdcdcdcd", state.NetworkDir(), ".jsonl", fresh)

	// Artifacts of a live session are never touched, even when ancient.
	liveSID := "ef01ef01"
	now := time.Now().UTC()
	record := sessionstore.Record{SID: liveSID, URL: "https://example.com", BrowserPID: os.Getpid(), CreatedAt: now, UpdatedAt: now}
	if err := sessionstore.NewRegistry(state.SessionsDir()).Save(record); err != nil {
		t.Fatal(err)
	}
	liveArtifact := writeArtifact(liveSID, state.SnapshotsDir(), ".json", old)

	stdout, stderr, err := executeForTest("session", "gc")
	if err != nil {
		t.Fatalf("session gc failed: %v stderr=%s", err, stderr)
	}

	assertArtifactsRemoved(t, []string{oldSnapshot, oldNetwork, oldBrowserLog})
	assertArtifactsPresent(t, []string{freshOrphan, liveArtifact, document})

	var got struct {
		Reaped int `json:"reaped_artifacts"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("gc output not JSON: %v (%q)", err, stdout)
	}
	if got.Reaped != 3 {
		t.Fatalf("reaped_artifacts = %d, want 3", got.Reaped)
	}
}

func TestProfileOwnershipAndRetention(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	if _, _, err := executeForTest("profile", "create", "work"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := executeForTest("profile", "create", "profiles.json"); err == nil {
		t.Fatal("reserved name accepted")
	}
	if err := os.MkdirAll(state.SessionsDir(), 0700); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(state.SessionsDir(), "abcdef12.json")
	if err := os.WriteFile(broken, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := executeForTest("profile", "delete", "work"); err == nil || !strings.Contains(stderr, "session_list_failed") {
		t.Fatal(stderr)
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if _, _, err := executeForTest("profile", "show", "work"); err != nil {
		t.Fatal(err)
	}
	sid := "abcd1234"
	if err := sessionstore.NewRegistry(state.SessionsDir()).Save(sessionstore.Record{SID: sid}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(state.NetworkDir(), 0700); err != nil {
		t.Fatal(err)
	}
	path := state.NetworkLogPath(sid)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := gcSessions(); err != nil {
		t.Fatal(err)
	}
	assertArtifactsPresent(t, []string{path})
}
