package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExplicitTargetRejectsNonPageAndMissing(t *testing.T) {
	f := startFakeCDP(t)
	if _, err := NewSessionDriverForContext(context.Background(), f.server.URL, "missing", ""); err == nil {
		t.Fatal("missing pinned target accepted")
	}
	targets, err := ListTargets(context.Background(), f.server.URL)
	if err != nil || len(targets) != 1 || targets[0].ID != "p1" {
		t.Fatalf("targets=%v err=%v", targets, err)
	}
}
func TestFrameContextNeverFallsBackAndPDFRejectsFrame(t *testing.T) {
	f := startFakeCDP(t)
	f.respond = func(method string, p json.RawMessage) any {
		switch method {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root", "url": "https://example.com"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root", "url": "https://example.com/child"}}}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 42}
		case "Runtime.evaluate":
			var args map[string]any
			_ = json.Unmarshal(p, &args)
			if args["contextId"] != float64(42) {
				t.Errorf("frame eval context=%v", args["contextId"])
			}
			return map[string]any{"result": map[string]any{"type": "string", "value": "child"}}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	if value, err := d.EvalString(context.Background(), "document.title"); err != nil || value != "child" {
		t.Fatalf("value=%q err=%v", value, err)
	}
	if _, err := d.PDF(context.Background()); err == nil {
		t.Fatal("frame PDF accepted")
	}
	if _, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "detached"); err == nil {
		t.Fatal("detached frame accepted")
	}
}
func TestLegacySwitchRemovalError(t *testing.T) {
	t.Setenv("AGET_CDP_LEGACY", "1")
	if _, err := NewChromeDPDriver(context.Background(), "unused"); err == nil || !strings.Contains(err.Error(), "unset AGET_CDP_LEGACY") {
		t.Fatalf("error=%v", err)
	}
}
func TestPDFReturnsDecodedBytes(t *testing.T) {
	f := startFakeCDP(t)
	f.respond = func(method string, p json.RawMessage) any {
		if method == "Page.printToPDF" {
			return map[string]any{"data": "JVBERi0xLjcK"}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	b, err := d.PDF(context.Background())
	if err != nil || !strings.HasPrefix(string(b), "%PDF-") {
		t.Fatalf("pdf=%q err=%v", b, err)
	}
}

func TestTargetCreateCloseProtocol(t *testing.T) {
	f := startFakeCDP(t)
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Target.createTarget":
			return map[string]any{"targetId": "new"}
		case "Target.closeTarget":
			return map[string]any{"success": true}
		}
		return map[string]any{}
	}
	created, err := CreateTarget(context.Background(), f.server.URL, "about:blank")
	if err != nil || created.ID != "new" {
		t.Fatalf("target=%v err=%v", created, err)
	}
	if err := CloseTarget(context.Background(), f.server.URL, "missing"); err == nil {
		t.Fatal("missing close accepted")
	}
	if err := CloseTarget(context.Background(), f.server.URL, "p1"); err != nil {
		t.Fatal(err)
	}
	if !containsMethod(f.recorded(), "Target.closeTarget") {
		t.Fatal("close did not reach browser")
	}
}
func TestFrameClickMapsViewportToOwnerContentQuad(t *testing.T) {
	f := startFakeCDP(t)
	var mouse []float64
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 7}
		case "Runtime.evaluate":
			var a struct {
				Expression string `json:"expression"`
			}
			_ = json.Unmarshal(p, &a)
			var v any
			switch {
			case strings.Contains(a.Expression, "elementFromPoint"):
				v = ""
			case strings.Contains(a.Expression, "window.innerWidth,window.innerHeight"):
				v = []float64{200, 100}
			default:
				v = []float64{20, 30}
			}
			return map[string]any{"result": map[string]any{"type": "object", "value": v}}
		case "DOM.getFrameOwner":
			return map[string]any{"backendNodeId": 3}
		case "DOM.getBoxModel":
			return map[string]any{"model": map[string]any{"content": []float64{100, 150, 500, 150, 500, 350, 100, 350}}}
		case "DOM.resolveNode":
			return map[string]any{"object": map[string]any{"type": "object", "objectId": "owner"}}
		case "Runtime.callFunctionOn":
			return map[string]any{"result": map[string]any{"type": "boolean", "value": true}}
		case "Input.dispatchMouseEvent":
			var a struct{ X, Y float64 }
			_ = json.Unmarshal(p, &a)
			mouse = []float64{a.X, a.Y}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	if err := d.Click(context.Background(), "#x"); err != nil {
		t.Fatal(err)
	}
	if len(mouse) != 2 || mouse[0] != 140 || mouse[1] != 210 {
		t.Fatalf("mouse=%v", mouse)
	}
}
func TestDownloadCompletesAndCancels(t *testing.T) {
	for _, complete := range []bool{true, false} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			f := startFakeCDP(t)
			downloadDir := ""
			f.respond = func(m string, p json.RawMessage) any {
				switch m {
				case "Page.getFrameTree":
					return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}}}
				case "Browser.setDownloadBehavior":
					var a struct {
						DownloadPath string `json:"downloadPath"`
					}
					_ = json.Unmarshal(p, &a)
					if a.DownloadPath != "" {
						downloadDir = a.DownloadPath
					}
				case "Runtime.evaluate":
					var a struct {
						Expression string `json:"expression"`
					}
					_ = json.Unmarshal(p, &a)
					v := any("")
					if strings.Contains(a.Expression, "getBoundingClientRect") && !strings.Contains(a.Expression, "elementFromPoint") {
						v = []float64{20, 30}
					}
					if strings.Contains(a.Expression, ".href") {
						v = "https://example.com/file"
					}
					return map[string]any{"result": map[string]any{"type": "object", "value": v}}
				case "Input.dispatchMouseEvent":
					var a struct {
						Type string `json:"type"`
					}
					_ = json.Unmarshal(p, &a)
					if a.Type == "mouseReleased" {
						events := []map[string]any{{"method": "Browser.downloadWillBegin", "params": map[string]any{"frameId": "root", "guid": "safe-guid", "suggestedFilename": "../../evil", "url": "https://example.com/file"}}}
						if complete {
							if err := os.WriteFile(filepath.Join(downloadDir, "safe-guid"), []byte("exact bytes"), 0600); err != nil {
								t.Error(err)
							}
							events = append(events, map[string]any{"method": "Browser.downloadProgress", "params": map[string]any{"guid": "safe-guid", "state": "completed", "receivedBytes": 11, "totalBytes": 11}})
						}
						return fakeResponse{Result: map[string]any{}, Events: events}
					}
				}
				return map[string]any{}
			}
			d, err := NewSessionDriver(context.Background(), f.server.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close(context.Background())
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			realDir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(realDir, "artifact")
			result, err := d.Download(ctx, "#link", dst)
			if complete {
				if err != nil {
					t.Fatal(err)
				}
				body, _ := os.ReadFile(result.Path)
				if string(body) != "exact bytes" || result.Bytes != 11 {
					t.Fatalf("result=%v body=%q", result, body)
				}
			} else {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("error=%v", err)
				}
				if !containsMethod(f.recorded(), "Browser.cancelDownload") {
					t.Fatal("download was not canceled")
				}
				if _, err := os.Stat(dst); !os.IsNotExist(err) {
					t.Fatal("failed download left artifact")
				}
			}
		})
	}
}

