package browser

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type LaunchOptions struct {
	BinaryPath   string
	BrowserName  string
	URL          string
	UserDataDir  string
	Port         int
	Headless     bool
	Fingerprint  string
	PlatformName string
	WindowWidth  int
	WindowHeight int
	Proxy        string
	Timezone     string
	Locale       string
	WebRTCIp     string
	// StderrPath optionally captures browser stdout/stderr into a log file so
	// launch failures (for example license-seat denials) stay diagnosable.
	StderrPath string
	// A successful launcher may hand off to a browser that is still starting.
	OnExitError func(error)
}

type Process struct {
	PID      int
	DebugURL string
	stop     func() error
}

func FindFreePort() (int, error) {
	// The returned port can be claimed before the browser starts; callers must handle launch and readiness errors.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()

	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("listener address is %T, want *net.TCPAddr", listener.Addr())
	}
	return addr.Port, nil
}

func Launch(options LaunchOptions) (*Process, error) {
	if err := os.MkdirAll(options.UserDataDir, 0700); err != nil {
		return nil, err
	}

	cmd := exec.Command(options.BinaryPath, buildArgs(options)...)
	configureCommand(cmd)
	if options.StderrPath != "" {
		if err := os.MkdirAll(filepath.Dir(options.StderrPath), 0o700); err != nil {
			return nil, err
		}
		logFile, err := os.OpenFile(options.StderrPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, err
		}
		defer logFile.Close()
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	done := make(chan struct{})
	onExitError := options.OnExitError
	go func() {
		err := cmd.Wait()
		close(done)
		if err != nil && onExitError != nil {
			onExitError(err)
		}
	}()
	return &Process{
		PID:      cmd.Process.Pid,
		DebugURL: fmt.Sprintf("http://127.0.0.1:%d", options.Port),
		stop:     sync.OnceValue(func() error { return stopCommand(cmd.Process, done) }),
	}, nil
}

func (p *Process) Stop() error {
	if p == nil || p.stop == nil {
		return nil
	}
	return p.stop()
}

func StopPID(pid int) error {
	if pid <= 0 {
		return nil
	}
	return stopPID(pid)
}

func buildArgs(options LaunchOptions) []string {
	args := []string{
		"--remote-debugging-address=127.0.0.1",
		fmt.Sprintf("--remote-debugging-port=%d", options.Port),
		"--user-data-dir=" + options.UserDataDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-blink-features=AutomationControlled",
	}
	if options.Proxy != "" {
		args = append(args, "--proxy-server="+options.Proxy)
	}
	if strings.EqualFold(options.BrowserName, "cloakbrowser") {
		args = append(args,
			"--fingerprint="+cloakFingerprint(options.Fingerprint),
			"--fingerprint-platform="+cloakPlatformName(options.PlatformName),
			// Upstream stealth defaults always include --no-sandbox; match the
			// tested configuration on every OS.
			"--no-sandbox",
		)
		// Headed mode (all platforms) and Windows (all modes) need the GPU
		// blocklist bypass or WebGL is served by a software rasterizer that
		// detectors flag (upstream issue #56).
		if !options.Headless || runtime.GOOS == "windows" {
			args = append(args, "--ignore-gpu-blocklist")
		}
		// Real Chrome overwhelmingly runs maximized; skip when the caller
		// chose explicit window geometry (mirrors upstream args.ts).
		if options.WindowWidth <= 0 || options.WindowHeight <= 0 {
			args = append(args, "--start-maximized")
		}
		if options.Timezone != "" {
			args = append(args, "--fingerprint-timezone="+options.Timezone)
		}
		if options.Locale != "" {
			args = append(args, "--fingerprint-locale="+options.Locale, "--lang="+options.Locale)
		}
		if options.WebRTCIp != "" {
			args = append(args, "--fingerprint-webrtc-ip="+options.WebRTCIp)
		}
	}
	if options.Headless {
		args = append(args, "--headless=new")
	}
	if options.WindowWidth > 0 && options.WindowHeight > 0 {
		args = append(args, fmt.Sprintf("--window-size=%d,%d", options.WindowWidth, options.WindowHeight))
	}
	if options.URL != "" {
		args = append(args, options.URL)
	}
	return args
}

func NewFingerprintSeed() string {
	return cloakFingerprint("")
}

func cloakFingerprint(seed string) string {
	if seed != "" {
		return seed
	}
	max := big.NewInt(900000)
	n, err := rand.Int(rand.Reader, max)
	if err != nil {
		return "123456"
	}
	return fmt.Sprintf("%06d", n.Int64()+100000)
}

func cloakPlatformName(name string) string {
	if name != "" {
		return name
	}
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return "windows"
}
