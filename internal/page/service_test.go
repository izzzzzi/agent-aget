package page

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/izzzzzi/agent-aget/internal/cdp"
	"github.com/izzzzzi/agent-aget/internal/policy"
	"github.com/izzzzzi/agent-aget/internal/snapshot"
)

func TestClickTargetsEnforcePolicy(t *testing.T) {
	for _, force := range []bool{false, true} {
		for _, tc := range []struct {
			name, rule string
			confirmed  bool
			want       error
		}{
			{"deny", `{"action":"click"}`, false, ErrActionDenied},
			{"deny confirmed", `{"action":"click"}`, true, ErrActionDenied},
			{"requires confirmation", `{"action":"click","require_confirm":true}`, false, ErrActionRequiresConfirmation},
			{"confirmed", `{"action":"click","require_confirm":true}`, true, nil},
			{"allowed", `{"action":"click","allow":true}`, false, nil},
		} {
			t.Run(fmt.Sprintf("force=%v/%s", force, tc.name), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "policy.json")
				if err := os.WriteFile(path, []byte(`{"rules":[`+tc.rule+`]}`), 0600); err != nil {
					t.Fatal(err)
				}
				p, err := policy.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				driver := &fakeDriver{state: cdp.PageState{URL: "https://example.com"}}
				svc := NewService(driver).WithPolicy(p).WithConfirmed(tc.confirmed)
				target := ActionTarget{Selector: "#submit"}
				if force {
					err = svc.ClickForceTarget(context.Background(), target)
				} else {
					err = svc.ClickTarget(context.Background(), target)
				}
				if !errors.Is(err, tc.want) {
					t.Fatalf("error = %v, want %v", err, tc.want)
				}
				if tc.want != nil && driver.clicked != "" {
					t.Fatal("denied click reached browser")
				}
				if tc.want == nil && driver.clicked != "#submit" {
					t.Fatal("allowed click did not reach target")
				}
			})
		}
	}
}

type fakeDriver struct {
	state          cdp.PageState
	snapshot       cdp.SnapshotState
	readCalls      int
	readLimit      int
	clicked        string
	typedSelector  string
	typedText      string
	filledSelector string
	filledText     string
	pressedKey     string
	scrolledDir    string
	scrolledPixels int
	waitOptions    cdp.WaitOptions
	getOptions     cdp.GetOptions
	getResult      string
	screenshotPath string
	findCriteria   cdp.FindCriteria
	findSelector   string
	findErr        error
	closed         bool
}

func (f *fakeDriver) Read(ctx context.Context, lineLimit int) (cdp.PageState, error) {
	f.readCalls++
	f.readLimit = lineLimit
	return f.state, nil
}

func (f *fakeDriver) Snapshot(ctx context.Context) (cdp.SnapshotState, error) {
	return f.snapshot, nil
}

func (f *fakeDriver) Find(ctx context.Context, criteria cdp.FindCriteria) (string, error) {
	f.findCriteria = criteria
	return f.findSelector, f.findErr
}

func (f *fakeDriver) Click(ctx context.Context, selector string) error {
	f.clicked = selector
	return nil
}

func (f *fakeDriver) ClickForce(ctx context.Context, selector string) error {
	f.clicked = selector
	return nil
}

func (f *fakeDriver) WaitAppear(ctx context.Context, selector string) error {
	f.waitOptions = cdp.WaitOptions{Selector: selector}
	return nil
}

func (f *fakeDriver) Type(ctx context.Context, selector, text string) error {
	f.typedSelector = selector
	f.typedText = text
	return nil
}

func (f *fakeDriver) Fill(ctx context.Context, selector, text string) error {
	f.filledSelector = selector
	f.filledText = text
	return nil
}

func (f *fakeDriver) Press(ctx context.Context, key string) error {
	f.pressedKey = key
	return nil
}

func (f *fakeDriver) Scroll(ctx context.Context, direction string, pixels int) error {
	f.scrolledDir = direction
	f.scrolledPixels = pixels
	return nil
}

func (f *fakeDriver) Wait(ctx context.Context, options cdp.WaitOptions) error {
	f.waitOptions = options
	return nil
}

