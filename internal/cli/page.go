package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/izzzzzi/agent-aget/internal/cdp"
	"github.com/izzzzzi/agent-aget/internal/page"
	"github.com/izzzzzi/agent-aget/internal/policy"
	sessionstore "github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/snapshot"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
)

var pageCommandTimeout = 30 * time.Second

func newPageCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "page",
		Short: "Inspect and control the active page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeInvalidArgs(cmd, "page subcommand required")
		},
	}
	configureAgentHelp(cmd)
	addContextFlags(cmd)
	cmd.AddCommand(
		newPageReadCommand(),
		newPageSnapshotCommand(),
		newPageFindCommand(),
		newPageClickCommand(),
		newPageTypeCommand(),
		newPageFillCommand(),
		newPageSelectCommand(),
		newPagePressCommand(),
		newPageWaitCommand(),
		newPageScrollCommand(),
		newPageGetCommand(),
		newPageScreenshotCommand(),
		newPageIsCommand(),
		newPageJSCommand(),
		newPageCheckCommand(),
		newPageUncheckCommand(),
		newPageHoverCommand(),
		newPageFocusCommand(),
		newPageUploadCommand(),
		newPageDialogAcceptCommand(),
		newPageDialogDismissCommand(),
		newPageNetworkCommand(),
		newPageNavigateCommand(),
		newPageReloadCommand(),
		newPDFCommand(), newDownloadCommand(), newConsoleCommand(),
	)
	return cmd
}

func newPageReadCommand() *cobra.Command {
	var sid string
	var limit int
	var cleanFlag bool
	var noCleanFlag bool
	cmd := &cobra.Command{
		Use:   "read",
		Short: "Read the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			ctx, cancel := pageOperationContext()
			defer cancel()

			driver, err := pageDriver(ctx, record)
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), map[string]any{"sid": sid})
			}
			defer driver.Close(context.Background())

			cleanMode := resolveCleanMode(cmd, record.Clean, cleanFlag, noCleanFlag)
			result, err := page.NewService(driver).Read(ctx, page.ReadOptions{Limit: limit, Clean: cleanMode})
			if err != nil {
				return writeError(cmd, "page_read_failed", err.Error(), map[string]any{"sid": sid})
			}
			result.OK = true
			return writeJSON(cmd, result)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().IntVar(&limit, "limit", 80, "maximum number of lines")
	cmd.Flags().BoolVar(&cleanFlag, "clean", false, "trim boilerplate noise (cookie banners, nav, duplicates) from output; overrides session default")
	cmd.Flags().BoolVar(&noCleanFlag, "no-clean", false, "disable boilerplate trimming even if the session enabled it")
	configureAgentHelp(cmd)
	return cmd
}

// resolveCleanMode decides whether boilerplate trimming is active for a read.
// Precedence: explicit --no-clean > explicit --clean > AGET_CLEAN env > the
// session default captured at open time.
func resolveCleanMode(cmd *cobra.Command, sessionDefault, cleanFlag, noCleanFlag bool) bool {
	if cmd.Flags().Changed("no-clean") && noCleanFlag {
		return false
	}
	if cmd.Flags().Changed("clean") {
		return cleanFlag
	}
	if env := os.Getenv("AGET_CLEAN"); env == "1" || strings.EqualFold(env, "true") {
		return true
	}
	return sessionDefault
}

// addConfirmFlag registers the shared --confirm flag that lets agents
// explicitly override RequireConfirm policy rules for mutating actions.
func addConfirmFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("confirm", false, "override RequireConfirm policy rules")
}

// applyConfirmFlag promotes the service to confirmed when the caller passed
// --confirm. Commands without the flag leave the service unchanged.
func applyConfirmFlag(cmd *cobra.Command, svc *page.Service) *page.Service {
	if flag := cmd.Flags().Lookup("confirm"); flag != nil && flag.Value.String() == "true" {
		return svc.WithConfirmed(true)
	}
	return svc
}

