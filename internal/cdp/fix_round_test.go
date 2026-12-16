package cdp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFramesDiscoversOwnedOOPIFMissingFromMainTree(t *testing.T) {
	f := startFakeCDP(t)
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}}}
		case "Target.getTargets":
			return map[string]any{"targetInfos": []any{map[string]any{"targetId": "cross", "type": "iframe", "url": "https://cross.test/"}, map[string]any{"targetId": "other-tab-frame", "type": "iframe"}}}
		case "DOM.getFrameOwner":
			var a struct {
				FrameID string `json:"frameId"`
			}
			_ = json.Unmarshal(p, &a)
			if a.FrameID != "cross" {
				return fakeResponse{Error: "No frame owner found"}
			}
			return map[string]any{"backendNodeId": 8}
		case "DOM.resolveNode":
			return map[string]any{"object": map[string]any{"type": "object", "objectId": "owner"}}
		case "Runtime.callFunctionOn":
			return map[string]any{"result": map[string]any{"type": "boolean", "value": true}}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	frames, err := d.Frames(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[1].ID != "cross" || frames[1].ParentID != "root" {
		t.Fatalf("frames=%v", frames)
	}
}
func TestFrameRefreshesContextAfterNavigation(t *testing.T) {
	f := startFakeCDP(t)
	world := 1
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": world}
		case "Page.navigate":
			world = 2
			return map[string]any{"frameId": "child"}
		case "Runtime.evaluate":
			var a struct {
				ContextID int `json:"contextId"`
			}
			_ = json.Unmarshal(p, &a)
			if a.ContextID != world {
				return fakeResponse{Error: "Cannot find context with specified id"}
			}
			return map[string]any{"result": map[string]any{"type": "string", "value": "new document"}}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	if err := d.Navigate(context.Background(), "https://new.test/", false); err != nil {
		t.Fatal(err)
	}
	if value, err := d.EvalString(context.Background(), "document.title"); err != nil || value != "new document" {
		t.Fatalf("value=%q err=%v", value, err)
	}
}
func TestNestedFrameFailsClosedBeforeAction(t *testing.T) {
	f := startFakeCDP(t)
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "parent", "parentId": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "parent"}}}}}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 3}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err == nil {
		d.Close(context.Background())
		t.Fatal("nested unsafe frame context accepted")
	}
	if !strings.Contains(err.Error(), "nested") {
		t.Fatalf("error=%v", err)
	}
	if containsMethod(f.recorded(), "Input.dispatchMouseEvent") {
		t.Fatal("unsafe nested input dispatched")
	}
}
func TestDownloadCorrelatesLinkAndCancelsAfterClickFailure(t *testing.T) {
	for _, failClick := range []bool{false, true} {
		t.Run(map[bool]string{false: "ignore-unrelated", true: "cancel-on-click-error"}[failClick], func(t *testing.T) {
			f := startFakeCDP(t)
			dir := ""
			f.respond = func(m string, p json.RawMessage) any {
				switch m {
				case "Page.getFrameTree":
					return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}}}
				case "Browser.setDownloadBehavior":
					var a struct {
						Path string `json:"downloadPath"`
					}
					_ = json.Unmarshal(p, &a)
					if a.Path != "" {
						dir = a.Path
					}
				case "Runtime.evaluate":
					var a struct {
						Expression string `json:"expression"`
					}
					_ = json.Unmarshal(p, &a)
					v := any("")
					if strings.Contains(a.Expression, ".href") {
						v = "https://example.com/wanted"
					} else if strings.Contains(a.Expression, "getBoundingClientRect") && !strings.Contains(a.Expression, "elementFromPoint") {
						v = []float64{20, 30}
					}
					return map[string]any{"result": map[string]any{"type": "object", "value": v}}
				case "Input.dispatchMouseEvent":
					var a struct {
						Type string `json:"type"`
					}
					_ = json.Unmarshal(p, &a)
					if a.Type == "mouseReleased" {
						began := func(frame, guid, url string) map[string]any {
							return map[string]any{"method": "Browser.downloadWillBegin", "params": map[string]any{"frameId": frame, "guid": guid, "url": url, "suggestedFilename": "file"}}
						}
						finished := func(guid string) map[string]any {
							return map[string]any{"method": "Browser.downloadProgress", "params": map[string]any{"guid": guid, "state": "completed", "receivedBytes": 6, "totalBytes": 6}}
						}
						if failClick {
							return fakeResponse{Error: "dispatch failed after download began", Events: []map[string]any{began("root", "wanted-guid", "https://example.com/wanted")}}
						}
						if err := os.WriteFile(filepath.Join(dir, "unrelated-guid"), []byte("wrong!"), 0600); err != nil {
							t.Error(err)
						}
						if err := os.WriteFile(filepath.Join(dir, "wanted-guid"), []byte("wanted"), 0600); err != nil {
							t.Error(err)
						}
						return fakeResponse{Result: map[string]any{}, Events: []map[string]any{began("child", "unrelated-guid", "https://example.com/other"), finished("unrelated-guid"), began("root", "wanted-guid", "https://example.com/wanted"), finished("wanted-guid")}}
					}
				}
				return map[string]any{}
			}
			d, err := NewSessionDriver(context.Background(), f.server.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close(context.Background())
			realDir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			result, err := d.Download(ctx, "#link", filepath.Join(realDir, "artifact"))
			if failClick {
				if err == nil {
					t.Fatal("click error ignored")
				}
				if !containsMethod(f.recorded(), "Browser.cancelDownload") {
					t.Fatal("begun download not canceled after click failed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(result.Path)
			if err != nil || string(body) != "wanted" {
				t.Fatalf("wrong download body=%q err=%v", body, err)
			}
		})
	}
}

func TestMainFrameSelectionUsesMainViewportForClick(t *testing.T) {
	f := startFakeCDP(t)
	var clicked bool
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 7}
		case "Runtime.evaluate":
			var a struct {
				Expression string `json:"expression"`
			}
			_ = json.Unmarshal(p, &a)
			v := any([]float64{20, 30})
			if strings.Contains(a.Expression, "elementFromPoint") {
				v = ""
			}
			return map[string]any{"result": map[string]any{"type": "object", "value": v}}
		case "Input.dispatchMouseEvent":
			clicked = true
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "root")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	if err := d.Click(context.Background(), "#x"); err != nil {
		t.Fatal(err)
	}
	if !clicked {
		t.Fatal("main frame click did not dispatch")
	}
	if containsMethod(f.recorded(), "DOM.getFrameOwner") {
		t.Fatal("main frame was treated as an iframe")
	}
}

