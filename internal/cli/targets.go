package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/izzzzzi/agent-aget/internal/cdp"
	sessionstore "github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
)

func addContextFlags(cmd *cobra.Command) {
	cmd.PersistentFlags().String("tab", "", "explicit page target ID for this command; does not change shared selection")
	cmd.PersistentFlags().String("frame", "", "explicit frame ID for this command, or main for the top document")
}

func contextOverrides(cmd *cobra.Command, record sessionstore.Record) sessionstore.Record {
	if flag := cmd.Flags().Lookup("tab"); flag != nil && flag.Value.String() != "" {
		record.TargetID = flag.Value.String()
		record.FrameID = ""
	}
	if flag := cmd.Flags().Lookup("frame"); flag != nil && flag.Value.String() != "" {
		record.FrameID = flag.Value.String()
		if record.FrameID == "main" {
			record.FrameID = ""
		}
	}
	return record
}

var pageDriver = func(ctx context.Context, record sessionstore.Record) (cdp.Driver, error) {
	if record.TargetID == "" {
		return nil, fmt.Errorf("legacy session has no pinned target; select one using tab list/use before page or batch actions")
	}
	driver, err := cdp.NewSessionDriverForContext(ctx, record.DebugURL, record.TargetID, record.FrameID)
	if err != nil {
		return nil, err
	}
	// Device emulation does not survive page-target session churn, so sessions
	// opened with --device re-apply their overrides on every connection. This
	// also covers tabs created after the initial open.
	if record.Device != "" {
		preset, ok := devicePresets[record.Device]
		if !ok {
			_ = driver.Close(context.Background())
			return nil, fmt.Errorf("session uses unknown device preset %q", record.Device)
		}
		if err := driver.ApplyDeviceEmulation(ctx, preset.Width, preset.Height, preset.Scale, preset.UserAgent, preset.Touch, preset.mobile()); err != nil {
			_ = driver.Close(context.Background())
			return nil, fmt.Errorf("apply device emulation: %w", err)
		}
	}
	return driver, nil
}

func selectedTarget(ctx context.Context, record sessionstore.Record) (cdp.Target, error) {
	targets, err := cdp.ListTargets(ctx, record.DebugURL)
	if err != nil {
		return cdp.Target{}, err
	}
	var pages []cdp.Target
	for _, target := range targets {
		if target.Type != "page" {
			continue
		}
		pages = append(pages, target)
		if record.TargetID != "" && target.ID == record.TargetID {
			return target, nil
		}
	}
	if record.TargetID != "" {
		return cdp.Target{}, fmt.Errorf("selected page target %s no longer exists; use tab list/use", record.TargetID)
	}
	if len(pages) != 1 {
		return cdp.Target{}, fmt.Errorf("legacy session has no pinned target; select one using tab list/use")
	}
	return pages[0], nil
}

func saveSelection(cmd *cobra.Command, record sessionstore.Record) error {
	record.UpdatedAt = time.Now().UTC()
	if err := sessionstore.NewRegistry(state.SessionsDir()).Save(record); err != nil {
		return writeError(cmd, "session_save_failed", err.Error(), map[string]any{"sid": record.SID})
	}
	return writeJSON(cmd, map[string]any{"ok": true, "sid": record.SID, "target_id": record.TargetID, "frame_id": record.FrameID})
}

