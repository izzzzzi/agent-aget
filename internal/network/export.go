package network

import (
	"encoding/json"
	"io"
	"net/url"
	"sort"
	"strings"
)

const redacted = "[REDACTED]"

var sensitiveKeyReplacer = strings.NewReplacer("-", "", "_", "", ".", "")

func sensitive(name string) bool {
	n := strings.ToLower(sensitiveKeyReplacer.Replace(name))
	switch n {
	case "authorization", "proxyauthorization", "cookie", "setcookie", "password", "passwd", "secret", "token", "accesstoken", "refreshtoken", "idtoken", "apikey", "xapikey", "session", "sessionid", "csrf", "csrftoken", "xcsrftoken":
		return true
	}
	return strings.HasSuffix(n, "token") || strings.HasSuffix(n, "password") || strings.HasSuffix(n, "secret")
}
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return redacted
	}
	if u.User != nil {
		u.User = url.User(redacted)
	}
	q := u.Query()
	for k := range q {
		if sensitive(k) {
			q.Set(k, redacted)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
func redactHeaders(h map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		if sensitive(k) {
			v = redacted
		} else if strings.EqualFold(k, "Location") || strings.EqualFold(k, "Referer") {
			v = redactURL(v)
		}
		out[k] = v
	}
	return out
}
func redactJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			if sensitive(k) {
				x[k] = redacted
			} else {
				x[k] = redactJSON(v)
			}
		}
	case []any:
		for i, v := range x {
			x[i] = redactJSON(v)
		}
	}
	return v
}
func redactBody(body, contentType string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "multipart/") {
		return redacted
	}
	var v any
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.UseNumber()
	if decoder.Decode(&v) == nil && decoder.Decode(&struct{}{}) == io.EOF {
		data, _ := json.Marshal(redactJSON(v))
		return string(data)
	}
	if strings.Contains(strings.ToLower(contentType), "application/x-www-form-urlencoded") {
		q, err := url.ParseQuery(body)
		if err != nil {
			return redacted
		}
		for k := range q {
			if sensitive(k) {
				q.Set(k, redacted)
			}
		}
		return q.Encode()
	}
	return body
}
func header(h map[string]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// Redacted clones presentation data; raw capture remains untouched and private.
func Redacted(r *Request) *Request {
	copy := *r
	copy.URL = redactURL(r.URL)
	copy.RequestHeaders = redactHeaders(r.RequestHeaders)
	copy.ResponseHeaders = redactHeaders(r.ResponseHeaders)
	copy.RequestBody = redactBody(r.RequestBody, header(r.RequestHeaders, "Content-Type"))
	copy.ResponseBody = redactBody(r.ResponseBody, r.ContentType)
	return &copy
}
func pairs(h map[string]string) []map[string]string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]string{"name": k, "value": h[k]})
	}
	return out
}

// HAR exports HAR 1.2 with unknown protocol timings marked -1.
func HAR(requests []*Request, includeSensitive bool) (map[string]any, error) {
	entries := make([]map[string]any, 0, len(requests))
	for _, raw := range requests {
		r := raw
		if !includeSensitive {
			r = Redacted(r)
		}
		u, err := url.Parse(r.URL)
		if err != nil {
			return nil, err
		}
		query := []map[string]string{}
		for k, values := range u.Query() {
			for _, v := range values {
				query = append(query, map[string]string{"name": k, "value": v})
			}
		}
		request := map[string]any{"method": r.Method, "url": r.URL, "httpVersion": "HTTP/1.1", "cookies": []any{}, "headers": pairs(r.RequestHeaders), "queryString": query, "headersSize": -1, "bodySize": len(r.RequestBody)}
		if r.RequestBody != "" {
			request["postData"] = map[string]any{"mimeType": header(r.RequestHeaders, "Content-Type"), "text": r.RequestBody}
		}
		timing := map[string]any{"blocked": -1, "dns": -1, "connect": -1, "ssl": -1, "send": 0, "wait": r.DurationMs, "receive": 0}
		for k, v := range r.Timings {
			if k != "_headers_end" {
				timing[k] = v
			}
		}
		if end, ok := r.Timings["_headers_end"]; ok && float64(r.DurationMs) >= end {
			timing["receive"] = float64(r.DurationMs) - end
		}
		entries = append(entries, map[string]any{"startedDateTime": r.Timestamp, "time": r.DurationMs, "request": request, "response": map[string]any{"status": r.Status, "statusText": r.StatusText, "httpVersion": "HTTP/1.1", "cookies": []any{}, "headers": pairs(r.ResponseHeaders), "content": map[string]any{"size": len(r.ResponseBody), "mimeType": r.ContentType, "text": r.ResponseBody}, "redirectURL": header(r.ResponseHeaders, "Location"), "headersSize": -1, "bodySize": len(r.ResponseBody)}, "cache": map[string]any{}, "timings": timing})
	}
	return map[string]any{"log": map[string]any{"version": "1.2", "creator": map[string]string{"name": "aget", "version": "1"}, "entries": entries}}, nil
}
