package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/mailru/easyjson"
)

type sessionListener func(interface{})

// session is a minimal synchronous CDP client over a single page-target
// websocket. It intentionally never enables the Runtime, Page, DOM, CSS, Log
// or Inspector domains, which are the signals CDP-based fingerprinting looks
// for (Runtime.enable and Target.setAutoAttach in particular).
type session struct {
	conn   *wsConn
	nextID int64

	writeMu sync.Mutex

	mu             sync.Mutex
	pending        map[int64]chan *cdproto.Message
	listeners      map[int]sessionListener
	nextListenerID int

	closeOnce sync.Once
	closedErr error
	done      chan struct{}
}

func dialSession(ctx context.Context, wsURL string) (*session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := dialWS(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	s := &session{
		conn:      conn,
		pending:   make(map[int64]chan *cdproto.Message),
		listeners: make(map[int]sessionListener),
		done:      make(chan struct{}),
	}
	go s.readLoop()
	return s, nil
}

func (s *session) readLoop() {
	for {
		msg := new(cdproto.Message)
		if err := s.conn.Read(context.Background(), msg); err != nil {
			s.fail(err)
			return
		}
		if msg.Method != "" {
			ev, err := cdproto.UnmarshalMessage(msg)
			if err != nil {
				continue
			}
			s.dispatch(ev)
			continue
		}
		s.deliver(msg)
	}
}

func (s *session) deliver(msg *cdproto.Message) {
	s.mu.Lock()
	ch := s.pending[msg.ID]
	delete(s.pending, msg.ID)
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (s *session) dispatch(ev interface{}) {
	s.mu.Lock()
	listeners := make([]sessionListener, 0, len(s.listeners))
	for _, l := range s.listeners {
		listeners = append(listeners, l)
	}
	s.mu.Unlock()
	for _, l := range listeners {
		l(ev)
	}
}

func (s *session) addListener(l sessionListener) func() {
	s.mu.Lock()
	id := s.nextListenerID
	s.nextListenerID++
	s.listeners[id] = l
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

func (s *session) fail(err error) {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closedErr = err
		for id, ch := range s.pending {
			delete(s.pending, id)
			close(ch)
		}
		s.mu.Unlock()
		close(s.done)
		_ = s.conn.Close()
	})
}

func (s *session) close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closedErr = nil
		for id, ch := range s.pending {
			delete(s.pending, id)
			close(ch)
		}
		s.mu.Unlock()
		close(s.done)
		_ = s.conn.Close()
	})
	return nil
}

func (s *session) closed() error {
	select {
	case <-s.done:
		s.mu.Lock()
		err := s.closedErr
		s.mu.Unlock()
		if err != nil {
			return err
		}
		return errors.New("cdp session closed")
	default:
		return nil
	}
}

func (s *session) Execute(ctx context.Context, method string, params easyjson.Marshaler, res easyjson.Unmarshaler) error {
	return s.executeFor(ctx, "", method, params, res)
}
func (s *session) executeFor(ctx context.Context, sid target.SessionID, method string, params easyjson.Marshaler, res easyjson.Unmarshaler) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.closed(); err != nil {
		return err
	}

	id := atomic.AddInt64(&s.nextID, 1)
	var body []byte
	if params != nil {
		var err error
		body, err = easyjson.Marshal(params)
		if err != nil {
			return err
		}
	}

	ch := make(chan *cdproto.Message, 1)
	s.mu.Lock()
	if s.closedErr != nil {
		s.mu.Unlock()
		return s.closedErr
	}
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()

	msg := &cdproto.Message{ID: id, Method: cdproto.MethodType(method), Params: body, SessionID: sid}
	s.writeMu.Lock()
	err := s.conn.Write(ctx, msg)
	s.writeMu.Unlock()
	if err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return s.closed()
	case reply, ok := <-ch:
		if !ok {
			return s.closed()
		}
		switch {
		case reply.Error != nil:
			return reply.Error
		case res != nil:
			return easyjson.Unmarshal(reply.Result, res)
		}
		return nil
	}
}

