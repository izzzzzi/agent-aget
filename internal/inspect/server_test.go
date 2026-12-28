package inspect

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/snapshot"
	"github.com/izzzzzi/agent-aget/internal/state"
)

func TestInspectListensOnLoopback(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	srv := New(0).httpServer()
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	address := listener.Addr().(*net.TCPAddr)
	if !address.IP.IsLoopback() {
		t.Fatalf("inspect exposes state on %s", address)
	}
}

func TestDashboardRendersUntrustedSessionAsText(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required for dashboard unit test")
	}
	// Execute the dashboard against a tiny DOM double; no browser is launched.
	// The test records HTML sinks and verifies the visible text independently.
	script := strings.Split(strings.Split(dashboardHTML, "<script>")[1], "</script>")[0]
	fixture := `
const assert = require('node:assert/strict');
const vm = require('node:vm');
const htmlWrites = [];
function element() {
  return {children:[], nodes:{}, style:{}, appendChild(e){this.children.push(e)}, prepend(){},
    querySelector(s){return this.nodes[s] ||= element()}, addEventListener(){},
    set innerHTML(v){htmlWrites.push(v)}, set textContent(v){this.text=String(v)}, get textContent(){return this.text}};
}
const sessions = element(), log = element();
const document = {getElementById(id){return id==='sessions'?sessions:log}, createElement:element};
const payload = {sid:'abc12345', name:'<img src=x onerror=alert(1)>', url:'<svg onload=alert(2)>', created_at:'2026-10-03T00:00:00Z'};
let eventSource;
const context = vm.createContext({document, Date, JSON, encodeURIComponent, EventSource:function(){eventSource=this}});
vm.runInContext(SCRIPT, context);
eventSource.onmessage({data:JSON.stringify({sessions:[payload]})});
assert.equal(sessions.children.length, 1);
const card = sessions.children[0];
assert.ok(htmlWrites.every(s=>!s.includes(payload.name)&&!s.includes(payload.url)), 'untrusted session entered HTML sink');
assert.equal(card.querySelector('h3').textContent, payload.name);
assert.equal(card.querySelector('.url').textContent, payload.url);
`
	encoded, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", strings.Replace(fixture, "SCRIPT", string(encoded), 1))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dashboard: %v\n%s", err, output)
	}
}

func TestSessionsAPI(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	srv := New(0) // port doesn't matter; we test handlers directly
	handler := http.HandlerFunc(srv.handleSessions)

	req := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp []any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json decode: %v", err)
	}
	if len(resp) != 0 {
		t.Fatalf("expected empty session list, got %d items", len(resp))
	}
}

func TestSnapshotAPI(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	srv := New(0)
	handler := http.HandlerFunc(srv.handleSnapshot)

	req := httptest.NewRequest(http.MethodGet, "/api/snapshot/missing-sid", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing snapshot, got %d", w.Code)
	}
}

func TestIndexHTML(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	srv := New(0)
	handler := http.HandlerFunc(srv.handleIndex)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if !containsHtml(w.Body.String(), "aget inspect") {
		t.Fatal("dashboard HTML missing title")
	}
}

