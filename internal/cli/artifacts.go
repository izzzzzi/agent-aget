package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/izzzzzi/agent-aget/internal/cdp"
	"github.com/izzzzzi/agent-aget/internal/page"
	"github.com/izzzzzi/agent-aget/internal/policy"

	"github.com/izzzzzi/agent-aget/internal/snapshot"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
)

// Canonicalize through the closest existing ancestor, including macOS temp
// aliases, while validating the final file separately to reject symlinks.
func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	ancestor := abs
	for {
		_, err := os.Lstat(ancestor)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", err
		}
		ancestor = parent
	}
	real, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(ancestor, abs)
	if err != nil {
		return "", err
	}
	return filepath.Join(real, rel), nil
}

func artifactPath(requested, defaultName string) (string, error) {
	if requested == "" {
		requested = filepath.Join(state.ArtifactsDir(), defaultName)
	}
	if info, err := os.Lstat(requested); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return "", errors.New("artifact destination must be a regular file, not a directory or symlink")
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	path, err := canonicalPath(requested)
	if err != nil {
		return "", err
	}
	allowed := false
	for _, root := range []string{os.TempDir(), "/tmp", state.ArtifactsDir(), state.SnapshotsDir()} {
		real, err := canonicalPath(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(real, path)
		if err == nil && rel != "." && !filepath.IsAbs(rel) && rel != ".." && len(rel) > 0 && (len(rel) < 3 || rel[:3] != ".."+string(filepath.Separator)) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", errors.New("path must stay under system temp or aget artifacts/snapshots")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	// Download's CDP backend independently validates this canonical parent.
	return path, nil
}

func writeArtifact(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".aget-artifact-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func newPDFCommand() *cobra.Command {
	var sid, path string
	cmd := &cobra.Command{Use: "pdf", Short: "Export the selected tab to a private PDF artifact", Args: noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			if record.FrameID != "" {
				return writeError(cmd, "frame_not_supported", "PDF prints a whole tab; clear frame selection or use --frame main", nil)
			}
			path, err = artifactPath(path, sid+".pdf")
			if err != nil {
				return writeError(cmd, "artifact_path_invalid", err.Error(), nil)
			}
			ctx, cancel := pageOperationContext()
			defer cancel()
			target, err := selectedTarget(ctx, record)
			if err != nil {
				return writeError(cmd, "target_not_found", err.Error(), nil)
			}
			driver, err := cdp.NewSessionDriverForContext(ctx, record.DebugURL, target.ID, "")
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), nil)
			}
			defer driver.Close(context.Background())
			data, err := driver.PDF(ctx)
			if err != nil {
				return writeError(cmd, "pdf_failed", err.Error(), nil)
			}
			if err := writeArtifact(path, data); err != nil {
				return writeError(cmd, "pdf_failed", err.Error(), nil)
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "target_id": target.ID, "path": path, "bytes": len(data)})
		}}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&path, "path", "", "private artifact path under temp/artifact roots")
	configureAgentHelp(cmd)
	return cmd
}

func authorizeArtifactClick(ctx context.Context, driver cdp.Driver, confirmed bool) error {
	p, err := loadPolicy()
	if err != nil {
		return err
	}
	if p == nil || !p.IsLoaded() {
		return nil
	}
	state, err := driver.Read(ctx, 0)
	if err != nil {
		return err
	}
	switch p.CheckWithConfirm("click", state.URL, confirmed) {
	case policy.Deny:
		return page.ErrActionDenied
	case policy.ConfirmRequired:
		return page.ErrActionRequiresConfirmation
	}
	return nil
}

func newDownloadCommand() *cobra.Command {
	var sid, path, selector, ref string
	var timeout time.Duration
	var confirmed bool
	cmd := &cobra.Command{Use: "download", Short: "Click a download target once and wait for its private artifact", Args: noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSelectorOrRef(cmd, selector, ref); err != nil {
				return err
			}
			if timeout <= 0 {
				return writeInvalidArgs(cmd, "timeout must be positive")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			path, err = artifactPath(path, fmt.Sprintf("%s-download-%d", sid, time.Now().UnixNano()))
			if err != nil {
				return writeError(cmd, "artifact_path_invalid", err.Error(), nil)
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			target, err := selectedTarget(ctx, record)
			if err != nil {
				return writeError(cmd, "target_not_found", err.Error(), nil)
			}
			driver, err := cdp.NewSessionDriverForContext(ctx, record.DebugURL, target.ID, record.FrameID)
			if err != nil {
				return writeError(cmd, "page_connect_failed", err.Error(), nil)
			}
			defer driver.Close(context.Background())
			if err := authorizeArtifactClick(ctx, driver, confirmed); err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}
			svc := page.NewServiceWithRefs(driver, snapshot.NewStore(state.SnapshotsDir())).WithContext(target.ID, record.FrameID)
			resolved, err := svc.ResolveTarget(ctx, page.ActionTarget{SID: sid, Selector: selector, Ref: ref})
			if err != nil {
				return writePageActionError(cmd, record, selector, ref, err)
			}
			result, err := driver.Download(ctx, resolved, path)
			if err != nil {
				return writeError(cmd, "download_failed", err.Error(), map[string]any{"sid": sid})
			}
			return writeJSON(cmd, map[string]any{"ok": true, "sid": sid, "target_id": target.ID, "path": result.Path, "bytes": result.Bytes, "suggested_filename": result.SuggestedFilename})
		}}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().StringVar(&path, "path", "", "private artifact destination; does not use the remote filename")
	cmd.Flags().StringVar(&selector, "selector", "", "CSS selector (prefer a snapshot ref)")
	cmd.Flags().StringVar(&ref, "ref", "", "ref from a snapshot in the same tab/frame")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "download completion timeout")
	cmd.Flags().BoolVar(&confirmed, "confirm", false, "override RequireConfirm policy rules for the download click")
	configureAgentHelp(cmd)
	return cmd
}