// SessionDriver implements Driver over a direct page-target CDP session.
type SessionDriver struct {
	sess                        *session
	debugURL, targetID, frameID string
	frameExec                   cdp.Executor
	frameContext                runtime.ExecutionContextID
	extra                       *session
}

func NewSessionDriver(parent context.Context, debugURL string) (*SessionDriver, error) {
	return NewSessionDriverForTarget(parent, debugURL, "")
}

func NewSessionDriverForTarget(parent context.Context, debugURL, targetID string) (*SessionDriver, error) {
	return NewSessionDriverForContext(parent, debugURL, targetID, "")
}
func NewSessionDriverForContext(parent context.Context, debugURL, targetID, frameID string) (*SessionDriver, error) {
	if parent == nil {
		parent = context.Background()
	}
	if err := legacyRemoved(); err != nil {
		return nil, err
	}
	selected, err := fetchPageTarget(parent, debugURL, targetID)
	if err != nil {
		return nil, err
	}
	if selected.WebSocketDebuggerURL == "" {
		return nil, fmt.Errorf("page target %s has no webSocketDebuggerUrl", selected.ID)
	}
	sess, err := dialSession(parent, selected.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}
	d := &SessionDriver{sess: sess, debugURL: debugURL, targetID: selected.ID, frameID: frameID}
	if frameID != "" {
		if err := d.bindFrame(parent); err != nil {
			_ = d.Close(parent)
			return nil, err
		}
	}
	return d, nil
}

// ApplyDeviceEmulation applies viewport, user-agent, and touch overrides on
// this session. Because emulation state does not reliably survive page-target
// session churn, callers re-apply it on every new connection for sessions
// opened with a device preset.
func (d *SessionDriver) ApplyDeviceEmulation(ctx context.Context, width, height int, scale float64, userAgent string, touch, mobile bool) error {
	params := emulation.SetDeviceMetricsOverride(int64(width), int64(height), scale, mobile).
		WithScreenWidth(int64(width)).
		WithScreenHeight(int64(height))
	if err := params.Do(d.ctx(ctx)); err != nil {
		return err
	}
	if userAgent != "" {
		if err := emulation.SetUserAgentOverride(userAgent).Do(d.ctx(ctx)); err != nil {
			return err
		}
	}
	if touch {
		if err := emulation.SetTouchEmulationEnabled(true).WithMaxTouchPoints(5).Do(d.ctx(ctx)); err != nil {
			return err
		}
	}
	return nil
}

func (d *SessionDriver) Listen(fn func(interface{})) func() {
	return d.sess.addListener(sessionListener(fn))
}

func (d *SessionDriver) EnableNetwork(maxTotalBuffer, maxResourceBuffer int64) error {
	params := network.Enable()
	if maxTotalBuffer > 0 {
		params = params.WithMaxTotalBufferSize(maxTotalBuffer)
	}
	if maxResourceBuffer > 0 {
		params = params.WithMaxResourceBufferSize(maxResourceBuffer)
	}
	return params.Do(d.ctx(context.Background()))
}

func (d *SessionDriver) GetResponseBody(ctx context.Context, requestID network.RequestID) ([]byte, error) {
	return network.GetResponseBody(requestID).Do(d.ctx(ctx))
}

func (d *SessionDriver) ctx(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if d.frameExec != nil {
		return cdp.WithExecutor(ctx, d.frameExec)
	}
	return cdp.WithExecutor(ctx, d.sess)
}

func (d *SessionDriver) evalRaw(ctx context.Context, expression string) ([]byte, error) {
	params := runtime.Evaluate(expression).WithReturnByValue(true).WithAwaitPromise(true)
	if d.frameID != "" {
		if err := d.refreshFrame(ctx); err != nil {
			return nil, err
		}
		params = params.WithContextID(d.frameContext)
	}
	result, exc, err := params.Do(d.ctx(ctx))
	if err != nil {
		return nil, err
	}
	if exc != nil {
		return nil, fmt.Errorf("evaluate failed: %s", exc.Text)
	}
	if result == nil {
		return nil, nil
	}
	return result.Value, nil
}

