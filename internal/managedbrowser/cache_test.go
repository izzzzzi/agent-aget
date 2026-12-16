package managedbrowser

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCacheDirUsesOverride(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)

	got, err := CacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Fatalf("CacheRoot() = %q, want %q", got, root)
	}
}

func TestInstallPathsUseVersionAndPlatform(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	entry := Platform{ExecutablePath: "chrome-linux64/chrome"}

	paths, err := PathsForManifest(Manifest{Browser: "chrome-for-testing", Version: "148.0.7778.98"}, "linux-x64", entry)
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(root, "agent-aget", "chrome-for-testing", "148.0.7778.98", "linux-x64")
	if paths.InstallDir != wantDir {
		t.Fatalf("InstallDir = %q, want %q", paths.InstallDir, wantDir)
	}
	if !strings.HasSuffix(paths.Executable, filepath.Join("linux-x64", "chrome-linux64", "chrome")) {
		t.Fatalf("Executable = %q", paths.Executable)
	}
}

func TestInstallPathsUseManifestBrowserAndPlatformVersion(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	manifest := Manifest{
		Browser: "cloakbrowser",
		Version: "146.0.7680.177.4",
		Platforms: map[string]Platform{
			"darwin-arm64": {
				Version:        "145.0.7632.109.2",
				ExecutablePath: "Chromium.app/Contents/MacOS/Chromium",
			},
		},
	}
	entry := manifest.Platforms["darwin-arm64"]

	paths, err := PathsForManifest(manifest, "darwin-arm64", entry)
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(root, "agent-aget", "cloakbrowser", "145.0.7632.109.2", "darwin-arm64")
	if paths.InstallDir != wantDir {
		t.Fatalf("InstallDir = %q, want %q", paths.InstallDir, wantDir)
	}
	if !strings.HasSuffix(paths.Executable, filepath.Join("darwin-arm64", "Chromium.app", "Contents", "MacOS", "Chromium")) {
		t.Fatalf("Executable = %q", paths.Executable)
	}
}

func TestPathsRejectsUnsafeExecutablePath(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)

	tests := []string{
		"/tmp/chrome",
		"../chrome",
		"chrome-linux64/../chrome",
	}
	for _, executablePath := range tests {
		t.Run(executablePath, func(t *testing.T) {
			_, err := PathsForManifest(Manifest{Browser: "chrome-for-testing", Version: "148.0.7778.98"}, "linux-x64", Platform{ExecutablePath: executablePath})
			if err == nil {
				t.Fatalf("PathsForManifest() error = nil, want error")
			}
		})
	}
}

func TestPathsRejectsUnsafeVersionAndPlatform(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	entry := Platform{ExecutablePath: "chrome-linux64/chrome"}

	tests := []struct {
		name     string
		version  string
		platform string
	}{
		{
			name:     "traversal version",
			version:  "../version",
			platform: "linux-x64",
		},
		{
			name:     "traversal platform",
			version:  "148.0.7778.98",
			platform: "../platform",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := PathsForManifest(Manifest{Browser: "chrome-for-testing", Version: tt.version}, tt.platform, entry)
			if err == nil {
				t.Fatalf("PathsForManifest() error = nil, want error")
			}
		})
	}
}

func TestStatusDetectsInstalledExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mode executable checks differ on windows")
	}
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	entry := Platform{ExecutablePath: "chrome-linux64/chrome"}

	paths, err := PathsForManifest(Manifest{Browser: "chrome-for-testing", Version: "148.0.7778.98"}, "linux-x64", entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.Executable), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Executable, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	status := Status(paths)
	if !status.Installed || !status.Executable {
		t.Fatalf("status = %#v, want installed executable", status)
	}
}
