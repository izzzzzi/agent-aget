package state

import (
	"os"
	"path/filepath"
	"runtime"
)

func BaseDir() string {
	if override := os.Getenv("AGET_STATE_DIR"); override != "" {
		return override
	}

	switch runtime.GOOS {
	case "windows":
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			return filepath.Join(localAppData, "aget")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, "Library", "Application Support", "aget")
		}
	default:
		if xdgStateHome := os.Getenv("XDG_STATE_HOME"); xdgStateHome != "" {
			return filepath.Join(xdgStateHome, "aget")
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, ".local", "state", "aget")
		}
	}

	return "aget"
}

func SessionsDir() string {
	return filepath.Join(BaseDir(), "sessions")
}

func ArtifactsDir() string {
	return filepath.Join(BaseDir(), "artifacts")
}

func SnapshotsDir() string {
	return filepath.Join(BaseDir(), "snapshots")
}

func ProfilesDir() string {
	return filepath.Join(BaseDir(), "profiles")
}

func ProfileMetaPath() string {
	return filepath.Join(ProfilesDir(), "profiles.json")
}

func ProfileUserDataDir(name string) string {
	return filepath.Join(ProfilesDir(), name)
}

// ProfileCookieFile returns the path to the cookie file saved alongside a profile.
// This file is written by profile create --cookies and read by open --profile.
func ProfileCookieFile(name string) string {
	return filepath.Join(ProfilesDir(), name+".cookies")
}

// NetworkDir returns the directory for captured network request logs.
func NetworkDir() string {
	return filepath.Join(BaseDir(), "network")
}

// NetworkLogPath returns the path to the network capture log for a session.
func NetworkLogPath(sid string) string {
	return filepath.Join(NetworkDir(), sid+".jsonl")
}

// NetworkPIDPath returns the path to the network capture PID file for a session.
func NetworkPIDPath(sid string) string {
	return filepath.Join(NetworkDir(), sid+".pid")
}

// NetworkErrPath returns the path to the network listener stderr log for a session.
func NetworkErrPath(sid string) string {
	return filepath.Join(NetworkDir(), sid+".err")
}

// NetworkReadyPath returns the path to the listener-ready marker for a session.
// The detached listener writes it once the Network domain is enabled;
// `start` polls for it before returning so capture does not miss early requests.
func NetworkReadyPath(sid string) string {
	return filepath.Join(NetworkDir(), sid+".ready")
}

// ProfileStorageFile returns the path to the localStorage backup for a profile.
func ProfileStorageFile(name string) string {
	return filepath.Join(ProfilesDir(), name+".storage")
}

func LogsDir() string {
	return filepath.Join(BaseDir(), "logs")
}

// BrowserLogPath returns the browser stdout/stderr log for a session. The log
// is the primary diagnostic when the browser exits during launch (for example
// when a CloakBrowser license seat is denied).
func BrowserLogPath(sid string) string {
	return filepath.Join(LogsDir(), "browser-"+sid+".log")
}

func ConsoleDir() string               { return filepath.Join(BaseDir(), "console") }
func ConsoleLogPath(sid string) string { return filepath.Join(ConsoleDir(), sid+".jsonl") }
