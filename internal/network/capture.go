package network

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/izzzzzi/agent-aget/internal/cdp"
)

// Capturer provides per-session network capture attached to the main page.
type Capturer struct {
	store         *Store
	driver        *cdp.SessionDriver
	unlisten      func()
	mu            sync.Mutex
	pending       map[string]*pendingRequest
	fetchPostData func(network.RequestID) (string, error)
	jobs          chan func()
	workers       sync.WaitGroup
	stopped       bool
	failed        chan error
}

type pendingRequest struct {
	StoreID   int
	URL       string
	Method    string
	Headers   map[string]string
	PostData  string
	Timestamp time.Time
}

// StartCapture begins capturing network requests from the user's page by
// attaching to the existing tab target specified by targetID.
func StartCapture(debugURL string, targetID string, store *Store) (*Capturer, error) {
	if targetID == "" {
		return nil, fmt.Errorf("network capture requires a pinned target")
	}
	driver, err := cdp.NewSessionDriverForTarget(context.Background(), debugURL, targetID)
	if err != nil {
		return nil, fmt.Errorf("network session: %w", err)
	}

	c := newCapturer(store)
	c.driver = driver
	c.fetchPostData = func(id network.RequestID) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return driver.GetRequestPostData(ctx, id)
	}
	c.unlisten = driver.Listen(c.handleEvent)
	// Enable network domain on the target with body caching
	if err := driver.EnableNetwork(10*1024*1024, 512*1024); err != nil { // 10MB total, 512KB per resource
		c.Stop()
		return nil, fmt.Errorf("network enable: %w", err)
	}

	return c, nil
}

func newCapturer(store *Store) *Capturer {
	c := &Capturer{store: store, pending: make(map[string]*pendingRequest), jobs: make(chan func(), 64), failed: make(chan error, 1)}
	for range 4 {
		c.workers.Go(func() {
			for job := range c.jobs {
				job()
			}
		})
	}
	return c
}

func (c *Capturer) Failed() <-chan error { return c.failed }

func (c *Capturer) report(err error) {
	if err != nil {
		select {
		case c.failed <- err:
		default:
		}
	}
}

// The CDP read loop also delivers body responses. Never block it on a full queue.
func (c *Capturer) submit(job func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	select {
	case c.jobs <- job:
	default:
		fmt.Fprintln(os.Stderr, "aget: capture queue full; body unavailable")
	}
}

func (c *Capturer) Stop() {
	if c.unlisten != nil {
		c.unlisten()
	}
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.stopped = true
	close(c.jobs)
	c.mu.Unlock()
	c.workers.Wait()
	if c.driver != nil {
		_ = c.driver.Close(context.Background())
	}
}

