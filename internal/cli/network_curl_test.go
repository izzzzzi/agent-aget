package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/izzzzzi/agent-aget/internal/network"
	"github.com/izzzzzi/agent-aget/internal/state"
)

func writeCurlCapture(t testing.TB, response string) *network.Request {
	t.Helper()
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	if err := os.MkdirAll(state.NetworkDir(), 0700); err != nil {
		t.Fatal(err)
	}
	req := &network.Request{
		Method: "POST", URL: "https://example.test/items?token=hidden",
		RequestHeaders:  map[string]string{"Authorization": "hidden"},
		RequestBody:     `{"password":"hidden","visible":true}`,
		ResponseHeaders: map[string]string{"X-Reply": "reply"}, ResponseBody: response,
	}
	if err := network.NewWriter(state.NetworkLogPath("abc12345")).Append(req); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestNetworkCurlOnlyExportsRequest(t *testing.T) {
	req := writeCurlCapture(t, `{"result":"reply"}`)
	args := []string{"page", "network", "curl", "-s", "abc12345", "--id", "1"}
	out, stderr, err := executeForTest(args...)
	if err != nil || stderr != "" || strings.Contains(out, "hidden") || out != network.Curl(network.Redacted(req))+"\n" {
		t.Fatal("expected only the redacted request")
	}
	out, stderr, err = executeForTest(append(args, "--include-sensitive")...)
	if err != nil || stderr != "" || out != network.Curl(req)+"\n" {
		t.Fatal("expected only the original request")
	}
}

func BenchmarkNetworkCurlLargeResponse(b *testing.B) {
	writeCurlCapture(b, "["+strings.Repeat(`{"x":0,"y":1,"z":2,"v":3,"flag":true,"team":1,"alt":2},`, 8000)+"{}]")
	for b.Loop() {
		if _, _, err := executeForTest("page", "network", "curl", "-s", "abc12345", "--id", "1"); err != nil {
			b.Fatal(err)
		}
	}
}
