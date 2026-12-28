// Package network provides CDP-based HTTP request/response capture for aget.
// It enables the Network domain, listens for requestWillBeSent, responseReceived,
// and loadingFinished events, and stores captured requests for later inspection.
package network

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"sync"
	"time"
)

// Request represents a single captured HTTP request/response pair.
type Request struct {
	BodySize        int                `json:"-"`
	ID              int                `json:"id"`
	URL             string             `json:"url"`
	Method          string             `json:"method"`
	RequestHeaders  map[string]string  `json:"request_headers,omitempty"`
	RequestBody     string             `json:"request_body,omitempty"`
	Status          int                `json:"status"`
	StatusText      string             `json:"status_text,omitempty"`
	ResponseHeaders map[string]string  `json:"response_headers,omitempty"`
	ResponseBody    string             `json:"response_body,omitempty"`
	ContentType     string             `json:"content_type,omitempty"`
	Timestamp       time.Time          `json:"timestamp"`
	Timings         map[string]float64 `json:"timings,omitempty"`
	DurationMs      int64              `json:"duration_ms,omitempty"`
}

// Base rows remain compatible with original JSONL. Updates append only changed
// fields. A detached writer retains no completed requests or response bodies.
type Store struct {
	mu           sync.Mutex
	path         string
	requests     []*Request
	byID         map[int]*Request
	nextID       int
	count        int
	err          error
	needsNewline bool
}

type update struct {
	ID       int    `json:"id"`
	Field    string `json:"update"`
	Body     string `json:"body"`
	Duration *int64 `json:"duration_ms,omitempty"`
}

const (
	writerOnly = -1
	countOnly  = -2
)

func NewStore(path string) *Store  { return load(path, 0, false) }
func NewWriter(path string) *Store { return load(path, writerOnly, false) }
func Summaries(path string) *Store { return load(path, 0, true) }

// CountRequests counts the same base rows as Summaries without retaining them.
func CountRequests(path string) (int, error) {
	s := load(path, countOnly, false)
	return s.count, s.err
}

func ReadRequest(path string, id int) (*Request, error) {
	if id < 1 {
		return nil, nil
	}
	s := load(path, id, false)
	return s.Get(id), s.err
}
func (s *Store) Err() error { s.mu.Lock(); defer s.mu.Unlock(); return s.err }

func load(path string, only int, summary bool) *Store {
	s := &Store{path: path, nextID: 1}
	if only >= 0 {
		s.byID = make(map[int]*Request)
	}
	f, err := os.Open(path)
	if err != nil {
		if !os.IsNotExist(err) {
			s.err = err
		}
		return s
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, math.MaxInt)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		n, line, err := bufio.ScanLines(data, atEOF)
		if n > 0 {
			s.needsNewline = data[n-1] != '\n'
		}
		return n, line, err
	})
	id := []byte(strconv.Itoa(only))
	for scanner.Scan() {
		data := scanner.Bytes()
		if only <= 0 || mayContainID(data, id) {
			s.replay(data, only, summary)
		}
	}
	s.err = scanner.Err()
	return s
}

// Only rule out impossible integer values. replay checks the key, ID and JSON.
func mayContainID(data, id []byte) bool {
	for {
		i := bytes.IndexByte(data, ':')
		if i < 0 {
			return false
		}
		// Quoted keys inside a captured JSON body have escaped closing quotes.
		if i >= 2 && data[i-2] == '\\' && data[i-1] == '"' {
			data = data[i+1:]
			continue
		}
		data = bytes.TrimSpace(data[i+1:])
		if tail, ok := bytes.CutPrefix(data, id); ok && (len(tail) == 0 || tail[0] < '0' || tail[0] > '9') {
			return true
		}
	}
}

// A body update below nextID cannot change the high-water mark or row count.
// Fall back to the decoder if another key could override id or update.
func knownBodyUpdate(data []byte, nextID int) bool {
	rest, ok := bytes.CutPrefix(data, []byte(`{"id":`))
	if !ok {
		return false
	}
	raw, rest, _ := bytes.Cut(rest, []byte(","))
	if !bytes.HasPrefix(rest, []byte(`"update":"response"`)) && !bytes.HasPrefix(rest, []byte(`"update":"request"`)) {
		return false
	}
	var id int
	if json.Unmarshal(raw, &id) != nil || id < 1 || id >= nextID {
		return false
	}
	for {
		_, rest, ok = bytes.Cut(rest, []byte(","))
		if !ok {
			return true
		}
		rest = bytes.TrimSpace(rest)
		if len(rest) > 0 && rest[0] == '"' && !bytes.HasPrefix(rest, []byte(`"body":`)) && !bytes.HasPrefix(rest, []byte(`"duration_ms":`)) {
			return false
		}
	}
}

