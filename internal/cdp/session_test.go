package cdp

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gobwas/ws"
	"github.com/gobwas/ws/wsutil"
)

type fakeResponse struct {
	Result any
	Error  string
	Events []map[string]any
}

type fakeCDP struct {
	server     *httptest.Server
	mu         sync.Mutex
	methods    []string
	conns      map[net.Conn]bool
	respond    func(string, json.RawMessage) any
	respondFor func(string, json.RawMessage, string) any
}

func startFakeCDP(t *testing.T) *fakeCDP {
	t.Helper()
	f := &fakeCDP{conns: make(map[net.Conn]bool)}
	upgrader := ws.HTTPUpgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		wsURL := "ws" + strings.TrimPrefix(f.server.URL, "http") + "/devtools/page/p1"
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"id":                   "p1",
			"type":                 "page",
			"url":                  "https://example.com",
			"webSocketDebuggerUrl": wsURL,
		}})
	})
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"webSocketDebuggerUrl": "ws" + strings.TrimPrefix(f.server.URL, "http") + "/devtools/page/p1"})
	})
	mux.HandleFunc("/devtools/page/p1", func(w http.ResponseWriter, r *http.Request) {
		conn, _, _, err := upgrader.Upgrade(r, w)
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns[conn] = true
		f.mu.Unlock()
		defer func() { f.mu.Lock(); delete(f.conns, conn); f.mu.Unlock(); conn.Close() }()
		for {
			data, op, err := wsutil.ReadClientData(conn)
			if err != nil {
				return
			}
			if op != ws.OpText {
				continue
			}
			var msg struct {
				ID        int64           `json:"id"`
				Method    string          `json:"method"`
				Params    json.RawMessage `json:"params"`
				SessionID string          `json:"sessionId"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			f.mu.Lock()
			f.methods = append(f.methods, msg.Method)
			f.mu.Unlock()

			var reply string
			var events []map[string]any
			if f.respond != nil || f.respondFor != nil {
				var result any
				if f.respondFor != nil {
					result = f.respondFor(msg.Method, msg.Params, msg.SessionID)
				} else {
					result = f.respond(msg.Method, msg.Params)
				}
				response := map[string]any{"id": msg.ID, "result": result}
				if special, ok := result.(fakeResponse); ok {
					response["result"] = special.Result
					events = special.Events
					if special.Error != "" {
						delete(response, "result")
						response["error"] = map[string]any{"code": -32000, "message": special.Error}
					}
				}
				encoded, _ := json.Marshal(response)
				reply = string(encoded)
			} else if msg.Method == "Runtime.evaluate" {
				reply = fmt.Sprintf(`{"id":%d,"result":{"result":{"type":"boolean","value":true}}}`, msg.ID)
			} else {
				reply = fmt.Sprintf(`{"id":%d,"result":{}}`, msg.ID)
			}
			f.mu.Lock()
			writer := wsutil.NewWriter(conn, ws.StateServerSide, ws.OpText)
			_, _ = writer.Write([]byte(reply))
			_ = writer.Flush()
			for _, event := range events {
				encoded, _ := json.Marshal(event)
				for receiver := range f.conns {
					_ = wsutil.WriteServerText(receiver, encoded)
				}
			}
			f.mu.Unlock()
		}
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeCDP) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.methods...)
}

func containsMethod(methods []string, want string) bool {
	for _, m := range methods {
		if m == want {
			return true
		}
	}
	return false
}

func TestSessionDriverSendsNoEnableDomains(t *testing.T) {
	f := startFakeCDP(t)

	driver, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close(context.Background())

	ctx := context.Background()
	if err := driver.WaitAppear(ctx, "#x"); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.Eval(ctx, "1+1"); err != nil {
		t.Fatal(err)
	}
	if err := driver.Scroll(ctx, "down", 100); err != nil {
		t.Fatal(err)
	}

	got := f.recorded()
	if !containsMethod(got, "Runtime.evaluate") {
		t.Fatalf("expected Runtime.evaluate on the wire, got %v", got)
	}

	forbidden := []string{
		"Runtime.enable",
		"Page.enable",
		"DOM.enable",
		"CSS.enable",
		"Log.enable",
		"Inspector.enable",
		"Network.enable",
		"Target.setAutoAttach",
		"Target.setDiscoverTargets",
		"Page.setLifecycleEventsEnabled",
	}
	for _, method := range forbidden {
		if containsMethod(got, method) {
			t.Fatalf("session sent forbidden %q; methods=%v", method, got)
		}
	}
}

func TestSessionDriverEnablesNetworkOnlyOnDemand(t *testing.T) {
	f := startFakeCDP(t)

	driver, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close(context.Background())

	if err := driver.EnableNetwork(1024, 512); err != nil {
		t.Fatal(err)
	}

	got := f.recorded()
	if !containsMethod(got, "Network.enable") {
		t.Fatalf("expected Network.enable after EnableNetwork, got %v", got)
	}
	if containsMethod(got, "Runtime.enable") {
		t.Fatalf("EnableNetwork must not enable Runtime; methods=%v", got)
	}
}

func TestSessionDriverEnablesPageOnlyForDialogs(t *testing.T) {
	f := startFakeCDP(t)

	driver, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close(context.Background())

	if _, err := driver.Eval(context.Background(), "1"); err != nil {
		t.Fatal(err)
	}
	if containsMethod(f.recorded(), "Page.enable") {
		t.Fatalf("Page.enable must not be sent for plain evaluation: %v", f.recorded())
	}

	if err := driver.DialogAccept(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if !containsMethod(f.recorded(), "Page.enable") {
		t.Fatalf("expected Page.enable after DialogAccept: %v", f.recorded())
	}
}
