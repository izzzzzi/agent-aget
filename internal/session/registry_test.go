package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestRegistrySaveGetListDelete(t *testing.T) {
	registry := NewRegistry(filepath.Join(t.TempDir(), "sessions"))
	record := Record{
		SID:        "abc12345",
		Name:       "work",
		URL:        "https://example.com",
		Title:      "Example",
		BrowserPID: 123,
		DebugURL:   "http://127.0.0.1:9222",
		Headless:   true,
		CreatedAt:  time.Unix(10, 0).UTC(),
		UpdatedAt:  time.Unix(20, 0).UTC(),
	}

	if err := registry.Save(record); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	got, err := registry.Get("abc12345")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != record {
		t.Fatalf("Get() = %+v, want %+v", got, record)
	}

	records, err := registry.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("len(List()) = %d, want 1", len(records))
	}
	if records[0] != record {
		t.Fatalf("List()[0] = %+v, want %+v", records[0], record)
	}

	if err := registry.Delete("abc12345"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	_, err = registry.Get("abc12345")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() after Delete() error = %v, want ErrNotFound", err)
	}
}

func TestRegistrySaveDoesNotFollowExistingSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "abc12345.json")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := NewRegistry(dir).Save(Record{SID: "abc12345", TargetID: "selected"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "unchanged" {
		t.Fatal("saving session followed a symlink outside registry")
	}
}

func TestRegistryRejectsInvalidSIDs(t *testing.T) {
	registry := NewRegistry(filepath.Join(t.TempDir(), "sessions"))
	invalidSIDs := []string{
		"../outside",
		"a/b",
		"",
		"abc1234/",
		"abc;rm",
		"abc def",
		"abc$(touch x)",
		"abc|cat",
		"a",
		"abc1234",
		"abc123456",
		"ABC12345",
		"Abc12345",
		"abcdefgh",
	}

	for _, sid := range invalidSIDs {
		t.Run(fmt.Sprintf("%q", sid), func(t *testing.T) {
			record := Record{SID: sid}

			if err := registry.Save(record); !errors.Is(err, ErrInvalidSID) {
				t.Fatalf("Save() error = %v, want ErrInvalidSID", err)
			}

			if _, err := registry.Get(sid); !errors.Is(err, ErrInvalidSID) {
				t.Fatalf("Get() error = %v, want ErrInvalidSID", err)
			}

			if err := registry.Delete(sid); !errors.Is(err, ErrInvalidSID) {
				t.Fatalf("Delete() error = %v, want ErrInvalidSID", err)
			}
		})
	}
}

func TestRegistrySaveTightensExistingPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows does not expose Unix permission bits")
	}

	dir := filepath.Join(t.TempDir(), "sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	path := filepath.Join(dir, "abc12345.json")
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	registry := NewRegistry(dir)
	if err := registry.Save(Record{SID: "abc12345"}); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if got, want := dirInfo.Mode().Perm(), os.FileMode(0o700); got != want {
		t.Fatalf("dir mode = %v, want %v", got, want)
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(file) error = %v", err)
	}
	if got, want := fileInfo.Mode().Perm(), os.FileMode(0o600); got != want {
		t.Fatalf("file mode = %v, want %v", got, want)
	}
}

func TestRegistryListSkipsCorruptFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	registry := NewRegistry(dir)
	record := Record{
		SID:        "abc12345",
		URL:        "https://example.com",
		BrowserPID: 123,
		CreatedAt:  time.Unix(10, 0).UTC(),
		UpdatedAt:  time.Unix(20, 0).UTC(),
	}
	if err := registry.Save(record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cafebabe.json"), []byte("{not valid json"), 0600); err != nil {
		t.Fatal(err)
	}

	records, err := registry.List()
	if err != nil {
		t.Fatalf("List() error = %v, want nil despite corrupt file", err)
	}
	if len(records) != 1 || records[0] != record {
		t.Fatalf("List() = %+v, want only the valid record", records)
	}
}
