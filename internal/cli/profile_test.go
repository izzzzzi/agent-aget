package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gobwas/ws"
	"github.com/gobwas/ws/wsutil"
	profilestore "github.com/izzzzzi/agent-aget/internal/profile"
	"github.com/izzzzzi/agent-aget/internal/state"
)

func TestInlineProfileCookiesRoundTrip(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	if err := profilestore.SeedCookies("research", "session=abc"); err != nil {
		t.Fatal(err)
	}
	got, err := profilestore.LoadCookies("research")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("loaded %d cookies; want 1", len(got))
	}
	if got[0].Domain != "" || got[0].Path != "/" || got[0].Value != "abc" {
		t.Fatalf("unexpected cookie: %#v", got[0])
	}
}
func TestLegacyProfileStorageFailsClosed(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	p := state.ProfileStorageFile("research")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"token":"synthetic"}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := profilestore.LoadStorage("research")
	if err == nil || !strings.Contains(err.Error(), "profile save") {
		t.Fatalf("legacy storage error = %v; want resave instruction", err)
	}
}

// A local fake protocol endpoint evaluates the generated expressions against a
// synthetic origin/storage object, never against a browser or user page.
type profileProtocol struct {
	server                 *httptest.Server
	mu                     sync.Mutex
	origin                 string
	storage                map[string]string
	methods                []string
	evalError, reloadError bool
}

