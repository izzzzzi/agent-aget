package cdp

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/gobwas/ws"
	"github.com/gobwas/ws/wsutil"
	"github.com/mailru/easyjson"
)

// wsConn is a minimal synchronous WebSocket connection speaking CDP JSON
// messages. It exists so aget does not depend on the full chromedp browser
// automation library for a single text-frame transport.
type wsConn struct {
	conn net.Conn
	// reader is the buffered reader left over from the HTTP upgrade when it
	// already consumed bytes from conn; reads must go through it or pre-read
	// frame bytes would be lost.
	reader io.Reader

	writeMu sync.Mutex
}

func dialWS(ctx context.Context, urlStr string) (*wsConn, error) {
	conn, br, _, err := ws.DefaultDialer.Dial(ctx, urlStr)
	if err != nil {
		return nil, err
	}
	c := &wsConn{conn: conn, reader: conn}
	if br != nil {
		// The handshake may have pre-read bytes belonging to the first
		// frame(s) into the bufio reader. Since it already wraps conn,
		// reading through it is both necessary and sufficient.
		c.reader = br
	}
	return c, nil
}

var errWSClosed = errors.New("websocket closed")

// Read reads one complete WebSocket message — reassembling fragmented frames
// and answering control frames — and unmarshals it into msg.
func (c *wsConn) Read(ctx context.Context, msg *cdproto.Message) error {
	var payload []byte
	for {
		header, err := ws.ReadHeader(c.reader)
		if err != nil {
			return err
		}
		body := make([]byte, header.Length)
		if _, err := io.ReadFull(c.reader, body); err != nil {
			return err
		}
		switch header.OpCode {
		case ws.OpPing:
			c.writeFrame(ws.OpPong, body)
			continue
		case ws.OpPong:
			continue
		case ws.OpClose:
			c.writeFrame(ws.OpClose, nil)
			return errWSClosed
		case ws.OpText, ws.OpBinary, ws.OpContinuation:
			payload = append(payload, body...)
			if !header.Fin {
				continue
			}
			return easyjson.Unmarshal(payload, msg)
		default:
			continue
		}
	}
}

// Write marshals msg and sends it as a single client-masked text frame,
// respecting the context deadline when one is set.
func (c *wsConn) Write(ctx context.Context, msg *cdproto.Message) error {
	data, err := easyjson.Marshal(msg)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if deadline, ok := ctx.Deadline(); ok {
		if err := c.conn.SetWriteDeadline(deadline); err != nil {
			return err
		}
		defer func() { _ = c.conn.SetWriteDeadline(time.Time{}) }()
	}
	return wsutil.WriteClientText(c.conn, data)
}

// writeFrame writes a control frame. Best-effort: a failed control write is
// irrelevant once the transport is broken, and Read surfaces the real error.
func (c *wsConn) writeFrame(op ws.OpCode, payload []byte) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = wsutil.WriteClientMessage(c.conn, op, payload)
}

func (c *wsConn) Close() error {
	return c.conn.Close()
}
