package cdp

import (
	"errors"
	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/network"
	"net/url"
	"sync"
)

// Download begins and redirects arrive on independent protocol connections.
// Keep beginnings until their same-frame request redirect chain is known.
type downloadTracker struct {
	mu          sync.Mutex
	frame, href string
	urls        map[string]bool
	requests    map[network.RequestID]bool
	beginnings  []*browser.EventDownloadWillBegin
	progress    map[string]*browser.EventDownloadProgress
	changed     chan struct{}
}

func downloadURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}
func newDownloadTracker(frame, href string) *downloadTracker {
	href = downloadURL(href)
	return &downloadTracker{frame: frame, href: href, urls: map[string]bool{href: true}, requests: map[network.RequestID]bool{}, progress: map[string]*browser.EventDownloadProgress{}, changed: make(chan struct{}, 1)}
}
func (t *downloadTracker) handle(event any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch e := event.(type) {
	case *network.EventRequestWillBeSent:
		if string(e.FrameID) != t.frame || e.Request == nil {
			return
		}
		next := downloadURL(e.Request.URL)
		if e.RedirectResponse == nil {
			if next != t.href {
				return
			}
			t.requests[e.RequestID] = true
		} else {
			if !t.requests[e.RequestID] || !t.urls[downloadURL(e.RedirectResponse.URL)] || next == "" {
				return
			}
			t.urls[next] = true
		}
	case *browser.EventDownloadWillBegin:
		if string(e.FrameID) != t.frame {
			return
		}
		t.beginnings = append(t.beginnings, e)
	case *browser.EventDownloadProgress:
		if e.State == browser.DownloadProgressStateInProgress {
			return
		}
		t.progress[e.GUID] = e
	default:
		return
	}
	select {
	case t.changed <- struct{}{}:
	default:
	}
}
func (t *downloadTracker) selected() (*browser.EventDownloadWillBegin, *browser.EventDownloadProgress, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, e := range t.beginnings {
		if !t.urls[downloadURL(e.URL)] {
			continue
		}
		if !safeDownloadGUID(e.GUID) {
			return nil, nil, errors.New("invalid browser download identifier")
		}
		return e, t.progress[e.GUID], nil
	}
	return nil, nil, nil
}
