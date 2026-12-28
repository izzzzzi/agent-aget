package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/izzzzzi/agent-aget/internal/ids"
	"github.com/izzzzzi/agent-aget/internal/network"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
)

func newPageNetworkCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "network",
		Short: "Capture and inspect HTTP requests made by the page",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeInvalidArgs(cmd, "network subcommand required: start, stop, list, get, curl")
		},
	}
	configureAgentHelp(cmd)

	cmd.AddCommand(
		newNetworkStartCommand(),
		newNetworkStopCommand(),
		newNetworkListCommand(),
		newNetworkGetCommand(),
		newNetworkCurlCommand(),
		newNetworkHARCommand(),
		newNetworkListenCommand(), // hidden, spawned by start
	)

	return cmd
}

func newNetworkStartCommand() *cobra.Command {
	var sid string
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start capturing network requests",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ids.ValidSessionID(sid) {
				return writeInvalidArgs(cmd, "invalid session id")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			if record.FrameID != "" {
				return writeError(cmd, "frame_not_supported", "network capture is tab-level; use --frame main", nil)
			}

			release, err := lockListenerTransition(sid)
			if err != nil {
				return writeError(cmd, "capture_failed", err.Error(), nil)
			}
			defer release()
			pidPath := state.NetworkPIDPath(sid)
			if _, err := os.Stat(pidPath); err == nil {
				return writeError(cmd, "capture_active", "network capture already running for this session", map[string]any{"sid": sid})
			}

			logPath := state.NetworkLogPath(sid)
			if err := os.MkdirAll(state.NetworkDir(), 0o700); err != nil {
				return writeError(cmd, "capture_failed", err.Error(), nil)
			}

			// Capture the detached listener's stderr for diagnostics.
			errLog, err := os.OpenFile(state.NetworkErrPath(sid), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if err != nil {
				return writeError(cmd, "capture_failed", "could not create listener log: "+err.Error(), nil)
			}

			defer errLog.Close()
			targetID := record.TargetID
			if targetID == "" {
				return writeError(cmd, "capture_failed", "session has no pinned target; reopen it", nil)
			}
			_ = os.Remove(state.NetworkReadyPath(sid))

			// Fork a background listener process that stays alive
			listenCmd := exec.Command(os.Args[0], "page", "network", "listen",
				"--sid", sid,
				"--store", logPath,
				"--debug-url", record.DebugURL,
				"--target-id", string(targetID),
			)
			detachListener(listenCmd)
			listenCmd.Stderr = errLog
			if err := listenCmd.Start(); err != nil {
				return writeError(cmd, "capture_failed", "could not start listener: "+err.Error(), nil)
			}

			_ = errLog.Close()
			pid := listenCmd.Process.Pid
			// Release the process — we track it via PID file
			_ = listenCmd.Process.Release()

			// Write PID file so network stop can find the listener
			if err := os.WriteFile(pidPath, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
				// Kill the child if we can't track it
				killListener(pid) //nolint:errcheck
				return writeError(cmd, "capture_failed", "could not write pid file: "+err.Error(), nil)
			}

			// Wait for the listener to enable the Network domain before returning,
			// otherwise requests fired right after start are missed.
			readyPath := state.NetworkReadyPath(sid)
			if !waitForListenerReady(readyPath, pid, 5*time.Second) {
				killListener(pid)  //nolint:errcheck
				os.Remove(pidPath) //nolint:errcheck
				return writeError(cmd, "capture_failed", "listener did not become ready in time", nil)
			}
			os.Remove(readyPath) //nolint:errcheck

			return writeJSON(cmd, map[string]any{
				"ok":    true,
				"sid":   sid,
				"pid":   pid,
				"state": "capturing",
				"path":  logPath,
			})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	configureAgentHelp(cmd)
	return cmd
}

func newNetworkListenCommand() *cobra.Command {
	var sid, storePath, debugURL, targetID string
	cmd := &cobra.Command{
		Use:    "listen",
		Short:  "Internal: run network capture listener",
		Hidden: true,
		Args:   noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ids.ValidSessionID(sid) {
				return writeInvalidArgs(cmd, "invalid session id")
			}
			store := network.NewWriter(storePath)
			if err := store.Err(); err != nil {
				return err
			}
			capturer, err := network.StartCapture(debugURL, targetID, store)
			if err != nil {
				return fmt.Errorf("capture failed: %w", err)
			}

			// Signal readiness: the Network domain is enabled and the listener is running.
			if err := os.WriteFile(state.NetworkReadyPath(sid), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
				capturer.Stop()
				return fmt.Errorf("could not write ready marker: %w", err)
			}

			// Block until SIGINT or SIGTERM
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
			defer signal.Stop(sigCh)
			select {
			case <-sigCh:
				// The stopping parent owns the transition lock and removes the PID.
				capturer.Stop()
				return store.Err()
			case err := <-capturer.Failed():
				fmt.Fprintln(os.Stderr, "aget: capture write failed")
				capturer.Stop()
				_ = removeListenerOwned(state.NetworkDir(), sid, os.Getpid())
				return err
			}
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "")
	cmd.Flags().StringVar(&storePath, "store", "", "")
	cmd.Flags().StringVar(&debugURL, "debug-url", "", "")
	cmd.Flags().StringVar(&targetID, "target-id", "", "")
	_ = cmd.MarkFlagRequired("store")
	_ = cmd.MarkFlagRequired("debug-url")
	_ = cmd.MarkFlagRequired("target-id")
	return cmd
}

func newNetworkStopCommand() *cobra.Command {
	var sid string
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop capturing network requests",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ids.ValidSessionID(sid) {
				return writeInvalidArgs(cmd, "invalid session id")
			}
			release, err := lockListenerTransition(sid)
			if err != nil {
				return writeError(cmd, "capture_failed", err.Error(), nil)
			}
			defer release()
			pidPath := state.NetworkPIDPath(sid)
			pidData, err := os.ReadFile(pidPath)
			if err != nil {
				if data, _ := os.ReadFile(state.NetworkErrPath(sid)); len(data) > 0 {
					return writeError(cmd, "capture_incomplete", "listener stopped with diagnostics", map[string]any{"sid": sid, "log": state.NetworkErrPath(sid)})
				}
				return writeError(cmd, "capture_not_active", "no active capture for this session", map[string]any{"sid": sid})
			}

			pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
			if err != nil || pid <= 0 {
				return writeError(cmd, "capture_failed", "invalid pid file", nil)
			}

			killListenerOwned(pid, sid, "network")
			_ = removeListenerOwnedLocked(state.NetworkDir(), sid, pid)
			diagnostics, _ := os.ReadFile(state.NetworkErrPath(sid))
			if len(diagnostics) > 0 {
				return writeError(cmd, "capture_incomplete", "some network data could not be captured", map[string]any{"sid": sid, "log": state.NetworkErrPath(sid)})
			}
			_ = os.Remove(state.NetworkErrPath(sid))

			store := network.Summaries(state.NetworkLogPath(sid))
			if err := store.Err(); err != nil {
				return writeError(cmd, "capture_read_failed", err.Error(), nil)
			}
			return writeJSON(cmd, map[string]any{
				"ok":       true,
				"sid":      sid,
				"state":    "stopped",
				"captured": store.Len(),
			})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	configureAgentHelp(cmd)
	return cmd
}

