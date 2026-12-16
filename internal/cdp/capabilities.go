package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/mailru/easyjson"
)

type Target struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	URL   string `json:"url"`
	Title string `json:"title"`
}
type Frame struct {
	ID       string `json:"id"`
	ParentID string `json:"parent_id,omitempty"`
	URL      string `json:"url"`
	Name     string `json:"name,omitempty"`
}

func legacyRemoved() error {
	if os.Getenv("AGET_CDP_LEGACY") == "1" {
		return errors.New("legacy CDP driver was removed; unset AGET_CDP_LEGACY to use the native driver")
	}
	return nil
}
func ListTargets(ctx context.Context, debugURL string) ([]Target, error) {
	all, err := fetchPageTargets(ctx, debugURL)
	if err != nil {
		return nil, err
	}
	out := []Target{}
	for _, t := range all {
		if t.Type == "page" && t.ID != "" {
			out = append(out, Target{ID: t.ID, Type: t.Type, URL: t.URL, Title: t.Title})
		}
	}
	return out, nil
}
func dialBrowser(ctx context.Context, debugURL string) (*session, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(debugURL, "/")+"/json/version", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("browser discovery returned %s", resp.Status)
	}
	var info struct {
		WebSocket string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, err
	}
	if info.WebSocket == "" {
		return nil, errors.New("browser debugger websocket unavailable")
	}
	return dialSession(ctx, info.WebSocket)
}
func CreateTarget(ctx context.Context, debugURL, url string) (Target, error) {
	s, err := dialBrowser(ctx, debugURL)
	if err != nil {
		return Target{}, err
	}
	defer s.close()
	id, err := target.CreateTarget(url).Do(cdp.WithExecutor(ctx, s))
	if err != nil {
		return Target{}, err
	}
	return Target{ID: string(id), Type: "page", URL: url}, nil
}
func CloseTarget(ctx context.Context, debugURL, targetID string) error {
	if targetID == "" {
		return errors.New("target ID required")
	}
	if _, err := fetchPageTarget(ctx, debugURL, targetID); err != nil {
		return err
	}
	s, err := dialBrowser(ctx, debugURL)
	if err != nil {
		return err
	}
	defer s.close()
	return target.CloseTarget(target.ID(targetID)).Do(cdp.WithExecutor(ctx, s))
}

type attachedExecutor struct {
	s  *session
	id target.SessionID
}

