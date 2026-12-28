package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWaitForPageURLAcceptsNonBlankPageTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/list" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"target-1","type":"page","url":"https://example.com/"}]`))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := WaitForPageURL(ctx, server.URL, "https://example.com"); err != nil {
		t.Fatalf("WaitForPageURL returned error for normalized URL: %v", err)
	}
}

func TestBodyTextExprBoundsTransferAtNonblankLines(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required for the text expression test")
	}
	// U+0085 is space to strings.TrimSpace, U+FEFF is not. JS trim differs on both.
	script := fmt.Sprintf(`
const assert = require("node:assert/strict");
const prefix = "\n\t\u0085\n  first\rpart  \n\u00a0\n\ufeff";
let text = prefix + "\n\u2028\nthird\nfourth", reads = 0;
const document = { body: { get innerText() { reads++; return text; } } };
const ready = () => %s, read = () => %s;
assert.equal(ready(), true);
assert.equal(reads, 1);
assert.equal(read(), prefix);
assert.equal(%s, text);
text = "one\n\n\u0085\n ";
assert.equal(read(), text);
text = "";
assert.equal(ready(), "");
assert.equal(read(), "");
document.body = null;
assert.equal(ready(), null);
assert.equal(read(), "");
`, readableBodyExpr(), bodyTextExpr(1), bodyTextExpr(0))
	if out, err := exec.Command(node, "-e", script).CombinedOutput(); err != nil {
		t.Fatalf("body text expression: %v\n%s", err, out)
	}
}

func TestSnapshotSelectorsTargetDuplicateButtons(t *testing.T) {
	elements := snapshotElementsForHTML(t, `<!doctype html>
<html><head><title>selectors</title></head><body>
  <section><button>First</button><button>Second</button></section>
  <section><button>Third</button><button>Fourth</button></section>
</body></html>`)

	want := map[string]string{
		"First":  "html > body > section:nth-of-type(1) > button:nth-of-type(1)",
		"Second": "html > body > section:nth-of-type(1) > button:nth-of-type(2)",
		"Third":  "html > body > section:nth-of-type(2) > button:nth-of-type(1)",
		"Fourth": "html > body > section:nth-of-type(2) > button:nth-of-type(2)",
	}
	assertSnapshotSelectors(t, elements, want)
}

func TestSnapshotSelectorsTargetNestedElements(t *testing.T) {
	elements := snapshotElementsForHTML(t, `<!doctype html>
<html><head><title>selectors</title></head><body>
  <form><label><span>Email</span><input placeholder="Email"></label></form>
</body></html>`)

	assertSnapshotSelectors(t, elements, map[string]string{
		"Email": "html > body > form > label > input",
	})
}

func TestSnapshotSelectorsAvoidRepeatedNameShortcuts(t *testing.T) {
	elements := snapshotElementsForHTML(t, `<!doctype html>
<html><head><title>selectors</title></head><body>
  <form><input name="q" placeholder="Search one"><input name="q" placeholder="Search two"></form>
</body></html>`)

	assertSnapshotSelectors(t, elements, map[string]string{
		"Search one": "html > body > form > input:nth-of-type(1)",
		"Search two": "html > body > form > input:nth-of-type(2)",
	})
}

func TestSnapshotSelectorsUseEscapedUniqueShortcuts(t *testing.T) {
	elements := snapshotElementsForHTML(t, `<!doctype html>
<html><head><title>selectors</title></head><body>
  <button id="save:primary">Save</button>
  <button data-testid='quote"button'>Quote</button>
  <input name="user.email" placeholder="Email">
</body></html>`)

	assertSnapshotSelectors(t, elements, map[string]string{
		"Save":  "#save\\:primary",
		"Quote": `[data-testid="quote\"button"]`,
		"Email": `input[name="user.email"]`,
	})
}

func TestSnapshotDoesNotExposeInputValues(t *testing.T) {
	elements := snapshotElementsForHTML(t, `<!doctype html>
<html><head><title>selectors</title></head><body>
  <input name="email" value="secret@example.com" placeholder="Email">
  <input name="token" type="password" value="super-secret-token" aria-label="API token">
  <textarea name="notes" placeholder="Notes">private notes</textarea>
</body></html>`)

	seen := map[string]Element{}
	for _, element := range elements {
		seen[element.Name] = element
		if strings.Contains(element.Text, "secret@example.com") ||
			strings.Contains(element.Text, "super-secret-token") ||
			strings.Contains(element.Text, "private notes") {
			t.Fatalf("snapshot leaked input value in %#v", element)
		}
	}
	if seen["email"].Text != "Email" {
		t.Fatalf("email text = %q, want placeholder", seen["email"].Text)
	}
	if seen["token"].Text != "API token" {
		t.Fatalf("token text = %q, want aria-label", seen["token"].Text)
	}
	if seen["notes"].Text != "Notes" {
		t.Fatalf("notes text = %q, want placeholder", seen["notes"].Text)
	}
}

