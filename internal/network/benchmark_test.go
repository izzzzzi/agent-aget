package network

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func BenchmarkRedactedJSON(b *testing.B) {
	const row = `{"id":1234,"x":0,"y":1,"z":2,"v":3,"flag":true,"team":1,"alt":2}`
	r := &Request{ResponseBody: "[" + strings.Repeat(row+",", 7999) + row + "]"}
	b.SetBytes(int64(len(r.ResponseBody)))
	for b.Loop() {
		if len(Redacted(r).ResponseBody) != len(r.ResponseBody) {
			b.Fatal("unexpected response size")
		}
	}
}

func BenchmarkCaptureLog(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			body := strings.Repeat("a", 1024)
			for i := 0; i < b.N; i++ {
				s := NewStore(filepath.Join(b.TempDir(), "log"))
				for j := 0; j < n; j++ {
					r := &Request{URL: "https://example.test/", Method: "GET", Status: 200}
					if err := s.Append(r); err != nil {
						b.Fatal(err)
					}
					if err := s.UpdateResponseBody(r.ID, body, 10); err != nil {
						b.Fatal(err)
					}
				}
				if got := NewStore(s.path).Get(n); got == nil || got.ResponseBody != body {
					b.Fatal("lost body")
				}
			}
		})
	}
}

func BenchmarkReadRequest(b *testing.B) {
	path := filepath.Join(b.TempDir(), "network.jsonl")
	writer := NewWriter(path)
	body := "[" + strings.Repeat(`{"id":1,"name":"record"},`, 5000) + "{}]"
	for range 128 {
		r := &Request{URL: "https://example.test/", Method: "GET", Status: 200}
		if err := writer.Append(r); err != nil {
			b.Fatal(err)
		}
		if err := writer.UpdateResponseBody(r.ID, body, 15); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		r, err := ReadRequest(path, 1)
		if err != nil || r == nil || r.ResponseBody != body {
			b.Fatal("bad replay", err)
		}
	}
}
