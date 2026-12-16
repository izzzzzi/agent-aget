package managedbrowser

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestMain isolates the package from a real CloakBrowser license key or
// ~/.cloakbrowser/license.key on the developer machine: without this, Install
// tests would silently take the licensed download path.
func TestMain(m *testing.M) {
	for _, env := range []string{licenseKeyEnv, licenseKeyAliasEnv, licenseVersionEnv, licenseVerAliasEnv, releaseChannelEnv} {
		_ = os.Unsetenv(env)
	}
	home, err := os.MkdirTemp("", "aget-managedbrowser-home")
	if err == nil {
		_ = os.Setenv("HOME", home)
		defer os.RemoveAll(home)
	}
	os.Exit(m.Run())
}

func TestLicenseKeyResolution(t *testing.T) {
	t.Run("alias env wins", func(t *testing.T) {
		t.Setenv(licenseKeyAliasEnv, "cb_alias")
		t.Setenv(licenseKeyEnv, "cb_upstream")
		t.Setenv("HOME", t.TempDir())
		if got := LicenseKey(); got != "cb_alias" {
			t.Fatalf("LicenseKey() = %q, want cb_alias", got)
		}
	})
	t.Run("upstream env", func(t *testing.T) {
		t.Setenv(licenseKeyAliasEnv, "")
		t.Setenv(licenseKeyEnv, "cb_upstream")
		t.Setenv("HOME", t.TempDir())
		if got := LicenseKey(); got != "cb_upstream" {
			t.Fatalf("LicenseKey() = %q, want cb_upstream", got)
		}
	})
	t.Run("license.key file", func(t *testing.T) {
		t.Setenv(licenseKeyAliasEnv, "")
		t.Setenv(licenseKeyEnv, "")
		home := t.TempDir()
		t.Setenv("HOME", home)
		dir := filepath.Join(home, ".cloakbrowser")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "license.key"), []byte("cb_file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := LicenseKey(); got != "cb_file" {
			t.Fatalf("LicenseKey() = %q, want cb_file", got)
		}
	})
	t.Run("empty", func(t *testing.T) {
		t.Setenv(licenseKeyAliasEnv, "")
		t.Setenv(licenseKeyEnv, "")
		t.Setenv("HOME", t.TempDir())
		if got := LicenseKey(); got != "" {
			t.Fatalf("LicenseKey() = %q, want empty", got)
		}
	})
}

func TestPinnedProVersion(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		t.Setenv(licenseVerAliasEnv, "")
		t.Setenv(licenseVersionEnv, "")
		v, err := pinnedProVersion()
		if err != nil || v != "" {
			t.Fatalf("pinnedProVersion() = %q, %v", v, err)
		}
	})
	t.Run("valid pin", func(t *testing.T) {
		t.Setenv(licenseVerAliasEnv, "")
		t.Setenv(licenseVersionEnv, "158.0.8127.36.1")
		v, err := pinnedProVersion()
		if err != nil || v != "158.0.8127.36.1" {
			t.Fatalf("pinnedProVersion() = %q, %v", v, err)
		}
	})
	t.Run("invalid pin", func(t *testing.T) {
		t.Setenv(licenseVerAliasEnv, "")
		t.Setenv(licenseVersionEnv, "latest")
		if _, err := pinnedProVersion(); err == nil {
			t.Fatal("expected error for invalid pin")
		}
	})
}

func TestPlatformMappings(t *testing.T) {
	for _, platform := range []string{"darwin-arm64", "darwin-x64", "linux-x64", "linux-arm64", "win32-x64"} {
		tag, err := upstreamPlatformTag(platform)
		if err != nil || tag == "" {
			t.Fatalf("upstreamPlatformTag(%q) = %q, %v", platform, tag, err)
		}
	}
	tag, err := upstreamPlatformTag("win32-x64")
	if err != nil || tag != "windows-x64" {
		t.Fatalf("win32-x64 tag = %q, %v", tag, err)
	}
	if _, err := upstreamPlatformTag("plan9-arm"); err == nil {
		t.Fatal("expected error for unsupported platform")
	}
	if name := proArchiveName("windows-x64"); name != "cloakbrowser-windows-x64.zip" {
		t.Fatalf("proArchiveName(windows-x64) = %q", name)
	}
	if name := proArchiveName("linux-x64"); name != "cloakbrowser-linux-x64.tar.gz" {
		t.Fatalf("proArchiveName(linux-x64) = %q", name)
	}
	if proExecutablePath("darwin") != "Chromium.app/Contents/MacOS/Chromium" {
		t.Fatal("darwin executable path")
	}
	if proExecutablePath("windows") != "chrome.exe" {
		t.Fatal("windows executable path")
	}
	if proExecutablePath("linux") != "chrome" {
		t.Fatal("linux executable path")
	}
}

