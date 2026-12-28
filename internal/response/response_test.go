package response

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMarshalAppendsNewline(t *testing.T) {
	body, err := Marshal(map[string]any{"ok": true, "sid": "abc12345"})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"ok\":true,\"sid\":\"abc12345\"}\n"
	if string(body) != want {
		t.Fatalf("body = %q, want %q", string(body), want)
	}
}

func TestMarshalErrorShape(t *testing.T) {
	body, err := MarshalError("session_not_found", "session missing", map[string]any{"sid": "abc12345"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != false {
		t.Fatalf("ok = %v, want false", got["ok"])
	}
	if got["code"] != "session_not_found" {
		t.Fatalf("code = %v", got["code"])
	}
	if got["message"] != "session missing" {
		t.Fatalf("message = %v", got["message"])
	}
	details, ok := got["details"].(map[string]any)
	if !ok {
		t.Fatalf("details = %v, want object", got["details"])
	}
	if details["sid"] != "abc12345" {
		t.Fatalf("details.sid = %v", details["sid"])
	}
}

func TestMarshalErrorIncludesEmptyMessage(t *testing.T) {
	body, err := MarshalError("invalid_args", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	message, ok := got["message"]
	if !ok {
		t.Fatalf("message missing from %s", body)
	}
	if message != "" {
		t.Fatalf("message = %v, want empty string", message)
	}
}

func TestMarshalLimitedBoundsValidJSON(t *testing.T) {
	for _, text := range []string{strings.Repeat("界", 300), strings.Repeat("\x00\n\"", 300)} {
		value := map[string]any{"ok": false, "sid": "abc12345", "code": "test_failure", "message": text}
		full, _ := Marshal(value)
		for _, budget := range []int{256, 257, 512, len(full)} {
			body, err := MarshalLimited(value, budget)
			if err != nil {
				t.Fatal(err)
			}
			if len(body) > budget || body[len(body)-1] != '\n' || !json.Valid(body) {
				t.Fatalf("invalid bounded body: %d/%d %q", len(body), budget, body)
			}
			var got map[string]any
			json.Unmarshal(body, &got)
			if got["ok"] != false || got["sid"] != "abc12345" || got["code"] != "test_failure" {
				t.Fatalf("lost metadata: %v", got)
			}
			if len(full) > budget && (got["output_truncated"] != true || got["original_bytes"] != float64(len(full))) {
				t.Fatalf("missing truncation metadata: %v", got)
			}
		}
	}
}

func TestMarshalLimitedLongestPreview(t *testing.T) {
	const budget = 256
	for _, text := range []string{"界🙂�", `\"\\/\n\t\u0000`, "<>&\u2028\u2029", "\xff", "a\x80"} {
		value := map[string]any{
			"data":  json.RawMessage(`"` + strings.Repeat(text, 300) + `"`),
			"error": map[string]any{"code": "invalid_args"}, "failed_index": 2, "ok": false,
		}
		full, err := Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		// Let encoding/json size each possible prefix independently.
		var want []byte
		for end := 0; end <= budget; end++ {
			if !utf8.RuneStart(full[end]) {
				continue
			}
			candidate, err := Marshal(map[string]any{
				"output_truncated": true, "original_bytes": len(full), "preview": string(full[:end]),
				"code": "invalid_args", "failed_index": 2, "ok": false,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(candidate) > budget {
				break
			}
			want = candidate
		}
		got, err := MarshalLimited(value, budget)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("text %q: got %q, %v, want %q", text, got, err, want)
		}
	}
}

func TestMarshalLimitedValidationAndUnlimited(t *testing.T) {
	for _, budget := range []int{-1, 1, 255} {
		if _, err := MarshalLimited(map[string]any{}, budget); err == nil {
			t.Fatalf("accepted budget %d", budget)
		}
	}
	value := map[string]any{"data": strings.Repeat("x", 1000)}
	full, _ := Marshal(value)
	got, err := MarshalLimited(value, 0)
	if err != nil || string(full) != string(got) {
		t.Fatal("unlimited output changed")
	}
	for _, budget := range []int{256, 512} {
		body, err := MarshalLimited(map[string]any{"ok": true, "sid": strings.Repeat("界", 1000), "code": strings.Repeat("\x00", 1000)}, budget)
		if err != nil || len(body) > budget || !json.Valid(body) {
			t.Fatalf("large metadata: %d %v", len(body), err)
		}
	}
}

func TestMarshalLimitedRetainsPresentMetadataKeys(t *testing.T) {
	value := map[string]any{"ok": true, "sid": "abc12345", "code": map[string]any{"detail": strings.Repeat("x", 1000)}}
	body, err := MarshalLimited(value, 256)
	if err != nil || len(body) > 256 {
		t.Fatalf("bounded metadata: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if _, exists := got["code"]; !exists {
		t.Fatalf("present metadata key was dropped: %s", body)
	}
}

func TestMarshalLimitedKeepsSmallSIDWithLargeCode(t *testing.T) {
	body, err := MarshalLimited(map[string]any{"ok": false, "sid": "abc12345", "code": strings.Repeat("x", 10000)}, 256)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	json.Unmarshal(body, &got)
	if got["sid"] != "abc12345" {
		t.Fatalf("small sid changed by oversized code: %v", got["sid"])
	}
}
