package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/izzzzzi/agent-aget/internal/browser"
	"github.com/izzzzzi/agent-aget/internal/ids"
	sessionstore "github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
)

func newSessionCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "session",
		Short: "Manage browser sessions",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeInvalidArgs(cmd, "session subcommand required")
		},
	}
	configureAgentHelp(cmd)
	cmd.AddCommand(newSessionListCommand(), newSessionCloseCommand(), newSessionGCCommand())
	return cmd
}

func newSessionListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List browser sessions",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			records, err := sessionstore.NewRegistry(state.SessionsDir()).List()
			if err != nil {
				return writeError(cmd, "session_list_failed", err.Error(), nil)
			}
			if records == nil {
				records = []sessionstore.Record{}
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sessions": records})
		},
	}
	configureAgentHelp(cmd)
	return cmd
}

func newSessionCloseCommand() *cobra.Command {
	var sid string
	cmd := &cobra.Command{
		Use:   "close",
		Short: "Close a browser session",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if sid == "" {
				return writeInvalidArgs(cmd, "session id required")
			}
			closed, err := closeSession(sid)
			if err != nil {
				if errors.Is(err, sessionstore.ErrNotFound) {
					return writeError(cmd, "session_not_found", "session not found", map[string]any{"sid": sid})
				}
				return writeError(cmd, "session_close_failed", err.Error(), map[string]any{"sid": sid})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "closed": closed})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	configureAgentHelp(cmd)
	return cmd
}

func newSessionGCCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Garbage collect stale sessions",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			removed, reaped, err := gcSessions()
			if err != nil {
				return writeError(cmd, "session_gc_failed", err.Error(), nil)
			}
			return writeJSON(cmd, map[string]any{"ok": true, "removed": removed, "reaped_artifacts": reaped})
		},
	}
	configureAgentHelp(cmd)
	return cmd
}

func closeSession(sid string) (map[string]any, error) {
	registry := sessionstore.NewRegistry(state.SessionsDir())
	record, err := registry.Get(sid)
	if err != nil {
		return nil, err
	}
	if err := stopSessionListeners(sid); err != nil {
		return nil, err
	}

	processErr := browser.StopBrowserPID(record.BrowserPID, record.DebugURL)
	if processErr != nil && !errors.Is(processErr, os.ErrProcessDone) {
		return nil, processErr
	}

	if err := removeSessionState(registry, record); err != nil {
		return nil, err
	}

	return map[string]any{
		"browser_pid":           record.BrowserPID,
		"process_already_gone":  errors.Is(processErr, os.ErrProcessDone),
		"removed_user_data_dir": record.Profile == "",
	}, nil
}

// Keep the record until cleanup succeeds so gc can retry failed removals.
func removeSessionState(registry *sessionstore.Registry, record sessionstore.Record) error {
	if !ids.ValidSessionID(record.SID) {
		return sessionstore.ErrInvalidSID
	}
	if record.Profile == "" {
		if err := os.RemoveAll(filepath.Join(state.ProfilesDir(), record.SID)); err != nil {
			return err
		}
	}
	if err := cleanupSessionArtifacts(record.SID); err != nil {
		return err
	}
	return registry.Delete(record.SID)
}

func gcSessions() ([]string, int, error) {
	registry := sessionstore.NewRegistry(state.SessionsDir())
	records, err := registry.ListStrict()
	if err != nil {
		return nil, 0, err
	}

	removed := make([]string, 0)
	liveSIDs := make(map[string]bool)
	for _, record := range records {
		if record.BrowserPID > 0 && processExists(record.BrowserPID) {
			liveSIDs[record.SID] = true
			continue
		}
		if err := stopSessionListeners(record.SID); err != nil {
			return nil, 0, err
		}
		if err := removeSessionState(registry, record); err != nil && !errors.Is(err, sessionstore.ErrNotFound) {
			return nil, 0, err
		}
		removed = append(removed, record.SID)
	}
	reaped := reapOrphanedArtifacts(liveSIDs, orphanArtifactTTL)
	return removed, reaped, nil
}

// cleanupSessionArtifacts removes the session-scoped files left behind by
// snapshot, browser-log, and listener housekeeping machinery. The network and
// console evidence logs (.jsonl) are deliberately preserved: the documented
// contract lets agents inspect them after session close. They are reaped
// later by gc once they outlive orphanArtifactTTL. Missing files are not an
// error; cleanup is best-effort.
func cleanupSessionArtifacts(sid string) error {
	now := time.Now()
	for _, path := range []string{state.NetworkLogPath(sid), state.ConsoleLogPath(sid)} {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			if err = os.Chtimes(path, now, now); err != nil {
				return err
			}
		}
	}
	paths := []string{
		filepath.Join(state.SnapshotsDir(), sid+".json"),
		state.BrowserLogPath(sid),
		state.NetworkPIDPath(sid),
		state.NetworkErrPath(sid),
		state.NetworkReadyPath(sid),
		filepath.Join(state.ConsoleDir(), sid+".pid"),
		filepath.Join(state.ConsoleDir(), sid+".mode"),
	}
	for _, path := range paths {
		_ = os.Remove(path)
	}
	return nil
}

// orphanArtifactTTL is how long artifacts whose session record is already
// gone (crashes, manual deletions, pre-cleanup installs) are kept before gc
// reaps them. Network and console evidence logs are the intended beneficiaries:
// agents may analyse them after session close, so deletion is never immediate.
const orphanArtifactTTL = 24 * time.Hour

// reapOrphanedArtifacts removes artifact files in the state dirs whose session
// record no longer exists and whose mtime is older than ttl. Artifacts of live
// sessions are never touched. Returns the number of files removed.
func reapOrphanedArtifacts(liveSIDs map[string]bool, ttl time.Duration) int {
	dirs := []string{
		state.SnapshotsDir(),
		state.LogsDir(),
		state.NetworkDir(),
		state.ConsoleDir(),
	}
	reaped := 0
	cutoff := time.Now().Add(-ttl)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			sid := artifactSID(dir, entry.Name())
			if sid == "" || liveSIDs[sid] {
				continue
			}
			info, err := entry.Info()
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			if os.Remove(filepath.Join(dir, entry.Name())) == nil {
				reaped++
			}
		}
	}
	return reaped
}

// artifactSID extracts the session id from an artifact filename such as
// "<sid>.json", "<sid>.jsonl", "<sid>.pid", or "browser-<sid>.log". Names that
// do not embed a valid session id return "".
func artifactSID(dir, name string) string {
	ext := filepath.Ext(name)
	sid := strings.TrimSuffix(name, ext)
	if dir == state.LogsDir() {
		sid = strings.TrimPrefix(sid, "browser-")
	}
	if !ids.ValidSessionID(sid) {
		return ""
	}
	path := filepath.Join(dir, name)
	switch path {
	case filepath.Join(state.SnapshotsDir(), sid+".json"), state.BrowserLogPath(sid),
		state.NetworkLogPath(sid), state.ConsoleLogPath(sid),
		state.NetworkPIDPath(sid), state.NetworkReadyPath(sid), state.NetworkErrPath(sid),
		filepath.Join(state.ConsoleDir(), sid+".pid"), filepath.Join(state.ConsoleDir(), sid+".mode"):
		return sid
	}
	return ""
}