func newPageSnapshotCommand() *cobra.Command {
	var sid string
	var diff bool
	var diffOnly, noLinks bool
	cmd := &cobra.Command{
		Use:   "snapshot",
		Short: "Capture an agent-friendly page snapshot",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if noLinks && (diff || diffOnly) {
				return writeInvalidArgs(cmd, "use --no-links for a form snapshot or --diff/--diff-only for changes")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			ctx, cancel := pageOperationContext()
			defer cancel()

			svc, err := pageServiceForRecord(ctx, record, true)
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), map[string]any{"sid": sid})
			}
			defer svc.Close(context.Background())
			result, err := svc.Snapshot(ctx, page.SnapshotOptions{SID: sid, Diff: diff || diffOnly, NoLinks: noLinks})
			if err != nil {
				return writeError(cmd, "page_snapshot_failed", err.Error(), map[string]any{"sid": sid})
			}
			if diffOnly {
				return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "url": result.URL, "title": result.Title, "target_id": record.TargetID, "frame_id": record.FrameID, "diff": result.Diff})
			}
			result.NextCommands = contextCommands(result.NextCommands, record)
			return writeJSON(cmd, result)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().BoolVar(&noLinks, "no-links", false, "omit links from output while saving all refs; use without diff flags")
	cmd.Flags().BoolVar(&diff, "diff", false, "include the delta (added/removed/changed elements) versus the previous snapshot of this session")
	cmd.Flags().BoolVar(&diffOnly, "diff-only", false, "return only the delta while storing the full snapshot for ref actions")
	configureAgentHelp(cmd)
	return cmd
}

func newPageScrollCommand() *cobra.Command {
	var sid string
	var direction string
	var pixels int
	cmd := &cobra.Command{
		Use:   "scroll",
		Short: "Scroll the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if direction == "" {
				return writeInvalidArgs(cmd, "direction required")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			ctx, cancel := pageOperationContext()
			defer cancel()

			svc, err := pageServiceForRecord(ctx, record, false)
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), map[string]any{"sid": sid})
			}
			defer svc.Close(context.Background())
			if err := svc.Scroll(ctx, page.ScrollOptions{Direction: direction, Pixels: pixels}); err != nil {
				return writeError(cmd, "page_action_failed", err.Error(), map[string]any{"sid": sid, "direction": direction})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "direction": direction, "pixels": pixels})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&direction, "direction", "", "scroll direction")
	cmd.Flags().IntVar(&pixels, "px", 800, "pixels to scroll")
	configureAgentHelp(cmd)
	return cmd
}

func newPageGetCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	cmd := &cobra.Command{
		Use:   "get KIND",
		Short: "Get focused page data",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return writeInvalidArgs(cmd, "exactly one get kind is required")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := args[0]
			if !validGetKind(kind) {
				return writeInvalidArgs(cmd, "unsupported get kind "+kind)
			}
			needsTarget := kind == "text" || kind == "html" || kind == "value"
			if needsTarget {
				if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
					return err
				}
			} else if selector != "" || ref != "" {
				return writeInvalidArgs(cmd, "selector/ref only valid for text, html, or value")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			ctx, cancel := pageOperationContext()
			defer cancel()

			svc, err := pageServiceForRecord(ctx, record, ref != "")
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), map[string]any{"sid": sid})
			}
			defer svc.Close(context.Background())
			value, err := svc.Get(ctx, page.GetOptions{Kind: kind, Target: page.ActionTarget{SID: sid, Selector: selector, Ref: ref}})
			if err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "kind": kind, "value": value})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	configureAgentHelp(cmd)
	return cmd
}

