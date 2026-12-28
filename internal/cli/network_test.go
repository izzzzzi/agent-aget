package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/izzzzzi/agent-aget/internal/network"
	"github.com/izzzzzi/agent-aget/internal/state"
)

func captureLog(t *testing.T, body string) {
	t.Helper()
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	if err := os.MkdirAll(state.NetworkDir(), 0700); err != nil {
		t.Fatal(err)
	}
	path := state.NetworkLogPath("abc12345")
	if err := network.NewWriter(path).Append(&network.Request{URL: "https://example.test/first", Method: "GET", Status: 404}); err != nil {
		t.Fatal(err)
	}
	// Reopen like a second capture on the same SID. Bodies arrive after headers.
	w := network.NewWriter(path)
	r := &network.Request{URL: "https://example.test/orders?token=private-test&limit=2", Method: "POST", Status: 201, RequestHeaders: map[string]string{"Authorization": "private-test"}}
	if err := w.Append(r); err != nil {
		t.Fatal(err)
	}
	if err := w.UpdateRequestBody(r.ID, "quantity=2"); err != nil {
		t.Fatal(err)
	}
	if err := w.UpdateResponseBody(r.ID, body, 37); err != nil {
		t.Fatal(err)
	}
}

func captureOutput(t *testing.T, dest any, args ...string) string {
	t.Helper()
	out, stderr, err := executeForTest(append([]string{"page", "network"}, append(args, "-s", "abc12345")...)...)
	if err != nil || stderr != "" {
		t.Fatalf("network command: %v %s", err, stderr)
	}
	if err := json.Unmarshal([]byte(out), dest); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNetworkReplayCLI(t *testing.T) {
	captureLog(t, "accepted")
	var list struct {
		Total, Captured int
		Entries         []struct {
			ID, Status int
			Method     string
		}
	}
	out := captureOutput(t, &list, "list", "--filter-status", "2xx")
	if list.Total != 1 || list.Captured != 2 || len(list.Entries) != 1 || list.Entries[0].ID != 2 || list.Entries[0].Status != 201 {
		t.Fatalf("filtered counts or IDs: %+v", list)
	}
	if list.Entries[0].Method != "POST" {
		t.Fatalf("filtered method = %q, want POST", list.Entries[0].Method)
	}
	if strings.Contains(out, "private-test") {
		t.Fatal("list leaked query token")
	}
	var got network.Request
	out = captureOutput(t, &got, "get", "--id", "2", "--full-body")
	if got.ID != 2 || got.Status != 201 || got.Method != "POST" || got.RequestBody != "quantity=2" || got.ResponseBody != "accepted" {
		t.Fatalf("request 2 mismatch: id=%d status=%d method=%s request=%q response=%q", got.ID, got.Status, got.Method, got.RequestBody, got.ResponseBody)
	}
	if strings.Contains(out, "private-test") || !strings.Contains(got.URL, "limit=2") {
		t.Fatal("get redaction changed safe data or leaked credentials")
	}
	var har struct {
		Log struct {
			Entries []struct {
				Time     int
				Request  struct{ Method, URL string }
				Response struct {
					Status  int
					Content struct{ Text string }
				}
			}
		}
	}
	out = captureOutput(t, &har, "har")
	if strings.Contains(out, "private-test") {
		t.Fatal("HAR leaked credentials")
	}
	if len(har.Log.Entries) != 2 {
		t.Fatal("HAR lost requests")
	}
	last := har.Log.Entries[1]
	if last.Time != 37 || last.Request.Method != "POST" || last.Response.Status != 201 || last.Response.Content.Text != "accepted" {
		t.Fatalf("HAR response mismatch: %+v", last)
	}
	har.Log.Entries = nil
	captureOutput(t, &har, "har", "--include-sensitive")
	if len(har.Log.Entries) != 2 || har.Log.Entries[1].Request.URL != "https://example.test/orders?token=private-test&limit=2" {
		t.Fatal("HAR opt-in lost original request URL")
	}
	got = network.Request{}
	captureOutput(t, &got, "get", "--id", "2", "--include-sensitive")
	if got.RequestHeaders["Authorization"] != "private-test" || !strings.Contains(got.URL, "token=private-test") {
		t.Fatal("raw capture lost credentials")
	}
}

func TestNetworkPreviewCLI(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		truncated        bool
	}{
		{"exact", strings.Repeat("a", 1000), strings.Repeat("a", 1000), false},
		{"over", strings.Repeat("a", 1001), strings.Repeat("a", 1000) + "...", true},
		{"utf8", strings.Repeat("a", 999) + "я", strings.Repeat("a", 999) + "...", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureLog(t, tc.body)
			var got struct {
				Body      string `json:"response_body"`
				Truncated bool   `json:"response_truncated"`
			}
			captureOutput(t, &got, "get", "--id", "2")
			if got.Body != tc.want || got.Truncated != tc.truncated {
				t.Fatalf("preview mismatch: %d bytes, truncated=%t, suffix=%q", len(got.Body), got.Truncated, got.Body[max(0, len(got.Body)-8):])
			}
			captureOutput(t, &got, "get", "--id", "2", "--full-body")
			if got.Body != tc.body || got.Truncated {
				t.Fatal("full body mismatch")
			}
		})
	}
}

func TestNetworkCurlPrivacyCLI(t *testing.T) {
	captureLog(t, "accepted")
	args := []string{"page", "network", "curl", "-s", "abc12345", "--id", "2"}
	out, stderr, err := executeForTest(args...)
	if err != nil || stderr != "" || !strings.Contains(out, "quantity=2") || !strings.Contains(out, "limit=2") {
		t.Fatalf("curl lost request fields: %v %s", err, stderr)
	}
	if strings.Contains(out, "private-test") {
		t.Fatal("curl leaked credentials by default")
	}
	out, stderr, err = executeForTest(append(args, "--include-sensitive")...)
	if err != nil || stderr != "" || !strings.Contains(out, "Authorization: private-test") || !strings.Contains(out, "token=private-test") {
		t.Fatalf("curl opt-in lost credentials: %v %s", err, stderr)
	}
}

func TestNetworkStopAfterListenerFailure(t *testing.T) {
	captureLog(t, "accepted")
	if err := os.WriteFile(state.NetworkErrPath("abc12345"), []byte("aget: capture write failed"), 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := executeForTest("page", "network", "stop", "-s", "abc12345")
	var failure struct{ Code string }
	if err == nil || out != "" || json.Unmarshal([]byte(stderr), &failure) != nil || failure.Code != "capture_incomplete" {
		t.Fatalf("lost listener diagnostics: code=%q err=%v", failure.Code, err)
	}
}
