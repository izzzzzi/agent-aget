package network

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestCurlPreservesUntrustedArguments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("generated command targets POSIX shells")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte("#!/bin/sh\nprintf '%s\\0' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, url := range []string{"https://example.test/'$(printf injected)`printf injected`\"\\\n", "--output=synthetic-file"} {
		req := &Request{
			Method:         "POST '$(printf injected)`printf injected`",
			URL:            url,
			RequestHeaders: map[string]string{"X-'$(printf injected)": "value'$(printf injected)`printf injected`\"\\\n"},
			RequestBody:    "@synthetic-file'$(printf injected)`printf injected`\"\\\n",
		}
		cmd := exec.Command("sh", "-c", Curl(req))
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("generated command did not execute: %v", err)
		}
		got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		want := []string{"-X", req.Method, "-H", "X-'$(printf injected): value'$(printf injected)`printf injected`\"\\\n", "--data-raw", req.RequestBody, "--", req.URL}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("shell arguments = %#v; want %#v", got, want)
		}
	}
}

func TestStoreReloadsLargeRecordsAndContinuesIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	s := NewStore(path)
	for _, body := range []string{"small", strings.Repeat("x", 128*1024), "later"} {
		if err := s.Append(&Request{URL: "https://synthetic.test", ResponseBody: body}); err != nil {
			t.Fatal(err)
		}
	}
	reloaded := NewStore(path)
	if reloaded.Len() != 3 || reloaded.Get(2) == nil || len(reloaded.Get(2).ResponseBody) != 128*1024 {
		t.Fatalf("reloaded %d records, want all three including large body", reloaded.Len())
	}
	last := &Request{URL: "https://synthetic.test/after-restart"}
	if err := reloaded.Append(last); err != nil {
		t.Fatal(err)
	}
	if last.ID != 4 || NewStore(path).Len() != 4 {
		t.Fatalf("restart appended ID %d, want 4 with four persisted records", last.ID)
	}
}

func TestStoreLoadsValidRecordsAfterMalformedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	first, _ := json.Marshal(Request{ID: 2, URL: "https://synthetic.test/first"})
	last, _ := json.Marshal(Request{ID: 9, URL: "https://synthetic.test/last"})
	if err := os.WriteFile(path, append(append(first, []byte("\nmalformed\n\n")...), last...), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(path)
	if s.Len() != 2 || s.Get(9) == nil {
		t.Fatalf("valid records after malformed line lost: count %d", s.Len())
	}
	next := &Request{URL: "https://synthetic.test/next"}
	if err := s.Append(next); err != nil {
		t.Fatal(err)
	}
	if next.ID != 10 {
		t.Fatalf("next ID = %d, want 10", next.ID)
	}
}

func TestStoreAppendAndList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	s := NewStore(path)

	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0", s.Len())
	}

	req := &Request{
		URL:         "https://api.example.com/data",
		Method:      "POST",
		Status:      200,
		ContentType: "application/json",
	}
	if err := s.Append(req); err != nil {
		t.Fatal(err)
	}

	if s.Len() != 1 {
		t.Fatalf("Len = %d, want 1", s.Len())
	}

	all := s.List()
	if len(all) != 1 {
		t.Fatalf("List = %d, want 1", len(all))
	}
	if all[0].ID != 1 {
		t.Fatalf("ID = %d, want 1", all[0].ID)
	}
	if all[0].URL != "https://api.example.com/data" {
		t.Fatalf("URL = %q", all[0].URL)
	}
}

func TestStoreGet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	s := NewStore(path)

	s.Append(&Request{URL: "https://a.com/1", Method: "GET"})
	s.Append(&Request{URL: "https://a.com/2", Method: "POST"})

	r1 := s.Get(1)
	if r1 == nil || r1.URL != "https://a.com/1" {
		t.Fatalf("Get(1) = %#v", r1)
	}
	r2 := s.Get(2)
	if r2 == nil || r2.URL != "https://a.com/2" {
		t.Fatalf("Get(2) = %#v", r2)
	}
	if s.Get(999) != nil {
		t.Fatal("Get(999) should be nil")
	}
}