func containsHtml(s, sub string) bool {
	for start := 0; start+len(sub) <= len(s); start++ {
		match := true
		for i := 0; i < len(sub); i++ {
			if s[start+i] != sub[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func saveInspectSession(t *testing.T, sid, url string) {
	t.Helper()
	now := time.Now().UTC()
	record := session.Record{
		SID:       sid,
		URL:       url,
		TargetID:  "target-" + sid,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := session.NewRegistry(state.SessionsDir()).Save(record); err != nil {
		t.Fatal(err)
	}
}

func TestSessionsAPIPopulated(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveInspectSession(t, "abc12345", "https://example.com")
	srv := New(0)
	handler := http.HandlerFunc(srv.handleSessions)

	req := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp) != 1 || resp[0]["sid"] != "abc12345" || resp[0]["url"] != "https://example.com" {
		t.Fatalf("resp = %#v", resp)
	}
}

func TestSnapshotAPIVariants(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	srv := New(0)

	// Empty sid -> 400.
	req := httptest.NewRequest(http.MethodGet, "/api/snapshot/", nil)
	w := httptest.NewRecorder()
	http.HandlerFunc(srv.handleSnapshot).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty sid status = %d, want 400", w.Code)
	}

	// Unknown sid -> 404.
	req = httptest.NewRequest(http.MethodGet, "/api/snapshot/deadbeef", nil)
	w = httptest.NewRecorder()
	http.HandlerFunc(srv.handleSnapshot).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown sid status = %d, want 404", w.Code)
	}

	// Existing sid -> 200 with the stored JSON.
	store := snapshot.NewStore(state.SnapshotsDir())
	if err := store.Save(snapshot.Record{SID: "abc12345", URL: "https://example.com", Title: "Example"}); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/snapshot/abc12345", nil)
	w = httptest.NewRecorder()
	http.HandlerFunc(srv.handleSnapshot).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("existing sid status = %d, want 200", w.Code)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["sid"] != "abc12345" || got["title"] != "Example" {
		t.Fatalf("snapshot = %#v", got)
	}
}

// readSSEEvent reads one SSE data line's JSON payload.
func readSSEEvent(t *testing.T, scanner *bufio.Scanner) map[string]any {
	t.Helper()
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}
	t.Fatalf("stream ended before event: %v", scanner.Err())
	return nil
}

func sseSessionSIDs(payload map[string]any) []string {
	var ids []string
	if sessions, ok := payload["sessions"].([]any); ok {
		for _, s := range sessions {
			if rec, ok := s.(map[string]any); ok {
				ids = append(ids, rec["sid"].(string))
			}
		}
	}
	return ids
}

func TestStreamFlushesEmptyListBeforeFirstTick(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		srv := New(0)
		ctx, cancel := context.WithTimeout(t.Context(), srv.streamInterval/2)
		defer cancel()
		w := httptest.NewRecorder()
		srv.handleStream(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/stream", nil))
		if !w.Flushed {
			t.Fatal("no initial event before the first tick")
		}
		event := readSSEEvent(t, bufio.NewScanner(w.Body))
		if sessions, ok := event["sessions"].([]any); !ok || len(sessions) != 0 {
			t.Fatalf("initial sessions = %#v, want []", event["sessions"])
		}
	})
}

func TestStreamSendsInitialAndDetectsReplacement(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveInspectSession(t, "aaaaaaaa", "https://a.example.com")

	srv := New(0)
	srv.streamInterval = 20 * time.Millisecond
	ts := httptest.NewServer(srv.httpServer().Handler)
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q", ct)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	// Initial event arrives with session A.
	first := readSSEEvent(t, scanner)
	ids := sseSessionSIDs(first)
	if len(ids) != 1 || ids[0] != "aaaaaaaa" {
		t.Fatalf("initial event sids = %v", ids)
	}

	// Replace A with B keeping the total count at exactly 1: the buggy
	// length-based check missed this, the signature must catch it.
	registry := session.NewRegistry(state.SessionsDir())
	if err := registry.Delete("aaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	saveInspectSession(t, "bbbbbbbb", "https://b.example.com")

	next := readSSEEvent(t, scanner)
	// One poll may land between Delete and Save. Only an empty list is valid there.
	if sessions, ok := next["sessions"].([]any); ok && len(sessions) == 0 {
		next = readSSEEvent(t, scanner)
	}
	ids = sseSessionSIDs(next)
	if len(ids) != 1 || ids[0] != "bbbbbbbb" {
		t.Fatalf("replacement event sids = %v, want [bbbbbbbb]", ids)
	}
}

func TestSessionsSignature(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	base := []session.Record{{SID: "abc12345", URL: "https://example.com", TargetID: "t1", UpdatedAt: now}}

	if sessionsSignature(nil) != "" {
		t.Fatal("nil records must produce empty signature")
	}
	sig := sessionsSignature(base)
	if sig == "" {
		t.Fatal("signature empty for one record")
	}
	// Same state -> same signature.
	if sessionsSignature(base) != sig {
		t.Fatal("signature not deterministic")
	}
	// Any field change changes the signature.
	for _, mutate := range []func(r *session.Record){
		func(r *session.Record) { r.SID = "deadbeef" },
		func(r *session.Record) { r.UpdatedAt = now.Add(time.Second) },
		func(r *session.Record) { r.URL = "https://other.com" },
		func(r *session.Record) { r.TargetID = "t2" },
		func(r *session.Record) { r.FrameID = "f1" },
	} {
		changed := base[0]
		mutate(&changed)
		if sessionsSignature([]session.Record{changed}) == sig {
			t.Fatalf("signature unchanged after mutation: %+v", changed)
		}
	}
	// Count changes are detected too.
	if sessionsSignature(append(base, base[0])) == sig {
		t.Fatal("signature unchanged after adding a record")
	}
}

func TestListenAndServeContextShutdown(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	srv := New(port)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServeContext(ctx) }()

	// Wait until the port accepts connections.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.Dial("tcp", srv.httpServer().Addr)
		if err == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListenAndServeContext = %v, want nil after cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down after context cancel")
	}
}