func TestDownloadLockHonorsCancellationAndRelease(t *testing.T) {
	key := t.Name() + t.TempDir()
	release, err := lockDownload(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if release2, err := lockDownload(ctx, key); !errors.Is(err, context.DeadlineExceeded) {
		if release2 != nil {
			release2()
		}
		t.Fatalf("second lock error=%v", err)
	}
	release()
	release2, err := lockDownload(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	release2()
}
func TestFrameDetachedFailsBeforeKeyboardDispatch(t *testing.T) {
	f := startFakeCDP(t)
	detached := false
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			tree := map[string]any{"frame": map[string]any{"id": "root"}}
			if !detached {
				tree["childFrames"] = []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}
			}
			return map[string]any{"frameTree": tree}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 7}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	detached = true
	if err := d.Press(context.Background(), "Enter"); err == nil {
		t.Fatal("detached frame key accepted")
	}
	if containsMethod(f.recorded(), "Input.dispatchKeyEvent") {
		t.Fatal("detached frame key reached other document")
	}
}

func TestOOPIFContextUsesMatchingAttachedTarget(t *testing.T) {
	f := startFakeCDP(t)
	f.respondFor = func(m string, p json.RawMessage, sid string) any {
		switch m {
		case "Page.getFrameTree":
			if sid == "oop-session" {
				return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "cross"}}}
			}
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "cross", "parentId": "root"}}}}}
		case "Page.createIsolatedWorld":
			if sid == "" {
				return fakeResponse{Error: "No frame for given id found"}
			}
			return map[string]any{"executionContextId": 91}
		case "Target.getTargets":
			return map[string]any{"targetInfos": []any{map[string]any{"targetId": "cross", "type": "iframe"}, map[string]any{"targetId": "unrelated", "type": "iframe"}}}
		case "Target.attachToTarget":
			var args map[string]any
			_ = json.Unmarshal(p, &args)
			if args["targetId"] != "cross" || args["flatten"] != true {
				t.Errorf("wrong attachment: %v", args)
			}
			return map[string]any{"sessionId": "oop-session"}
		case "Runtime.evaluate":
			var args map[string]any
			_ = json.Unmarshal(p, &args)
			if sid != "oop-session" || args["contextId"] != float64(91) {
				t.Errorf("wrong context session=%s args=%v", sid, args)
			}
			return map[string]any{"result": map[string]any{"type": "string", "value": "cross-origin"}}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "cross")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	text, err := d.EvalString(context.Background(), "document.title")
	if err != nil || text != "cross-origin" {
		t.Fatalf("value=%q err=%v", text, err)
	}
	if containsMethod(f.recorded(), "Runtime.enable") {
		t.Fatal("OOPIF implicitly enabled Runtime")
	}
}
func TestNativeTransientReadinessRetriesAndScreenshotCleanup(t *testing.T) {
	f := startFakeCDP(t)
	evalAttempts, shots, cleanups := 0, 0, 0
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Runtime.evaluate":
			var args struct {
				Expression string `json:"expression"`
			}
			_ = json.Unmarshal(p, &args)
			if args.Expression == "document.title" {
				evalAttempts++
				if evalAttempts == 1 {
					return fakeResponse{Error: "Execution context was destroyed."}
				}
				return map[string]any{"result": map[string]any{"type": "string", "value": "ready"}}
			}
			if strings.Contains(args.Expression, "markers.push") {
				return map[string]any{"result": map[string]any{"type": "object", "value": []string{"_ag_ann_0"}}}
			}
			if strings.Contains(args.Expression, "m.remove()") {
				cleanups++
			}
			return map[string]any{"result": map[string]any{"type": "undefined"}}
		case "Page.captureScreenshot":
			shots++
			if shots == 1 {
				return fakeResponse{Error: "Cannot take screenshot with 0 width"}
			}
			return map[string]any{"data": "aW1hZ2U="}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	var title string
	if err := d.evalRetry(context.Background(), "document.title", &title); err != nil || title != "ready" || evalAttempts != 2 {
		t.Fatalf("title=%q attempts=%d err=%v", title, evalAttempts, err)
	}
	if err := d.AnnotatedScreenshot(context.Background(), filepath.Join(t.TempDir(), "shot"), []Element{{Selector: "#x", Ref: "@e1"}}); err != nil {
		t.Fatal(err)
	}
	if shots != 2 || cleanups != 1 {
		t.Fatalf("shots=%d cleanups=%d", shots, cleanups)
	}
}

