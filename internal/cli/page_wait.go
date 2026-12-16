package cli

import (
	"context"
	"strconv"

	"github.com/izzzzzi/agent-aget/internal/page"
	"github.com/spf13/cobra"
)

func newPageWaitCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	var text string
	var url string
	var load string
	var appear string
	cmd := &cobra.Command{
		Use:   "wait",
		Short: "Wait for a page condition",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if countNonEmpty(selector, ref, text, url, load, appear) != 1 {
				return writeInvalidArgs(cmd, "exactly one wait condition required")
			}
			if load != "" && load != "ready" {
				return writeInvalidArgs(cmd, "unsupported load state "+strconv.Quote(load)+": use ready")
			}
			if selector != "" && ref != "" {
				return writeInvalidArgs(cmd, "selector and ref are mutually exclusive")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			ctx, cancel := pageOperationContext()
			defer cancel()

			svc, err := pageServiceForRecord(ctx, record, ref != "" || appear != "")
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), map[string]any{"sid": sid})
			}
			defer svc.Close(context.Background())

			if appear != "" {
				err = svc.WaitAppearTarget(ctx, page.ActionTarget{SID: sid, Selector: appear})
			} else {
				err = svc.Wait(ctx, page.WaitOptions{Target: page.ActionTarget{SID: sid, Selector: selector, Ref: ref}, Text: text, URL: url, Load: load})
			}
			if err != nil {
				if actionErrorCode(err) != "" {
					return writePageActionError(cmd, record, selector, ref, err)
				}
				return writeError(cmd, "page_wait_timeout", err.Error(), map[string]any{"sid": sid})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	cmd.Flags().StringVar(&text, "text", "", "text to wait for")
	cmd.Flags().StringVar(&url, "url", "", "URL substring; leading and trailing * are ignored")
	cmd.Flags().StringVar(&load, "load", "", "document readiness (use ready)")
	cmd.Flags().StringVar(&appear, "appear", "", "css selector to wait for element to appear in DOM")
	configureAgentHelp(cmd)
	return cmd
}

func newPageIsCommand() *cobra.Command {
	var sid string
	var selector string
	var ref string
	cmd := &cobra.Command{
		Use:   "is PROP",
		Short: "Check element state: visible, hidden, enabled, disabled, checked, editable, focused",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return writeInvalidArgs(cmd, "exactly one property is required")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			prop := args[0]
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
			result, err := svc.Is(ctx, target, prop)
			if err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "prop": prop, "value": result})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&selector, "selector", "", "css selector")
	cmd.Flags().StringVar(&ref, "ref", "", "snapshot ref")
	configureAgentHelp(cmd)
	return cmd
}