func newProfileProtocol(t *testing.T, origin string) *profileProtocol {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node required for expression regression")
	}
	f := &profileProtocol{origin: origin, storage: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "profile-test", "type": "page", "url": f.origin, "webSocketDebuggerUrl": "ws" + strings.TrimPrefix(f.server.URL, "http") + "/page"}})
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		conn, _, _, err := (ws.HTTPUpgrader{}).Upgrade(r, w)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			body, _, err := wsutil.ReadClientData(conn)
			if err != nil {
				return
			}
			var request struct {
				ID     int64  `json:"id"`
				Method string `json:"method"`
				Params struct {
					Expression string `json:"expression"`
				} `json:"params"`
			}
			if err := json.Unmarshal(body, &request); err != nil {
				return
			}
			f.mu.Lock()
			f.methods = append(f.methods, request.Method)
			result := map[string]any{}
			reply := map[string]any{"id": request.ID, "result": result}
			switch request.Method {
			case "Network.getCookies":
				result["cookies"] = []any{}
			case "Page.reload":
				if f.reloadError {
					reply = map[string]any{"id": request.ID, "error": map[string]any{"code": -32000, "message": "synthetic reload failure"}}
				}
			case "Runtime.evaluate":
				if f.evalError {
					reply = map[string]any{"id": request.ID, "error": map[string]any{"code": -32000, "message": "synthetic eval failure"}}
					break
				}
				input, _ := json.Marshal(map[string]any{"origin": f.origin, "storage": f.storage, "expression": request.Params.Expression})
				cmd := exec.Command("node", "-e", `const fs=require('node:fs'),vm=require('node:vm'); const input=JSON.parse(fs.readFileSync(0,'utf8'));const storage=input.storage;Object.defineProperty(storage,'setItem',{value:(k,v)=>storage[k]=String(v),enumerable:false});const value=vm.runInNewContext(input.expression,{location:{origin:input.origin},localStorage:storage,window:{localStorage:storage},document:{readyState:'complete',body:{}}});process.stdout.write(JSON.stringify({value,storage}));`)
				cmd.Stdin = strings.NewReader(string(input))
				output, err := cmd.Output()
				if err != nil {
					f.mu.Unlock()
					t.Errorf("evaluate synthetic expression: %v", err)
					return
				}
				var evaluated struct {
					Value   any               `json:"value"`
					Storage map[string]string `json:"storage"`
				}
				if err := json.Unmarshal(output, &evaluated); err != nil {
					f.mu.Unlock()
					t.Error(err)
					return
				}
				f.storage = evaluated.Storage
				valueType := "string"
				if _, ok := evaluated.Value.(bool); ok {
					valueType = "boolean"
				}
				result["result"] = map[string]any{"type": valueType, "value": evaluated.Value}
			}
			f.mu.Unlock()
			data, _ := json.Marshal(reply)
			if err := wsutil.WriteServerMessage(conn, ws.OpText, data); err != nil {
				return
			}
		}
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}
func writeProfileStorageFixture(t *testing.T, body string) {
	t.Helper()
	p := state.ProfileStorageFile("research")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestProfileStorageRejectsOtherOrigin(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	writeProfileStorageFixture(t, `{"origin":"https://a.example","data":{"token":"synthetic"}}`)
	f := newProfileProtocol(t, "https://b.example")
	saved, err := profilestore.LoadStorage("research")
	if err != nil {
		t.Fatal(err)
	}
	if err := injectProfileStorage(f.server.URL, saved); err == nil {
		t.Fatal("accepted storage on another origin")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.storage) != 0 {
		t.Fatalf("storage leaked: %#v", f.storage)
	}
	for _, method := range f.methods {
		if method == "Page.reload" {
			t.Fatal("reloaded rejected origin")
		}
	}
}
func TestProfileStorageRestoresThenReloads(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	writeProfileStorageFixture(t, `{"origin":"https://a.example","data":{"token":"synthetic"}}`)
	f := newProfileProtocol(t, "https://a.example")
	saved, err := profilestore.LoadStorage("research")
	if err != nil {
		t.Fatal(err)
	}
	if err := injectProfileStorage(f.server.URL, saved); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.storage["token"] != "synthetic" {
		t.Fatalf("not restored: %#v", f.storage)
	}
	reload := -1
	for i, m := range f.methods {
		if m == "Page.reload" {
			reload = i
		}
	}
	if reload < 1 || f.methods[reload-1] != "Runtime.evaluate" {
		t.Fatalf("missing reload after restore: %v", f.methods)
	}
}
func TestProfileStorageSurfacesRestoreFailures(t *testing.T) {
	for _, failure := range []string{"eval", "reload"} {
		t.Run(failure, func(t *testing.T) {
			t.Setenv("AGET_STATE_DIR", t.TempDir())
			writeProfileStorageFixture(t, `{"origin":"https://a.example","data":{"token":"synthetic"}}`)
			f := newProfileProtocol(t, "https://a.example")
			f.evalError = failure == "eval"
			f.reloadError = failure == "reload"
			saved, err := profilestore.LoadStorage("research")
			if err != nil {
				t.Fatal(err)
			}
			if err := injectProfileStorage(f.server.URL, saved); err == nil {
				t.Fatal("ignored restore failure")
			}
		})
	}
}
func TestProfileSaveBindsOrigin(t *testing.T) {
	f := newProfileProtocol(t, "https://a.example")
	f.storage["token"] = "synthetic"
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	if err := os.MkdirAll(state.ProfilesDir(), 0700); err != nil {
		t.Fatal(err)
	}
	storagePath := state.ProfileStorageFile("example")
	if _, _, err := saveBrowserState(f.server.URL, "example"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(storagePath)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Origin string            `json:"origin"`
		Data   map[string]string `json:"data"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Origin != "https://a.example" || saved.Data["token"] != "synthetic" {
		t.Fatalf("storage not origin bound: %s", data)
	}
}
func TestProfileSavePreservesStorageOnEvalFailure(t *testing.T) {
	f := newProfileProtocol(t, "https://a.example")
	f.evalError = true
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	if err := os.MkdirAll(state.ProfilesDir(), 0700); err != nil {
		t.Fatal(err)
	}
	storagePath := state.ProfileStorageFile("example")
	if err := os.WriteFile(storagePath, []byte("previous-state"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := saveBrowserState(f.server.URL, "example"); err == nil {
		t.Fatal("ignored storage capture failure")
	}
	data, err := os.ReadFile(storagePath)
	if err != nil || string(data) != "previous-state" {
		t.Fatalf("destroyed existing state: %s %v", data, err)
	}
}
func TestLegacyNetscapeProfileCookiesStillLoad(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	p := state.ProfileCookieFile("research")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("example.com\tFALSE\t/\tFALSE\t0\tsession\tabc\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := profilestore.LoadCookies("research")
	if err != nil || len(got) != 1 || got[0].Domain != "example.com" {
		t.Fatalf("Netscape compatibility: %#v %v", got, err)
	}
}

func TestJSONProfileCookiesSkipExpired(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	p := state.ProfileCookieFile("research")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`[{"name":"session","value":"synthetic","domain":"example.com","path":"/","expires":1}]`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := profilestore.LoadCookies("research")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("restored expired cookies: %#v", got)
	}
}