func TestWriteScreenshotOverwritesWithPrivateMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screenshot.png")
	if err := os.WriteFile(path, []byte("old"), 0o666); err != nil {
		t.Fatal(err)
	}

	if err := writeScreenshot(path, []byte("new")); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "new" {
		t.Fatalf("body = %q, want %q", string(body), "new")
	}

	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %v, want 0600", got)
	}
}

func TestFetchFirstPageTargetID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/list" {
			t.Fatalf("path = %q, want /json/list", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id":"browser","type":"browser","url":""},
			{"id":"page-one","type":"page","url":"https://habr.com/ru/articles/776402/"},
			{"id":"page-two","type":"page","url":"about:blank"}
		]`))
	}))
	defer server.Close()

	id, err := FetchFirstPageTargetID(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if id.String() != "page-one" {
		t.Fatalf("id = %q, want page-one", id)
	}
}

func assertSnapshotSelectors(t *testing.T, elements []Element, want map[string]string) {
	t.Helper()

	seen := make(map[string]Element, len(elements))
	for _, element := range elements {
		seen[element.Text] = element
	}
	for text, selector := range want {
		element, ok := seen[text]
		if !ok {
			t.Fatalf("missing snapshot element with text %q in %#v", text, elements)
		}
		if element.Selector != selector {
			t.Fatalf("selector for %q = %q, want %q", text, element.Selector, selector)
		}
	}
}

// Optional live regressions go through the installed CLI, never a test browser driver.
func cliFixture(t *testing.T, html string) string {
	t.Helper()
	if os.Getenv("AGET_RUN_CHROME_TESTS") != "1" {
		t.Skip("set AGET_RUN_CHROME_TESTS=1 and put built aget on PATH for CLI smoke")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, html)
	}))
	t.Cleanup(server.Close)
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	result, err := cliResult("open", server.URL, "-n", "native-regression")
	if err != nil {
		t.Fatalf("open fixture: %v %v", result["code"], err)
	}
	sid, _ := result["sid"].(string)
	if sid == "" {
		t.Fatal("open did not return session")
	}
	t.Cleanup(func() {
		if _, err := cliResult("session", "close", "-s", sid); err != nil {
			t.Errorf("close fixture: %v", err)
		}
	})
	return sid
}
func cliResult(args ...string) (map[string]any, error) {
	binary := os.Getenv("AGET_TEST_BINARY")
	if binary == "" {
		binary = "aget"
	}
	body, err := exec.Command(binary, args...).CombinedOutput()
	var result map[string]any
	if decodeErr := json.Unmarshal(body, &result); decodeErr != nil {
		return nil, fmt.Errorf("aget exit %v, invalid JSON: %w", err, decodeErr)
	}
	return result, err
}
func snapshotElementsForHTML(t *testing.T, html string) []Element {
	t.Helper()
	sid := cliFixture(t, html)
	result, err := cliResult("page", "snapshot", "-s", sid)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(result["elements"])
	if err != nil {
		t.Fatal(err)
	}
	var elements []Element
	if err := json.Unmarshal(body, &elements); err != nil {
		t.Fatal(err)
	}
	return elements
}
func TestSelectMatchesVisibleTextAndRejectsMissingOption(t *testing.T) {
	sid := cliFixture(t, `<select id="team"><option value="fe">Frontend</option><option value="be">Backend</option></select>`)
	if _, err := cliResult("page", "wait", "-s", sid, "--selector", "#team"); err != nil {
		t.Fatal(err)
	}
	if got, err := cliResult("page", "select", "-s", sid, "--selector", "#team", "--value", "Backend"); err != nil {
		t.Fatalf("select failure: %v %v", err, got)
	}
	result, err := cliResult("page", "get", "value", "-s", sid, "--selector", "#team")
	if err != nil || result["value"] != "be" {
		t.Fatalf("selected value=%v err=%v", result["value"], err)
	}
	failed, err := cliResult("page", "select", "-s", sid, "--selector", "#team", "--value", "Missing")
	message, _ := failed["message"].(string)
	if err == nil || failed["code"] != "page_action_failed" || message != "select option not found" {
		t.Fatalf("unexpected missing option diagnostic: %v", err)
	}
	if body, marshalErr := json.Marshal(failed); marshalErr != nil || strings.Contains(string(body), "Missing") {
		t.Fatal("missing option value exposed in error response")
	}
	result, err = cliResult("page", "get", "value", "-s", sid, "--selector", "#team")
	if err != nil || result["value"] != "be" {
		t.Fatalf("failed select changed value: %v %v", result, err)
	}
}
func TestFindResolvesSemanticLocators(t *testing.T) {
	sid := cliFixture(t, `<button id="go">Submit</button><label for="em">Email</label><input id="em" placeholder="you@example.com"><a href="/x">Details</a><a href="/y">Details</a>`)
	result, err := cliResult("page", "find", "-s", sid, "--role", "button", "--name", "Submit")
	if err != nil || result["selector"] != "#go" {
		t.Fatalf("find result=%v err=%v", result, err)
	}
	if _, err := cliResult("page", "find", "-s", sid, "--role", "textbox", "--name", "Email"); err != nil {
		t.Fatal(err)
	}
	if failed, err := cliResult("page", "find", "-s", sid, "--role", "link", "--name", "Details"); err == nil || failed["code"] != "locator_ambiguous" {
		t.Fatalf("ambiguous link: %v %v", failed, err)
	}
	if _, err := cliResult("page", "find", "-s", sid, "--role", "link", "--name", "Details", "--nth", "2"); err != nil {
		t.Fatal(err)
	}
}
func TestClickDetectsOcclusion(t *testing.T) {
	sid := cliFixture(t, `<!doctype html><title>untouched</title>
