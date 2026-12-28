package network

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cdpnetwork "github.com/chromedp/cdproto/network"
)

func syntheticCapturer(t *testing.T) *Capturer {
	c := newCapturer(NewStore(filepath.Join(t.TempDir(), "network.jsonl")))
	t.Cleanup(c.Stop)
	return c
}
func TestEncodedPostDataEntriesProduceRawBodyAndRedactedPresentation(t *testing.T) {
	c := syntheticCapturer(t)
	parts := []string{`{"password":"synthetic-private-value",`, `"safe":"yes"}`}
	entries := []*cdpnetwork.PostDataEntry{}
	for _, part := range parts {
		entries = append(entries, &cdpnetwork.PostDataEntry{Bytes: base64.StdEncoding.EncodeToString([]byte(part))})
	}
	c.handleEvent(&cdpnetwork.EventRequestWillBeSent{RequestID: "request", Type: cdpnetwork.ResourceTypeXHR, Request: &cdpnetwork.Request{URL: "https://example.test/api", Method: "POST", Headers: cdpnetwork.Headers{"Content-Type": "application/json"}, HasPostData: true, PostDataEntries: entries}})
	c.handleEvent(&cdpnetwork.EventResponseReceived{RequestID: "request", Response: &cdpnetwork.Response{Status: 200, MimeType: "application/json"}})
	r := c.store.Get(1)
	if r == nil || r.RequestBody != strings.Join(parts, "") {
		t.Fatal("capture did not decode and join POST entries")
	}
	if r.Method != "POST" || r.Status != 200 || r.URL != "https://example.test/api" {
		t.Fatalf("capture mismatch: %s %s status=%d", r.Method, r.URL, r.Status)
	}
	data, _ := json.Marshal(Redacted(r))
	if strings.Contains(string(data), "synthetic-private-value") {
		t.Fatal("captured JSON credential leaked")
	}
	if !strings.Contains(string(data), "yes") {
		t.Fatal("safe JSON data lost")
	}
	har, err := HAR(c.store.List(), false)
	if err != nil {
		t.Fatal(err)
	}
	export, _ := json.Marshal(har)
	if strings.Contains(string(export), "synthetic-private-value") || strings.Contains(Curl(Redacted(r)), "synthetic-private-value") {
		t.Fatal("default export leaked captured JSON credential")
	}
}
func TestMissingPostDataEntriesFallbackUpdatesPersistedRequest(t *testing.T) {
	c := syntheticCapturer(t)
	started := make(chan struct{})
	release := make(chan struct{})
	c.fetchPostData = func(id cdpnetwork.RequestID) (string, error) {
		close(started)
		<-release
		return `{"password":"synthetic-private-value"}`, nil
	}
	c.handleEvent(&cdpnetwork.EventRequestWillBeSent{RequestID: "request", Type: cdpnetwork.ResourceTypeFetch, Request: &cdpnetwork.Request{URL: "https://example.test/api", Method: "POST", Headers: cdpnetwork.Headers{"Content-Type": "application/json"}, HasPostData: true}})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("missing request body was not fetched")
	}
	c.handleEvent(&cdpnetwork.EventResponseReceived{RequestID: "request", Response: &cdpnetwork.Response{Status: 200}})
	close(release)
	deadline := time.Now().Add(time.Second)
	for {
		r := NewStore(c.store.path).Get(1)
		if r != nil && r.RequestBody != "" {
			if r.RequestBody != `{"password":"synthetic-private-value"}` {
				t.Fatal("fallback body inaccurate")
			}
			data, _ := json.Marshal(Redacted(r))
			if strings.Contains(string(data), "synthetic-private-value") {
				t.Fatal("fallback body leaked")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("late fallback body was not persisted")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCaptureDrainsAndPropagatesWriteFailure(t *testing.T) {
	c := newCapturer(NewWriter(filepath.Join(t.TempDir(), "missing", "log")))
	defer c.Stop()
	c.handleEvent(&cdpnetwork.EventRequestWillBeSent{RequestID: "r", Type: cdpnetwork.ResourceTypeXHR, Request: &cdpnetwork.Request{Method: "GET"}})
	c.handleEvent(&cdpnetwork.EventResponseReceived{RequestID: "r", Response: &cdpnetwork.Response{Status: 200}})
	select {
	case <-c.Failed():
	default:
		t.Fatal("missing listener error")
	}
	jobs := make(chan bool, 32)
	for range cap(jobs) {
		c.submit(func() { jobs <- true })
	}
	c.Stop()
	if len(jobs) != cap(jobs) {
		t.Fatal("undrained jobs")
	}
}