func TestDownloadTracksOnlyInitiatingRedirectChainAndStripsFragment(t *testing.T) {
	f := startFakeCDP(t)
	dir := ""
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}}}
		case "Browser.setDownloadBehavior":
			var a struct {
				Path string `json:"downloadPath"`
			}
			_ = json.Unmarshal(p, &a)
			if a.Path != "" {
				dir = a.Path
			}
		case "Runtime.evaluate":
			var a struct {
				Expression string `json:"expression"`
			}
			_ = json.Unmarshal(p, &a)
			v := any("")
			if strings.Contains(a.Expression, ".href") {
				v = "https://example.com/start#fragment"
			} else if strings.Contains(a.Expression, "getBoundingClientRect") && !strings.Contains(a.Expression, "elementFromPoint") {
				v = []float64{20, 30}
			}
			return map[string]any{"result": map[string]any{"type": "object", "value": v}}
		case "Input.dispatchMouseEvent":
			var a struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(p, &a)
			if a.Type == "mouseReleased" {
				for guid, body := range map[string]string{"unrelated-guid": "wrong!", "wanted-guid": "wanted"} {
					if err := os.WriteFile(filepath.Join(dir, guid), []byte(body), 0600); err != nil {
						t.Error(err)
					}
				}
				request := func(frame, id, url, from string) map[string]any {
					params := map[string]any{"frameId": frame, "requestId": id, "request": map[string]any{"url": url, "method": "GET"}}
					if from != "" {
						params["redirectResponse"] = map[string]any{"url": from, "status": 302}
					}
					return map[string]any{"method": "Network.requestWillBeSent", "params": params}
				}
				began := func(guid, url string) map[string]any {
					return map[string]any{"method": "Browser.downloadWillBegin", "params": map[string]any{"frameId": "root", "guid": guid, "url": url}}
				}
				completed := func(guid string) map[string]any {
					return map[string]any{"method": "Browser.downloadProgress", "params": map[string]any{"guid": guid, "state": "completed"}}
				}
				return fakeResponse{Result: map[string]any{}, Events: []map[string]any{
					request("root", "legit", "https://example.com/start", ""),
					request("child", "other", "https://example.com/evil", "https://example.com/start"),
					request("root", "untracked", "https://example.com/evil", "https://example.com/start"),
					began("unrelated-guid", "https://example.com/evil"), completed("unrelated-guid"),
					// A browser begin/terminal event can beat the redirect event on the observer connection.
					began("wanted-guid", "https://example.com/final"), completed("wanted-guid"),
					request("root", "legit", "https://example.com/final", "https://example.com/start"),
				}}
			}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	realDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := d.Download(ctx, "#link", filepath.Join(realDir, "artifact"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(result.Path)
	if err != nil || string(body) != "wanted" {
		t.Fatalf("body=%q err=%v", body, err)
	}
	if !containsMethod(f.recorded(), "Network.enable") || !containsMethod(f.recorded(), "Network.disable") {
		t.Fatal("download redirect observer lifecycle was not bounded")
	}
}

func TestOOPIFMouseUsesAttachedSessionLocalViewportAfterOwnerCheck(t *testing.T) {
	f := startFakeCDP(t)
	var inputSession string
	var coords []float64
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
			return map[string]any{"targetInfos": []any{map[string]any{"targetId": "cross", "type": "iframe"}}}
		case "Target.attachToTarget":
			return map[string]any{"sessionId": "oop-session"}
		case "Runtime.evaluate":
			var args struct {
				Expression string `json:"expression"`
			}
			_ = json.Unmarshal(p, &args)
			v := any([]float64{20, 30})
			if strings.Contains(args.Expression, "elementFromPoint") {
				v = ""
			}
			if strings.Contains(args.Expression, "window.innerWidth,window.innerHeight") {
				v = []float64{200, 100}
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
			var args struct{ X, Y float64 }
			_ = json.Unmarshal(p, &args)
			inputSession = sid
			coords = []float64{args.X, args.Y}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "cross")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	if err := d.Click(context.Background(), "#button"); err != nil {
		t.Fatal(err)
	}
	if inputSession != "oop-session" || len(coords) != 2 || coords[0] != 20 || coords[1] != 30 {
		t.Fatalf("input session=%q coords=%v; want attached frame local20/30", inputSession, coords)
	}
	if !containsMethod(f.recorded(), "Runtime.callFunctionOn") {
		t.Fatal("parent owner visibility was not checked")
	}
}

func TestHoverUsesMappedSameOriginAndLocalAttachedOOPIFViewport(t *testing.T) {
	for _, oop := range []bool{false, true} {
		t.Run(map[bool]string{false: "same-origin", true: "oopif"}[oop], func(t *testing.T) {
			f := startFakeCDP(t)
			var sidSeen string
			var coords []float64
			var typeSeen string
			f.respondFor = func(m string, p json.RawMessage, sid string) any {
				switch m {
				case "Page.getFrameTree":
					if sid == "oop-session" {
						return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "child"}}}
					}
					return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}}}
				case "Page.createIsolatedWorld":
					if oop && sid == "" {
						return fakeResponse{Error: "No frame for given id found"}
					}
					return map[string]any{"executionContextId": 73}
				case "Target.getTargets":
					if oop {
						return map[string]any{"targetInfos": []any{map[string]any{"targetId": "child", "type": "iframe"}}}
					}
				case "Target.attachToTarget":
					return map[string]any{"sessionId": "oop-session"}
				case "Runtime.evaluate":
					var a struct {
						Expression string `json:"expression"`
					}
					_ = json.Unmarshal(p, &a)
					v := any([]float64{20, 30})
					if strings.Contains(a.Expression, "window.innerWidth,window.innerHeight") {
						v = []float64{200, 100}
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
					var a struct {
						X, Y float64
						Type string
					}
					_ = json.Unmarshal(p, &a)
					sidSeen = sid
					coords = []float64{a.X, a.Y}
					typeSeen = a.Type
				}
				return map[string]any{}
			}
			d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close(context.Background())
			if err := d.Hover(context.Background(), "#button"); err != nil {
				t.Fatal(err)
			}
			wantX, wantY, wantSID := float64(140), float64(210), ""
			if oop {
				wantX, wantY, wantSID = 20, 30, "oop-session"
			}
			if len(coords) != 2 || coords[0] != wantX || coords[1] != wantY || sidSeen != wantSID || typeSeen != "mouseMoved" {
				t.Fatalf("hover session=%q coords=%v type=%q", sidSeen, coords, typeSeen)
			}
		})
	}
}
func TestFrameUploadResolvesObjectInSelectedRealmAndReleasesIt(t *testing.T) {
	f := startFakeCDP(t)
	selectedObject := ""
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 73}
		case "Runtime.evaluate":
			var a struct {
				Context int `json:"contextId"`
			}
			_ = json.Unmarshal(p, &a)
			id := "main-same-selector"
			if a.Context == 73 {
				id = "selected-file-input"
			}
			return map[string]any{"result": map[string]any{"type": "object", "objectId": id}}
		case "DOM.setFileInputFiles":
			var a struct {
				ObjectID string `json:"objectId"`
			}
			_ = json.Unmarshal(p, &a)
			selectedObject = a.ObjectID
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	file := filepath.Join(t.TempDir(), "synthetic-upload.txt")
	if err := os.WriteFile(file, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.Upload(context.Background(), "#same-selector", []string{file}); err != nil {
		t.Fatal(err)
	}
	if selectedObject != "selected-file-input" {
		t.Fatalf("upload modified object %q", selectedObject)
	}
	if containsMethod(f.recorded(), "DOM.getDocument") || containsMethod(f.recorded(), "DOM.querySelector") {
		t.Fatal("upload consulted main document")
	}
	if !containsMethod(f.recorded(), "Runtime.releaseObject") {
		t.Fatal("upload retained remote object")
	}
}
func TestTabLevelDiagnosticsRejectSubframeBeforeProtocol(t *testing.T) {
	f := startFakeCDP(t)
	f.respond = func(m string, p json.RawMessage) any {
		switch m {
		case "Page.getFrameTree":
			return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root"}, "childFrames": []any{map[string]any{"frame": map[string]any{"id": "child", "parentId": "root"}}}}}
		case "Page.createIsolatedWorld":
			return map[string]any{"executionContextId": 73}
		}
		return map[string]any{}
	}
	d, err := NewSessionDriverForContext(context.Background(), f.server.URL, "p1", "child")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close(context.Background())
	for _, action := range []func() error{func() error { return d.DialogAccept(context.Background(), "") }, func() error { return d.DialogDismiss(context.Background()) }, func() error { _, err := d.CaptureScreenshot(context.Background()); return err }} {
		if err := action(); err == nil {
			t.Fatal("tab-level operation accepted a selected subframe")
		}
	}
	if containsMethod(f.recorded(), "Page.enable") || containsMethod(f.recorded(), "Page.captureScreenshot") {
		t.Fatal("tab-level protocol action reached main document")
	}
}