// fakeProServer serves the cloakbrowser.dev API surface for tests.
type fakeProServer struct {
	*httptest.Server
	pub             ed25519.PublicKey
	priv            ed25519.PrivateKey
	version         string
	manifestVersion string
	archive         []byte
	archiveName     string
	gotAuth         string
	gotPlatform     string
	validateValid   bool
}

func newFakeProServer(t *testing.T, version string) *fakeProServer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeProServer{version: version, pub: pub, priv: priv, validateValid: true}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/license/validate", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"valid": f.validateValid, "plan": "free", "expires": nil})
	})
	mux.HandleFunc("/api/download/version", func(w http.ResponseWriter, r *http.Request) {
		f.gotPlatform = r.Header.Get("X-Platform")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": version, "requested_channel": "stable", "resolved_channel": "stable", "fallback": false})
	})
	mux.HandleFunc("/api/download/"+version, func(w http.ResponseWriter, r *http.Request) {
		f.gotAuth = r.Header.Get("Authorization")
		f.gotPlatform = r.Header.Get("X-Platform")
		_, _ = w.Write(f.archive)
	})
	mux.HandleFunc("/releases/pro/chromium-v"+version+"/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(f.manifest()))
	})
	mux.HandleFunc("/releases/pro/chromium-v"+version+"/SHA256SUMS.sig", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(f.manifest())))))
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeProServer) manifest() string {
	v := f.version
	if f.manifestVersion != "" {
		v = f.manifestVersion
	}
	sum := sha256.Sum256(f.archive)
	return "version=" + v + "\n" + hex.EncodeToString(sum[:]) + "  " + f.archiveName + "\n"
}

func useFakeProServer(t *testing.T, f *fakeProServer) {
	t.Helper()
	oldBase, oldKeys := proBaseURL, proSigningPubKeysB64
	proBaseURL = f.URL
	proSigningPubKeysB64 = []string{base64.StdEncoding.EncodeToString(f.pub)}
	t.Cleanup(func() {
		proBaseURL = oldBase
		proSigningPubKeysB64 = oldKeys
	})
	t.Setenv(licenseVerAliasEnv, "")
	t.Setenv(licenseVersionEnv, "")
	t.Setenv(releaseChannelEnv, "")
}

func TestInstallProEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar.gz fixture is not the windows archive format")
	}
	platform := CurrentPlatformKey()
	tag, err := upstreamPlatformTag(platform)
	if err != nil {
		t.Fatal(err)
	}
	version := "158.0.8127.36.1"
	archiveName := proArchiveName(tag)
	execRel := proExecutablePath(runtime.GOOS)

	f := newFakeProServer(t, version)
	f.archiveName = archiveName
	f.archive = makeTarGz(t, execRel, "#!/bin/sh\nexit 0\n", 0o755)
	useFakeProServer(t, f)

	t.Setenv(CacheEnv, t.TempDir())
	t.Setenv(licenseKeyEnv, "cb_test_key")
	t.Setenv(licenseKeyAliasEnv, "")
	t.Setenv("HOME", t.TempDir())

	manifest, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	result, err := Install(context.Background(), manifest, platform)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !result.OK || result.Version != version || result.Browser != "cloakbrowser" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if f.gotAuth != "Bearer cb_test_key" {
		t.Fatalf("Authorization = %q", f.gotAuth)
	}
	if f.gotPlatform != tag {
		t.Fatalf("X-Platform = %q, want %q", f.gotPlatform, tag)
	}
	if got := readProMarker(platform); got != version {
		t.Fatalf("marker = %q, want %q", got, version)
	}
	pro, ok := ProManifest()
	if !ok || pro.Version != version {
		t.Fatalf("ProManifest = %+v, %v", pro, ok)
	}
	paths, err := PathsForManifest(pro, platform, pro.Platforms[platform])
	if err != nil {
		t.Fatal(err)
	}
	if status := Status(paths); !status.Installed || !status.Executable {
		t.Fatalf("installed pro binary missing: %+v", status)
	}

	// Second install is a no-op.
	again, err := Install(context.Background(), manifest, platform)
	if err != nil || !again.AlreadyInstalled {
		t.Fatalf("second Install = %+v, %v", again, err)
	}
}