func newTabCommand() *cobra.Command {
	group := &cobra.Command{Use: "tab", Short: "Manage page targets within a managed session", Args: noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return writeInvalidArgs(cmd, "tab subcommand required") }}
	configureAgentHelp(group)
	for _, action := range []string{"list", "new", "use", "close"} {
		action := action
		var sid, id, url string
		cmd := &cobra.Command{Use: action, Short: action + " a session page target", Args: noPositionalArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				record, err := lookupSession(cmd, sid)
				if err != nil {
					return err
				}
				ctx, cancel := pageOperationContext()
				defer cancel()
				switch action {
				case "list":
					targets, err := cdp.ListTargets(ctx, record.DebugURL)
					if err != nil {
						return writeError(cmd, "target_list_failed", err.Error(), nil)
					}
					pages := make([]cdp.Target, 0, len(targets))
					for _, target := range targets {
						if target.Type == "page" {
							pages = append(pages, target)
						}
					}
					return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "target_id": record.TargetID, "tabs": pages})
				case "new":
					if url == "" {
						return writeInvalidArgs(cmd, "url required")
					}
					target, err := cdp.CreateTarget(ctx, record.DebugURL, url)
					if err != nil {
						return writeError(cmd, "target_create_failed", err.Error(), nil)
					}
					return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "target": target, "selected": false})
				case "use":
					if id == "" {
						return writeInvalidArgs(cmd, "id required")
					}
					targets, err := cdp.ListTargets(ctx, record.DebugURL)
					if err != nil {
						return writeError(cmd, "target_list_failed", err.Error(), nil)
					}
					for _, target := range targets {
						if target.Type == "page" && target.ID == id {
							record.TargetID, record.FrameID, record.URL, record.Title = id, "", target.URL, target.Title
							return saveSelection(cmd, record)
						}
					}
					return writeError(cmd, "target_not_found", "requested page target not found", map[string]any{"target_id": id})
				case "close":
					if id == "" {
						id = record.TargetID
					}
					if id == "" {
						return writeInvalidArgs(cmd, "id required for legacy session")
					}
					if err := cdp.CloseTarget(ctx, record.DebugURL, id); err != nil {
						return writeError(cmd, "target_close_failed", err.Error(), nil)
					}
					// Keep a closed selection pinned: later actions fail rather than switch.
					return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "closed_target_id": id})
				}
				return nil
			}}
		cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
		if action == "use" || action == "close" {
			cmd.Flags().StringVar(&id, "id", "", "exact page target ID from tab list")
		}
		if action == "new" {
			cmd.Flags().StringVar(&url, "url", "", "URL to open in a new unselected tab")
		}
		configureAgentHelp(cmd)
		group.AddCommand(cmd)
	}
	return group
}

func newFrameCommand() *cobra.Command {
	group := &cobra.Command{Use: "frame", Short: "Select an explicit frame within the current page target", Args: noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeInvalidArgs(cmd, "frame subcommand required")
		}}
	configureAgentHelp(group)
	for _, action := range []string{"list", "use", "clear"} {
		action := action
		var sid, id string
		cmd := &cobra.Command{Use: action, Short: action + " session frame context", Args: noPositionalArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				record, err := lookupSession(cmd, sid)
				if err != nil {
					return err
				}
				if action == "clear" {
					record.FrameID = ""
					return saveSelection(cmd, record)
				}
				ctx, cancel := pageOperationContext()
				defer cancel()
				target, err := selectedTarget(ctx, record)
				if err != nil {
					return writeError(cmd, "target_not_found", err.Error(), nil)
				}
				driver, err := cdp.NewSessionDriverForContext(ctx, record.DebugURL, target.ID, "")
				if err != nil {
					return writeError(cmd, "frame_list_failed", err.Error(), nil)
				}
				defer driver.Close(context.Background())
				frames, err := driver.Frames(ctx)
				if err != nil {
					return writeError(cmd, "frame_list_failed", err.Error(), nil)
				}
				if action == "list" {
					return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "target_id": target.ID, "frame_id": record.FrameID, "frames": frames})
				}
				if id == "" {
					return writeInvalidArgs(cmd, "id required")
				}
				for _, frame := range frames {
					if frame.ID == id {
						record.TargetID, record.FrameID = target.ID, id
						if frame.ParentID == "" {
							record.FrameID = ""
						}
						return saveSelection(cmd, record)
					}
				}
				return writeError(cmd, "frame_not_found", "requested frame not found", map[string]any{"frame_id": id})
			}}
		cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
		if action == "use" {
			cmd.Flags().StringVar(&id, "id", "", "exact frame ID from frame list")
		}
		configureAgentHelp(cmd)
		group.AddCommand(cmd)
	}
	return group
}

func contextCommands(commands []string, record sessionstore.Record) []string {
	if record.TargetID == "" {
		return commands
	}
	frame := record.FrameID
	if frame == "" {
		frame = "main"
	}
	for i, command := range commands {
		if !strings.HasPrefix(command, "aget page ") && !strings.HasPrefix(command, "aget batch ") {
			continue
		}
		commands[i] = strings.Replace(command, " -s "+record.SID, " -s "+record.SID+" --tab "+record.TargetID+" --frame "+frame, 1)
	}
	return commands
}

func contextCommandMap(commands map[string]string, record sessionstore.Record) map[string]string {
	for name, command := range commands {
		commands[name] = contextCommands([]string{command}, record)[0]
	}
	return commands
}
