package managedbrowser

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// CloakBrowser Pro distribution (cloakbrowser.dev). Free and Pro license keys
// both download the latest signed Chromium build through this API; the binary
// itself enforces concurrent-session limits. Keyless installs keep using the
// pinned GitHub-release manifest (the last free keyless build).
const (
	proBaseURLDefault   = "https://cloakbrowser.dev"
	licenseKeyEnv       = "CLOAKBROWSER_LICENSE_KEY"
	licenseKeyAliasEnv  = "AGET_CLOAKBROWSER_LICENSE_KEY"
	licenseVersionEnv   = "CLOAKBROWSER_VERSION"
	licenseVerAliasEnv  = "AGET_CLOAKBROWSER_VERSION"
	releaseChannelEnv   = "CLOAKBROWSER_RELEASE_CHANNEL"
	licenseValidatePath = "/api/license/validate"
	proVersionPath      = "/api/download/version"
	proReleasePathTmpl  = "/releases/pro/chromium-v%s"

	proAPIIdleTimeout = 15 * time.Second
)

// proSigningPubKeysB64 are the pinned Ed25519 public keys CloakHQ uses to sign
// SHA256SUMS manifests. Mirrors BINARY_SIGNING_PUBKEYS in the upstream wrapper
// (js/src/config.ts); multiple keys may be added for rotation. A var so tests
// can pin a throwaway key.
var proSigningPubKeysB64 = []string{"MKFKwIhUcKWq5xTuNA0Ovg99njcDEcEJvmWYYhApvaU="}

// proBaseURL is a var so tests can point the client at an httptest server.
var proBaseURL = proBaseURLDefault

var versionPinPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+){3,4}$`)

// LicenseKey resolves the CloakBrowser license key: explicit aget alias env,
// upstream env, then ~/.cloakbrowser/license.key. Returns "" when unset.
func LicenseKey() string {
	for _, env := range []string{licenseKeyAliasEnv, licenseKeyEnv} {
		if key := strings.TrimSpace(os.Getenv(env)); key != "" {
			return key
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(home, ".cloakbrowser", "license.key"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// pinnedProVersion returns an explicit Chromium version pin from the
// environment, or "" for latest. Invalid pins are an error upstream-style.
func pinnedProVersion() (string, error) {
	for _, env := range []string{licenseVerAliasEnv, licenseVersionEnv} {
		raw := strings.TrimSpace(os.Getenv(env))
		if raw == "" {
			continue
		}
		if !versionPinPattern.MatchString(raw) {
			return "", fmt.Errorf("invalid browser version pin %q: use a full numeric Chromium version, e.g. '158.0.8127.36.1'", raw)
		}
		return raw, nil
	}
	return "", nil
}

func proReleaseChannel() string {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(releaseChannelEnv)), "preview") {
		return "preview"
	}
	return "stable"
}

// upstreamPlatformTag maps the aget platform key to the tag the
// cloakbrowser.dev API expects (note: windows-x64, not win32-x64).
func upstreamPlatformTag(platform string) (string, error) {
	switch platform {
	case "darwin-arm64", "darwin-x64", "linux-x64", "linux-arm64":
		return platform, nil
	case "win32-x64":
		return "windows-x64", nil
	default:
		return "", fmt.Errorf("unsupported cloakbrowser platform: %s", platform)
	}
}

// proExecutablePath is the executable location inside the Pro archive,
// matching the upstream wrapper layout.
func proExecutablePath(goos string) string {
	switch goos {
	case "darwin":
		return "Chromium.app/Contents/MacOS/Chromium"
	case "windows":
		return "chrome.exe"
	default:
		return "chrome"
	}
}

func proArchiveName(platformTag string) string {
	if platformTag == "windows-x64" {
		return "cloakbrowser-windows-x64.zip"
	}
	return "cloakbrowser-" + platformTag + ".tar.gz"
}

// proMarker records which Pro build was installed so Resolve/status can find
// it without a license round-trip.
func proMarkerPath(platform string) (string, error) {
	root, err := CacheRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "agent-aget", "cloakbrowser", ".pro_version_"+platform), nil
}

func writeProMarker(platform, version string) error {
	path, err := proMarkerPath(platform)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(version+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readProMarker(platform string) string {
	path, err := proMarkerPath(platform)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// ProManifest synthesizes a Manifest for the Pro build recorded by the
// install marker, so Resolve/status/path treat it like the bundled one.
func ProManifest() (Manifest, bool) {
	platform := CurrentPlatformKey()
	version := readProMarker(platform)
	if version == "" || !versionPinPattern.MatchString(version) {
		return Manifest{}, false
	}
	return Manifest{
		Browser: "cloakbrowser",
		Version: version,
		Platforms: map[string]Platform{
			platform: {ExecutablePath: proExecutablePath(runtime.GOOS)},
		},
	}, true
}

type proClient struct {
	base string
	http *http.Client
}

func newProClient() *proClient {
	return &proClient{
		base: strings.TrimRight(proBaseURL, "/"),
		http: &http.Client{},
	}
}

func (c *proClient) doJSON(ctx context.Context, method, url string, body any, headers map[string]string, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("cloakbrowser API %s: unexpected HTTP status %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// ValidateLicense checks a key against the license server.
func (c *proClient) ValidateLicense(ctx context.Context, key string) (valid bool, plan string, err error) {
	ctx, cancel := context.WithTimeout(ctx, proAPIIdleTimeout)
	defer cancel()
	var out struct {
		Valid   bool   `json:"valid"`
		Plan    string `json:"plan"`
		Expires string `json:"expires"`
	}
	err = c.doJSON(ctx, http.MethodPost, c.base+licenseValidatePath, map[string]string{"license_key": key}, nil, &out)
	return out.Valid, out.Plan, err
}

// LatestVersion resolves the newest Pro build for the platform.
func (c *proClient) LatestVersion(ctx context.Context, platformTag, channel string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, proAPIIdleTimeout)
	defer cancel()
	url := c.base + proVersionPath
	if channel == "preview" {
		url += "?channel=preview"
	}
	var out struct {
		Version string `json:"version"`
	}
	err := c.doJSON(ctx, http.MethodGet, url, nil, map[string]string{"X-Platform": platformTag}, &out)
	if err != nil {
		return "", err
	}
	if !versionPinPattern.MatchString(out.Version) {
		return "", errors.New("cloakbrowser API returned an invalid version")
	}
	return out.Version, nil
}

// Download fetches the signed build archive for a version.
func (c *proClient) Download(ctx context.Context, version, key, platformTag, destination string) error {
	url := fmt.Sprintf("%s/api/download/%s", c.base, version)
	if err := validateDownloadURL(url); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Platform", platformTag)
	client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return validateDownloadURL(r.URL.String())
	}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("cloakbrowser download: unexpected HTTP status %s", resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	file, err := os.Create(destination)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(file, resp.Body)
	return err
}

var checksumLinePattern = regexp.MustCompile(`(?i)^([a-f0-9]{64})\s+\*?(.+)$`)

// VerifyProDownload authenticates a downloaded archive: fetch the signed
// SHA256SUMS manifest, verify its Ed25519 signature against the pinned key,
// bind the manifest to the requested version, then check the archive hash.
// Fails closed — a tampered manifest or archive is an error, never a skip.
func (c *proClient) VerifyProDownload(ctx context.Context, version, archivePath, archiveName string) error {
	ctx, cancel := context.WithTimeout(ctx, proAPIIdleTimeout)
	defer cancel()
	base := fmt.Sprintf("%s"+proReleasePathTmpl, c.base, version)
	manifestBytes, err := c.fetchBytes(ctx, base+"/SHA256SUMS")
	if err != nil {
		return fmt.Errorf("fetch SHA256SUMS: %w", err)
	}
	sigBytes, err := c.fetchBytes(ctx, base+"/SHA256SUMS.sig")
	if err != nil {
		return fmt.Errorf("fetch SHA256SUMS.sig: %w", err)
	}
	if err := verifyManifestSignature(manifestBytes, sigBytes); err != nil {
		return err
	}
	manifest := string(manifestBytes)
	foundVersion := false
	expectedHash := ""
	for _, raw := range strings.Split(manifest, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "version=") {
			if strings.TrimSpace(strings.TrimPrefix(line, "version=")) == version {
				foundVersion = true
			}
			continue
		}
		m := checksumLinePattern.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if strings.TrimSpace(m[2]) == archiveName {
			expectedHash = strings.ToLower(m[1])
		}
	}
	if !foundVersion {
		return fmt.Errorf("SHA256SUMS manifest does not match requested version %s", version)
	}
	if expectedHash == "" {
		return fmt.Errorf("SHA256SUMS manifest has no entry for %s", archiveName)
	}
	return verifySHA256(archivePath, expectedHash)
}

func (c *proClient) fetchBytes(ctx context.Context, url string) ([]byte, error) {
	if err := validateDownloadURL(url); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func verifyManifestSignature(manifestBytes, sigBytes []byte) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigBytes)))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("SHA256SUMS.sig is not valid base64 or wrong length")
	}
	for _, keyB64 := range proSigningPubKeysB64 {
		pubKey, err := base64.StdEncoding.DecodeString(keyB64)
		if err != nil || len(pubKey) != ed25519.PublicKeySize {
			continue
		}
		if ed25519.Verify(ed25519.PublicKey(pubKey), manifestBytes, sig) {
			return nil
		}
	}
	return errors.New("SHA256SUMS signature verification failed")
}

// installPro downloads and installs the licensed latest (or pinned) Pro build.
func installPro(ctx context.Context, key, platform string) (InstallResult, error) {
	platformTag, err := upstreamPlatformTag(platform)
	if err != nil {
		return InstallResult{}, err
	}
	version, err := pinnedProVersion()
	if err != nil {
		return InstallResult{}, err
	}
	client := newProClient()

	valid, plan, err := client.ValidateLicense(ctx, key)
	if err != nil {
		return InstallResult{}, fmt.Errorf("license validation failed: %w", err)
	}
	if !valid {
		return InstallResult{}, errors.New("cloakbrowser license key is invalid or expired; check CLOAKBROWSER_LICENSE_KEY or ~/.cloakbrowser/license.key")
	}
	// A free key always tracks the latest build (upstream behavior — the
	// server force-serves latest, so a pinned manifest would mismatch the
	// served bytes), so a version pin is dropped.
	if plan == "free" {
		version = ""
	}
	if version == "" {
		version, err = client.LatestVersion(ctx, platformTag, proReleaseChannel())
		if err != nil {
			return InstallResult{}, fmt.Errorf("resolve latest cloakbrowser version: %w", err)
		}
	}
	paths, err := paths("cloakbrowser", version, platform, Platform{ExecutablePath: proExecutablePath(runtime.GOOS)})
	if err != nil {
		return InstallResult{}, err
	}
	if status := Status(paths); status.Installed && status.Executable {
		if err := writeProMarker(platform, version); err != nil {
			return InstallResult{}, err
		}
		return InstallResult{OK: true, Browser: "cloakbrowser", Version: version, Platform: platform, Path: paths.Executable, CacheDir: paths.CacheRoot, AlreadyInstalled: true}, nil
	}
	archiveName := proArchiveName(platformTag)
	if err := os.MkdirAll(paths.CacheRoot, 0o700); err != nil {
		return InstallResult{}, err
	}
	tmp, err := os.MkdirTemp(paths.CacheRoot, "agent-aget-browser-")
	if err != nil {
		return InstallResult{}, err
	}
	defer os.RemoveAll(tmp)
	archivePath := filepath.Join(tmp, archiveName)
	if err := client.Download(ctx, version, key, platformTag, archivePath); err != nil {
		return InstallResult{}, fmt.Errorf("download browser archive: %w", err)
	}
	if err := client.VerifyProDownload(ctx, version, archivePath, archiveName); err != nil {
		return InstallResult{}, err
	}
	result, err := installArchive(tmp, archivePath, archiveName, paths, "cloakbrowser", version, platform)
	if err != nil {
		return InstallResult{}, err
	}
	if err := writeProMarker(platform, version); err != nil {
		return InstallResult{}, err
	}
	return result, nil
}
