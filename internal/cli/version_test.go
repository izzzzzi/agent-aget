package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVersionReturnsJSON(t *testing.T) {
	stdout, stderr, err := executeForTest("version")
	if err != nil {
		t.Fatalf("version failed: %v stderr=%s", err, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not json: %s", stdout)
	}
	if got["ok"] != true || got["version"] == nil {
		t.Fatalf("version response = %#v", got)
	}
}

func TestVersionCheckDevBuild(t *testing.T) {
	// With version = "dev", --check should fail gracefully
	stdout, stderr, err := executeForTest("version", "--check")
	if err == nil {
		t.Fatal("expected error for dev build")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "development build") {
		t.Fatalf("stderr = %q, want 'development build' hint", stderr)
	}
}