func (e attachedExecutor) Execute(ctx context.Context, m string, p easyjson.Marshaler, r easyjson.Unmarshaler) error {
	return e.s.executeFor(ctx, e.id, m, p, r)
}
func flattenFrames(tree *page.FrameTree) []Frame {
	out := []Frame{}
	var walk func(*page.FrameTree)
	walk = func(t *page.FrameTree) {
		if t == nil || t.Frame == nil {
			return
		}
		f := t.Frame
		out = append(out, Frame{ID: string(f.ID), ParentID: string(f.ParentID), URL: f.URL, Name: f.Name})
		for _, child := range t.ChildFrames {
			walk(child)
		}
	}
	walk(tree)
	return out
}
func (d *SessionDriver) Frames(ctx context.Context) ([]Frame, error) {
	tree, err := page.GetFrameTree().Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return nil, err
	}
	frames := flattenFrames(tree)
	if len(frames) == 0 {
		return nil, errors.New("selected target frame tree unavailable")
	}
	browser, err := dialBrowser(ctx, d.debugURL)
	if err != nil {
		return nil, err
	}
	defer browser.close()
	infos, err := target.GetTargets().Do(cdp.WithExecutor(ctx, browser))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, f := range frames {
		seen[f.ID] = true
	}
	for _, info := range infos {
		id := string(info.TargetID)
		if info.Type != "iframe" || id == "" || seen[id] {
			continue
		}
		owner, _, err := dom.GetFrameOwner(cdp.FrameID(id)).Do(cdp.WithExecutor(ctx, d.sess))
		if err != nil || owner == 0 {
			continue
		} // An iframe from another tab is not a member.
		direct, err := d.directFrameOwner(ctx, owner)
		if err != nil {
			return nil, err
		}
		parentID := frames[0].ID
		if !direct {
			parentID = "nested-unavailable"
		}
		frames = append(frames, Frame{ID: id, ParentID: parentID, URL: info.URL})
		seen[id] = true
	}
	return frames, nil
}
func (d *SessionDriver) directFrameOwner(ctx context.Context, owner cdp.BackendNodeID) (bool, error) {
	object, err := dom.ResolveNode().WithBackendNodeID(owner).Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return false, err
	}
	if object == nil || object.ObjectID == "" {
		return false, errors.New("frame owner object unavailable")
	}
	defer runtime.ReleaseObject(object.ObjectID).Do(cdp.WithExecutor(ctx, d.sess))
	result, exception, err := runtime.CallFunctionOn(`function(){return this.ownerDocument.defaultView===this.ownerDocument.defaultView.top;}`).WithObjectID(object.ObjectID).WithReturnByValue(true).Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return false, err
	}
	if exception != nil || result == nil {
		return false, errors.New("frame owner identity unavailable")
	}
	return string(result.Value) == "true", nil
}
func (d *SessionDriver) validateFrame(ctx context.Context) error {
	frames, err := d.Frames(ctx)
	if err != nil {
		return err
	}
	for _, f := range frames {
		if f.ID == d.frameID {
			if f.ID != frames[0].ID && f.ParentID != frames[0].ID {
				return errors.New("nested frame actions are unavailable: ancestor input mapping cannot be verified")
			}
			return nil
		}
	}
	return fmt.Errorf("frame %s detached or unavailable in target %s", d.frameID, d.targetID)
}
func (d *SessionDriver) bindFrame(ctx context.Context) error {
	if err := d.validateFrame(ctx); err != nil {
		return err
	}
	if d.extra != nil {
		_ = d.extra.close()
		d.extra = nil
	}
	d.frameExec = nil
	d.frameContext = 0
	exec := cdp.Executor(d.sess)
	// An OOPIF has its own target; an isolated world request on its parent fails.
	world, err := page.CreateIsolatedWorld(cdp.FrameID(d.frameID)).WithWorldName("aget").Do(cdp.WithExecutor(ctx, exec))
	if err != nil {
		browser, berr := dialBrowser(ctx, d.debugURL)
		if berr != nil {
			return fmt.Errorf("frame %s unavailable: %w", d.frameID, err)
		}
		d.extra = browser
		infos, berr := target.GetTargets().Do(cdp.WithExecutor(ctx, browser))
		if berr != nil {
			return berr
		}
		found := false
		for _, info := range infos {
			if string(info.TargetID) == d.frameID && info.Type == "iframe" {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("frame %s has no live iframe target: %w", d.frameID, err)
		}
		sid, berr := target.AttachToTarget(target.ID(d.frameID)).WithFlatten(true).Do(cdp.WithExecutor(ctx, browser))
		if berr != nil {
			return berr
		}
		exec = attachedExecutor{s: browser, id: sid}
		tree, berr := page.GetFrameTree().Do(cdp.WithExecutor(ctx, exec))
		if berr != nil {
			return berr
		}
		if tree == nil || tree.Frame == nil || string(tree.Frame.ID) != d.frameID {
			return errors.New("iframe target identity mismatch")
		}
		world, err = page.CreateIsolatedWorld(cdp.FrameID(d.frameID)).WithWorldName("aget").Do(cdp.WithExecutor(ctx, exec))
	}
	if err != nil {
		return err
	}
	if world == 0 {
		return errors.New("frame execution context unavailable")
	}
	d.frameExec = exec
	d.frameContext = world
	return nil
}

// Recreate the named isolated world in the current document before evaluation.
// Navigation can replace a context (or move a frame between renderer targets).
func (d *SessionDriver) refreshFrame(ctx context.Context) error {
	if err := d.validateFrame(ctx); err != nil {
		return err
	}
	world, err := page.CreateIsolatedWorld(cdp.FrameID(d.frameID)).WithWorldName("aget").Do(d.ctx(ctx))
	if err != nil || world == 0 {
		return d.bindFrame(ctx)
	}
	d.frameContext = world
	return nil
}
func (d *SessionDriver) framePoint(ctx context.Context, x, y float64) (float64, float64, error) {
	if err := d.validateFrame(ctx); err != nil {
		return 0, 0, err
	}
	tree, err := page.GetFrameTree().Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return 0, 0, err
	}
	if tree != nil && tree.Frame != nil && string(tree.Frame.ID) == d.frameID {
		return x, y, nil
	}
	var viewport []float64
	if err := d.eval(ctx, `[window.innerWidth,window.innerHeight]`, &viewport); err != nil {
		return 0, 0, err
	}
	if len(viewport) != 2 || viewport[0] <= 0 || viewport[1] <= 0 {
		return 0, 0, errors.New("frame viewport unavailable")
	}
	owner, _, err := dom.GetFrameOwner(cdp.FrameID(d.frameID)).Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return 0, 0, fmt.Errorf("frame owner unavailable: %w", err)
	}
	model, err := dom.GetBoxModel().WithBackendNodeID(owner).Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return 0, 0, err
	}
	if model == nil || len(model.Content) != 8 {
		return 0, 0, errors.New("frame owner geometry unavailable")
	}
	q := model.Content
	// Reject rotated/skewed frames rather than dispatching at a wrong element.
	if q[1] != q[3] || q[0] != q[6] || q[2] != q[4] || q[5] != q[7] {
		return 0, 0, errors.New("rotated or skewed frame input is unsupported")
	}
	if x < 0 || y < 0 || x >= viewport[0] || y >= viewport[1] || q[2] <= q[0] || q[7] <= q[1] {
		return 0, 0, errors.New("frame click is outside visible geometry")
	}
	ownerObject, err := dom.ResolveNode().WithBackendNodeID(owner).Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return 0, 0, err
	}
	if ownerObject == nil || ownerObject.ObjectID == "" {
		return 0, 0, errors.New("frame owner object unavailable")
	}
	defer runtime.ReleaseObject(ownerObject.ObjectID).Do(cdp.WithExecutor(ctx, d.sess))
	fx, _ := json.Marshal(x / viewport[0])
	fy, _ := json.Marshal(y / viewport[1])
	visible, exception, err := runtime.CallFunctionOn(`function(fx,fy){const r=this.getBoundingClientRect();const s=getComputedStyle(this);const sx=r.width/this.offsetWidth,sy=r.height/this.offsetHeight;const l=(this.clientLeft+parseFloat(s.paddingLeft||0))*sx,t=(this.clientTop+parseFloat(s.paddingTop||0))*sy;const w=(this.clientWidth-parseFloat(s.paddingLeft||0)-parseFloat(s.paddingRight||0))*sx,h=(this.clientHeight-parseFloat(s.paddingTop||0)-parseFloat(s.paddingBottom||0))*sy;const hit=this.ownerDocument.elementFromPoint(r.left+l+fx*w,r.top+t+fy*h);return hit===this||this.contains(hit);}`).WithObjectID(ownerObject.ObjectID).WithReturnByValue(true).WithArguments([]*runtime.CallArgument{{Value: fx}, {Value: fy}}).Do(cdp.WithExecutor(ctx, d.sess))
	if err != nil {
		return 0, 0, err
	}
	if exception != nil || visible == nil || string(visible.Value) != "true" {
		return 0, 0, fmt.Errorf("%w: frame owner is covered in its parent document", ErrElementOccluded)
	}

	return q[0] + x*(q[2]-q[0])/viewport[0], q[1] + y*(q[7]-q[1])/viewport[1], nil
}
func (d *SessionDriver) requireMainFrame(ctx context.Context, action string) error {
	if d.frameID == "" {
		return nil
	}
	frames, err := d.Frames(ctx)
	if err != nil {
		return err
	}
	if len(frames) > 0 && frames[0].ID == d.frameID {
		return nil
	}
	return fmt.Errorf("%s is tab-level; use --frame main", action)
}
func (d *SessionDriver) PDF(ctx context.Context) ([]byte, error) {
	if err := d.requireMainFrame(ctx, "PDF"); err != nil {
		return nil, err
	}
	data, _, err := page.PrintToPDF().WithPrintBackground(true).Do(d.ctx(ctx))
	return data, err
}
