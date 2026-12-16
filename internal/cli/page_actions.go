package cli

import (
	"context"
	"strings"

	"github.com/izzzzzi/agent-aget/internal/page"
	"github.com/spf13/cobra"
)

func newPageClickCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	var force bool
	var clickConfirm bool
	cmd := &cobra.Command{
		Use:   "click",
		Short: "Click an element on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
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
			svc = svc.WithConfirmed(clickConfirm)
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			var clickErr error
			if force {
				clickErr = svc.ClickForceTarget(ctx, target)
			} else {
				clickErr = svc.ClickTarget(ctx, target)
			}
			if clickErr != nil {
				return writePageActionError(cmd, record, selector, ref, clickErr)
			}

			payload := map[string]any{"ok": true, "sid": sid}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			if force {
				payload["force"] = true
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	cmd.Flags().BoolVar(&force, "force", false, "click once; use a synthetic target event if occluded")
	cmd.Flags().BoolVar(&clickConfirm, "confirm", false, "override RequireConfirm policy rules")
	configureAgentHelp(cmd)
	return cmd
}

func newPageTypeCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	var text string
	cmd := &cobra.Command{
		Use:   "type",
		Short: "Type text into an element on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
			}
			if !cmd.Flags().Changed("text") {
				return writeInvalidArgs(cmd, "text required")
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
			svc = applyConfirmFlag(cmd, svc)
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.TypeTarget(ctx, target, text); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}

			payload := map[string]any{"ok": true, "sid": sid, "text_len": len(text)}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	cmd.Flags().StringVar(&text, "text", "", "text to type")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageFillCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	var text string
	cmd := &cobra.Command{
		Use:   "fill",
		Short: "Clear and fill an element on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
			}
			if !cmd.Flags().Changed("text") {
				return writeInvalidArgs(cmd, "text required")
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
			svc = applyConfirmFlag(cmd, svc)
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.Fill(ctx, page.FillOptions{Target: target, Text: text}); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}
			payload := map[string]any{"ok": true, "sid": sid, "text_len": len(text)}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	cmd.Flags().StringVar(&text, "text", "", "text to fill")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageSelectCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	var value string
	cmd := &cobra.Command{
		Use:   "select",
		Short: "Select an option in a dropdown on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
			}
			if value == "" {
				return writeInvalidArgs(cmd, "value required")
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
			svc = applyConfirmFlag(cmd, svc)
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.Select(ctx, target, value); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}

			payload := map[string]any{"ok": true, "sid": sid}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	cmd.Flags().StringVar(&value, "value", "", "option value or visible text")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPagePressCommand() *cobra.Command {
	var sid string
	var key string
	cmd := &cobra.Command{
		Use:   "press",
		Short: "Press a key on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if key == "" {
				return writeInvalidArgs(cmd, "key required")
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
			if err := svc.Press(ctx, page.PressOptions{Key: key}); err != nil {
				return writeError(cmd, "page_action_failed", err.Error(), map[string]any{"sid": sid, "key": key})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "key": key})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&key, "key", "", "key to press")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageNavigateCommand() *cobra.Command {
	var sid, url string
	cmd := &cobra.Command{
		Use:   "navigate",
		Short: "Navigate the current page to a URL",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if url == "" {
				return writeInvalidArgs(cmd, "url required")
			}
			if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
				return writeInvalidArgs(cmd, "url must be http:// or https://")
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
			svc = applyConfirmFlag(cmd, svc)
			if err := svc.Navigate(ctx, url, true); err != nil {
				return writeError(cmd, "page_navigate_failed", err.Error(), map[string]any{"sid": sid, "url": url})
			}
			return writeJSON(cmd, map[string]any{
				"ok":  true,
				"sid": sid,
				"url": url,
				"next_commands": contextCommandMap(map[string]string{
					"snapshot": "aget page snapshot -s " + sid,
					"read":     "aget page read -s " + sid + " --limit 80",
				}, record),
			})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&url, "url", "", "target URL to navigate to")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageReloadCommand() *cobra.Command {
	var sid string
	var hard bool
	cmd := &cobra.Command{
		Use:   "reload",
		Short: "Reload the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			svc = applyConfirmFlag(cmd, svc)
			if err := svc.Reload(ctx, hard); err != nil {
				return writeError(cmd, "page_reload_failed", err.Error(), map[string]any{"sid": sid, "hard": hard})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "hard": hard})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().BoolVar(&hard, "hard", false, "hard reload with cache bypass")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageCheckCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check a checkbox or radio button on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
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
			svc = applyConfirmFlag(cmd, svc)
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.Check(ctx, target); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}

			payload := map[string]any{"ok": true, "sid": sid}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageUncheckCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	cmd := &cobra.Command{
		Use:   "uncheck",
		Short: "Uncheck a checkbox on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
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
			svc = applyConfirmFlag(cmd, svc)
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.Uncheck(ctx, target); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}

			payload := map[string]any{"ok": true, "sid": sid}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageHoverCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	cmd := &cobra.Command{
		Use:   "hover",
		Short: "Hover over an element on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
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
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.Hover(ctx, target); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}

			payload := map[string]any{"ok": true, "sid": sid}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	configureAgentHelp(cmd)
	return cmd
}

func newPageFocusCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	cmd := &cobra.Command{
		Use:   "focus",
		Short: "Focus an element on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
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
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.Focus(ctx, target); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}

			payload := map[string]any{"ok": true, "sid": sid}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	configureAgentHelp(cmd)
	return cmd
}

func newPageUploadCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	var filePath string
	cmd := &cobra.Command{
		Use:   "upload",
		Short: "Upload files to a file input on the current page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
			}
			if filePath == "" {
				return writeInvalidArgs(cmd, "file required")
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
			svc = applyConfirmFlag(cmd, svc)
			target := page.ActionTarget{SID: sid, Selector: selector, Ref: ref}
			if err := svc.Upload(ctx, target, []string{filePath}); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}

			payload := map[string]any{"ok": true, "sid": sid}
			if selector != "" {
				payload["selector"] = selector
			}
			if ref != "" {
				payload["ref"] = ref
			}
			return writeJSON(cmd, payload)
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	cmd.Flags().StringVar(&filePath, "file", "", "path to file")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	return cmd
}

func newPageDialogAcceptCommand() *cobra.Command {
	var sid string
	var text string
	cmd := &cobra.Command{
		Use:   "dialog-accept",
		Short: "Auto-accept the next browser dialog (alert/confirm/prompt)",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			if err := svc.DialogAccept(ctx, text); err != nil {
				return writeError(cmd, "page_action_failed", err.Error(), map[string]any{"sid": sid})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&text, "text", "", "prompt response text")
	configureAgentHelp(cmd)
	return cmd
}

func newPageDialogDismissCommand() *cobra.Command {
	var sid string
	cmd := &cobra.Command{
		Use:   "dialog-dismiss",
		Short: "Auto-dismiss the next browser dialog (alert/confirm/prompt)",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			if err := svc.DialogDismiss(ctx); err != nil {
				return writeError(cmd, "page_action_failed", err.Error(), map[string]any{"sid": sid})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	configureAgentHelp(cmd)
	return cmd
}