func TestFrameClickRejectsOwnerOcclusion(t *testing.T) {
	f := startFakeCDP(t)
	domClicks := 0
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 7}
		case "Runtime.evaluate":
			var a struct {
				Expression string `json:"expression"`
			}
			_ = json.Unmarshal(p, &a)
			if strings.Contains(a.Expression, "dispatchEvent(ev)") {
				domClicks++
			}
			v := any([]float64{20, 30, 40, 20})
			if strings.Contains(a.Expression, "elementFromPoint") {
				v = ""
			}
			if strings.Contains(a.Expression, "window.innerWidth,window.innerHeight") {
				v = []float64{200, 100}
			}
			return map[string]any{"result": map[string]any{"type": "object", "value": v}}
		case "DOM.getFrameOwner":
			return map[string]any{"backendNodeId": 3}
		case "DOM.getBoxModel":
			return map[string]any{"model": map[string]any{"content": []float64{100, 150, 300, 150, 300, 250, 100, 250}}}
		case "DOM.resolveNode":
			return map[string]any{"object": map[string]any{"type": "object", "objectId": "owner"}}
		case "Runtime.callFunctionOn":
			return map[string]any{"result": map[string]any{"type": "boolean", "value": false}}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	if err := d.Click(context.Background(), "#x"); !errors.Is(err, ErrElementOccluded) {
		t.Fatalf("error=%v", err)
	}
	if containsMethod(f.recorded(), "Input.dispatchMouseEvent") {
		t.Fatal("click reached covering parent document")
	}
	if err := d.ClickForce(context.Background(), "#x"); err != nil {
		t.Fatalf("force owner-occluded click: %v", err)
	}
	if domClicks != 1 || containsMethod(f.recorded(), "Input.dispatchMouseEvent") {
		t.Fatalf("force DOMclicks=%d mouse=%v", domClicks, containsMethod(f.recorded(), "Input.dispatchMouseEvent"))
	}
}

func TestAnnotationCleansMarkersWhenCaptureFails(t *testing.T) {
	f := startFakeCDP(t)
	cleanups := 0
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Runtime.evaluate":
			var args struct {
				Expression string `json:"expression"`
			}
			_ = json.Unmarshal(p, &args)
			if strings.Contains(args.Expression, "markers.push") {
				return map[string]any{"result": map[string]any{"type": "object", "value": []string{"_ag_ann_0"}}}
			}
			if strings.Contains(args.Expression, "m.remove()") {
				cleanups++
			}
			return map[string]any{"result": map[string]any{"type": "undefined"}}
		case "Page.captureScreenshot":
			return fakeResponse{Error: "capture unavailable"}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	if err := d.AnnotatedScreenshot(context.Background(), filepath.Join(t.TempDir(), "shot"), []Element{{Selector: "#x", Ref: "@e1"}}); err == nil {
		t.Fatal("capture failure ignored")
	}
	if cleanups != 1 {
		t.Fatalf("cleanups=%d", cleanups)
	}
}

func TestNativeIsReturnsEvaluatedState(t *testing.T) {
	f := startFakeCDP(t)
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	visible, err := d.Is(context.Background(), "#x", "visible")
	if err != nil || !visible {
		t.Fatalf("visible=%v err=%v", visible, err)
	}
}