func (f *fakeDriver) Get(ctx context.Context, options cdp.GetOptions) (string, error) {
	f.getOptions = options
	if f.getResult != "" {
		return f.getResult, nil
	}
	if options.Kind == "url" {
		return f.state.URL, nil
	}
	return "", nil
}

func (f *fakeDriver) Select(ctx context.Context, selector, value string) error { return nil }

func (f *fakeDriver) Is(ctx context.Context, selector, prop string) (bool, error) { return true, nil }

func (f *fakeDriver) Eval(ctx context.Context, expression string) (string, error) { return `"ok"`, nil }

func (f *fakeDriver) Check(ctx context.Context, selector string) error { return nil }

func (f *fakeDriver) Uncheck(ctx context.Context, selector string) error { return nil }

func (f *fakeDriver) Hover(ctx context.Context, selector string) error { return nil }

func (f *fakeDriver) Focus(ctx context.Context, selector string) error { return nil }

func (f *fakeDriver) Upload(ctx context.Context, selector string, files []string) error { return nil }

func (f *fakeDriver) Navigate(ctx context.Context, url string, waitReady bool) error { return nil }

func (f *fakeDriver) Reload(ctx context.Context, hard bool) error { return nil }

func (f *fakeDriver) DialogAccept(ctx context.Context, promptText string) error { return nil }

func (f *fakeDriver) DialogDismiss(ctx context.Context) error { return nil }

func (f *fakeDriver) Screenshot(ctx context.Context, path string) error {
	f.screenshotPath = path
	return nil
}

func (f *fakeDriver) AnnotatedScreenshot(ctx context.Context, path string, elements []cdp.Element) error {
	f.screenshotPath = path
	return nil
}

func (f *fakeDriver) Close(ctx context.Context) error {
	f.closed = true
	return nil
}

