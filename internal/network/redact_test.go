package network

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRedactionAndHAR(t *testing.T) {
	r := &Request{URL: "https://person:synthetic@example.test/?access_token=synthetic&safe=yes", Method: "POST", RequestHeaders: map[string]string{"Authorization": "synthetic", "Content-Type": "application/json"}, RequestBody: `{"nested":[{"password":"synthetic","safe":"yes"}]}`, ResponseBody: `{"token":"synthetic"}`, Timestamp: time.Now(), DurationMs: 12}
	clean := Redacted(r)
	data, _ := json.Marshal(clean)
	if strings.Contains(string(data), "synthetic") {
		t.Fatal("secret leaked")
	}
	if !strings.Contains(string(data), "yes") {
		t.Fatal("safe data lost")
	}
	if !strings.Contains(r.URL, "synthetic") {
		t.Fatal("mutated raw record")
	}
	har, err := HAR([]*Request{r}, false)
	if err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(har)
	if strings.Contains(string(data), "synthetic") {
		t.Fatal("HAR leaked")
	}
	var decoded map[string]any
	json.Unmarshal(data, &decoded)
	log := decoded["log"].(map[string]any)
	if log["version"] != "1.2" {
		t.Fatal("wrong HAR")
	}
}
func TestFormAndHARExplicitSensitiveOptIn(t *testing.T) {
	r := &Request{URL: "https://example.test/?api_key=synthetic", RequestHeaders: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Cookie": "synthetic"}, RequestBody: "password=synthetic&safe=yes", ResponseHeaders: map[string]string{"Set-Cookie": "synthetic"}}
	red := Redacted(r)
	if strings.Contains(red.RequestBody, "synthetic") || red.RequestHeaders["Cookie"] != "[REDACTED]" || red.ResponseHeaders["Set-Cookie"] != "[REDACTED]" {
		t.Fatal("form/cookie leak")
	}
	h, err := HAR([]*Request{r}, true)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(h)
	if !strings.Contains(string(data), "synthetic") {
		t.Fatal("explicit original export lost")
	}
}
func TestMultipartRedactionFailsClosed(t *testing.T) {
	r := &Request{RequestHeaders: map[string]string{"Content-Type": "multipart/form-data; boundary=synthetic-boundary"}, RequestBody: "--synthetic-boundary\r\nContent-Disposition: form-data; name=\"password\"\r\n\r\nsynthetic-private-value\r\n--synthetic-boundary--\r\n"}
	data, _ := json.Marshal(Redacted(r))
	if strings.Contains(string(data), "synthetic-private-value") {
		t.Fatal("multipart credential leaked")
	}
	if !strings.Contains(r.RequestBody, "synthetic-private-value") {
		t.Fatal("raw body changed")
	}
}

func TestRedactionPreservesNumericValues(t *testing.T) {
	const body = `{"amount":123456789012345.67,"id":9007199254740993,"token":"private-test"}`
	got := Redacted(&Request{RequestBody: body})
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got.RequestBody), &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["amount"]) != "123456789012345.67" || string(fields["id"]) != "9007199254740993" || string(fields["token"]) != `"[REDACTED]"` {
		t.Fatalf("redaction changed amount or id: %s", got.RequestBody)
	}
}