func TestStoreClear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	s := NewStore(path)
	s.Append(&Request{URL: "https://a.com/1", Method: "GET"})

	if s.Len() != 1 {
		t.Fatalf("Len = %d, want 1", s.Len())
	}

	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}

	if s.Len() != 0 {
		t.Fatalf("Len after Clear = %d, want 0", s.Len())
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file should be deleted after Clear")
	}
}

func TestStorePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	s1 := NewStore(path)
	s1.Append(&Request{URL: "https://persist.test/1", Method: "GET"})
	s1.Append(&Request{URL: "https://persist.test/2", Method: "POST"})

	// Create a new store pointing at the same file
	s2 := NewStore(path)
	if s2.Len() != 2 {
		t.Fatalf("Len after reload = %d, want 2", s2.Len())
	}
	if s2.Get(1).URL != "https://persist.test/1" {
		t.Fatalf("reloaded request 1 URL = %q", s2.Get(1).URL)
	}
}

func TestCurl(t *testing.T) {
	req := &Request{
		Method: "POST",
		URL:    "https://api.example.com/data",
		RequestHeaders: map[string]string{
			"Authorization": "Bearer token123",
			"Content-Type":  "application/json",
		},
		RequestBody: `{"key":"value"}`,
	}
	curl := Curl(req)
	if curl == "" {
		t.Fatal("Curl returned empty")
	}
	if !contains(curl, "POST") {
		t.Fatal("curl missing method")
	}
	if !contains(curl, "api.example.com") {
		t.Fatal("curl missing URL")
	}
	if !contains(curl, "Bearer token123") {
		t.Fatal("curl missing auth header")
	}
	if !contains(curl, "key") || !contains(curl, "value") {
		t.Fatal("curl missing body data")
	}
}

func TestMatchStatus(t *testing.T) {
	tests := []struct {
		status int
		filter string
		want   bool
	}{
		{200, "", true},
		{200, "200", true},
		{201, "200", false},
		{404, "4xx", true},
		{500, "4xx", false},
		{500, "5xx", true},
		{503, "5xx", true},
	}
	for _, tt := range tests {
		got := MatchStatus(tt.status, tt.filter)
		if got != tt.want {
			t.Errorf("MatchStatus(%d, %q) = %v, want %v", tt.status, tt.filter, got, tt.want)
		}
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && index(s, sub) >= 0)
}

func TestUpdateResponseBody(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "network.jsonl"))
	req := &Request{URL: "https://example.com/api", Method: "POST"}
	if err := s.Append(req); err != nil {
		t.Fatal(err)
	}

	// Update the body
	if err := s.UpdateResponseBody(1, `{"status":"ok"}`); err != nil {
		t.Fatal(err)
	}

	got := s.Get(1)
	if got == nil {
		t.Fatal("request not found after update")
	}
	if got.ResponseBody != `{"status":"ok"}` {
		t.Fatalf("got body %q, want %q", got.ResponseBody, `{"status":"ok"}`)
	}

	// A separate process (new Store from the same file) must observe the body —
	// the capture listener is detached, so bodies must persist to disk.
	s2 := NewStore(s.path)
	got2 := s2.Get(1)
	if got2 == nil || got2.ResponseBody != `{"status":"ok"}` {
		t.Fatalf("body not persisted to disk; got2=%+v", got2)
	}

	// Non-existent ID
	if err := s.UpdateResponseBody(999, "x"); err == nil {
		t.Fatal("expected error for non-existent ID")
	}
}

