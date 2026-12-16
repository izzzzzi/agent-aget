package browser

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

// Exit-IP resolution for `--webrtc-ip auto`. The CloakBrowser binary expects a
// literal IP in --fingerprint-webrtc-ip; the upstream wrapper resolves `auto`
// to the proxy exit IP before launch (js/src/geoip.ts). This mirrors that
// behavior: query IP echo services through the same proxy the browser will
// use, so the WebRTC ICE candidate matches the egress IP.

// ipEchoServices are tried in order until one returns a parseable IP. A var so
// tests can point resolution at an httptest server.
var ipEchoServices = []string{
	"https://api.ipify.org",
	"https://ifconfig.me/ip",
}

const exitIPTimeout = 10 * time.Second

// ResolveExitIP returns the public exit IP seen through the given proxy URL
// (http://, https://, socks5://, socks5h://), or the machine's own public IP
// when proxyURL is empty.
func ResolveExitIP(ctx context.Context, proxyURL string) (string, error) {
	client, err := exitIPClient(proxyURL)
	if err != nil {
		return "", err
	}
	var lastErr error
	for _, echo := range ipEchoServices {
		ip, err := queryExitIP(ctx, client, echo)
		if err != nil {
			lastErr = err
			continue
		}
		return ip, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no IP echo services configured")
	}
	return "", fmt.Errorf("could not resolve %s exit IP: %w", exitIPTargetDesc(proxyURL), lastErr)
}

func exitIPTargetDesc(proxyURL string) string {
	if proxyURL == "" {
		return "machine"
	}
	if u, err := url.Parse(proxyURL); err == nil && u.Host != "" {
		return "proxy " + u.Host
	}
	return "proxy"
}

func exitIPClient(proxyURL string) (*http.Client, error) {
	if proxyURL == "" {
		return &http.Client{Timeout: exitIPTimeout}, nil
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return &http.Client{
			Timeout:   exitIPTimeout,
			Transport: &http.Transport{Proxy: http.ProxyURL(u)},
		}, nil
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if u.User != nil {
			password, _ := u.User.Password()
			auth = &proxy.Auth{User: u.User.Username(), Password: password}
		}
		dialer, err := proxy.SOCKS5("tcp", u.Host, auth, proxy.Direct)
		if err != nil {
			return nil, fmt.Errorf("invalid socks5 proxy: %w", err)
		}
		transport := &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				type contextDialer interface {
					DialContext(context.Context, string, string) (net.Conn, error)
				}
				if cd, ok := dialer.(contextDialer); ok {
					return cd.DialContext(ctx, network, addr)
				}
				return dialer.Dial(network, addr)
			},
		}
		return &http.Client{Timeout: exitIPTimeout, Transport: transport}, nil
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q for exit-IP resolution (use http, https, socks5, or socks5h)", u.Scheme)
	}
}

func queryExitIP(ctx context.Context, client *http.Client, echoURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, echoURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: unexpected HTTP status %s", echoURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return "", err
	}
	ip := strings.TrimSpace(string(body))
	if net.ParseIP(ip) == nil {
		return "", fmt.Errorf("%s: response is not an IP address", echoURL)
	}
	return ip, nil
}

// ResolveWebRTCIp validates an explicit --webrtc-ip value or resolves `auto`
// through the proxy. Returns the literal IP to pass to the browser binary.
func ResolveWebRTCIp(ctx context.Context, value, proxyURL string) (string, error) {
	if value == "" {
		return "", nil
	}
	if value != "auto" {
		if net.ParseIP(value) == nil {
			return "", fmt.Errorf("invalid --webrtc-ip %q: use a literal IP address or 'auto'", value)
		}
		return value, nil
	}
	if proxyURL == "" {
		return "", fmt.Errorf("--webrtc-ip auto requires --proxy so the WebRTC IP matches the proxy exit IP")
	}
	return ResolveExitIP(ctx, proxyURL)
}
