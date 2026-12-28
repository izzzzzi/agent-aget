package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/izzzzzi/agent-aget/internal/cdp"
)

func executeForTestWithStdin(stdin string, args ...string) (string, string, error) {
	cmd := NewRootCommand()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func TestBatchRequiresStdinFlag(t *testing.T) {
	stdout, stderr, err := executeForTestWithStdin(`[]`, "batch", "-s", "abc12345")
	if err == nil {
		t.Fatal("expected error")
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	assertInvalidArgsJSON(t, stderr)
}

func TestBatchHelpReturnsAgentHelp(t *testing.T) {
	stdout, stderr, err := executeForTest("batch", "--help")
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
	if got["ok"] != true || got["kind"] != "agent_help" || got["command_group"] != "batch" {
		t.Fatalf("unexpected batch help payload: %#v", got)
	}
}

func TestBatchSnapshotHintsKeepExplicitContext(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	restore := replaceChromeDPDriverForTest(t, &recordingDriver{snapshot: cdp.SnapshotState{Elements: []cdp.Element{{Kind: "button", Selector: "#submit", Text: "Submit"}}}})
	defer restore()
	stdout, stderr, err := executeForTestWithStdin(`[{"cmd":"snapshot"}]`, "batch", "-s", "abc12345", "--tab", "explicit-page", "--frame", "explicit-frame", "--stdin")
	if err != nil {
		t.Fatalf("batch: %v %s", err, stderr)
	}
	var result struct {
		Results []struct {
			Commands []string `json:"next_commands"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 1 || len(result.Results[0].Commands) == 0 {
		t.Fatal("missing snapshot hints")
	}
	for _, command := range result.Results[0].Commands {
		if !strings.Contains(command, "--tab explicit-page --frame explicit-frame") {
			t.Fatalf("hint loses context: %s", command)
		}
	}
}

func TestBatchStopsOnFirstErrorAndKeepsFailureOnStdout(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &failingBatchDriver{failOnPress: true}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	input := `[
		{"cmd":"fill","selector":"#email","text":"secret@example.com"},
		{"cmd":"press","key":"Enter"},
		{"cmd":"click","selector":"#after"}
	]`
	stdout, stderr, err := executeForTestWithStdin(input, "batch", "-s", "abc12345", "--stdin")
	if err == nil {
		t.Fatal("expected error")
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	if strings.Contains(stdout, "secret@example.com") {
		t.Fatalf("stdout leaked fill text: %s", stdout)
	}
	if driver.clicked != "" {
		t.Fatalf("batch did not stop on first failure; clicked = %q", driver.clicked)
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != false || got["sid"] != "abc12345" || got["failed_index"] != float64(1) {
		t.Fatalf("response = %#v", got)
	}
	results := got["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("results len = %d, want 1", len(results))
	}
	first := results[0].(map[string]any)
	if first["cmd"] != "fill" || first["text_len"] != float64(18) {
		t.Fatalf("first result = %#v", first)
	}
	errorPayload := got["error"].(map[string]any)
	if errorPayload["code"] != "page_action_failed" || errorPayload["message"] == "" {
		t.Fatalf("error = %#v", errorPayload)
	}
}

func TestBatchSuccessIncludesResultsAndSavesSnapshotRefs(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &recordingDriver{
		snapshot: cdp.SnapshotState{
			URL:   "https://example.com",
			Title: "Example",
			Elements: []cdp.Element{
				{Kind: "button", Selector: "button[type=submit]", Text: "Submit", Visible: true, Enabled: true},
			},
		},
	}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	input := `[
		{"cmd":"snapshot"},
		{"cmd":"click","ref":"@e1"},
		{"cmd":"get","kind":"url"}
	]`
	stdout, stderr, err := executeForTestWithStdin(input, "batch", "-s", "abc12345", "--stdin")
	if err != nil {
		t.Fatalf("batch failed: %v stderr=%s stdout=%s", err, stderr, stdout)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	if driver.clicked != "button[type=submit]" {
		t.Fatalf("clicked = %q", driver.clicked)
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != true || got["sid"] != "abc12345" {
		t.Fatalf("response = %#v", got)
	}
	results := got["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("results len = %d, want 3", len(results))
	}
	snapshot := results[0].(map[string]any)
	elements := snapshot["elements"].([]any)
	first := elements[0].(map[string]any)
	if first["ref"] != "@e1" {
		t.Fatalf("snapshot first ref = %v", first["ref"])
	}
}

func TestBatchInvalidJSONReturnsStructuredStdoutError(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")

	stdout, stderr, err := executeForTestWithStdin(`{"cmd":"fill"}`, "batch", "-s", "abc12345", "--stdin")
	if err == nil {
		t.Fatal("expected error")
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != false || got["sid"] != "abc12345" || got["failed_index"] != nil {
		t.Fatalf("response = %#v", got)
	}
	errorPayload := got["error"].(map[string]any)
	if errorPayload["code"] != "invalid_json" {
		t.Fatalf("error = %#v", errorPayload)
	}
}

func TestBatchFillRequiresText(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	stdout, stderr, err := executeForTestWithStdin(`[{"cmd":"fill","selector":"#email"}]`, "batch", "-s", "abc12345", "--stdin")
	if err == nil {
		t.Fatal("expected error")
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != false || got["failed_index"] != float64(0) {
		t.Fatalf("response = %#v", got)
	}
	errorPayload := got["error"].(map[string]any)
	if errorPayload["code"] != "invalid_args" {
		t.Fatalf("error = %#v", errorPayload)
	}
}

func TestBatchFillAllowsEmptyText(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	stdout, stderr, err := executeForTestWithStdin(`[{"cmd":"fill","selector":"#email","text":""}]`, "batch", "-s", "abc12345", "--stdin")
	if err != nil {
		t.Fatalf("batch failed: %v stderr=%s stdout=%s", err, stderr, stdout)
	}
	if driver.filledSelector != "#email" || driver.filledText != "" {
		t.Fatalf("filled selector/text = %q/%q", driver.filledSelector, driver.filledText)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	results := got["results"].([]any)
	first := results[0].(map[string]any)
	if first["text_len"] != float64(0) {
		t.Fatalf("first result = %#v", first)
	}
}

func TestBatchUnsupportedGetKindReturnsInvalidArgs(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	stdout, stderr, err := executeForTestWithStdin(`[{"cmd":"get","kind":"bogus"}]`, "batch", "-s", "abc12345", "--stdin")
	if err == nil {
		t.Fatal("expected error")
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	errorPayload := got["error"].(map[string]any)
	if errorPayload["code"] != "invalid_args" {
		t.Fatalf("error = %#v", errorPayload)
	}
}

type failingBatchDriver struct {
	recordingDriver
	failOnPress bool
}

func (d *failingBatchDriver) Press(context.Context, string) error {
	if d.failOnPress {
		return errors.New("press failed")
	}
	return nil
}

func setTestPolicy(t *testing.T, rules string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(path, []byte(`{"rules":[`+rules+`]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGET_POLICY", path)
}

func runBatchForTest(t *testing.T, input string, args ...string) (map[string]any, error) {
	t.Helper()
	args = append([]string{"batch", "-s", "abc12345", "--stdin"}, args...)
	stdout, stderr, err := executeForTestWithStdin(input, args...)
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]any
	if uerr := json.Unmarshal([]byte(stdout), &got); uerr != nil {
		t.Fatalf("stdout %q: %v", stdout, uerr)
	}
	return got, err
}

func TestBatchMissingPolicyStopsBeforeClickAndRecovers(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	path := filepath.Join(t.TempDir(), "policy.json")
	t.Setenv("AGET_POLICY", path)
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	const steps = `[{"cmd":"click","selector":"#go"}]`
	got, err := runBatchForTest(t, steps, "--confirm")
	if err == nil || driver.clicked != "" || !strings.Contains(got["error"].(map[string]any)["message"].(string), "policy load") {
		t.Fatalf("missing policy: %#v, clicked %q", got, driver.clicked)
	}
	if err := os.WriteFile(path, []byte(`{"rules":[{"action":"click","allow":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runBatchForTest(t, steps); err != nil || driver.clicked != "#go" {
		t.Fatalf("restored policy: %v, clicked %q", err, driver.clicked)
	}
}

func TestBatchDeniedActionReturnsActionDeniedCode(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	setTestPolicy(t, `{"action":"click"}`)
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	got, err := runBatchForTest(t, `[{"cmd":"click","selector":"#go"}]`)
	if err == nil {
		t.Fatal("expected error")
	}
	errorPayload := got["error"].(map[string]any)
	if errorPayload["code"] != "action_denied" {
		t.Fatalf("error = %#v", errorPayload)
	}
	if driver.clicked != "" {
		t.Fatal("denied click reached browser")
	}
}

func TestBatchConfirmRequiredReturnsConfirmationCode(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	setTestPolicy(t, `{"action":"click","require_confirm":true}`)
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	got, err := runBatchForTest(t, `[{"cmd":"click","selector":"#go"}]`)
	if err == nil {
		t.Fatal("expected error")
	}
	errorPayload := got["error"].(map[string]any)
	if errorPayload["code"] != "action_requires_confirmation" {
		t.Fatalf("error = %#v", errorPayload)
	}
}

func TestBatchPerStepConfirmDoesNotLeakToNextStep(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	setTestPolicy(t, `{"action":"click","require_confirm":true}`)
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	input := `[
		{"cmd":"click","selector":"#first","confirm":true},
		{"cmd":"click","selector":"#second"}
	]`
	got, err := runBatchForTest(t, input)
	if err == nil {
		t.Fatal("expected error: second click must still require confirmation")
	}
	results := got["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("results len = %d, want 1 (first click confirmed)", len(results))
	}
	if got["failed_index"] != float64(1) {
		t.Fatalf("failed_index = %v, want 1", got["failed_index"])
	}
	errorPayload := got["error"].(map[string]any)
	if errorPayload["code"] != "action_requires_confirmation" {
		t.Fatalf("error = %#v, want action_requires_confirmation (confirm leaked?)", errorPayload)
	}
	if driver.clickCount != 1 {
		t.Fatalf("click count = %d, want 1", driver.clickCount)
	}
	if driver.clicked != "#first" {
		t.Fatalf("clicked = %q, want only #first", driver.clicked)
	}
}

func TestBatchTypeSelectCheckUncheckNavigateRead(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &recordingDriver{
		state: cdp.PageState{
			URL:   "https://example.com",
			Title: "Example",
			Text:  "hello world",
		},
	}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	input := `[
		{"cmd":"type","selector":"#email","text":"me@example.com"},
		{"cmd":"select","selector":"#country","value":"us"},
		{"cmd":"check","selector":"#agree"},
		{"cmd":"uncheck","selector":"#agree"},
		{"cmd":"navigate","url":"https://example.com/next"},
		{"cmd":"read","limit":5}
	]`
	got, err := runBatchForTest(t, input)
	if err != nil {
		t.Fatalf("batch failed: %v got=%#v", err, got)
	}
	results := got["results"].([]any)
	if len(results) != 6 {
		t.Fatalf("results len = %d, want 6", len(results))
	}
	if driver.typedSelector != "#email" || driver.typedText != "me@example.com" {
		t.Fatalf("typed = %q/%q", driver.typedSelector, driver.typedText)
	}
	if driver.selectedSelector != "#country" || driver.selectedValue != "us" {
		t.Fatalf("selected = %q/%q", driver.selectedSelector, driver.selectedValue)
	}
	if driver.checkedSelector != "#agree" || driver.uncheckedSelector != "#agree" {
		t.Fatalf("checked/unchecked = %q/%q", driver.checkedSelector, driver.uncheckedSelector)
	}
	if driver.navigatedURL != "https://example.com/next" {
		t.Fatalf("navigated = %q", driver.navigatedURL)
	}
	typeResult := results[0].(map[string]any)
	if typeResult["cmd"] != "type" || typeResult["text_len"] != float64(len("me@example.com")) {
		t.Fatalf("type result = %#v", typeResult)
	}
	selectResult := results[1].(map[string]any)
	if selectResult["value"] != "us" {
		t.Fatalf("select result = %#v", selectResult)
	}
	navResult := results[4].(map[string]any)
	if navResult["cmd"] != "navigate" || navResult["url"] != "https://example.com/next" {
		t.Fatalf("navigate result = %#v", navResult)
	}
	readResult := results[5].(map[string]any)
	if readResult["cmd"] != "read" || readResult["url"] != "https://example.com" || readResult["title"] != "Example" {
		t.Fatalf("read result = %#v", readResult)
	}
	text := readResult["text"].([]any)
	if len(text) != 1 || text[0] != "hello world" {
		t.Fatalf("read text = %#v", text)
	}
}

func TestBatchNavigateValidatesURL(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &recordingDriver{}
	restore := replaceChromeDPDriverForTest(t, driver)
	defer restore()

	for _, input := range []string{
		`[{"cmd":"navigate"}]`,
		`[{"cmd":"navigate","url":"javascript:alert(1)"}]`,
	} {
		got, err := runBatchForTest(t, input)
		if err == nil {
			t.Fatalf("expected error for %s", input)
		}
		errorPayload := got["error"].(map[string]any)
		if errorPayload["code"] != "invalid_args" {
			t.Fatalf("%s: error = %#v, want invalid_args", input, errorPayload)
		}
	}
	if driver.navigatedURL != "" {
		t.Fatal("invalid navigate reached browser")
	}
}

func TestFormSnapshotPreservesRefsAndBatchRecovery(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	saveTestSession(t, "abc12345", "http://127.0.0.1:9222")
	driver := &recordingDriver{snapshot: cdp.SnapshotState{Elements: []cdp.Element{
		{Kind: "link", Selector: "#home", Visible: true, Enabled: true},
		{Kind: "button", Selector: "#disabled", Visible: true},
		{Kind: "button", Selector: "#go", Visible: true, Enabled: true},
		{Kind: "button", Selector: "#more", Visible: true, Enabled: true},
		{Kind: "input", Type: "file", Selector: "#file", Visible: true, Enabled: true},
	}}}
	defer replaceChromeDPDriverForTest(t, driver)()
	out, stderr, err := executeForTest("page", "snapshot", "-s", "abc12345", "--no-links")
	var view struct {
		Elements []cdp.Element
		Omitted  int      `json:"omitted_links"`
		Hints    []string `json:"next_commands"`
	}
	if err != nil || json.Unmarshal([]byte(out), &view) != nil || view.Omitted != 1 || len(view.Elements) != 4 || view.Elements[1].Ref != "@e3" {
		t.Fatalf("snapshot %s %s", out, stderr)
	}
	hints := strings.Join(view.Hints, " ")
	if strings.Count(hints, "page click") != 1 || !strings.Contains(hints, "--ref @e3") || !strings.Contains(hints, "page upload") {
		t.Fatal(hints)
	}
	if _, stderr, err = executeForTest("page", "click", "-s", "abc12345", "--ref", "@e3"); err != nil || driver.clicked != "#go" {
		t.Fatal(stderr, driver.clicked)
	}
	out, stderr, err = executeForTest("page", "snapshot", "-s", "abc12345", "--diff-only")
	if err != nil || !strings.Contains(out, `"added":[]`) {
		t.Fatal(out, stderr)
	}
	out, stderr, err = executeForTestWithStdin(`[{"cmd":"snapshot","no_links":true},{"cmd":"get","kind":"bogus"}]`, "batch", "-s", "abc12345", "--stdin", "--max-output", "256")
	var failure struct {
		Index *int `json:"failed_index"`
		Code  string
	}
	if err == nil || stderr != "" || len(out) > 256 || json.Unmarshal([]byte(out), &failure) != nil || failure.Index == nil || *failure.Index != 1 || failure.Code != "invalid_args" {
		t.Fatal(out, stderr)
	}
}