func newNetworkListCommand() *cobra.Command {
	var sid string
	var filterStatus string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List captured network requests",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ids.ValidSessionID(sid) {
				return writeInvalidArgs(cmd, "invalid session id")
			}
			store := network.Summaries(state.NetworkLogPath(sid))
			if err := store.Err(); err != nil {
				return writeError(cmd, "capture_read_failed", err.Error(), nil)
			}
			all := store.List()

			var entries []map[string]any
			for _, r := range all {
				if filterStatus != "" && !network.MatchStatus(r.Status, filterStatus) {
					continue
				}
				entries = append(entries, map[string]any{
					"id":           r.ID,
					"method":       r.Method,
					"url":          network.Redacted(r).URL,
					"status":       r.Status,
					"content_type": r.ContentType,
					"body_size":    r.BodySize,
				})
			}

			return writeJSON(cmd, map[string]any{
				"ok":       true,
				"sid":      sid,
				"total":    len(entries),
				"captured": store.Len(),
				"entries":  entries,
			})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&filterStatus, "filter-status", "", "filter by status code (e.g. 200, 4xx, 5xx)")
	configureAgentHelp(cmd)
	return cmd
}

func networkRequestArgs(cmd *cobra.Command, args []string) error {
	if err := noPositionalArgs(cmd, args); err != nil {
		return err
	}
	id, err := cmd.Flags().GetInt("id")
	if err != nil || id < 1 {
		return writeInvalidArgs(cmd, "positive --id required; use aget page network list -s SID")
	}
	return nil
}

