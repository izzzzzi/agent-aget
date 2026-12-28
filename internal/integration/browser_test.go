package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBrowserSessionSmoke(t *testing.T) {
	browserPath := os.Getenv("AGET_BROWSER_PATH")
	if browserPath == "" {
		t.Skip("AGET_BROWSER_PATH not set")
	}
	stateDir := t.TempDir()
	binary := filepath.Join(t.TempDir(), "aget.exe")
	build := exec.Command("go", "build", "-o", binary, "./cmd/aget")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build aget: %v\n%s", err, out)
	}
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "AGET_STATE_DIR="+stateDir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("aget %v failed: %v\n%s", args, err, out)
		}
		return out
	}

	var orders atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<!doctype html><title>aget smoke</title><main><h1>aget smoke</h1><p>ready</p>
<form method="post" action="/orders"><input name="quantity" value="2"><button>Order</button></form></main>`)
		case "/orders":
			orders.Add(1)
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Method != "POST" || r.RequestURI != "/orders" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || string(body) != "quantity=2" {
				t.Errorf("unexpected form submission: %s %s %q %q %v", r.Method, r.RequestURI, r.Header.Get("Content-Type"), body, err)
			}
			io.WriteString(w, "<p>order accepted</p>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	openOut := run("open", server.URL, "--browser-path", browserPath)
	var opened struct {
		SID     string
		Browser struct{ PID int }
	}
	if err := json.Unmarshal(openOut, &opened); err != nil || opened.SID == "" {
		t.Fatalf("invalid open: %v %s", err, openOut)
	}
	defer func() {
		run("session", "close", "-s", opened.SID)
		if n := orders.Load(); n != 1 {
			t.Errorf("received %d order requests, want 1", n)
		}
	}()
	if opened.Browser.PID <= 0 {
		t.Fatal("missing browser PID")
	}
	run("page", "wait", "-s", opened.SID, "--text", "ready")
	out := run("page", "read", "-s", opened.SID, "--limit", "10")
	var read struct {
		OK         bool
		Title, URL string
		Text       []string
	}
	if err := json.Unmarshal(out, &read); err != nil || !read.OK || read.URL != server.URL+"/" || read.Title != "aget smoke" || !strings.Contains(strings.Join(read.Text, "\n"), "ready") {
		t.Fatalf("page read mismatch: %v %s", err, out)
	}
	run("page", "find", "-s", opened.SID, "--role", "button", "--name", "Order", "--action", "click")
	run("page", "wait", "-s", opened.SID, "--text", "order accepted")
}