func newPageScreenshotCommand() *cobra.Command {
	var sid string
	var path string
	var annotate bool
	cmd := &cobra.Command{
		Use:   "screenshot",
		Short: "Capture a page screenshot",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			ctx, cancel := pageOperationContext()
			defer cancel()

			svc, err := pageServiceForRecord(ctx, record, annotate)
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), map[string]any{"sid": sid})
			}
			defer svc.Close(context.Background())

			if path == "" {
				path = filepath.Join(state.ArtifactsDir(), sid+".png")
			} else {
				resolved, err := filepath.Abs(path)
				if err != nil {
					return writeError(cmd, "page_screenshot_failed", "invalid path", map[string]any{"sid": sid})
				}
				if !isPathUnderSafeRoots(resolved, []string{os.TempDir(), "/tmp", state.ArtifactsDir(), state.SnapshotsDir()}) {
					return writeError(cmd, "page_screenshot_failed", "--path must be under /tmp or aget state directory", map[string]any{"sid": sid})
				}
				path = resolved
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return writeError(cmd, "page_screenshot_failed", err.Error(), map[string]any{"sid": sid})
			}

			if annotate {
				// Take a snapshot first to get elements with refs.
				snap, err := svc.Snapshot(ctx, page.SnapshotOptions{SID: sid})
				if err != nil {
					return writeError(cmd, "page_snapshot_failed", err.Error(), map[string]any{"sid": sid})
				}
				if err := svc.ScreenshotAnnotated(ctx, path, snap.Elements); err != nil {
					return writeError(cmd, "page_screenshot_failed", err.Error(), map[string]any{"sid": sid, "path": path})
				}
			} else {
				if err := svc.Screenshot(ctx, path); err != nil {
					return writeError(cmd, "page_screenshot_failed", err.Error(), map[string]any{"sid": sid, "path": path})
				}
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "path": path})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&path, "path", "", "artifact path")
	cmd.Flags().BoolVar(&annotate, "annotate", false, "add numbered element markers (takes a snapshot first)")
	configureAgentHelp(cmd)
	return cmd
}

func newPageJSCommand() *cobra.Command {
	var sid string
	var expr string
	var file string
	cmd := &cobra.Command{
		Use:   "js",
		Short: "Execute JavaScript on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if expr == "" && file == "" {
				return writeInvalidArgs(cmd, "expr or file required")
			}
			if expr != "" && file != "" {
				return writeInvalidArgs(cmd, "expr and file are mutually exclusive")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			ctx, cancel := pageOperationContext()
			defer cancel()

			svc, err := pageServiceForRecord(ctx, record, false)
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), map[string]any{"sid": sid})
			}
			defer svc.Close(context.Background())
			svc = applyConfirmFlag(cmd, svc)
			expression := expr
			fromFile := file != ""
			if fromFile {
				resolved, err := filepath.Abs(file)
				if err != nil {
					return writeError(cmd, "page_action_failed", "invalid file path", map[string]any{"sid": sid})
				}
				// Resolve symlinks on both sides: on macOS /tmp and the temp dir
				// are symlinked (/private/...), so lexical checks alone both
				// reject valid paths and can be bypassed.
				if canonical, err := filepath.EvalSymlinks(resolved); err == nil {
					resolved = canonical
				}
				safeRoots := []string{os.TempDir(), "/tmp", state.ArtifactsDir()}
				allowed := false
				for _, root := range safeRoots {
					if canonical, err := filepath.EvalSymlinks(root); err == nil {
						root = canonical
					}
					rel, err := filepath.Rel(root, resolved)
					if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
						allowed = true
						break
					}
				}
				if !allowed {
					return writeError(cmd, "page_action_failed", "--file path must be under /tmp or aget artifacts directory", map[string]any{"sid": sid})
				}
				data, err := os.ReadFile(resolved)
				if err != nil {
					return writeError(cmd, "page_action_failed", "cannot read file", map[string]any{"sid": sid})
				}
				expression = string(data)
			}
			result, err := svc.Eval(ctx, expression)
			if err != nil {
				msg := err.Error()
				if fromFile {
					msg = "JavaScript evaluation failed"
				}
				return writeError(cmd, "page_action_failed", msg, map[string]any{"sid": sid})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "result": result})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&expr, "expr", "", "JavaScript expression")
	cmd.Flags().StringVar(&file, "file", "", "JavaScript file to execute")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func pageOperationContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), pageCommandTimeout)
}

func pageServiceForRecord(ctx context.Context, record sessionstore.Record, withRefs bool) (*page.Service, error) {
	driver, err := pageDriver(ctx, record)
	if err != nil {
		return nil, err
	}
	var svc *page.Service
	if withRefs {
		svc = page.NewServiceWithRefs(driver, snapshot.NewStore(state.SnapshotsDir())).WithContext(record.TargetID, record.FrameID)
	} else {
		svc = page.NewService(driver)
	}
	p, err := loadPolicy()
	if err != nil {
		_ = driver.Close(context.Background())
		return nil, fmt.Errorf("policy load: %w", err)
	}
	if p != nil {
		svc = svc.WithPolicy(p)
	}
	return svc, nil
}