func index(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestCaptureMetadataMatchesFullReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	rows := []string{
		`{"id":7,"url":"https://example.test/first"}`,
		`{"id":7,"update":"response","body":"` + strings.Repeat("x", 1<<20) + `","duration_ms":42}`,
		`{"id":7,"update":"request","body":"{\"ID\":123,\"update\":\"\"}"}`,
		`{"id":91,"update":"response","body":"torn`,
		`{"id":9,"status":"invalid"}`,
		`{"id":2}`,
		`{"id":2,"update":"response","body":"overridden", "\u0075PdAtE":""}`,
	}
	for _, tail := range []string{
		`{"id":41,"update":"response","body":"orphan"}`,
		`{"id":7,"update":"request","body":"", "I\u0044":41}`,
	} {
		if err := os.WriteFile(path, []byte(strings.Join(append(rows, tail), "\r\n")), 0600); err != nil {
			t.Fatal(err)
		}
		full := NewStore(path)
		got, err := CountRequests(path)
		if err != nil || full.Err() != nil || got != 3 || got != full.Len() {
			t.Fatalf("count=%d full=%d err=%v/%v", got, full.Len(), err, full.Err())
		}
		next := new(Request)
		if err := NewWriter(path).Append(next); err != nil || next.ID != 42 || next.ID != full.nextID || Summaries(path).Len() != got+1 {
			t.Fatalf("append after %s: id=%d err=%v", tail, next.ID, err)
		}
	}
	if _, err := CountRequests(filepath.Dir(path)); err == nil {
		t.Fatal("ignored read error")
	}
}

func TestWriterReplayAndRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	if err := os.WriteFile(path, []byte(`{"id":5,"url":"https://example.test"}`), 0600); err != nil {
		t.Fatal(err)
	}
	writer := NewWriter(path)
	r := &Request{Method: "POST"}
	if err := writer.Append(r); err != nil || r.ID != 6 {
		t.Fatal(err, r.ID)
	}
	if err := writer.UpdateRequestBody(r.ID, "post"); err != nil {
		t.Fatal(err)
	}
	if err := writer.UpdateResponseBody(r.ID, "response", 22); err != nil {
		t.Fatal(err)
	}
	if writer.byID != nil || len(writer.requests) > 0 {
		t.Fatal("writer retained completed history")
	}
	got, err := ReadRequest(path, r.ID)
	if err != nil || got == nil || got.DurationMs != 22 || got.RequestBody != "post" || got.ResponseBody != "response" {
		t.Fatalf("replay: %+v %v", got, err)
	}
	summary := Summaries(path)
	if summary.Len() != 2 || summary.Get(6).BodySize != 8 || summary.Get(6).ResponseBody != "" {
		t.Fatal("bad summary")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writer.Append(r); err == nil || writer.Err() == nil || r.ID != 0 {
		t.Fatal("write error ignored")
	}
}

func TestReadRequestMatchesFullReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.jsonl")
	rows := []string{
		`{"url":"https://example.test/one","iD" : 1}`,
		`{"id":11,"response_body":"` + strings.Repeat("x", 1<<20) + `"}`,
		`{"id":1,"update":"response","body":"torn`,
		`{"id":11,"\u0069\u0064":1,"update":"response","body":"late"}`,
		`{"id":1,"ID":11,"update":"request","body":"{\"id\":1}"}`,
		`{"body":"posted","update":"request","id":` + "\t1}",
	}
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\r\n")), 0600); err != nil {
		t.Fatal(err)
	}
	all := NewStore(path)
	one := all.Get(1)
	if all.Err() != nil || all.Len() != 2 || one == nil || one.ResponseBody != "late" || one.RequestBody != "posted" {
		t.Fatal("incomplete replay", all.Err())
	}
	for _, id := range []int{1, 11, 99} {
		got, err := ReadRequest(path, id)
		if err != nil || !reflect.DeepEqual(got, all.Get(id)) {
			t.Fatalf("single request differs from full replay for ID %d: %v", id, err)
		}
	}
	if _, err := ReadRequest(filepath.Dir(path), 1); err == nil {
		t.Fatal("ignored read error")
	}
}
