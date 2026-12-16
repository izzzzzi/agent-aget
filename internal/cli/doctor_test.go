package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorReturnsJSON(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())

	stdout, stderr, err := executeForTest("doctor")

	if err != nil && stdout == "" {
		t.Fatalf("doctor returned no JSON: err=%v stderr=%s", err, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not json: %s", stdout)
	}
	if got["ok"] == nil || got["checks"] == nil {
		t.Fatalf("doctor response = %#v", got)
	}
	checks, ok := got["checks"].([]any)
	if !ok || len(checks) == 0 {
		t.Fatalf("checks missing or empty: %#v", got["checks"])
	}
	names := map[string]bool{}
	for _, raw := range checks {
		check, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("check has wrong shape: %#v", raw)
		}
		name, _ := check["name"].(string)
		names[name] = true
		if check["ok"] == nil || check["message"] == nil {
			t.Fatalf("check missing fields: %#v", check)
		}
	}
	if !names["state_dir"] || !names["sessions_dir"] || !names["artifacts_dir"] || !names["snapshots_dir"] || !names["browser"] {
		t.Fatalf("required checks missing: %#v", names)
	}
}

func TestDoctorRejectsPositionalsWithJSONError(t *testing.T) {
	stdout, stderr, err := executeForTest("doctor", "extra")
	if err == nil {
		t.Fatal("expected error")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	assertInvalidArgsJSON(t, stderr)
}

func TestDoctorFailedCheckReturnsErrorWithJSONStdout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state-file")
	if err := os.WriteFile(path, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGET_STATE_DIR", path)

	stdout, stderr, err := executeForTest("doctor")

	if err == nil {
		t.Fatal("expected error")
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not json: %s", stdout)
	}
	if got["ok"] != false {
		t.Fatalf("ok = %v, want false", got["ok"])
	}
}

func TestDoctorWritableCheckDoesNotOverwriteExistingProbeName(t *testing.T) {
	dir := t.TempDir()
	probe := filepath.Join(dir, ".doctor-write-test")
	if err := os.WriteFile(probe, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := checkWritableDir(dir)()

	if !got.OK {
		t.Fatalf("check failed: %#v", got)
	}
	body, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "keep" {
		t.Fatalf("probe body = %q, want keep", string(body))
	}
}

func TestDoctorHelpReturnsAgentHelp(t *testing.T) {
	stdout, stderr, err := executeForTest("doctor", "--help")
	if err != nil {
		t.Fatalf("expected help success, got err=%v stderr=%s", err, stderr)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != true || got["kind"] != "agent_help" {
		t.Fatalf("unexpected help payload: %#v", got)
	}
	if got["command_group"] != "doctor" {
		t.Fatalf("command_group = %v, want doctor", got["command_group"])
	}
}

func TestDoctorValidatesProfileEncryptionWithoutKeyDisclosure(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		wantOK    bool
	}{{"unset", "", true}, {"valid", strings.Repeat("a", 64), true}, {"short", "private-invalid", false}, {"nonhex", strings.Repeat("z", 64), false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGET_STATE_DIR", t.TempDir())
			t.Setenv("AGET_ENCRYPTION_KEY", tc.key)
			stdout, stderr, _ := executeForTest("doctor")
			var result struct {
				Checks []struct {
					Name    string
					OK      bool
					Message string
				}
			}
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, check := range result.Checks {
				if check.Name == "profile_encryption" {
					found = true
					if check.OK != tc.wantOK {
						t.Fatalf("encryption check: %#v", check)
					}
				}
			}
			if !found {
				t.Fatal("profile_encryption check missing")
			}
			if tc.key != "" && strings.Contains(stdout+stderr, tc.key) {
				t.Fatal("doctor disclosed encryption key")
			}
		})
	}
}