func TestInstallProRejectsInvalidKey(t *testing.T) {
	platform := CurrentPlatformKey()
	f := newFakeProServer(t, "158.0.8127.36.1")
	f.validateValid = false
	useFakeProServer(t, f)
	t.Setenv(CacheEnv, t.TempDir())
	t.Setenv(licenseKeyEnv, "cb_bad")
	t.Setenv(licenseKeyAliasEnv, "")
	t.Setenv("HOME", t.TempDir())

	manifest, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	_, err = Install(context.Background(), manifest, platform)
	if err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected invalid license error, got %v", err)
	}
}

func TestVerifyProDownloadFailures(t *testing.T) {
	platform := CurrentPlatformKey()
	tag, _ := upstreamPlatformTag(platform)
	archiveName := proArchiveName(tag)
	version := "158.0.8127.36.1"

	writeArchive := func() string {
		dir := t.TempDir()
		p := filepath.Join(dir, archiveName)
		if err := os.WriteFile(p, makeTarGz(t, "chrome", "x", 0o755), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("bad signature", func(t *testing.T) {
		f := newFakeProServer(t, version)
		f.archiveName = archiveName
		f.archive = makeTarGz(t, "chrome", "x", 0o755)
		useFakeProServer(t, f)
		old := proSigningPubKeysB64
		proSigningPubKeysB64 = []string{base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))}
		t.Cleanup(func() { proSigningPubKeysB64 = old })
		err := newProClient().VerifyProDownload(context.Background(), version, writeArchive(), archiveName)
		if err == nil || !strings.Contains(err.Error(), "signature") {
			t.Fatalf("expected signature failure, got %v", err)
		}
	})

	t.Run("version mismatch", func(t *testing.T) {
		f := newFakeProServer(t, version)
		f.archiveName = archiveName
		f.archive = makeTarGz(t, "chrome", "x", 0o755)
		f.manifestVersion = "999.0.0.0"
		useFakeProServer(t, f)
		err := newProClient().VerifyProDownload(context.Background(), version, writeArchive(), archiveName)
		if err == nil || !strings.Contains(err.Error(), "version") {
			t.Fatalf("expected version mismatch, got %v", err)
		}
	})

	t.Run("checksum mismatch", func(t *testing.T) {
		f := newFakeProServer(t, version)
		f.archiveName = archiveName
		f.archive = []byte("signed-content")
		useFakeProServer(t, f)
		// Archive on disk differs from what the manifest hashes.
		err := newProClient().VerifyProDownload(context.Background(), version, writeArchive(), archiveName)
		if err == nil || !strings.Contains(err.Error(), "sha256") {
			t.Fatalf("expected checksum failure, got %v", err)
		}
	})
}

func TestInstallProFreeKeyDropsVersionPin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar.gz fixture is not the windows archive format")
	}
	platform := CurrentPlatformKey()
	tag, err := upstreamPlatformTag(platform)
	if err != nil {
		t.Fatal(err)
	}
	latest := "158.0.8127.36.1"
	f := newFakeProServer(t, latest)
	f.archiveName = proArchiveName(tag)
	f.archive = makeTarGz(t, proExecutablePath(runtime.GOOS), "#!/bin/sh\nexit 0\n", 0o755)
	useFakeProServer(t, f)

	// Free key + a stale pin: upstream force-serves latest, so the pin must be
	// dropped or the download/manifest verification mismatches and fails.
	t.Setenv(licenseVersionEnv, "146.0.7680.177.4")
	t.Setenv(CacheEnv, t.TempDir())
	t.Setenv(licenseKeyEnv, "cb_test_key")
	t.Setenv(licenseKeyAliasEnv, "")
	t.Setenv("HOME", t.TempDir())

	manifest, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	result, err := Install(context.Background(), manifest, platform)
	if err != nil {
		t.Fatalf("Install with free key + pin must drop the pin and succeed: %v", err)
	}
	if result.Version != latest {
		t.Fatalf("Version = %q, want latest %q (pin dropped for free key)", result.Version, latest)
	}
}