func (c *Capturer) handleEvent(ev interface{}) {
	switch e := ev.(type) {
	case *network.EventRequestWillBeSent:
		if !isCaptureable(e.Type) {
			return
		}
		headers := map[string]string{}
		if e.Request.Headers != nil {
			for k, v := range e.Request.Headers {
				headers[k] = fmt.Sprintf("%v", v)
			}
		}
		postData := ""
		decodedComplete := true
		if len(e.Request.PostDataEntries) > 0 {
			for _, entry := range e.Request.PostDataEntries {
				if entry == nil {
					decodedComplete = false
					postData = ""
					break
				}
				data, err := base64.StdEncoding.DecodeString(entry.Bytes)
				if err != nil {
					decodedComplete = false
					postData = ""
					break
				}
				postData += string(data)
			}
		}
		c.mu.Lock()
		p := &pendingRequest{
			URL:       e.Request.URL,
			Method:    e.Request.Method,
			Headers:   headers,
			PostData:  postData,
			Timestamp: time.Now(),
		}
		c.pending[string(e.RequestID)] = p
		c.mu.Unlock()
		if c.fetchPostData != nil && e.Request.HasPostData && (len(e.Request.PostDataEntries) == 0 || !decodedComplete) {
			id := e.RequestID
			c.submit(func() {
				body, err := c.fetchPostData(id)
				if err != nil {
					fmt.Fprintln(os.Stderr, "aget: request body unavailable")
					return
				}
				c.mu.Lock()
				p.PostData = body
				storeID := p.StoreID
				c.mu.Unlock()
				if storeID > 0 {
					c.report(c.store.UpdateRequestBody(storeID, body))
				}
			})
		}

	case *network.EventResponseReceived:
		c.mu.Lock()
		p, ok := c.pending[string(e.RequestID)]
		c.mu.Unlock()
		if !ok {
			return
		}

		respHeaders := map[string]string{}
		if e.Response.Headers != nil {
			for k, v := range e.Response.Headers {
				respHeaders[k] = fmt.Sprintf("%v", v)
			}
		}

		timings := map[string]float64{}
		if t := e.Response.Timing; t != nil {
			delta := func(start, end float64) float64 {
				if start < 0 || end < start {
					return -1
				}
				return end - start
			}
			timings = map[string]float64{"dns": delta(t.DNSStart, t.DNSEnd), "connect": delta(t.ConnectStart, t.ConnectEnd), "ssl": delta(t.SslStart, t.SslEnd), "send": delta(t.SendStart, t.SendEnd), "wait": delta(t.SendEnd, t.ReceiveHeadersEnd), "_headers_end": t.ReceiveHeadersEnd}
		}
		c.mu.Lock()
		req := &Request{Timings: timings,
			URL:             p.URL,
			Method:          p.Method,
			RequestHeaders:  p.Headers,
			RequestBody:     p.PostData,
			Status:          int(e.Response.Status),
			StatusText:      e.Response.StatusText,
			ResponseHeaders: respHeaders,
			ContentType:     e.Response.MimeType,
			Timestamp:       p.Timestamp,
			DurationMs:      time.Since(p.Timestamp).Milliseconds(),
		}
		if err := c.store.Append(req); err != nil {
			delete(c.pending, string(e.RequestID))
			c.report(err)
		} else {
			p.StoreID = req.ID
		}
		c.mu.Unlock()
	case *network.EventLoadingFinished:
		c.mu.Lock()
		p := c.pending[string(e.RequestID)]
		delete(c.pending, string(e.RequestID))
		c.mu.Unlock()
		if p == nil || p.StoreID == 0 {
			return
		}
		duration := time.Since(p.Timestamp).Milliseconds()
		id := e.RequestID
		c.submit(func() {
			body, err := c.fetchBody(id)
			if err != nil {
				fmt.Fprintf(os.Stderr, "aget: response body unavailable for req %d\n", p.StoreID)
			}
			c.report(c.store.UpdateResponseBody(p.StoreID, string(body), duration))
		})
	case *network.EventLoadingFailed:
		c.mu.Lock()
		delete(c.pending, string(e.RequestID))

		c.mu.Unlock()
	}
}

func (c *Capturer) fetchBody(requestID network.RequestID) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.driver.GetResponseBody(ctx, requestID)
}

// isCaptureable returns true for XHR, fetch, document requests.
func isCaptureable(t network.ResourceType) bool {
	switch t {
	case network.ResourceTypeXHR,
		network.ResourceTypeFetch,
		network.ResourceTypeDocument:
		return true
	default:
		return false
	}
}

// MatchStatus checks if a status code matches a filter like "200", "4xx", "5xx".
func MatchStatus(status int, filter string) bool {
	if filter == "" {
		return true
	}
	if strings.HasSuffix(filter, "xx") {
		if len(filter) < 2 {
			return false
		}
		category := filter[:1]
		statusPrefix := fmt.Sprintf("%d", status)[:1]
		return category == statusPrefix
	}
	code, err := strconv.Atoi(filter)
	if err != nil {
		return false
	}
	return status == code
}

// Curl generates a curl command from a captured request.
func Curl(req *Request) string {
	var b strings.Builder
	b.WriteString("curl")
	b.WriteString(" -X " + shellQuote(req.Method))

	for k, v := range req.RequestHeaders {
		if strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") {
			continue
		}
		b.WriteString(" -H " + shellQuote(k+": "+v))
	}

	if req.RequestBody != "" {
		b.WriteString(" --data-raw " + shellQuote(req.RequestBody))
	}
	b.WriteString(" -- " + shellQuote(req.URL))

	return b.String()
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