func TestReadLimitsTextLines(t *testing.T) {
	driver := &fakeDriver{
		state: cdp.PageState{
			URL:   "https://example.com",
			Title: "Example",
			Text:  "one\ntwo\nthree\nfour",
			Links: []cdp.Element{{Selector: "a:nth-of-type(1)", Text: "More", Href: "https://example.com/more"}},
		},
	}
	service := NewService(driver)
	got, err := service.Read(context.Background(), ReadOptions{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if driver.readLimit != 2 {
		t.Fatalf("driver read limit = %d, want 2", driver.readLimit)
	}
	if len(got.Text) != 2 || got.Text[0] != "one" || got.Text[1] != "two" {
		t.Fatalf("text = %#v", got.Text)
	}
	if got.Truncated != true {
		t.Fatalf("truncated = %v", got.Truncated)
	}
	if len(got.Links) != 1 || got.Links[0].Text != "More" {
		t.Fatalf("links = %#v", got.Links)
	}
	if got.CleanEnabled {
		t.Fatalf("clean must be off by default, got CleanEnabled=true")
	}
}

func TestReadCleanDropsBoilerplate(t *testing.T) {
	driver := &fakeDriver{
		state: cdp.PageState{
			URL:   "https://example.com",
			Title: "Example",
			Text:  "We use cookies to improve your experience.\nAccept all\nReal heading\nBody text.",
		},
	}
	service := NewService(driver)

	// Default (clean off): boilerplate is preserved.
	plain, err := service.Read(context.Background(), ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if driver.readLimit != 80 {
		t.Fatalf("default driver read limit = %d, want 80", driver.readLimit)
	}
	if len(plain.Text) != 4 {
		t.Fatalf("clean off: expected 4 lines, got %#v", plain.Text)
	}

	// Clean on: boilerplate dropped, content kept.
	got, err := service.Read(context.Background(), ReadOptions{Limit: 2, Clean: true})
	if err != nil {
		t.Fatal(err)
	}
	if driver.readLimit != 0 || got.Truncated {
		t.Fatalf("clean driver read limit = %d, truncated = %v", driver.readLimit, got.Truncated)
	}
	if !got.CleanEnabled {
		t.Fatalf("CleanEnabled = false, want true")
	}
	if got.CleanDropped != 2 {
		t.Fatalf("CleanDropped = %d, want 2", got.CleanDropped)
	}
	want := []string{"Real heading", "Body text."}
	if len(got.Text) != 2 || got.Text[0] != want[0] || got.Text[1] != want[1] {
		t.Fatalf("text = %#v, want %#v", got.Text, want)
	}
}

func TestClickAndTypeDelegateToDriver(t *testing.T) {
	driver := &fakeDriver{}
	service := NewService(driver)
	if err := service.Click(context.Background(), "#login"); err != nil {
		t.Fatal(err)
	}
	if err := service.Type(context.Background(), "#email", "me@example.com"); err != nil {
		t.Fatal(err)
	}
	if driver.clicked != "#login" {
		t.Fatalf("clicked = %q", driver.clicked)
	}
	if driver.typedSelector != "#email" || driver.typedText != "me@example.com" {
		t.Fatalf("typed selector/text = %q/%q", driver.typedSelector, driver.typedText)
	}
}

type fakeResolver struct {
	elements map[string]snapshot.Element
	saved    snapshot.Record
	prev     snapshot.Record
	prevErr  error
}

func (f *fakeResolver) Save(record snapshot.Record) error {
	f.saved = record
	return nil
}

func (f *fakeResolver) Load(sid string) (snapshot.Record, error) {
	if f.prevErr != nil {
		return snapshot.Record{}, f.prevErr
	}
	record := f.prev
	if record.Elements == nil {
		for ref, element := range f.elements {
			element.Ref = ref
			record.Elements = append(record.Elements, element)
		}
	}
	return record, nil
}

func TestSnapshotAssignsRefsAndNextCommands(t *testing.T) {
	driver := &fakeDriver{
		snapshot: cdp.SnapshotState{
			URL:   "https://example.com/login",
			Title: "Login",
			Elements: []cdp.Element{
				{Kind: "button", Selector: "button[type=submit]", Text: "Sign in", Visible: true, Enabled: true},
				{Kind: "input", Selector: "input[name=email]", Type: "email", Name: "email", Visible: true, Enabled: true},
				{Kind: "a", Selector: "a.help", Text: "Help", Href: "https://example.com/help", Visible: true, Enabled: true},
				{Kind: "textarea", Selector: "textarea[name=note]", Name: "note", Visible: true, Enabled: true},
			},
		},
	}
	resolver := &fakeResolver{}
	service := NewServiceWithRefs(driver, resolver)

	got, err := service.Snapshot(context.Background(), SnapshotOptions{SID: "abc12345"})
	if err != nil {
		t.Fatal(err)
	}

	if !got.OK || got.SID != "abc12345" || got.URL != "https://example.com/login" || got.Title != "Login" {
		t.Fatalf("snapshot result = %#v", got)
	}
	wantRefs := []string{"@e1", "@i1", "@e2", "@i2"}
	if len(got.Elements) != len(wantRefs) {
		t.Fatalf("elements = %#v", got.Elements)
	}
	for i, want := range wantRefs {
		if got.Elements[i].Ref != want {
			t.Fatalf("element %d ref = %q, want %q", i, got.Elements[i].Ref, want)
		}
	}
	if len(got.NextCommands) == 0 {
		t.Fatalf("next commands = %#v", got.NextCommands)
	}
	if got.NextCommands[0] != "aget page get -s abc12345 url" {
		t.Fatalf("first next command = %q", got.NextCommands[0])
	}
	if got.NextCommands[3] != "aget page fill -s abc12345 --ref @i1 --text TEXT" {
		t.Fatalf("fill next command = %q", got.NextCommands[3])
	}
	if resolver.saved.SID != "abc12345" || len(resolver.saved.Elements) != 4 {
		t.Fatalf("saved record = %#v", resolver.saved)
	}
	if resolver.saved.Elements[1].Selector != "input[name=email]" || resolver.saved.Elements[1].Ref != "@i1" {
		t.Fatalf("saved input = %#v", resolver.saved.Elements[1])
	}
}

func TestSnapshotDiffComputesDelta(t *testing.T) {
	driver := &fakeDriver{
		snapshot: cdp.SnapshotState{
			URL:   "https://example.com",
			Title: "Example",
			Elements: []cdp.Element{
				{Kind: "button", Name: "Submit", Selector: "#go", Visible: true, Enabled: true},
				{Kind: "link", Text: "About", Selector: "a#about", Visible: true, Enabled: true},
			},
		},
	}
	resolver := &fakeResolver{
		prev: snapshot.Record{
			SID: "abc12345",
			Elements: []snapshot.Element{
				// same identity as button but disabled before -> Changed
				{Kind: "button", Name: "Submit", Selector: "#go", Visible: true, Enabled: false},
				// present before, gone now -> Removed
				{Kind: "link", Text: "Home", Selector: "a#home", Visible: true, Enabled: true},
			},
		},
	}
	service := NewServiceWithRefs(driver, resolver)

	// Without --diff: no diff field.
	plain, err := service.Snapshot(context.Background(), SnapshotOptions{SID: "abc12345"})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Diff != nil {
		t.Fatalf("diff should be nil without --diff, got %#v", plain.Diff)
	}

	// With --diff: added (About), removed (Home), changed (Submit enabled).
	got, err := service.Snapshot(context.Background(), SnapshotOptions{SID: "abc12345", Diff: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Diff == nil {
		t.Fatal("expected diff, got nil")
	}
	if len(got.Diff.Added) != 1 || got.Diff.Added[0].Text != "About" {
		t.Fatalf("added = %#v", got.Diff.Added)
	}
	if len(got.Diff.Removed) != 1 || got.Diff.Removed[0].Text != "Home" {
		t.Fatalf("removed = %#v", got.Diff.Removed)
	}
	if len(got.Diff.Changed) != 1 || got.Diff.Changed[0].After.Enabled != true {
		t.Fatalf("changed = %#v", got.Diff.Changed)
	}
}

func TestClickAndFillResolveRefs(t *testing.T) {
	driver := &fakeDriver{}
	resolver := &fakeResolver{elements: map[string]snapshot.Element{
		"@e1": {Ref: "@e1", Selector: "button[type=submit]"},
		"@i1": {Ref: "@i1", Selector: "input[name=email]"},
	}}
	service := NewServiceWithRefs(driver, resolver)

	if err := service.ClickTarget(context.Background(), ActionTarget{SID: "abc12345", Ref: "@e1"}); err != nil {
		t.Fatal(err)
	}
	if err := service.Fill(context.Background(), FillOptions{
		Target: ActionTarget{SID: "abc12345", Ref: "@i1"},
		Text:   "me@example.com",
	}); err != nil {
		t.Fatal(err)
	}

	if driver.clicked != "button[type=submit]" {
		t.Fatalf("clicked = %q", driver.clicked)
	}
	if driver.filledSelector != "input[name=email]" || driver.filledText != "me@example.com" {
		t.Fatalf("filled selector/text = %q/%q", driver.filledSelector, driver.filledText)
	}
}

func TestMissingRefReturnsErrRefNotFound(t *testing.T) {
	service := NewServiceWithRefs(&fakeDriver{}, &fakeResolver{elements: map[string]snapshot.Element{}})
	err := service.ClickTarget(context.Background(), ActionTarget{SID: "abc12345", Ref: "@missing"})
	if !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("err = %v, want ErrRefNotFound", err)
	}
}

func TestWaitScrollPressAndGetDelegateToDriver(t *testing.T) {
	driver := &fakeDriver{getResult: "Ready"}
	resolver := &fakeResolver{elements: map[string]snapshot.Element{
		"@e1": {Ref: "@e1", Selector: "#status"},
	}}
	service := NewServiceWithRefs(driver, resolver)

	if err := service.Wait(context.Background(), WaitOptions{
		Target: ActionTarget{SID: "abc12345", Ref: "@e1"},
		Text:   "Ready",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.Scroll(context.Background(), ScrollOptions{Direction: "down", Pixels: 400}); err != nil {
		t.Fatal(err)
	}
	if err := service.Press(context.Background(), PressOptions{Key: "Enter"}); err != nil {
		t.Fatal(err)
	}
	value, err := service.Get(context.Background(), GetOptions{
		Kind:   "text",
		Target: ActionTarget{SID: "abc12345", Ref: "@e1"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if driver.waitOptions.Selector != "#status" || driver.waitOptions.Text != "Ready" {
		t.Fatalf("wait options = %#v", driver.waitOptions)
	}
	if driver.scrolledDir != "down" || driver.scrolledPixels != 400 {
		t.Fatalf("scroll = %q/%d", driver.scrolledDir, driver.scrolledPixels)
	}
	if driver.pressedKey != "Enter" {
		t.Fatalf("pressed = %q", driver.pressedKey)
	}
	if driver.getOptions.Kind != "text" || driver.getOptions.Selector != "#status" || value != "Ready" {
		t.Fatalf("get options/result = %#v/%q", driver.getOptions, value)
	}
}

func TestGetURLAndTitleDoNotRequireTarget(t *testing.T) {
	driver := &fakeDriver{getResult: "https://example.com"}
	service := NewServiceWithRefs(driver, &fakeResolver{})

	value, err := service.Get(context.Background(), GetOptions{Kind: "url"})
	if err != nil {
		t.Fatal(err)
	}
	if value != "https://example.com" || driver.getOptions.Kind != "url" || driver.getOptions.Selector != "" {
		t.Fatalf("get url options/result = %#v/%q", driver.getOptions, value)
	}
}

func TestGetTextRequiresTarget(t *testing.T) {
	service := NewServiceWithRefs(&fakeDriver{}, &fakeResolver{})
	_, err := service.Get(context.Background(), GetOptions{Kind: "text"})
	if !errors.Is(err, ErrTargetRequired) {
		t.Fatalf("err = %v, want ErrTargetRequired", err)
	}
}

func TestSnapshotFirstAndContextResetDelta(t *testing.T) {
	driver := &fakeDriver{snapshot: cdp.SnapshotState{Elements: []cdp.Element{{Kind: "button", Selector: "#a", Text: "A"}}}}
	for _, previous := range []snapshot.Record{{}, {TargetID: "old", FrameID: "frame", Elements: []snapshot.Element{{Kind: "button", Selector: "#old"}}}, {TargetID: "new", FrameID: "other", Elements: []snapshot.Element{{Kind: "button", Selector: "#old"}}}} {
		resolver := &fakeResolver{prev: previous}
		service := NewServiceWithRefs(driver, resolver).WithContext("new", "frame")
		got, err := service.Snapshot(context.Background(), SnapshotOptions{SID: "abc12345", Diff: true})
		if err != nil {
			t.Fatal(err)
		}
		if got.Diff == nil || len(got.Diff.Added) != 1 || len(got.Diff.Removed) != 0 {
			t.Fatalf("baseline delta: %#v", got.Diff)
		}
		if len(got.Elements) != 1 || resolver.saved.TargetID != "new" || resolver.saved.FrameID != "frame" {
			t.Fatalf("full contextual record: %#v", resolver.saved)
		}
	}
}

func TestRefsCannotCrossTargetOrFrame(t *testing.T) {
	for _, previous := range []snapshot.Record{{TargetID: "other", FrameID: "frame"}, {TargetID: "tab", FrameID: "other"}} {
		driver := &fakeDriver{}
		resolver := &fakeResolver{prev: previous, elements: map[string]snapshot.Element{"@e1": {Selector: "#a"}}}
		service := NewServiceWithRefs(driver, resolver).WithContext("tab", "frame")
		if err := service.ClickTarget(context.Background(), ActionTarget{SID: "abc12345", Ref: "@e1"}); !errors.Is(err, snapshot.ErrContextMismatch) {
			t.Fatalf("stale context accepted: %v", err)
		}
	}
}

func TestSnapshotEmptyFirstDeltaWithoutStore(t *testing.T) {
	got, err := NewService(&fakeDriver{}).Snapshot(context.Background(), SnapshotOptions{SID: "abc12345", Diff: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Diff == nil || got.Diff.Added == nil || got.Diff.Removed == nil || got.Diff.Changed == nil {
		t.Fatalf("empty baseline must serialize arrays: %#v", got.Diff)
	}
}

func TestRefUsesSameRecordAsContextValidation(t *testing.T) {
	driver := &fakeDriver{}
	resolver := &fakeResolver{prev: snapshot.Record{Elements: []snapshot.Element{{Ref: "@e1", Selector: "#validated"}}}, elements: map[string]snapshot.Element{"@e1": {Ref: "@e1", Selector: "#new-context"}}}
	if err := NewServiceWithRefs(driver, resolver).ClickTarget(context.Background(), ActionTarget{SID: "abc12345", Ref: "@e1"}); err != nil {
		t.Fatal(err)
	}
	if driver.clicked != "#validated" {
		t.Fatalf("ref resolved from a different record: %s", driver.clicked)
	}
}

func writePolicyFile(t *testing.T, rules string) *policy.Policy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(path, []byte(`{"rules":[`+rules+`]}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckPolicyNeverCallsRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rule    string
		wantGet bool
	}{
		{"no url pattern", `{"action":"click","allow":true}`, false},
		{"with url pattern", `{"action":"click","url_pattern":"example.com","allow":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver := &fakeDriver{state: cdp.PageState{URL: "https://example.com"}}
			svc := NewService(driver).WithPolicy(writePolicyFile(t, tc.rule))
			if err := svc.ClickTarget(context.Background(), ActionTarget{Selector: "#go"}); err != nil {
				t.Fatal(err)
			}
			if driver.readCalls != 0 {
				t.Fatalf("Read called %d times; policy checks must use Get(url)", driver.readCalls)
			}
			gotGet := driver.getOptions.Kind == "url"
			if gotGet != tc.wantGet {
				t.Fatalf("Get(url) called = %v, want %v", gotGet, tc.wantGet)
			}
		})
	}
}

func TestNavigateEvaluatesURLPatternAgainstDestination(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pattern string
		dest    string
		want    error
	}{
		{"matching destination denied", "evil.com", "https://evil.com/page", ErrActionDenied},
		{"non-matching destination allowed", "evil.com", "https://good.com/page", nil},
		{"current url irrelevant", "example.com", "https://other.com/page", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := `{"action":"navigate","url_pattern":"` + tc.pattern + `"}`
			if tc.want == nil {
				rule = `{"action":"navigate","url_pattern":"` + tc.pattern + `"},{"action":"navigate","allow":true}`
			}
			driver := &fakeDriver{state: cdp.PageState{URL: "https://example.com"}}
			svc := NewService(driver).WithPolicy(writePolicyFile(t, rule))
			err := svc.Navigate(context.Background(), tc.dest, true)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if driver.readCalls != 0 {
				t.Fatal("navigate policy check must not read the page")
			}
		})
	}
}

func TestTypeEnforcesPolicy(t *testing.T) {
	driver := &fakeDriver{state: cdp.PageState{URL: "https://example.com"}}
	svc := NewService(driver).WithPolicy(writePolicyFile(t, `{"action":"type"}`))
	if err := svc.Type(context.Background(), "#field", "text"); !errors.Is(err, ErrActionDenied) {
		t.Fatalf("err = %v, want ErrActionDenied", err)
	}
	if driver.typedSelector != "" {
		t.Fatal("denied type reached browser")
	}

	allowed := NewService(driver).WithPolicy(writePolicyFile(t, `{"action":"type","allow":true}`))
	if err := allowed.Type(context.Background(), "#field", "text"); err != nil {
		t.Fatal(err)
	}
	if driver.typedSelector != "#field" || driver.typedText != "text" {
		t.Fatalf("typed = %q/%q", driver.typedSelector, driver.typedText)
	}
}

func TestCloseClosesUnderlyingDriver(t *testing.T) {
	driver := &fakeDriver{}
	svc := NewService(driver)
	if err := svc.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !driver.closed {
		t.Fatal("driver was not closed")
	}

	var nilSvc *Service
	if err := nilSvc.Close(context.Background()); err != nil {
		t.Fatalf("nil service close = %v, want nil", err)
	}
	if err := (&Service{}).Close(context.Background()); err != nil {
		t.Fatalf("nil driver close = %v, want nil", err)
	}
}

func (*fakeDriver) MatchesRef(context.Context, string, string) (bool, error) { return true, nil }