func validateSelectorOrRef(cmd *cobra.Command, selector, ref string) error {
	if selector == "" && ref == "" {
		return writeInvalidArgs(cmd, "selector or ref required")
	}
	if selector != "" && ref != "" {
		return writeInvalidArgs(cmd, "selector and ref are mutually exclusive")
	}
	return nil
}

func loadPolicy() (*policy.Policy, error) {
	path := os.Getenv("AGET_POLICY")
	return policy.Load(path)
}

func actionErrorCode(err error) string {
	if errors.Is(err, page.ErrActionDenied) {
		return "action_denied"
	}
	if errors.Is(err, page.ErrActionRequiresConfirmation) {
		return "action_requires_confirmation"
	}
	if errors.Is(err, snapshot.ErrStale) {
		return "ref_stale"
	}
	if errors.Is(err, snapshot.ErrContextMismatch) {
		return "ref_context_mismatch"
	}
	if errors.Is(err, snapshot.ErrRefNotFound) || errors.Is(err, snapshot.ErrNotFound) {
		return "ref_not_found"
	}
	if errors.Is(err, cdp.ErrElementOccluded) {
		return "element_occluded"
	}
	return ""
}

func writePageActionError(cmd *cobra.Command, record sessionstore.Record, selector, ref string, err error) error {
	sid := record.SID
	details := map[string]any{"sid": sid}
	if selector != "" {
		details["selector"] = selector
	}
	if ref != "" {
		details["ref"] = ref
	}
	code := actionErrorCode(err)
	switch code {
	case "ref_stale", "ref_not_found", "ref_context_mismatch":
		details["hint"] = "Verify the intended target in a fresh snapshot before acting."
		details["next_commands"] = contextCommands([]string{"aget page snapshot -s " + sid}, record)
	case "element_occluded":
		details["hint"] = "Inspect and dismiss the blocker before retrying. --force can dispatch a synthetic click."
	case "action_denied":
		details["hint"] = "Stop. The configured policy denies this action. --confirm cannot override it."
	case "action_requires_confirmation":
		details["hint"] = "Verify authorization for this specific action before using --confirm."
	case "":
		code = "page_action_failed"
	}
	return writeError(cmd, code, err.Error(), details)
}

func countNonEmpty(values ...string) int {
	count := 0
	for _, value := range values {
		if value != "" {
			count++
		}
	}
	return count
}

func isPathUnderSafeRoots(path string, roots []string) bool {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	for _, root := range roots {
		resolvedRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			resolvedRoot = root
		}
		// Try resolving symlinks on the path's parent directory
		dir := filepath.Dir(path)
		resolvedDir, err := filepath.EvalSymlinks(dir)
		if err == nil {
			path = filepath.Join(resolvedDir, filepath.Base(path))
		}
		// Clean both for comparison
		resolvedRoot = filepath.Clean(resolvedRoot) + string(filepath.Separator)
		cleanPath := filepath.Clean(path) + string(filepath.Separator)
		if strings.HasPrefix(cleanPath, resolvedRoot) {
			return true
		}
	}
	return false
}

func validGetKind(kind string) bool {
	switch kind {
	case "url", "title", "text", "html", "value":
		return true
	default:
		return false
	}
}

func lookupSession(cmd *cobra.Command, sid string) (sessionstore.Record, error) {
	if sid == "" {
		return sessionstore.Record{}, writeInvalidArgs(cmd, "session id required")
	}
	record, err := sessionstore.NewRegistry(state.SessionsDir()).Get(sid)
	if err != nil {
		if errors.Is(err, sessionstore.ErrNotFound) {
			return sessionstore.Record{}, writeError(cmd, "session_not_found", "session not found", map[string]any{"sid": sid})
		}
		return sessionstore.Record{}, writeError(cmd, "session_lookup_failed", err.Error(), map[string]any{"sid": sid})
	}
	return contextOverrides(cmd, record), nil
}
