package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEncryptedSidecarFailsClosed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "example.cookies")
	key := strings.Repeat("01", 32)
	t.Setenv("AGET_ENCRYPTION_KEY", key)
	if err := NewStore(filepath.Join(filepath.Dir(p), "profiles.json")).SaveExport("example", []byte(`{"synthetic":"value"}`), nil, false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if strings.Contains(string(raw), "synthetic") {
		t.Fatal("plaintext persisted")
	}
	got, err := ReadSidecar(p)
	if err != nil || string(got) != `{"synthetic":"value"}` {
		t.Fatal("roundtrip failed")
	}
	for _, k := range []string{"", strings.Repeat("02", 32), "bad"} {
		t.Setenv("AGET_ENCRYPTION_KEY", k)
		if _, err := ReadSidecar(p); err == nil {
			t.Fatal("accepted unavailable/wrong key")
		}
	}
	t.Setenv("AGET_ENCRYPTION_KEY", key)
	raw[len(raw)-3] ^= 1
	os.WriteFile(p, raw, 0600)
	if _, err := ReadSidecar(p); err == nil {
		t.Fatal("accepted tamper")
	}
}
func TestSidecarInvalidKeyPreservesPrevious(t *testing.T) {
	p := filepath.Join(t.TempDir(), "example.cookies")
	os.WriteFile(p, []byte("previous"), 0600)
	t.Setenv("AGET_ENCRYPTION_KEY", "bad")
	if NewStore(filepath.Join(filepath.Dir(p), "profiles.json")).SaveExport("example", []byte("new"), nil, false) == nil {
		t.Fatal("accepted invalid key")
	}
	got, _ := os.ReadFile(p)
	if string(got) != "previous" {
		t.Fatal("lost previous state")
	}
}
func TestEncryptedOverwriteNeedsKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "example.cookies")
	t.Setenv("AGET_ENCRYPTION_KEY", strings.Repeat("01", 32))
	if err := NewStore(filepath.Join(filepath.Dir(p), "profiles.json")).SaveExport("example", []byte("synthetic"), nil, false); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	t.Setenv("AGET_ENCRYPTION_KEY", "")
	if NewStore(filepath.Join(filepath.Dir(p), "profiles.json")).SaveExport("example", []byte("plain"), nil, false) == nil {
		t.Fatal("silently replaced encrypted sidecar")
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Fatal("changed rejected write")
	}
}
func TestEncryptMigrationAndPrivateAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "profiles.json"))
	if err := store.Create("example", true); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "example.cookies")
	os.WriteFile(p, []byte("synthetic"), 0644)
	t.Setenv("AGET_ENCRYPTION_KEY", strings.Repeat("01", 32))
	if err := store.EncryptSidecars("example", p); err != nil {
		t.Fatal(err)
	}
	got, err := ReadSidecar(p)
	if err != nil || string(got) != "synthetic" {
		t.Fatal("migration failed")
	}
	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0600 {
		t.Fatal("nonprivate sidecar")
	}
	linked := filepath.Join(dir, "linked")
	if err := os.Symlink(p, linked); err == nil {
		if WritePrivate(linked, []byte("bad")) == nil {
			t.Fatal("followed symlink")
		}
	}
}
func TestSidecarSaveWaitsForMigrationLock(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "example.cookies")
	os.WriteFile(p, []byte("previous"), 0600)
	t.Setenv("AGET_ENCRYPTION_KEY", strings.Repeat("01", 32))
	encrypted, err := encodeSidecar([]byte("migrated"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGET_ENCRYPTION_KEY", "")
	release, err := NewStore(filepath.Join(dir, "profiles.json")).lock()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { release() }()
	done := make(chan error, 1)
	go func() {
		done <- NewStore(filepath.Join(filepath.Dir(p), "profiles.json")).SaveExport("example", []byte("plain"), nil, false)
	}()
	select {
	case <-done:
		t.Fatal("save ignored migration lock")
	case <-time.After(50 * time.Millisecond):
	}
	if err := WritePrivate(p, encrypted); err != nil {
		t.Fatal(err)
	}
	release()
	release = func() {}
	if err := <-done; err == nil {
		t.Fatal("no-key save overwrote migrated state")
	}
	got, _ := os.ReadFile(p)
	if string(got) != string(encrypted) {
		t.Fatal("encrypted state changed")
	}
}
func TestSidecarPairPreflightsBeforeReplacement(t *testing.T) {
	dir := t.TempDir()
	cookiePath := filepath.Join(dir, "example.cookies")
	storagePath := filepath.Join(dir, "example.storage")
	os.WriteFile(cookiePath, []byte("previous"), 0600)
	t.Setenv("AGET_ENCRYPTION_KEY", strings.Repeat("01", 32))
	if err := NewStore(filepath.Join(dir, "profiles.json")).SaveExport("example", []byte("previous"), []byte("synthetic"), false); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(storagePath)
	beforeCookie, _ := os.ReadFile(cookiePath)
	t.Setenv("AGET_ENCRYPTION_KEY", "")
	if err := NewStore(filepath.Join(dir, "profiles.json")).SaveExport("example", []byte("new"), []byte("new"), false); err == nil {
		t.Fatal("pair ignored encrypted state")
	}
	cookie, _ := os.ReadFile(cookiePath)
	storage, _ := os.ReadFile(storagePath)
	if string(cookie) != string(beforeCookie) || string(storage) != string(before) {
		t.Fatal("rejected pair write modified state")
	}
}
