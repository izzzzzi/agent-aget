package browser

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBuildArgsHeadless(t *testing.T) {
	args := buildArgs(LaunchOptions{
		URL:         "https://example.com",
		UserDataDir: "/tmp/profile",
		Port:        9333,
		Headless:    true,
	})

	assertContains(t, args, "--remote-debugging-address=127.0.0.1")
	assertContains(t, args, "--remote-debugging-port=9333")
	assertContains(t, args, "--user-data-dir=/tmp/profile")
	assertContains(t, args, "--headless=new")
	assertContains(t, args, "https://example.com")
	assertContains(t, args, "--disable-blink-features=AutomationControlled")
}

func TestBuildArgsNeverEnablesAutomation(t *testing.T) {
	for _, browserName := range []string{"", "cloakbrowser", "chromium"} {
		args := buildArgs(LaunchOptions{
			BrowserName: browserName,
			UserDataDir: "/tmp/profile",
			Port:        9333,
		})
		assertNotContains(t, args, "--enable-automation")
		for _, arg := range args {
			if strings.HasPrefix(arg, "--enable-automation") {
				t.Fatalf("browser %q: args = %v, must not contain --enable-automation", browserName, args)
			}
		}
	}
}

func TestBuildArgsCloakBrowserAddsStealthDefaults(t *testing.T) {
	args := buildArgs(LaunchOptions{
		BrowserName:  "cloakbrowser",
		URL:          "https://example.com",
		UserDataDir:  "/tmp/profile",
		Port:         9333,
		Headless:     true,
		Fingerprint:  "12345",
		PlatformName: "macos",
	})

	assertContains(t, args, "--fingerprint=12345")
	assertContains(t, args, "--fingerprint-platform=macos")
	assertContains(t, args, "--headless=new")
	assertContains(t, args, "--no-sandbox")
	assertContains(t, args, "--start-maximized")
}

func TestBuildArgsCloakBrowserStealthOptions(t *testing.T) {
	args := buildArgs(LaunchOptions{
		BrowserName:  "cloakbrowser",
		UserDataDir:  "/tmp/profile",
		Port:         9333,
		Headless:     false,
		Proxy:        "http://user:pass@127.0.0.1:8080",
		Timezone:     "Europe/Berlin",
		Locale:       "de-DE",
		WebRTCIp:     "auto",
		WindowWidth:  1280,
		WindowHeight: 720,
	})

	assertContains(t, args, "--proxy-server=http://user:pass@127.0.0.1:8080")
	assertContains(t, args, "--fingerprint-timezone=Europe/Berlin")
	assertContains(t, args, "--fingerprint-locale=de-DE")
	assertContains(t, args, "--lang=de-DE")
	assertContains(t, args, "--fingerprint-webrtc-ip=auto")
	assertContains(t, args, "--ignore-gpu-blocklist")
	assertContains(t, args, "--window-size=1280,720")
	assertNotContains(t, args, "--start-maximized")
}

func TestBuildArgsHeadlessSkipsGPUBlocklistBypass(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows always gets --ignore-gpu-blocklist")
	}
	args := buildArgs(LaunchOptions{
		BrowserName: "cloakbrowser",
		UserDataDir: "/tmp/profile",
		Port:        9333,
		Headless:    true,
	})
	assertNotContains(t, args, "--ignore-gpu-blocklist")
}

func TestBuildArgsCloakBrowserDefaultsFingerprintPlatform(t *testing.T) {
	args := buildArgs(LaunchOptions{
		BrowserName: "cloakbrowser",
		UserDataDir: "/tmp/profile",
		Port:        9333,
	})

	assertContainsPrefix(t, args, "--fingerprint=")
	if runtime.GOOS == "darwin" {
		assertContains(t, args, "--fingerprint-platform=macos")
	} else {
		assertContains(t, args, "--fingerprint-platform=windows")
	}
}

func TestFindFreePort(t *testing.T) {
	port, err := FindFreePort()
	if err != nil {
		t.Fatal(err)
	}
	if port <= 0 {
		t.Fatalf("FindFreePort() = %d, want > 0", port)
	}
}

func TestLaunchWithFakeExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake executable is not portable to windows")
	}

	dir := t.TempDir()
	exe := filepath.Join(dir, "fake-browser")
	logPath := filepath.Join(dir, "args.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + logPath + "\nsleep 5\n"
	if err := os.WriteFile(exe, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	process, err := Launch(LaunchOptions{
		BinaryPath:  exe,
		URL:         "https://example.com",
		UserDataDir: filepath.Join(dir, "profile"),
		Port:        9334,
		Headless:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := process.Stop(); err != nil {
			t.Fatal(err)
		}
	}()

	if process.PID <= 0 {
		t.Fatalf("PID = %d, want > 0", process.PID)
	}
}

func assertContains(t *testing.T, args []string, want string) {
	t.Helper()
	if !slices.Contains(args, want) {
		t.Fatalf("args = %v, want %q", args, want)
	}
}

func assertContainsPrefix(t *testing.T, args []string, prefix string) {
	t.Helper()
	for _, arg := range args {
		if len(arg) >= len(prefix) && arg[:len(prefix)] == prefix {
			return
		}
	}
	t.Fatalf("args = %v, want prefix %q", args, prefix)
}

func assertNotContains(t *testing.T, args []string, unwanted string) {
	t.Helper()
	if slices.Contains(args, unwanted) {
		t.Fatalf("args = %v, must not contain %q", args, unwanted)
	}
}
