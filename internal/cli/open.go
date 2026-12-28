package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"

	"github.com/izzzzzi/agent-aget/internal/browser"
	"github.com/izzzzzi/agent-aget/internal/cdp"
	"github.com/izzzzzi/agent-aget/internal/cookies"
	"github.com/izzzzzi/agent-aget/internal/ids"
	profilestore "github.com/izzzzzi/agent-aget/internal/profile"
	sessionstore "github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
)

var waitForOpenPage = cdp.WaitForPageURL

var resolveOpenTarget = func(ctx context.Context, debugURL, pageURL string) (string, error) {
	targets, err := cdp.ListTargets(ctx, debugURL)
	if err != nil {
		return "", err
	}
	exact := ""
	for _, target := range targets {
		if target.URL == pageURL {
			if exact != "" {
				return "", errors.New("multiple opened page targets match the requested URL")
			}
			exact = target.ID
		}
	}
	if exact != "" {
		return exact, nil
	}
	if len(targets) == 1 {
		return targets[0].ID, nil
	}
	return "", errors.New("opened page target is ambiguous; open a single page before navigating")
}

var openPageReadyTimeout = 30 * time.Second
var cdpReadyTimeout = 10 * time.Second

type devicePreset struct {
	Width     int
	Height    int
	Scale     float64
	UserAgent string
	Touch     bool
}

// mobile reports whether the preset emulates a mobile handset/tablet rather
// than a desktop viewport; it drives the CDP mobile flag.
func (p devicePreset) mobile() bool {
	return p.Touch
}

var devicePresets = map[string]devicePreset{
	"mobile": {
		Width:     375,
		Height:    812,
		Scale:     3,
		UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1",
		Touch:     true,
	},
	"tablet": {
		Width:     768,
		Height:    1024,
		Scale:     2,
		UserAgent: "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1",
		Touch:     true,
	},
	"desktop": {
		Width:     1280,
		Height:    720,
		Scale:     1,
		UserAgent: "",
		Touch:     false,
	},
}

