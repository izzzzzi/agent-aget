package cdp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
)

type DownloadResult struct {
	Path              string `json:"path"`
	Bytes             int64  `json:"bytes"`
	SuggestedFilename string `json:"suggested_filename,omitempty"`
}

// Download observes one explicitly invoked link. Suggested filenames never
// participate in paths; Chromium writes a GUID in a private temporary directory.
func (d *SessionDriver) Download(ctx context.Context, selector, destination string) (DownloadResult, error) {
	if selector == "" || destination == "" {
		return DownloadResult{}, errors.New("download selector and destination required")
	}
	if err := validateArtifactDestination(destination); err != nil {
		return DownloadResult{}, err
	}
	release, err := lockDownload(ctx, d.debugURL)
	if err != nil {
		return DownloadResult{}, err
	}
	defer release()
	frames, err := d.Frames(ctx)
	if err != nil {
		return DownloadResult{}, err
	}
	if len(frames) == 0 {
		return DownloadResult{}, errors.New("download frame is detached")
	}
	initiatingFrame := frames[0].ID
	if d.frameID != "" {
		if err := d.validateFrame(ctx); err != nil {
			return DownloadResult{}, err
		}
		initiatingFrame = d.frameID
	}
	var expectedURL string
	if err := d.eval(ctx, fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e||e.tagName!=='A'||!e.href)throw new Error('download requires a link with an href');return e.href;})()`, selector), &expectedURL); err != nil {
		return DownloadResult{}, err
	}
	if expectedURL == "" {
		return DownloadResult{}, errors.New("download link URL is unavailable")
	}
	s, err := dialBrowser(ctx, d.debugURL)
	if err != nil {
		return DownloadResult{}, err
	}
	defer s.close()
	dir, err := os.MkdirTemp(filepath.Dir(destination), ".aget-download-*")
	if err != nil {
		return DownloadResult{}, err
	}
	defer os.RemoveAll(dir)
	tracker := newDownloadTracker(initiatingFrame, expectedURL)
	var actionStarted atomic.Bool
	observer, err := NewSessionDriverForContext(ctx, d.debugURL, d.targetID, d.frameID)
	if err != nil {
		return DownloadResult{}, err
	}
	observedSession := observer.sess
	if observer.extra != nil {
		observedSession = observer.extra
	}
	unlistenNetwork := observedSession.addListener(func(event any) {
		if actionStarted.Load() {
			if _, ok := event.(*network.EventRequestWillBeSent); ok {
				tracker.handle(event)
			}
		}
	})
	defer func() {
		unlistenNetwork()
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = network.Disable().Do(observer.ctx(cleanup))
		_ = observer.Close(cleanup)
	}()
	// Network is enabled only on this short-lived download observer, never on
	// the ordinary action driver or another diagnostic listener's session.
	if err := network.Enable().Do(observer.ctx(ctx)); err != nil {
		return DownloadResult{}, err
	}
	remove := s.addListener(func(event any) {
		if !actionStarted.Load() {
			return
		}
		switch event.(type) {
		case *browser.EventDownloadWillBegin, *browser.EventDownloadProgress:
			tracker.handle(event)
		}
	})
	defer remove()
	bctx := cdp.WithExecutor(ctx, s)
	if err := browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorAllowAndName).WithDownloadPath(dir).WithEventsEnabled(true).Do(bctx); err != nil {
		return DownloadResult{}, err
	}
	guid, suggested := "", ""
	completed := false
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cleanup = cdp.WithExecutor(cleanup, s)
		if !completed {
			// A download may begin even when the final click response fails. Drain its
			// correlated beginning event before canceling; browser events arrive on a
			// different connection from the input response.
			if guid == "" && actionStarted.Load() {
				timer := time.NewTimer(250 * time.Millisecond)
				waiting := true
				for waiting {
					if begin, _, _ := tracker.selected(); begin != nil {
						guid = begin.GUID
						break
					}
					select {
					case <-tracker.changed:
					case <-timer.C:
						waiting = false
					case <-s.done:
						waiting = false
					}
				}
				timer.Stop()
			}

			if guid != "" {
				_ = browser.CancelDownload(guid).Do(cleanup)
			}
		}
		_ = browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorDefault).WithEventsEnabled(false).Do(cleanup)
	}()
	actionStarted.Store(true)
	if err := d.Click(ctx, selector); err != nil {
		return DownloadResult{}, err
	}
	for {
		begin, progress, err := tracker.selected()
		if err != nil {
			return DownloadResult{}, err
		}
		if begin != nil {
			guid = begin.GUID
			suggested = begin.SuggestedFilename
			if progress != nil {
				if progress.State == browser.DownloadProgressStateCanceled {
					return DownloadResult{}, errors.New("download canceled by browser")
				}
				if progress.State == browser.DownloadProgressStateCompleted {
					completed = true
					bytes, err := commitDownload(filepath.Join(dir, guid), destination)
					if err != nil {
						return DownloadResult{}, err
					}
					return DownloadResult{Path: destination, Bytes: bytes, SuggestedFilename: suggested}, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return DownloadResult{}, ctx.Err()
		case <-s.done:
			return DownloadResult{}, errors.New("download browser connection closed")
		case <-tracker.changed:
		}
	}
}

func safeDownloadGUID(guid string) bool {
	return guid != "" && filepath.Base(guid) == guid && !strings.ContainsAny(guid, "/\\") && guid != "." && guid != ".."
}
func validateArtifactDestination(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for current := abs; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("artifact path contains a symlink")
		}
		if err == nil && current == abs && !info.Mode().IsRegular() {
			return errors.New("artifact destination is not a regular file")
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
	}
	return nil
}
func commitDownload(source, destination string) (int64, error) {
	info, err := os.Lstat(source)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("download is not a regular file")
	}
	in, err := os.Open(source)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(destination), ".aget-artifact-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(out.Name())
	n, err := io.Copy(out, in)
	if err != nil {
		out.Close()
		return 0, err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return 0, err
	}
	if err := out.Close(); err != nil {
		return 0, err
	}
	if err := validateArtifactDestination(destination); err != nil {
		return 0, err
	}
	if err := os.Rename(out.Name(), destination); err != nil {
		return 0, fmt.Errorf("commit download: %w", err)
	}
	return n, nil
}
