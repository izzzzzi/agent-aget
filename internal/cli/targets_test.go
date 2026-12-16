package cli

import (
	"context"
	"encoding/json"
	"github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/state"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLegacyPageRequiresExplicitTargetSelection(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write([]byte(`[{"id":"other-page","type":"page","url":"https://other.test"}]`))
	}))
	defer server.Close()
	_, err := pageDriver(context.Background(), session.Record{DebugURL: server.URL})
	if err == nil || !strings.Contains(err.Error(), "pinned target") {
		t.Fatalf("legacy target not rejected: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatal("legacy page attempted first-page discovery before explicit selection")
	}
}

func TestOpenTargetPinRejectsDuplicateMatchingURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"first","type":"page","url":"https://same.test"},{"id":"second","type":"page","url":"https://same.test"}]`))
	}))
	defer server.Close()
	if id, err := resolveOpenTarget(context.Background(), server.URL, "https://same.test"); err == nil {
		t.Fatalf("arbitrarily pinned matching target %s", id)
	}
}

func TestTabUsePersistsExactTargetAndClearsFrame(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"first","type":"page","url":"https://first.test","title":"First"},{"id":"second","type":"page","url":"https://second.test","title":"Second"}]`))
	}))
	defer server.Close()
	registry := session.NewRegistry(state.SessionsDir())
	record := session.Record{SID: "abc12345", DebugURL: server.URL, TargetID: "first", FrameID: "old-frame", URL: "https://first.test"}
	if err := registry.Save(record); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := executeForTest("tab", "use", "-s", record.SID, "--id", "second")
	if err != nil {
		t.Fatalf("use: %v %s", err, stderr)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	saved, err := registry.Get(record.SID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.TargetID != "second" || saved.FrameID != "" || saved.URL != "https://second.test" {
		t.Fatalf("wrong selected context: %#v", saved)
	}
	if result["target_id"] != "second" {
		t.Fatalf("target missing in result: %s", stdout)
	}
	_, _, err = executeForTest("tab", "use", "-s", record.SID, "--id", "missing")
	if err == nil {
		t.Fatal("unknown target selected")
	}
	saved, _ = registry.Get(record.SID)
	if saved.TargetID != "second" {
		t.Fatal("failed selection changed target")
	}
}

func TestExplicitContextOverridesDoNotChangeSharedSelection(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	registry := session.NewRegistry(state.SessionsDir())
	original := session.Record{SID: "abc12345", TargetID: "first", FrameID: "selected-frame"}
	if err := registry.Save(original); err != nil {
		t.Fatal(err)
	}
	cmd := newPageReadCommand()
	addContextFlags(cmd)
	if err := cmd.ParseFlags([]string{"--tab", "second", "--frame", "main"}); err != nil {
		t.Fatal(err)
	}
	actual, err := lookupSession(cmd, original.SID)
	if err != nil {
		t.Fatal(err)
	}
	if actual.TargetID != "second" || actual.FrameID != "" {
		t.Fatalf("overrides not applied: %#v", actual)
	}
	saved, _ := registry.Get(original.SID)
	if saved != original {
		t.Fatal("per-command override mutated default context")
	}
}
