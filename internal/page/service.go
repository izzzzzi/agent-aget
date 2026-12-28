package page

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/izzzzzi/agent-aget/internal/cdp"
	"github.com/izzzzzi/agent-aget/internal/clean"
	"github.com/izzzzzi/agent-aget/internal/policy"
	"github.com/izzzzzi/agent-aget/internal/snapshot"
)

var (
	ErrTargetRequired = errors.New("target selector or ref required")
	ErrRefNotFound    = snapshot.ErrRefNotFound
)

type RefResolver interface {
	Save(record snapshot.Record) error
	Load(sid string) (snapshot.Record, error)
}

type Service struct {
	driver    cdp.Driver
	resolver  RefResolver
	policy    *policy.Policy
	confirmed bool
	targetID  string
	frameID   string
}

type ReadOptions struct {
	Limit int
	Clean bool
}

type ReadResult struct {
	OK           bool          `json:"ok"`
	URL          string        `json:"url"`
	Title        string        `json:"title"`
	Text         []string      `json:"text"`
	Truncated    bool          `json:"truncated"`
	CleanEnabled bool          `json:"clean_enabled"`
	CleanDropped int           `json:"clean_dropped"`
	Links        []cdp.Element `json:"links,omitempty"`
	Buttons      []cdp.Element `json:"buttons,omitempty"`
	Inputs       []cdp.Element `json:"inputs,omitempty"`
}

type SnapshotOptions struct {
	NoLinks bool
	SID     string
	Diff    bool
}

type SnapshotResult struct {
	OmittedLinks int                  `json:"omitted_links,omitempty"`
	OK           bool                 `json:"ok"`
	SID          string               `json:"sid"`
	URL          string               `json:"url"`
	Title        string               `json:"title"`
	Elements     []cdp.Element        `json:"elements"`
	Diff         *snapshot.DiffResult `json:"diff,omitempty"`
	NextCommands []string             `json:"next_commands"`
}

type ActionTarget struct {
	SID      string
	Selector string
	Ref      string
}

type FillOptions struct {
	Target ActionTarget
	Text   string
}

type PressOptions struct {
	Key string
}

type WaitOptions struct {
	Target ActionTarget
	Text   string
	URL    string
	Load   string
}

type ScrollOptions struct {
	Direction string
	Pixels    int
}

type GetOptions struct {
	Kind   string
	Target ActionTarget
}

var (
	ErrActionDenied               = errors.New("action denied by policy")
	ErrActionRequiresConfirmation = errors.New("action requires confirmation")
)

func NewService(driver cdp.Driver) *Service {
	return &Service{driver: driver}
}

func NewServiceWithRefs(driver cdp.Driver, resolver RefResolver) *Service {
	return &Service{driver: driver, resolver: resolver}
}

// WithContext binds saved snapshots and ref actions to a target and frame.
func (s *Service) WithContext(targetID, frameID string) *Service {
	s.targetID, s.frameID = targetID, frameID
	return s
}

// WithPolicy attaches an action policy to the service.
func (s *Service) WithPolicy(p *policy.Policy) *Service {
	s.policy = p
	return s
}

// WithConfirmed marks the service as having explicit agent confirmation,
// which bypasses any RequireConfirm policy rules.
func (s *Service) WithConfirmed(confirmed bool) *Service {
	s.confirmed = confirmed
	return s
}

// WithConfirmedCopy returns a shallow copy of the service with the given
// confirmation state, leaving the receiver unchanged. Batch steps use it so
// a per-step confirm does not leak into subsequent steps.
func (s *Service) WithConfirmedCopy(confirmed bool) *Service {
	clone := *s
	clone.confirmed = confirmed
	return &clone
}

// Close releases the underlying driver connection. A nil service or driver
// is a no-op.
func (s *Service) Close(ctx context.Context) error {
	if s == nil || s.driver == nil {
		return nil
	}
	return s.driver.Close(ctx)
}