func newNetworkGetCommand() *cobra.Command {
	var sid string
	var id int
	var fullBody, includeSensitive bool
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show full details of a captured request by ID",
		Args:  networkRequestArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ids.ValidSessionID(sid) {
				return writeInvalidArgs(cmd, "invalid session id")
			}
			req, err := network.ReadRequest(state.NetworkLogPath(sid), id)
			if err != nil {
				return writeError(cmd, "capture_read_failed", err.Error(), nil)
			}
			if req == nil {
				return writeError(cmd, "request_not_found", fmt.Sprintf("no captured request with id %d", id), map[string]any{"sid": sid, "id": id})
			}

			if !includeSensitive {
				req = network.Redacted(req)
			}
			// Truncate long bodies for display unless --full-body is set
			bodyPreview := req.ResponseBody
			truncated := false
			if !fullBody && len(bodyPreview) > 1000 {
				bodyPreview = bodyPreview[:1000] + "..."
				truncated = true
			}

			return writeJSON(cmd, map[string]any{
				"ok":                 true,
				"sid":                sid,
				"id":                 req.ID,
				"url":                req.URL,
				"method":             req.Method,
				"status":             req.Status,
				"status_text":        req.StatusText,
				"content_type":       req.ContentType,
				"request_headers":    req.RequestHeaders,
				"request_body":       req.RequestBody,
				"response_body":      bodyPreview,
				"response_truncated": truncated,
				"response_headers":   req.ResponseHeaders,
				"timestamp":          req.Timestamp,
			})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().IntVar(&id, "id", 0, "request ID (from list)")
	cmd.Flags().BoolVar(&includeSensitive, "include-sensitive", false, "include original recognized sensitive values")
	cmd.Flags().BoolVar(&fullBody, "full-body", false, "include the full response body without truncation")

	_ = cmd.MarkFlagRequired("id")
	configureAgentHelp(cmd)
	return cmd
}

func newNetworkCurlCommand() *cobra.Command {
	var includeSensitive bool
	var sid string
	var id int
	cmd := &cobra.Command{
		Use:   "curl",
		Short: "Generate a curl command from a captured request",
		Args:  networkRequestArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ids.ValidSessionID(sid) {
				return writeInvalidArgs(cmd, "invalid session id")
			}
			req, err := network.ReadRequest(state.NetworkLogPath(sid), id)
			if err != nil {
				return writeError(cmd, "capture_read_failed", err.Error(), nil)
			}
			if req == nil {
				return writeError(cmd, "request_not_found", fmt.Sprintf("no captured request with id %d", id), map[string]any{"sid": sid, "id": id})
			}

			if !includeSensitive {
				// curl only emits the request. Drop the unused response before redaction.
				req.ResponseHeaders = nil
				req.ResponseBody = ""
				req = network.Redacted(req)
			}
			curl := network.Curl(req)
			_, _ = fmt.Fprint(cmd.OutOrStdout(), curl+"\n")
			return nil
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().IntVar(&id, "id", 0, "request ID (from list)")

	cmd.Flags().BoolVar(&includeSensitive, "include-sensitive", false, "include original recognized sensitive values")
	_ = cmd.MarkFlagRequired("id")
	configureAgentHelp(cmd)
	return cmd
}

func newNetworkHARCommand() *cobra.Command {
	var sid, path string
	var include bool
	cmd := &cobra.Command{Use: "har", Short: "Export captured requests as HAR 1.2 (redacted by default)", Args: noPositionalArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if !ids.ValidSessionID(sid) {
			return writeInvalidArgs(cmd, "invalid session id")
		}
		store := network.NewStore(state.NetworkLogPath(sid))
		if err := store.Err(); err != nil {
			return writeError(cmd, "capture_read_failed", err.Error(), nil)
		}
		har, err := network.HAR(store.List(), include)
		if err != nil {
			return writeError(cmd, "har_failed", "invalid capture URL", nil)
		}
		if path == "" {
			return writeJSON(cmd, har)
		}
		path, err = artifactPath(path, sid+".har")
		if err != nil {
			return writeInvalidArgs(cmd, err.Error())
		}
		data, _ := json.MarshalIndent(har, "", "  ")
		if err := writeArtifact(path, data); err != nil {
			return writeError(cmd, "har_failed", err.Error(), nil)
		}
		return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "path": path})
	}}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&path, "path", "", "HAR destination (omit for JSON output)")
	cmd.Flags().BoolVar(&include, "include-sensitive", false, "include original recognized sensitive values")
	configureAgentHelp(cmd)
	return cmd
}
func stopSessionListeners(sid string) error {
	if !ids.ValidSessionID(sid) {
		return fmt.Errorf("invalid session id")
	}
	release, err := lockListenerTransition(sid)
	if err != nil {
		return err
	}
	defer release()
	for _, base := range []string{state.NetworkDir(), state.ConsoleDir()} {
		pidPath := filepath.Join(base, sid+".pid")
		data, err := os.ReadFile(pidPath)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || pid <= 0 {
			return fmt.Errorf("invalid listener PID")
		}
		kind := "network"
		if base == state.ConsoleDir() {
			kind = "console"
		}
		killListenerOwned(pid, sid, kind)
		_ = removeListenerOwnedLocked(base, sid, pid)
	}
	return nil
}
