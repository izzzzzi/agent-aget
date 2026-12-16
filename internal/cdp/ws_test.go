package cdp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/gobwas/ws"
	"github.com/gobwas/ws/wsutil"
	"github.com/mailru/easyjson"
)

// startWSServer upgrades HTTP connections and echoes every text message back,
// optionally fragmenting large payloads to exercise continuation handling.
func startWSServer(t *testing.T, fragment bool) (*httptest.Server, chan struct{}) {
	t.Helper()
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, _, err := ws.UpgradeHTTP(r, w)
		if err != nil {
			return
		}
		go func() {
			defer close(closed)
			defer conn.Close()
			for {
				data, op, err := wsutil.ReadClientData(conn)
				if err != nil {
					return
				}
				if op == ws.OpText {
					if fragment && len(data) > 100 {
						// Write the echo fragmented into small frames.
						frame := ws.NewFrame(ws.OpText, false, data[:100])
						if err := ws.WriteFrame(conn, frame); err != nil {
							return
						}
						for offset := 100; offset < len(data); offset += 1000 {
							end := offset + 1000
							if end > len(data) {
								end = len(data)
							}
							frame = ws.NewFrame(ws.OpContinuation, end == len(data), data[offset:end])
							if err := ws.WriteFrame(conn, frame); err != nil {
								return
							}
						}
					} else if err := wsutil.WriteServerText(conn, data); err != nil {
						return
					}
				}
			}
		}()
	}))
	t.Cleanup(server.Close)
	return server, closed
}

func TestWSConnRoundTrip(t *testing.T) {
	for _, fragment := range []bool{false, true} {
		name := "plain"
		if fragment {
			name = "fragmented"
		}
		t.Run(name, func(t *testing.T) {
			server, _ := startWSServer(t, fragment)
			wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
			conn, err := dialWS(context.Background(), wsURL)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()

			// Large payload > 64KB to verify framing beyond 16-bit lengths.
			params := easyjson.RawMessage(`{"data":"` + strings.Repeat("x", 100000) + `"}`)
			sent := &cdproto.Message{ID: 42, Method: "Test.method", Params: params}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := conn.Write(ctx, sent); err != nil {
				t.Fatal(err)
			}

			got := new(cdproto.Message)
			if err := conn.Read(ctx, got); err != nil {
				t.Fatal(err)
			}
			if got.ID != 42 || got.Method != "Test.method" || len(got.Params) != len(params) {
				t.Fatalf("round trip mismatch: id=%d method=%q params=%d bytes", got.ID, got.Method, len(got.Params))
			}
		})
	}
}

func TestWSConnClose(t *testing.T) {
	server, closed := startWSServer(t, false)
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, err := dialWS(context.Background(), wsURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not observe connection close")
	}
}