func (d *SessionDriver) eval(ctx context.Context, expression string, out interface{}) error {
	raw, err := d.evalRaw(ctx, expression)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (d *SessionDriver) evalRetry(ctx context.Context, expression string, out interface{}) error {
	waitCtx := ctx
	if waitCtx == nil {
		waitCtx = context.Background()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := d.eval(ctx, expression, out)
		if err == nil || !isTransientPageReadinessError(err) {
			return err
		}
		if !time.Now().Before(deadline) {
			return err
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return waitCtx.Err()
		case <-timer.C:
		}
	}
}

func (d *SessionDriver) poll(ctx context.Context, expression string, timeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var ok bool
	for {
		err := d.eval(ctx, expression, &ok)
		if err == nil && ok {
			return nil
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (d *SessionDriver) Read(ctx context.Context, lineLimit int) (PageState, error) {
	var state PageState
	_ = d.poll(ctx, readableBodyExpr(), 5*time.Second)
	if err := d.evalRetry(ctx, `location.href`, &state.URL); err != nil {
		return PageState{}, err
	}
	if err := d.evalRetry(ctx, `document.title`, &state.Title); err != nil {
		return PageState{}, err
	}
	if err := d.evalRetry(ctx, bodyTextExpr(lineLimit), &state.Text); err != nil {
		return PageState{}, err
	}
	return state, nil
}

func (d *SessionDriver) Snapshot(ctx context.Context) (SnapshotState, error) {
	var state SnapshotState
	_ = d.poll(ctx, snapshotReadyExpr(), 5*time.Second)
	var raw string
	if err := d.evalRetry(ctx, snapshotScript(""), &raw); err != nil {
		return SnapshotState{}, err
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return SnapshotState{}, err
	}
	return state, nil
}

func (d *SessionDriver) MatchesRef(ctx context.Context, selector, identity string) (bool, error) {
	if selector == "" || identity == "" {
		return false, nil
	}
	current, err := d.EvalString(ctx, snapshotScript(selector))
	return current == identity, err
}

func (d *SessionDriver) Find(ctx context.Context, criteria FindCriteria) (string, error) {
	if criteria.IsEmpty() {
		return "", errors.New("find criteria required")
	}
	spec, err := json.Marshal(map[string]any{
		"role":        criteria.Role,
		"name":        criteria.Name,
		"text":        criteria.Text,
		"placeholder": criteria.Placeholder,
		"testid":      criteria.TestID,
		"nth":         criteria.Nth,
	})
	if err != nil {
		return "", err
	}
	var raw string
	if err := d.evalRetry(ctx, findScript(string(spec)), &raw); err != nil {
		return "", err
	}
	var result findResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return "", err
	}
	switch {
	case result.Matches == 0:
		return "", ErrNoMatch
	case result.Selector == "":
		return "", fmt.Errorf("%w: %d candidates but none uniquely addressable", ErrAmbiguousMatch, result.Matches)
	case result.Matches > 1 && criteria.Nth == 0:
		return "", fmt.Errorf("%w: %d candidates (use --nth to pick one)", ErrAmbiguousMatch, result.Matches)
	}
	return result.Selector, nil
}

func (d *SessionDriver) Click(ctx context.Context, selector string) error {
	var coords []float64
	if err := d.eval(ctx, clickPointExpr(selector), &coords); err != nil {
		return err
	}
	if len(coords) < 2 {
		return fmt.Errorf("click: element %s has no dimensions", selector)
	}
	occluder, err := d.occludedBy(ctx, selector)
	if err != nil {
		return err
	}
	if occluder != "" {
		return fmt.Errorf("%w: %s", ErrElementOccluded, occluder)
	}
	return d.mouseClickAt(ctx, coords[0], coords[1])
}

func (d *SessionDriver) occludedBy(ctx context.Context, selector string) (string, error) {
	var occluder string
	if err := d.eval(ctx, occlusionScript(selector), &occluder); err != nil {
		return "", err
	}
	return occluder, nil
}

func (d *SessionDriver) ClickForce(ctx context.Context, selector string) error {
	var result []float64
	if err := d.eval(ctx, clickForcePointExpr(selector), &result); err != nil {
		return err
	}
	if len(result) < 2 {
		return fmt.Errorf("click force: element %s has no dimensions", selector)
	}
	occluder, err := d.occludedBy(ctx, selector)
	if err != nil {
		return err
	}
	x, y := result[0], result[1]
	if occluder != "" || len(result) < 4 || result[2] <= 0 || result[3] <= 0 {
		return d.eval(ctx, clickDispatchFallbackExpr(selector, x, y), nil)
	}
	err = d.mouseClickAt(ctx, x, y)
	if errors.Is(err, ErrElementOccluded) {
		return d.eval(ctx, clickDispatchFallbackExpr(selector, x, y), nil)
	}
	return err
}

func (d *SessionDriver) mouseClickAt(ctx context.Context, x, y float64) error {
	if x == 0 {
		x = 1
	}
	if y == 0 {
		y = 1
	}
	sctx, x, y, err := d.pointerContext(ctx, x, y)
	if err != nil {
		return err
	}
	if err := input.DispatchMouseEvent(input.MousePressed, x, y).WithButton(input.Left).WithClickCount(1).Do(sctx); err != nil {
		return err
	}
	return input.DispatchMouseEvent(input.MouseReleased, x, y).WithButton(input.Left).WithClickCount(1).Do(sctx)
}

// pointerContext validates parent visibility and chooses the renderer's
// coordinate system: page viewport for in-process frames, local for OOPIFs.
func (d *SessionDriver) pointerContext(ctx context.Context, x, y float64) (context.Context, float64, float64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	localX, localY := x, y
	if d.frameID != "" {
		var err error
		x, y, err = d.framePoint(ctx, x, y)
		if err != nil {
			return nil, 0, 0, err
		}
	}
	sctx := cdp.WithExecutor(ctx, d.sess)
	if d.extra != nil {
		sctx = d.ctx(ctx)
		x, y = localX, localY
	}
	return sctx, x, y, nil
}

func (d *SessionDriver) Type(ctx context.Context, selector, text string) error {
	if err := d.eval(ctx, focusExpr(selector), nil); err != nil {
		return err
	}
	return d.sendKeys(ctx, text)
}

func (d *SessionDriver) Fill(ctx context.Context, selector, text string) error {
	if err := d.eval(ctx, clearValueExpr(selector), nil); err != nil {
		return err
	}
	return d.sendKeys(ctx, text)
}

func (d *SessionDriver) sendKeys(ctx context.Context, text string) error {
	if d.frameID != "" {
		if err := d.eval(ctx, `window.focus()`, nil); err != nil {
			return err
		}
	}
	sctx := d.ctx(ctx)
	for _, r := range text {
		for _, ev := range encodeKey(r) {
			if err := ev.Do(sctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *SessionDriver) Select(ctx context.Context, selector, value string) error {
	var selected bool
	if err := d.eval(ctx, selectScript(selector, value), &selected); err != nil {
		return err
	}
	if !selected {
		return errors.New("select option not found")
	}
	return nil
}

func (d *SessionDriver) Is(ctx context.Context, selector, prop string) (bool, error) {
	script, ok := isScript(selector, prop)
	if !ok {
		return false, fmt.Errorf("unsupported is prop %q", prop)
	}
	var result bool
	return result, d.eval(ctx, script, &result)
}

func (d *SessionDriver) Eval(ctx context.Context, expression string) (string, error) {
	raw, err := d.evalRaw(ctx, expression)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (d *SessionDriver) Navigate(ctx context.Context, url string, waitReady bool) error {
	params := page.Navigate(url)
	if d.frameID != "" {
		if err := d.refreshFrame(ctx); err != nil {
			return err
		}
		params = params.WithFrameID(cdp.FrameID(d.frameID))
	}
	if _, _, _, err := params.Do(d.ctx(ctx)); err != nil {
		return err
	}
	if waitReady {
		return d.poll(ctx, readyStateExpr(), 0)
	}
	return nil
}

func (d *SessionDriver) Reload(ctx context.Context, hard bool) error {
	if d.frameID != "" {
		return d.eval(ctx, `location.reload()`, nil)
	}
	params := page.Reload()
	if hard {
		params = params.WithIgnoreCache(true)
	}
	if err := params.Do(d.ctx(ctx)); err != nil {
		return err
	}
	return d.poll(ctx, readyStateExpr(), 0)
}

func (d *SessionDriver) Check(ctx context.Context, selector string) error {
	return d.eval(ctx, checkScript(selector, true), nil)
}

func (d *SessionDriver) Uncheck(ctx context.Context, selector string) error {
	return d.eval(ctx, checkScript(selector, false), nil)
}

func (d *SessionDriver) Hover(ctx context.Context, selector string) error {
	var coords []float64
	if err := d.eval(ctx, clickPointExpr(selector), &coords); err != nil {
		return err
	}
	if len(coords) < 2 {
		return fmt.Errorf("hover: element %s has no dimensions", selector)
	}
	sctx, x, y, err := d.pointerContext(ctx, coords[0], coords[1])
	if err != nil {
		return err
	}
	return input.DispatchMouseEvent(input.MouseMoved, x, y).Do(sctx)
}

func (d *SessionDriver) Focus(ctx context.Context, selector string) error {
	return d.eval(ctx, focusExpr(selector), nil)
}

func (d *SessionDriver) Upload(ctx context.Context, selector string, files []string) error {
	params := runtime.Evaluate(nodeExpr(selector))
	if d.frameID != "" {
		if err := d.refreshFrame(ctx); err != nil {
			return err
		}
		params = params.WithContextID(d.frameContext)
	}
	result, exc, err := params.Do(d.ctx(ctx))
	if err != nil {
		return err
	}
	if exc != nil {
		return fmt.Errorf("upload failed: %s", exc.Text)
	}
	if result == nil || result.ObjectID == "" {
		return fmt.Errorf("upload: element %s not found", selector)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = runtime.ReleaseObject(result.ObjectID).Do(d.ctx(cleanup))
	}()
	return dom.SetFileInputFiles(files).WithObjectID(result.ObjectID).Do(d.ctx(ctx))
}

func (d *SessionDriver) DialogAccept(ctx context.Context, promptText string) error {
	if err := d.requireMainFrame(ctx, "dialogs"); err != nil {
		return err
	}
	if err := page.Enable().Do(d.ctx(ctx)); err != nil {
		return err
	}
	d.sess.addListener(func(ev interface{}) {
		if e, ok := ev.(*page.EventJavascriptDialogOpening); ok {
			go func() {
				action := page.HandleJavaScriptDialog(true)
				if e.Type == page.DialogTypePrompt && promptText != "" {
					action.PromptText = promptText
				}
				_ = action.Do(d.ctx(context.Background()))
			}()
		}
	})
	return nil
}

func (d *SessionDriver) DialogDismiss(ctx context.Context) error {
	if err := d.requireMainFrame(ctx, "dialogs"); err != nil {
		return err
	}
	if err := page.Enable().Do(d.ctx(ctx)); err != nil {
		return err
	}
	d.sess.addListener(func(ev interface{}) {
		if _, ok := ev.(*page.EventJavascriptDialogOpening); ok {
			go func() {
				_ = page.HandleJavaScriptDialog(false).Do(d.ctx(context.Background()))
			}()
		}
	})
	return nil
}

func (d *SessionDriver) Press(ctx context.Context, key string) error {
	return d.sendKeys(ctx, pressKey(key))
}

func (d *SessionDriver) Scroll(ctx context.Context, direction string, pixels int) error {
	if pixels <= 0 {
		pixels = 800
	}
	x, y := 0, 0
	switch direction {
	case "up":
		y = -pixels
	case "down":
		y = pixels
	case "left":
		x = -pixels
	case "right":
		x = pixels
	default:
		return fmt.Errorf("unsupported scroll direction %q", direction)
	}
	return d.eval(ctx, fmt.Sprintf(`window.scrollBy(%d, %d)`, x, y), nil)
}

func (d *SessionDriver) WaitAppear(ctx context.Context, selector string) error {
	return d.poll(ctx, fmt.Sprintf(`document.querySelector(%q) !== null`, selector), 0)
}

func (d *SessionDriver) Wait(ctx context.Context, options WaitOptions) error {
	switch {
	case options.Selector != "":
		return d.poll(ctx, visibleSelectorExpr(options.Selector), 0)
	case options.Text != "":
		return d.poll(ctx, waitTextExpr(options.Text), 0)
	case options.URL != "":
		return d.poll(ctx, waitURLExpr(options.URL), 0)
	case options.Load != "":
		return d.poll(ctx, readyStateExpr(), 0)
	default:
		return errors.New("wait condition required")
	}
}

func (d *SessionDriver) Get(ctx context.Context, options GetOptions) (string, error) {
	var out string
	var err error
	switch options.Kind {
	case "url":
		err = d.eval(ctx, `location.href`, &out)
	case "title":
		err = d.eval(ctx, `document.title`, &out)
	case "text":
		err = d.eval(ctx, elementTextExpr(options.Selector), &out)
	case "html":
		err = d.eval(ctx, elementInnerHTMLExpr(options.Selector), &out)
	case "value":
		err = d.eval(ctx, fmt.Sprintf(`document.querySelector(%q)?.value ?? ""`, options.Selector), &out)
	default:
		return "", fmt.Errorf("unsupported get kind %q", options.Kind)
	}
	return out, err
}

func (d *SessionDriver) Screenshot(ctx context.Context, path string) error {
	body, err := d.CaptureScreenshot(ctx)
	if err != nil {
		return err
	}
	return writeScreenshot(path, body)
}

func (d *SessionDriver) CaptureScreenshot(ctx context.Context) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := d.requireMainFrame(ctx, "screenshots"); err != nil {
		return nil, err
	}
	body, err := page.CaptureScreenshot().
		WithCaptureBeyondViewport(true).
		WithFromSurface(true).
		WithFormat(page.CaptureScreenshotFormatJpeg).
		WithQuality(90).
		Do(d.ctx(ctx))
	if err != nil && isTransientPageReadinessError(err) {
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		return page.CaptureScreenshot().
			WithCaptureBeyondViewport(true).
			WithFromSurface(true).
			WithFormat(page.CaptureScreenshotFormatJpeg).
			WithQuality(90).
			Do(d.ctx(ctx))
	}
	return body, err
}

func (d *SessionDriver) AnnotatedScreenshot(ctx context.Context, path string, elements []Element) error {
	if err := d.requireMainFrame(ctx, "screenshots"); err != nil {
		return err
	}
	var cleanup []string
	if err := d.eval(ctx, buildAnnotationScript(elements), &cleanup); err != nil {
		return err
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = d.eval(cleanupCtx, cleanupScript(cleanup), nil)
	}()
	body, err := d.CaptureScreenshot(ctx)
	if err != nil {
		return err
	}
	return writeScreenshot(path, body)
}

func (d *SessionDriver) Close(ctx context.Context) error {
	if d.extra != nil {
		_ = d.extra.close()
	}
	return d.sess.close()
}

func (d *SessionDriver) EvalString(ctx context.Context, expression string) (string, error) {
	var out string
	if err := d.eval(ctx, expression, &out); err != nil {
		return "", err
	}
	return out, nil
}

func (d *SessionDriver) GetCookies(ctx context.Context) ([]*network.Cookie, error) {
	return network.GetCookies().Do(d.ctx(ctx))
}

func (d *SessionDriver) SetCookies(ctx context.Context, cookieParams []*network.CookieParam) error {
	if len(cookieParams) == 0 {
		return nil
	}
	var failures []error
	for i := 0; i < len(cookieParams); i += 50 {
		end := i + 50
		if end > len(cookieParams) {
			end = len(cookieParams)
		}
		if err := network.SetCookies(cookieParams[i:end]).Do(d.ctx(ctx)); err != nil {
			failures = append(failures, fmt.Errorf("failed to inject cookie batch %d-%d: %w", i, end, err))
		}
	}
	return errors.Join(failures...)
}
