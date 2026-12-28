package network

import (
	"encoding/base64"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	cdpnetwork "github.com/chromedp/cdproto/network"
)

func TestDecodePostDataDiscardsPartialBody(t *testing.T) {
	first := &cdpnetwork.PostDataEntry{Bytes: "YWJj"}
	for _, invalid := range []*cdpnetwork.PostDataEntry{nil, {Bytes: "ZGVm!!!!"}} {
		if body, complete := decodePostData([]*cdpnetwork.PostDataEntry{first, invalid}); complete || body != "" {
			t.Fatal("incomplete POST must discard all fragments and allow fallback")
		}
	}
	if body, complete := decodePostData([]*cdpnetwork.PostDataEntry{{}}); !complete || body != "" {
		t.Fatal("an explicit empty fragment is a complete POST")
	}
}

func BenchmarkPostDataEntries(b *testing.B) {
	const size = 256 << 10
	for _, n := range []int{1, 64, 512, 2048} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			c := newCapturer(NewWriter(filepath.Join(b.TempDir(), "log")))
			defer c.Stop()
			part := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", size/n)))
			entries := make([]*cdpnetwork.PostDataEntry, n)
			for i := range entries {
				entries[i] = &cdpnetwork.PostDataEntry{Bytes: part}
			}
			event := &cdpnetwork.EventRequestWillBeSent{
				RequestID: "r", Type: cdpnetwork.ResourceTypeXHR,
				Request: &cdpnetwork.Request{Method: "POST", URL: "https://example.test/items", HasPostData: true, PostDataEntries: entries},
			}
			b.SetBytes(size)
			for b.Loop() {
				c.handleEvent(event)
				if len(c.pending["r"].PostData) != size {
					b.Fatal("lost POST data")
				}
			}
		})
	}
}