// checkPolicy evaluates the action against the policy. targetURL is the URL
// the action applies to when known (for example the navigate destination);
// otherwise the current page URL is fetched lazily, and only when the policy
// has URL-pattern rules.
func (s *Service) checkPolicy(ctx context.Context, action, targetURL string) error {
	if s.policy == nil || !s.policy.IsLoaded() {
		return nil
	}
	url := targetURL
	if url == "" && s.policy.HasURLPatterns() {
		current, err := s.driver.Get(ctx, cdp.GetOptions{Kind: "url"})
		if err != nil {
			return fmt.Errorf("policy url check: %w", err)
		}
		url = current
	}
	r := s.policy.CheckWithConfirm(action, url, s.confirmed)
	switch r {
	case policy.Allow:
		return nil
	case policy.Deny:
		return ErrActionDenied
	case policy.ConfirmRequired:
		return ErrActionRequiresConfirmation
	default:
		return ErrActionDenied
	}
}

func (s *Service) Read(ctx context.Context, options ReadOptions) (ReadResult, error) {
	limit := options.Limit
	if limit <= 0 {
		limit = 80
	}
	readLimit := limit
	if options.Clean {
		// Cleaning and its dropped count depend on the entire page.
		readLimit = 0
	}
	state, err := s.driver.Read(ctx, readLimit)
	if err != nil {
		return ReadResult{}, err
	}

	lines := compactLines(state.Text)

	dropped := 0
	if options.Clean {
		lines, dropped = clean.Extract(lines)
	}

	truncated := false
	if len(lines) > limit {
		lines = lines[:limit]
		truncated = true
	}

	return ReadResult{
		OK:           true,
		URL:          state.URL,
		Title:        state.Title,
		Text:         lines,
		Truncated:    truncated,
		CleanEnabled: options.Clean,
		CleanDropped: dropped,
		Links:        state.Links,
		Buttons:      state.Buttons,
		Inputs:       state.Inputs,
	}, nil
}

func (s *Service) Snapshot(ctx context.Context, options SnapshotOptions) (SnapshotResult, error) {
	state, err := s.driver.Snapshot(ctx)
	if err != nil {
		return SnapshotResult{}, err
	}

	elements := assignRefs(state.Elements)
	current := snapshotElements(elements)

	var diff *snapshot.DiffResult
	var baseline []snapshot.Element
	if s.resolver != nil {
		if options.Diff {
			prev, loadErr := s.resolver.Load(options.SID)
			if loadErr != nil && !errors.Is(loadErr, snapshot.ErrNotFound) {
				return SnapshotResult{}, loadErr
			}
			if loadErr == nil && prev.TargetID == s.targetID && prev.FrameID == s.frameID {
				baseline = prev.Elements
			}
		}
		if err := s.resolver.Save(snapshot.Record{
			SID:        options.SID,
			TargetID:   s.targetID,
			FrameID:    s.frameID,
			URL:        state.URL,
			Title:      state.Title,
			CreatedAt:  time.Now().UTC(),
			Elements:   current,
			Identities: state.Identities,
		}); err != nil {
			return SnapshotResult{}, err
		}
	}
	if options.Diff {
		d := snapshot.Diff(baseline, current)
		diff = &d
	}

	// Filter only the response. Keep the saved refs and diff baseline complete.
	total := len(elements)
	if options.NoLinks {
		elements = slices.DeleteFunc(elements, func(e cdp.Element) bool { return e.Kind == "link" || e.Kind == "a" })
	}
	return SnapshotResult{
		OmittedLinks: total - len(elements),
		OK:           true,
		SID:          options.SID,
		URL:          state.URL,
		Title:        state.Title,
		Elements:     elements,
		Diff:         diff,
		NextCommands: nextCommands(options.SID, elements),
	}, nil
}

// Find resolves a semantic locator to a unique CSS selector.
func (s *Service) Find(ctx context.Context, criteria cdp.FindCriteria) (string, error) {
	return s.driver.Find(ctx, criteria)
}

func (s *Service) Click(ctx context.Context, selector string) error {
	if err := s.checkPolicy(ctx, "click", ""); err != nil {
		return err
	}
	return s.driver.Click(ctx, selector)
}

// ResolveClickTarget checks the click policy before resolving the selector.
// The caller performs the click so downloads can attach their listeners first.
func (s *Service) ResolveClickTarget(ctx context.Context, target ActionTarget) (string, error) {
	if err := s.checkPolicy(ctx, "click", ""); err != nil {
		return "", err
	}
	return s.ResolveTarget(ctx, target)
}

func (s *Service) ClickTarget(ctx context.Context, target ActionTarget) error {
	selector, err := s.ResolveClickTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Click(ctx, selector)
}