// Skip torn rows without discarding the valid records after them.
func (s *Store) replay(data []byte, only int, summary bool) {
	if only < 0 && knownBodyUpdate(data, s.nextID) {
		return
	}
	var header struct {
		ID    int    `json:"id"`
		Field string `json:"update"`
	}
	if json.Unmarshal(data, &header) != nil || header.ID <= 0 {
		return
	}
	if header.ID >= s.nextID {
		s.nextID = header.ID + 1
	}
	if only == writerOnly || (only > 0 && only != header.ID) {
		return
	}
	if header.Field != "" {
		var u update
		if r := s.byID[header.ID]; r != nil && json.Unmarshal(data, &u) == nil {
			u.apply(r, summary)
		}
		return
	}
	var r Request
	if json.Unmarshal(data, &r) != nil {
		return
	}
	if only == countOnly {
		s.count++
		return
	}
	if summary {
		r = Request{ID: r.ID, Method: r.Method, URL: r.URL, Status: r.Status, ContentType: r.ContentType, BodySize: len(r.ResponseBody)}
	}
	s.requests = append(s.requests, &r)
	s.byID[r.ID] = &r
}

func (u update) apply(r *Request, summary bool) {
	switch u.Field {
	case "request":
		if !summary {
			r.RequestBody = u.Body
		}
	case "response":
		if summary {
			r.BodySize = len(u.Body)
		} else {
			r.ResponseBody = u.Body
		}
		if u.Duration != nil {
			r.DurationMs = *u.Duration
		}
	}
}

func (s *Store) Append(req *Request) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	req.ID = s.nextID
	if err := s.write(req); err != nil {
		req.ID = 0
		return err
	}
	s.nextID++
	if s.byID != nil {
		r := cloneRequest(req)
		s.requests = append(s.requests, r)
		s.byID[r.ID] = r
	}
	return nil
}

func (s *Store) write(value any) error {
	if s.err != nil {
		return s.err
	}
	var buf bytes.Buffer
	if s.needsNewline {
		buf.WriteByte('\n')
	}
	if err := json.NewEncoder(&buf).Encode(value); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err == nil {
		_, err = f.Write(buf.Bytes())
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		s.err = fmt.Errorf("write network log: %w", err)
		return s.err
	}
	s.needsNewline = false
	return nil
}

// List returns all captured requests.
func (s *Store) List() []*Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := make([]*Request, len(s.requests))
	for i, r := range s.requests {
		result[i] = cloneRequest(r)
	}
	return result
}

// Get returns a single request by ID, or nil.
func (s *Store) Get(id int) *Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	if r := s.byID[id]; r != nil {
		return cloneRequest(r)
	}
	return nil
}

// Len returns the number of captured requests.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// Clear removes all captured requests.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.Remove(s.path); err != nil {
		return err
	}
	clear(s.byID)
	s.err = nil
	s.needsNewline = false
	s.requests = nil
	s.nextID = 1
	return nil
}

// ErrRequestNotFound is returned when a request ID is not found.
var ErrRequestNotFound = fmt.Errorf("request not found")

func (s *Store) UpdateResponseBody(id int, body string, duration ...int64) error {
	u := update{ID: id, Field: "response", Body: body}
	if len(duration) > 0 {
		u.Duration = &duration[0]
	}
	return s.patch(u)
}
func (s *Store) UpdateRequestBody(id int, body string) error {
	return s.patch(update{ID: id, Field: "request", Body: body})
}
func (s *Store) patch(u update) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.byID[u.ID]
	if u.ID < 1 || u.ID >= s.nextID || (s.byID != nil && r == nil) {
		return ErrRequestNotFound
	}
	if err := s.write(u); err != nil {
		return err
	}
	if r != nil {
		u.apply(r, false)
	}
	return nil
}

func cloneRequest(r *Request) *Request {
	out := *r
	out.Timings = make(map[string]float64, len(r.Timings))
	for k, v := range r.Timings {
		out.Timings[k] = v
	}
	out.RequestHeaders = make(map[string]string, len(r.RequestHeaders))
	for k, v := range r.RequestHeaders {
		out.RequestHeaders[k] = v
	}
	out.ResponseHeaders = make(map[string]string, len(r.ResponseHeaders))
	for k, v := range r.ResponseHeaders {
		out.ResponseHeaders[k] = v
	}
	return &out
}
