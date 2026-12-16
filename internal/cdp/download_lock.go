package cdp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Browser.setDownloadBehavior affects every page in a browser context, so
// cooperating CLI processes serialize downloads for this browser endpoint.
func lockDownload(ctx context.Context, debugURL string) (func(), error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "agent-aget", "download-locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if canonical, err := filepath.EvalSymlinks(dir); err != nil {
		return nil, err
	} else {
		dir = canonical
	}
	path := filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(debugURL))))
	if err := validateArtifactDestination(path); err != nil {
		return nil, err
	}
	file, err := openDownloadLock(path)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			file.Close()
			return nil, err
		}
		acquired, err := tryDownloadLock(file)
		if err != nil {
			file.Close()
			return nil, err
		}
		if acquired {
			return func() { unlockDownload(file); file.Close() }, nil
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			file.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