<button id="visible" onclick="document.title='visible'">Visible</button><div style="height:200vh"></div>
<button id="go" onclick="document.title='target'">Submit</button>
<div style="position:fixed;inset:0;z-index:999" onclick="document.title='overlay'">Overlay</div>`)
	if _, err := cliResult("page", "snapshot", "-s", sid); err != nil {
		t.Fatal(err)
	}
	if failed, err := cliResult("page", "click", "-s", sid, "--selector", "#visible"); err == nil || failed["code"] != "element_occluded" {
		t.Fatalf("visible occluded click: %v %v", failed, err)
	}
	if failed, err := cliResult("page", "click", "-s", sid, "--selector", "#go"); err == nil || failed["code"] != "element_occluded" {
		t.Fatalf("occluded click: %v %v", failed, err)
	}
	if got, err := cliResult("page", "get", "title", "-s", sid); err != nil || got["value"] != "untouched" {
		t.Fatalf("click affected document: %v %v", got, err)
	}
}
func TestAnnotatedScreenshotCreatesAndCleansMarkers(t *testing.T) {
	sid := cliFixture(t, `<button id="go">Submit</button><a href="/">Home</a>`)
	path := filepath.Join(t.TempDir(), "annotated.png")
	if _, err := cliResult("page", "screenshot", "-s", sid, "--path", path, "--annotate"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() < 100 {
		t.Fatal("annotation screenshot missing")
	}
	result, err := cliResult("page", "js", "-s", sid, "--expr", `document.querySelectorAll('[id^="_ag_ann_"]').length`)
	if err != nil {
		t.Fatal(err)
	}
	if result["result"] != float64(0) && result["result"] != "0" {
		t.Fatalf("markers remain: %v", result)
	}
}

func TestNativeActionsRespectCanceledContext(t *testing.T) {
	f := startFakeCDP(t)
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, action := range []func() error{
		func() error { return d.Click(ctx, "#x") }, func() error { return d.Fill(ctx, "#x", "text") }, func() error { return d.Press(ctx, "Enter") }, func() error { return d.Wait(ctx, WaitOptions{Text: "Ready"}) },
	} {
		if err := action(); !errors.Is(err, context.Canceled) {
			t.Fatalf("error=%v", err)
		}
	}
	if len(f.recorded()) != 0 {
		t.Fatalf("canceled actions sent protocol commands: %v", f.recorded())
	}
}
func TestNativeSurvivesConstructorParentCancellation(t *testing.T) {
	f := startFakeCDP(t)
	ctx, cancel := context.WithCancel(context.Background())
	d, err := NewChromeDPDriver(ctx, f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	cancel()
	if _, err := d.Eval(context.Background(), "1"); err != nil {
		t.Fatal(err)
	}
}
func TestNativeActionDeadlineDoesNotCloseDriver(t *testing.T) {
	f := startFakeCDP(t)
	f.respond = func(method string, p json.RawMessage) any {
		return map[string]any{"result": map[string]any{"type": "boolean", "value": false}}
	}
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := d.WaitAppear(ctx, "#missing"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error=%v", err)
	}
	if _, err := d.Eval(context.Background(), "false"); err != nil {
		t.Fatalf("driver died after call deadline: %v", err)
	}
}