func newOpenCommand(launch func(browser.LaunchOptions) (*browser.Process, error)) *cobra.Command {
	var name string
	var headful bool
	var browserPath string
	var cookieInput string
	var profileName string
	var deviceName string
	var cleanMode bool
	var proxyURL, timezone, locale, webrtcIP string
	cmd := &cobra.Command{
		Use:   "open URL",
		Short: "Open a URL in a managed browser session",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return writeInvalidArgs(cmd, "exactly one URL is required")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			url := args[0]
			// Match page navigate: only web URLs. file:// would expose local
			// files to page automation and javascript:/data: are never valid
			// session entry points.
			if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
				return writeInvalidArgs(cmd, "url must be http:// or https://")
			}
			resolved, err := browser.Resolve(browserPath)
			if err != nil {
				return writeError(cmd, "browser_not_found", err.Error(), nil)
			}

			// Validate device preset
			var device *devicePreset
			if deviceName != "" {
				d, ok := devicePresets[deviceName]
				if !ok {
					return writeInvalidArgs(cmd, "unsupported device: "+deviceName+" (use mobile, tablet, or desktop)")
				}
				device = &d
			}

			sid, err := ids.NewSessionID()
			if err != nil {
				return writeError(cmd, "session_create_failed", err.Error(), nil)
			}
			port, err := browser.FindFreePort()
			if err != nil {
				return writeError(cmd, "browser_launch_failed", err.Error(), nil)
			}

			// Determine user data directory: profile or session-scoped
			var fingerprint string
			var savedStorage *profilestore.Storage
			userDataDir := filepath.Join(state.ProfilesDir(), sid)
			if profileName != "" {
				release, lockErr := lockProfileTransition(profileName)
				if lockErr != nil {
					return writeError(cmd, "profile_lock_failed", lockErr.Error(), nil)
				}
				defer release()
				store := profilestore.NewStore(state.ProfileMetaPath())
				if _, err := store.Get(profileName); err != nil {
					if errors.Is(err, profilestore.ErrNotFound) {
						return writeError(cmd, "profile_not_found", "profile not found: "+profileName, map[string]any{"profile": profileName})
					}
					return writeError(cmd, "profile_lookup_failed", err.Error(), map[string]any{"profile": profileName})
				}

				if err := checkProfileAvailable(cmd, profileName); err != nil {
					return err
				}
				savedStorage, err = profilestore.LoadStorage(profileName)
				if err != nil {
					return writeError(cmd, "profile_storage_failed", err.Error(), map[string]any{"profile": profileName})
				}
				userDataDir = state.ProfileUserDataDir(profileName)

				if resolved.Browser == "cloakbrowser" {
					seed, err := store.EnsureFingerprint(profileName, browser.NewFingerprintSeed)
					if err != nil {
						return writeError(cmd, "profile_fingerprint_failed", err.Error(), map[string]any{"profile": profileName})
					}
					fingerprint = seed
				}
			}

			// Parse cookies early so we fail fast before launching the browser.
			// When --profile is set, cookies are already seeded in the profile;
			// --cookies is ignored in that case.
			var parsedCookies []*network.CookieParam
			if cookieInput != "" && profileName == "" {
				parsedCookies, err = cookies.ParseCookies(cookieInput)
				if err != nil {
					return writeError(cmd, "cookie_parse_failed", err.Error(), nil)
				}
				if len(parsedCookies) == 0 {
					return writeError(cmd, "cookie_parse_failed", "0 valid cookies parsed from input", nil)
				}
			} else if profileName != "" {
				parsedCookies, err = profilestore.LoadCookies(profileName)
				if err != nil {
					return writeError(cmd, "profile_cookie_failed", err.Error(), map[string]any{"profile": profileName})
				}
			}
			cookies.ApplyDomain(parsedCookies, url)

			var windowWidth, windowHeight int
			if device != nil {
				windowWidth = device.Width
				windowHeight = device.Height
			}

			// The CloakBrowser binary takes a literal IP in
			// --fingerprint-webrtc-ip; resolve `auto` to the proxy exit IP the
			// same way the upstream wrapper does (upstream js/src/geoip.ts).
			if webrtcIP != "" {
				resolveCtx, resolveCancel := context.WithTimeout(context.Background(), 15*time.Second)
				resolvedIP, err := browser.ResolveWebRTCIp(resolveCtx, webrtcIP, proxyURL)
				resolveCancel()
				if err != nil {
					return writeError(cmd, "webrtc_ip_resolution_failed", err.Error(), nil)
				}
				webrtcIP = resolvedIP
			}

			browserLog := state.BrowserLogPath(sid)
			registered := false
			var process *browser.Process
			if profileName == "" {
				if err := os.MkdirAll(state.ProfilesDir(), 0700); err != nil {
					return writeError(cmd, "session_create_failed", err.Error(), nil)
				}
				if err := os.Mkdir(userDataDir, 0700); err != nil {
					return writeError(cmd, "session_create_failed", err.Error(), nil)
				}
			}
			defer func() {
				if registered {
					return
				}
				if err := process.Stop(); err != nil && !errors.Is(err, os.ErrProcessDone) {
					fmt.Fprintln(cmd.ErrOrStderr(), "browser cleanup failed:", err)
					return
				}
				if profileName == "" {
					if err := os.RemoveAll(userDataDir); err != nil {
						fmt.Fprintln(cmd.ErrOrStderr(), "session cleanup failed:", err)
					}
				}
			}()
			launchCtx, launchFailed := context.WithCancelCause(context.Background())
			defer launchFailed(nil)
			process, err = launch(browser.LaunchOptions{
				OnExitError:  launchFailed,
				BinaryPath:   resolved.Path,
				BrowserName:  resolved.Browser,
				URL:          url,
				UserDataDir:  userDataDir,
				Port:         port,
				Headless:     !headful,
				Fingerprint:  fingerprint,
				WindowWidth:  windowWidth,
				WindowHeight: windowHeight,
				Proxy:        proxyURL,
				Timezone:     timezone,
				Locale:       locale,
				WebRTCIp:     webrtcIP,
				StderrPath:   browserLog,
			})
			if err != nil {
				return writeError(cmd, "browser_launch_failed", err.Error(), nil)
			}

			// Wait for the page to be ready first (browser auto-navigates to URL)
			readyCtx, readyCancel := context.WithTimeout(launchCtx, openPageReadyTimeout)
			var targetID string
			if err = waitForOpenPage(readyCtx, process.DebugURL, url); err == nil {
				targetID, err = resolveOpenTarget(readyCtx, process.DebugURL, url)
				if err != nil {
					err = fmt.Errorf("could not pin opened page: %w", err)
				}
			}
			if readyCtx.Err() == context.Canceled {
				err = fmt.Errorf("browser exited before the page was ready: %w", context.Cause(readyCtx))
			}
			readyCancel()
			if err != nil {
				return writeError(cmd, "browser_launch_failed", err.Error(), browserFailureDetails(process.DebugURL, browserLog))
			}

			// Apply device emulation (viewport scale, user-agent, touch) and reload
			if device != nil {
				if err := emulateDeviceAndReload(process.DebugURL, *device, targetID); err != nil {
					return writeError(cmd, "device_emulation_failed", err.Error(), nil)
				}
			}

			if len(parsedCookies) > 0 {
				if err := injectCookiesAndReload(process.DebugURL, url, parsedCookies, targetID); err != nil {
					return writeError(cmd, "cookie_injection_failed", err.Error(), map[string]any{"debug_url": process.DebugURL})
				}
			}
			if savedStorage != nil {
				if err := injectProfileStorage(process.DebugURL, savedStorage, targetID); err != nil {
					return writeError(cmd, "profile_storage_failed", err.Error(), map[string]any{"profile": profileName})
				}
			}

			now := time.Now().UTC()
			record := sessionstore.Record{
				SID:        sid,
				Name:       name,
				URL:        url,
				Profile:    profileName,
				BrowserPID: process.PID,
				DebugURL:   process.DebugURL,
				TargetID:   targetID,
				Headless:   !headful,
				Device:     deviceName,
				Clean:      cleanMode,
				CreatedAt:  now,
				UpdatedAt:  now,
			}
			if err := sessionstore.NewRegistry(state.SessionsDir()).Save(record); err != nil {
				return writeError(cmd, "session_save_failed", err.Error(), map[string]any{"sid": sid})
			}

			registered = true
			return writeJSON(cmd, map[string]any{
				"ok":        true,
				"sid":       sid,
				"target_id": targetID,
				"session":   name,
				"device":    deviceName,
				"browser":   map[string]any{"name": resolved.Browser, "path": resolved.Path, "pid": process.PID, "debug_url": process.DebugURL, "headless": !headful},
				"page":      map[string]any{"url": url},
				"record":    record,
				"next_commands": contextCommandMap(map[string]string{
					"snapshot":   "aget page snapshot -s " + sid,
					"read":       "aget page read -s " + sid,
					"click_ref":  "aget page click -s " + sid + " --ref REF",
					"fill_ref":   "aget page fill -s " + sid + " --ref REF --text TEXT",
					"wait":       "aget page wait -s " + sid + " --text TEXT",
					"get":        "aget page get -s " + sid + " text --ref REF",
					"batch":      "aget batch -s " + sid + " --stdin",
					"click":      "aget page click -s " + sid + " --selector CSS",
					"type":       "aget page type -s " + sid + " --selector CSS --text TEXT",
					"screenshot": "aget page screenshot -s " + sid,
					"close":      "aget session close -s " + sid,
				}, record),
			})
		},
	}
	cmd.Flags().StringVarP(&name, "name", "n", "", "session name")
	cmd.Flags().BoolVar(&headful, "headful", false, "run browser with a visible window")
	cmd.Flags().StringVar(&browserPath, "browser-path", "", "browser binary path")
	cmd.Flags().StringVar(&cookieInput, "cookies", "", "cookies to inject (file path for Netscape format, or inline name=value; pairs)")
	cmd.Flags().StringVar(&profileName, "profile", "", "persistent browser profile to use (created with aget profile create)")
	cmd.Flags().StringVar(&deviceName, "device", "", "device preset: mobile, tablet, or desktop; omitted keeps browser defaults")
	cmd.Flags().BoolVar(&cleanMode, "clean", false, "trim boilerplate noise (cookie banners, nav, duplicates) from page read output in the Go layer; off by default, no page mutation")
	cmd.Flags().StringVar(&proxyURL, "proxy", "", "proxy URL for the browser, e.g. http://user:pass@host:port or socks5://host:port")
	cmd.Flags().StringVar(&timezone, "timezone", "", "fingerprint timezone, e.g. Europe/Berlin; match it to the proxy exit IP")
	cmd.Flags().StringVar(&locale, "locale", "", "fingerprint locale, e.g. de-DE; sets --fingerprint-locale and --lang")
	cmd.Flags().StringVar(&webrtcIP, "webrtc-ip", "", "WebRTC ICE candidate IP override; 'auto' resolves the proxy exit IP (cloakbrowser)")
	configureAgentHelp(cmd)
	return cmd
}