func (s *Service) ClickForceTarget(ctx context.Context, target ActionTarget) error {
	selector, err := s.ResolveClickTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.ClickForce(ctx, selector)
}

func (s *Service) WaitAppearTarget(ctx context.Context, target ActionTarget) error {
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.WaitAppear(ctx, selector)
}

func (s *Service) Type(ctx context.Context, selector, text string) error {
	if err := s.checkPolicy(ctx, "type", ""); err != nil {
		return err
	}
	return s.driver.Type(ctx, selector, text)
}

func (s *Service) TypeTarget(ctx context.Context, target ActionTarget, text string) error {
	if err := s.checkPolicy(ctx, "type", ""); err != nil {
		return err
	}
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Type(ctx, selector, text)
}

func (s *Service) Fill(ctx context.Context, options FillOptions) error {
	if err := s.checkPolicy(ctx, "fill", ""); err != nil {
		return err
	}
	selector, err := s.ResolveTarget(ctx, options.Target)
	if err != nil {
		return err
	}
	return s.driver.Fill(ctx, selector, options.Text)
}

func (s *Service) Select(ctx context.Context, target ActionTarget, value string) error {
	if err := s.checkPolicy(ctx, "select", ""); err != nil {
		return err
	}
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Select(ctx, selector, value)
}

func (s *Service) Is(ctx context.Context, target ActionTarget, prop string) (bool, error) {
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return false, err
	}
	return s.driver.Is(ctx, selector, prop)
}

func (s *Service) Eval(ctx context.Context, expression string) (string, error) {
	if err := s.checkPolicy(ctx, "js", ""); err != nil {
		return "", err
	}
	return s.driver.Eval(ctx, expression)
}

func (s *Service) Check(ctx context.Context, target ActionTarget) error {
	if err := s.checkPolicy(ctx, "check", ""); err != nil {
		return err
	}
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Check(ctx, selector)
}

func (s *Service) Uncheck(ctx context.Context, target ActionTarget) error {
	if err := s.checkPolicy(ctx, "uncheck", ""); err != nil {
		return err
	}
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Uncheck(ctx, selector)
}

func (s *Service) Hover(ctx context.Context, target ActionTarget) error {
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Hover(ctx, selector)
}

func (s *Service) Focus(ctx context.Context, target ActionTarget) error {
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Focus(ctx, selector)
}

func (s *Service) Upload(ctx context.Context, target ActionTarget, files []string) error {
	if err := s.checkPolicy(ctx, "upload", ""); err != nil {
		return err
	}
	selector, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	return s.driver.Upload(ctx, selector, files)
}

func (s *Service) DialogAccept(ctx context.Context, promptText string) error {
	return s.driver.DialogAccept(ctx, promptText)
}

func (s *Service) DialogDismiss(ctx context.Context) error {
	return s.driver.DialogDismiss(ctx)
}

func (s *Service) Press(ctx context.Context, options PressOptions) error {
	if err := s.checkPolicy(ctx, "press", ""); err != nil {
		return err
	}
	return s.driver.Press(ctx, options.Key)
}

func (s *Service) Navigate(ctx context.Context, url string, waitReady bool) error {
	if err := s.checkPolicy(ctx, "navigate", url); err != nil {
		return err
	}
	return s.driver.Navigate(ctx, url, waitReady)
}

func (s *Service) Reload(ctx context.Context, hard bool) error {
	if err := s.checkPolicy(ctx, "reload", ""); err != nil {
		return err
	}
	return s.driver.Reload(ctx, hard)
}

func (s *Service) Wait(ctx context.Context, options WaitOptions) error {
	selector, err := s.resolveOptionalTarget(ctx, options.Target)
	if err != nil {
		return err
	}
	return s.driver.Wait(ctx, cdp.WaitOptions{
		Selector: selector,
		Text:     options.Text,
		URL:      options.URL,
		Load:     options.Load,
	})
}

func (s *Service) Scroll(ctx context.Context, options ScrollOptions) error {
	return s.driver.Scroll(ctx, options.Direction, options.Pixels)
}

func (s *Service) Get(ctx context.Context, options GetOptions) (string, error) {
	selector, err := s.getSelector(ctx, options)
	if err != nil {
		return "", err
	}
	return s.driver.Get(ctx, cdp.GetOptions{Kind: options.Kind, Selector: selector})
}

