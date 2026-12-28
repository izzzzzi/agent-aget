package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/izzzzzi/agent-aget/internal/cdp"
	"github.com/izzzzzi/agent-aget/internal/ids"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

func newConsoleCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "console", Short: "Opt-in persistent console/error diagnostics (enables Runtime and Log)", Args: noPositionalArgs}
	configureAgentHelp(cmd)
	for _, action := range []string{"start", "stop", "list", "clear", "listen"} {
		cmd.AddCommand(consoleAction(action))
	}
	return cmd
}
func consoleAction(action string) *cobra.Command {
	var sid, debugURL, targetID string
	cmd := &cobra.Command{Use: action, Short: action + " console diagnostics", Hidden: action == "listen", Args: noPositionalArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if !ids.ValidSessionID(sid) {
			return writeInvalidArgs(cmd, "invalid session id")
		}
		base := state.ConsoleDir()
		path := state.ConsoleLogPath(sid)
		pidPath := filepath.Join(base, sid+".pid")
		ready := filepath.Join(base, sid+".ready")
		modePath := filepath.Join(base, sid+".mode")
		if action == "start" || action == "stop" || action == "clear" {
			release, err := lockListenerTransition(sid)
			if err != nil {
				return err
			}
			defer release()
			// A concurrent transition can prevent cleanup after an external signal.
			if data, err := os.ReadFile(pidPath); err == nil {
				if pid, err := strconv.Atoi(string(data)); err == nil && pid > 0 && (!processExists(pid) || action != "stop" && isZombie(pid)) {
					if err := removeListenerOwnedLocked(base, sid, pid); err != nil {
						return err
					}
				}
			}
		}
		switch action {
		case "start":
			rec, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			if rec.FrameID != "" {
				return writeError(cmd, "frame_not_supported", "console capture is tab-level; use --frame main", nil)
			}
			if rec.TargetID == "" {
				return writeError(cmd, "console_failed", "session has no pinned target; reopen it", nil)
			}
			if _, err := os.Stat(pidPath); err == nil {
				return writeError(cmd, "capture_active", "console capture already running", nil)
			}
			if err := os.MkdirAll(base, 0700); err != nil {
				return err
			}
			_ = os.Remove(ready)
			errLog, err := os.OpenFile(filepath.Join(base, sid+".err"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			defer errLog.Close()
			child := exec.Command(os.Args[0], "page", "console", "listen", "-s", sid, "--debug-url", rec.DebugURL, "--target-id", rec.TargetID)
			detachListener(child)
			child.Stderr = errLog
			if err = child.Start(); err != nil {
				return err
			}
			pid := child.Process.Pid
			_ = child.Process.Release()
			if err = os.WriteFile(pidPath, []byte(strconv.Itoa(pid)), 0600); err != nil {
				killListener(pid)
				return err
			}
			if !waitForListenerReady(ready, pid, 5*time.Second) {
				killListener(pid)
				_ = os.Remove(pidPath)
				return writeError(cmd, "console_failed", "native console listener did not become ready; restart diagnostics or use a compatible browser", nil)
			}
			_ = os.Remove(ready)
			mode, _ := os.ReadFile(modePath)
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "state": "capturing", "pid": pid, "path": path, "capture_mode": string(mode)})
		case "stop":
			data, err := os.ReadFile(pidPath)
			if err != nil {
				return writeError(cmd, "capture_not_active", "no active console capture", nil)
			}
			pid, err := strconv.Atoi(string(data))
			if err != nil || pid <= 0 {
				return writeError(cmd, "console_failed", "invalid listener PID", nil)
			}
			killListenerOwned(pid, sid, "console")
			_ = removeListenerOwnedLocked(base, sid, pid)
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "state": "stopped"})
		case "clear":
			if _, err := os.Stat(pidPath); err == nil {
				return writeError(cmd, "capture_active", "stop console capture before clearing", nil)
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			_ = os.Remove(modePath)
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid})
		case "list":
			entries := []json.RawMessage{}
			f, err := os.Open(path)
			if err == nil {
				defer f.Close()
				reader := bufio.NewReader(f)
				for {
					line, e := reader.ReadBytes('\n')
					if json.Valid(line) {
						entries = append(entries, json.RawMessage(line))
					}
					if e != nil {
						break
					}
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			mode, _ := os.ReadFile(modePath)
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "entries": entries, "capture_mode": string(mode)})
		case "listen":
			if targetID == "" {
				return fmt.Errorf("console capture requires a pinned target")
			}
			driver, err := cdp.NewSessionDriverForTarget(context.Background(), debugURL, targetID)
			if err != nil {
				return err
			}
			defer driver.Close(context.Background())
			f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			defer f.Close()
			var mu sync.Mutex
			unlisten := driver.Listen(func(ev interface{}) {
				var kind string
				switch ev.(type) {
				case *runtime.EventConsoleAPICalled:
					kind = "console"
				case *runtime.EventExceptionThrown:
					kind = "exception"
				case *cdplog.EventEntryAdded:
					kind = "log"
				default:
					return
				}
				mu.Lock()
				defer mu.Unlock()
				_ = json.NewEncoder(f).Encode(map[string]any{"timestamp": time.Now().UTC(), "kind": kind, "event": ev})
			})
			defer unlisten()
			if err = driver.EnableConsole(context.Background()); err != nil {
				return err
			}
			if err = os.WriteFile(modePath, []byte("native"), 0600); err != nil {
				return err
			}

			if err = os.WriteFile(ready, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
				return err
			}
			defer removeConsoleListener(base, sid, os.Getpid())
			signals := make(chan os.Signal, 1)
			signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
			defer signal.Stop(signals)
			<-signals
			return nil
		}
		return fmt.Errorf("unsupported console action")
	}}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	if action == "listen" {
		cmd.Flags().StringVar(&debugURL, "debug-url", "", "")
		cmd.Flags().StringVar(&targetID, "target-id", "", "")
	}
	configureAgentHelp(cmd)
	return cmd
}
