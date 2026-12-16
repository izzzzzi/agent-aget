package browser

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func useEchoServices(t *testing.T, urls ...string) {
	t.Helper()
	old := ipEchoServices
	ipEchoServices = urls
	t.Cleanup(func() { ipEchoServices = old })
}

func echoServer(t *testing.T, ip string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(ip))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestResolveExitIPDirect(t *testing.T) {
	srv := echoServer(t, "203.0.113.7\n")
	useEchoServices(t, srv.URL)
	ip, err := ResolveExitIP(context.Background(), "")
	if err != nil {
		t.Fatalf("ResolveExitIP: %v", err)
	}
	if ip != "203.0.113.7" {
		t.Fatalf("ip = %q", ip)
	}
}

func TestResolveExitIPRejectsNonIP(t *testing.T) {
	srv := echoServer(t, "not-an-ip")
	useEchoServices(t, srv.URL)
	if _, err := ResolveExitIP(context.Background(), ""); err == nil {
		t.Fatal("expected error for non-IP echo response")
	}
}

func TestResolveExitIPFallsBackToNextService(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(dead.Close)
	live := echoServer(t, "198.51.100.2")
	useEchoServices(t, dead.URL, live.URL)
	ip, err := ResolveExitIP(context.Background(), "")
	if err != nil || ip != "198.51.100.2" {
		t.Fatalf("ResolveExitIP = %q, %v", ip, err)
	}
}

// connectProxy is a minimal HTTP CONNECT tunnel proxy for tests.
type connectProxy struct {
	addr     string
	listener net.Listener
	sawHost  string
}

func startConnectProxy(t *testing.T) *connectProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &connectProxy{addr: ln.Addr().String(), listener: ln}
	go p.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return p
}

func (p *connectProxy) serve() {
	for {
		conn, err := p.listener.Accept()
		if err != nil {
			return
		}
		go p.handle(conn)
	}
}

func (p *connectProxy) handle(client net.Conn) {
	defer client.Close()
	reader := bufio.NewReader(client)
	line, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	parts := strings.Fields(line)
	if len(parts) < 2 {
		return
	}
	if strings.HasPrefix(line, "CONNECT ") {
		p.tunnel(client, reader, parts[1])
		return
	}
	// Plain-HTTP forward proxying: Go's transport sends absolute-URI requests
	// to the proxy without CONNECT for http:// targets.
	if parts[0] == http.MethodGet && strings.HasPrefix(parts[1], "http://") {
		p.forward(client, reader, line, parts[1])
		return
	}
}

func (p *connectProxy) tunnel(client net.Conn, reader *bufio.Reader, hostport string) {
	p.sawHost = hostport
	for {
		hl, err := reader.ReadString('\n')
		if err != nil || hl == "\r\n" || hl == "\n" {
			break
		}
	}
	upstream, err := net.Dial("tcp", hostport)
	if err != nil {
		fmt.Fprintf(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer upstream.Close()
	fmt.Fprintf(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
	go func() {
		_, _ = io.Copy(upstream, reader)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(client, upstream)
}

func (p *connectProxy) forward(client net.Conn, reader *bufio.Reader, requestLine, absoluteURL string) {
	rest := strings.TrimPrefix(absoluteURL, "http://")
	hostport := rest
	if idx := strings.Index(rest, "/"); idx >= 0 {
		hostport = rest[:idx]
	}
	p.sawHost = hostport
	upstream, err := net.Dial("tcp", hostport)
	if err != nil {
		fmt.Fprintf(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer upstream.Close()
	// Rewrite the absolute URI to origin form for the upstream server.
	path := "/"
	if idx := strings.Index(rest, "/"); idx >= 0 {
		path = rest[idx:]
	}
	fmt.Fprintf(upstream, "%s %s HTTP/1.1\r\n", http.MethodGet, path)
	for {
		hl, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		if !strings.HasPrefix(strings.ToLower(hl), "connection") {
			_, _ = io.WriteString(upstream, hl)
		}
		if hl == "\r\n" || hl == "\n" {
			break
		}
	}
	_, _ = io.Copy(client, upstream)
}

func TestResolveExitIPThroughConnectProxy(t *testing.T) {
	// Go forwards plain-HTTP requests through the proxy in absolute-URI form
	// (no CONNECT), so the fake proxy implements both CONNECT and forward modes.
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echoLn.Close() })
	echoSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("192.0.2.55"))
	})}
	go func() { _ = echoSrv.Serve(echoLn) }()
	t.Cleanup(func() { _ = echoSrv.Close() })

	proxy := startConnectProxy(t)
	useEchoServices(t, "http://"+echoLn.Addr().String()+"/")

	ip, err := ResolveExitIP(context.Background(), "http://"+proxy.addr)
	if err != nil {
		t.Fatalf("ResolveExitIP through proxy: %v", err)
	}
	if ip != "192.0.2.55" {
		t.Fatalf("ip = %q", ip)
	}
	if !strings.HasPrefix(proxy.sawHost, "127.0.0.1:") {
		t.Fatalf("proxy saw CONNECT to %q, want echo server address — proxy not used", proxy.sawHost)
	}
}

func TestResolveWebRTCIp(t *testing.T) {
	t.Run("empty passthrough", func(t *testing.T) {
		ip, err := ResolveWebRTCIp(context.Background(), "", "")
		if err != nil || ip != "" {
			t.Fatalf("ResolveWebRTCIp empty = %q, %v", ip, err)
		}
	})
	t.Run("explicit literal ip", func(t *testing.T) {
		ip, err := ResolveWebRTCIp(context.Background(), "203.0.113.9", "")
		if err != nil || ip != "203.0.113.9" {
			t.Fatalf("ResolveWebRTCIp literal = %q, %v", ip, err)
		}
	})
	t.Run("explicit invalid ip rejected", func(t *testing.T) {
		if _, err := ResolveWebRTCIp(context.Background(), "auto-ish", ""); err == nil {
			t.Fatal("expected error for invalid literal ip")
		}
		if _, err := ResolveWebRTCIp(context.Background(), "999.1.1.1", ""); err == nil {
			t.Fatal("expected error for out-of-range ip")
		}
	})
	t.Run("auto without proxy is an error", func(t *testing.T) {
		_, err := ResolveWebRTCIp(context.Background(), "auto", "")
		if err == nil || !strings.Contains(err.Error(), "proxy") {
			t.Fatalf("expected proxy-required error, got %v", err)
		}
	})
	t.Run("auto with dead proxy is an error", func(t *testing.T) {
		srv := echoServer(t, "203.0.113.44")
		useEchoServices(t, srv.URL)
		// Port 1 is never listening, so resolution through it must fail.
		if ip, err := ResolveWebRTCIp(context.Background(), "auto", "http://127.0.0.1:1"); err == nil {
			t.Fatalf("expected connection failure through dead proxy, got ip %q", ip)
		}
	})
}

func TestResolveExitIPUnsupportedScheme(t *testing.T) {
	if _, err := ResolveExitIP(context.Background(), "gopher://127.0.0.1:70"); err == nil {
		t.Fatal("expected unsupported scheme error")
	}
}