// browserFailureDetails enriches launch errors with the browser log location
// and its tail so license-seat denials and startup crashes stay diagnosable.
func browserFailureDetails(debugURL, logPath string) map[string]any {
	details := map[string]any{"debug_url": debugURL, "browser_log": logPath}
	if tail := tailFile(logPath, 2048); tail != "" {
		details["browser_log_tail"] = tail
	}
	return details
}

// tailFile reads at most the last maxBytes of a log file. Binary and control
// noise is trimmed so the payload stays valid readable JSON text.
func tailFile(path string, maxBytes int64) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return ""
	}
	offset := int64(0)
	if info.Size() > maxBytes {
		offset = info.Size() - maxBytes
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Seek(offset, 0); err != nil {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return ""
	}
	return strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 32 && r != 0x7f {
			return r
		}
		return -1
	}, string(data)), " \n")
}

// emulateDeviceAndReload applies device emulation (viewport scale, user-agent,
// touch) through a direct page-target session and reloads the page so the
// site is re-rendered and re-fetched with the emulated environment. The
// overrides are re-applied on every later connection for the session (see
// pageDriver), because Chrome resets them when the page-target session ends.
func emulateDeviceAndReload(debugURL string, preset devicePreset, targetID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cdpReadyTimeout)
	defer cancel()
	if err := waitForCDPPort(ctx, debugURL); err != nil {
		return fmt.Errorf("browser CDP port not ready: %w", err)
	}
	driver, err := cdp.NewSessionDriverForTarget(ctx, debugURL, targetID)
	if err != nil {
		return fmt.Errorf("cdp device emulation: %w", err)
	}
	defer driver.Close(context.Background())
	if err := driver.ApplyDeviceEmulation(ctx, preset.Width, preset.Height, preset.Scale, preset.UserAgent, preset.Touch, preset.mobile()); err != nil {
		return fmt.Errorf("cdp device emulation: %w", err)
	}
	if err := driver.Reload(ctx, false); err != nil {
		return fmt.Errorf("reload after device emulation: %w", err)
	}
	return nil
}

// waitForCDPPort polls the browser's DevTools Protocol endpoint until
// it responds successfully.
func waitForCDPPort(ctx context.Context, debugURL string) error {
	base := strings.TrimRight(debugURL, "/")
	url := base + "/json/version"

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			return nil
		}

		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