func (s *Service) Screenshot(ctx context.Context, path string) error {
	return s.driver.Screenshot(ctx, path)
}

// ScreenshotAnnotated captures a screenshot with numbered markers for each
// element from the last snapshot, then removes the markers.
func (s *Service) ScreenshotAnnotated(ctx context.Context, path string, elements []cdp.Element) error {
	return s.driver.AnnotatedScreenshot(ctx, path, elements)
}

func (s *Service) getSelector(ctx context.Context, options GetOptions) (string, error) {
	switch options.Kind {
	case "url", "title":
		return "", nil
	case "text", "html", "value":
		return s.ResolveTarget(ctx, options.Target)
	default:
		selector, err := s.resolveOptionalTarget(ctx, options.Target)
		if err != nil {
			return "", err
		}
		return selector, nil
	}
}

func (s *Service) ResolveTarget(ctx context.Context, target ActionTarget) (string, error) {
	selector, err := s.resolveOptionalTarget(ctx, target)
	if err != nil {
		return "", err
	}
	if selector == "" {
		return "", ErrTargetRequired
	}
	return selector, nil
}

func (s *Service) resolveOptionalTarget(ctx context.Context, target ActionTarget) (string, error) {
	if target.Selector != "" {
		return target.Selector, nil
	}
	if target.Ref == "" {
		return "", nil
	}
	if s.resolver == nil {
		return "", ErrRefNotFound
	}
	record, loadErr := s.resolver.Load(target.SID)
	if loadErr != nil {
		return "", loadErr
	}
	if record.TargetID != s.targetID || record.FrameID != s.frameID {
		return "", snapshot.ErrContextMismatch
	}
	for i, element := range record.Elements {
		if element.Ref == target.Ref {
			var id string
			if i < len(record.Identities) {
				id = record.Identities[i]
			}
			valid, err := s.driver.MatchesRef(ctx, element.Selector, id)
			if err != nil {
				return "", err
			}
			if !valid {
				return "", snapshot.ErrStale
			}
			return element.Selector, nil
		}
	}
	return "", ErrRefNotFound
}

func compactLines(text string) []string {
	raw := strings.Split(text, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

func assignRefs(elements []cdp.Element) []cdp.Element {
	out := make([]cdp.Element, 0, len(elements))
	elementCount := 0
	inputCount := 0
	for _, element := range elements {
		if isInputKind(element.Kind) {
			inputCount++
			element.Ref = "@i" + strconv.Itoa(inputCount)
		} else {
			elementCount++
			element.Ref = "@e" + strconv.Itoa(elementCount)
		}
		out = append(out, element)
	}
	return out
}

func isInputKind(kind string) bool {
	switch strings.ToLower(kind) {
	case "input", "textarea", "select":
		return true
	default:
		return false
	}
}

func snapshotElements(elements []cdp.Element) []snapshot.Element {
	out := make([]snapshot.Element, 0, len(elements))
	for _, element := range elements {
		out = append(out, snapshot.Element{
			Ref:      element.Ref,
			Kind:     element.Kind,
			Text:     element.Text,
			Selector: element.Selector,
			Href:     element.Href,
			Type:     element.Type,
			Name:     element.Name,
			Visible:  element.Visible,
			Enabled:  element.Enabled,
		})
	}
	return out
}

func nextCommands(sid string, elements []cdp.Element) []string {
	commands := []string{
		"aget page get -s " + sid + " url",
		"aget page get -s " + sid + " title",
	}
	// One example per action keeps long lists from crowding out the refs.
	seen := map[string]bool{}
	for _, element := range elements {
		if !element.Visible || !element.Enabled || element.Selector == "" {
			continue
		}
		action, suffix := "click", ""
		switch element.Kind {
		case "select":
			action, suffix = "select", " --value VALUE"
		case "input", "textarea":
			switch strings.ToLower(element.Type) {
			case "checkbox", "radio":
				action = "check"
			case "file":
				action, suffix = "upload", " --file PATH"
			case "button", "submit", "reset", "image":
			case "hidden":
				continue
			default:
				action, suffix = "fill", " --text TEXT"
			}
		}
		if !seen[action] {
			seen[action] = true
			commands = append(commands, "aget page "+action+" -s "+sid+" --ref "+element.Ref+suffix)
		}
	}
	return commands
}
