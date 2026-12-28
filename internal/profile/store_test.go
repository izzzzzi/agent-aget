package profile

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCreateAndList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	store := NewStore(path)

	if err := store.Create("ozon", true); err != nil {
		t.Fatal(err)
	}

	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Name != "ozon" || !records[0].CookiesImported {
		t.Fatalf("records = %#v", records)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("profiles.json is empty")
	}
}

func TestCreateDuplicate(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "profiles.json"))
	if err := store.Create("ozon", false); err != nil {
		t.Fatal(err)
	}
	err := store.Create("ozon", false)
	if !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
}

func TestGet(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "profiles.json"))
	if err := store.Create("samokat", true); err != nil {
		t.Fatal(err)
	}

	rec, err := store.Get("samokat")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Name != "samokat" || !rec.CookiesImported {
		t.Fatalf("record = %#v", rec)
	}

	_, err = store.Get("missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestDelete(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "profiles.json"))
	if err := store.Create("ozon", false); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("ozon"); err != nil {
		t.Fatal(err)
	}
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %#v", records)
	}

	err = store.Delete("missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestEmptyList(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "profiles.json"))
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %#v", records)
	}
}

func TestEnsureFingerprintStable(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "profiles.json"))
	if err := store.Create("ozon", false); err != nil {
		t.Fatal(err)
	}

	calls := 0
	generate := func() string {
		calls++
		return "seed-1"
	}

	first, err := store.EnsureFingerprint("ozon", generate)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.EnsureFingerprint("ozon", generate)
	if err != nil {
		t.Fatal(err)
	}
	if first != "seed-1" || second != "seed-1" {
		t.Fatalf("fingerprints = %q, %q; want stable seed-1", first, second)
	}
	if calls != 1 {
		t.Fatalf("generate called %d times, want 1", calls)
	}

	rec, err := store.Get("ozon")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Fingerprint != "seed-1" {
		t.Fatalf("stored fingerprint = %q, want seed-1", rec.Fingerprint)
	}
}

func TestEnsureFingerprintMissingProfile(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "profiles.json"))
	_, err := store.EnsureFingerprint("missing", func() string { return "x" })
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestUnsafeNamesRejectedByAllAccessors(t *testing.T) {
	for _, name := range []string{"profiles.json", "PROFILES.JSON.lock", "x.Cookies", "x.storage", "deadbeef", "profiles.json.", ".", "..", "a/b", `a\b`} {
		store := NewStore(filepath.Join(t.TempDir(), "profiles.json"))
		for action, call := range map[string]func() error{
			"validate":    func() error { return ValidateName(name) },
			"create":      func() error { return store.Create(name, false) },
			"get":         func() error { _, err := store.Get(name); return err },
			"delete":      func() error { return store.Delete(name) },
			"fingerprint": func() error { _, err := store.EnsureFingerprint(name, func() string { return "seed" }); return err },
		} {
			if err := call(); !errors.Is(err, ErrInvalidName) {
				t.Errorf("%s(%q) = %v; want ErrInvalidName", action, name, err)
			}
		}
	}
}

func TestStoreConcurrentProcesses(t *testing.T) {
	if meta := os.Getenv("AGET_PROFILE_TEST_META"); meta != "" {
		gate := os.Getenv("AGET_PROFILE_TEST_GATE")
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("gate timeout")
			}
			time.Sleep(time.Millisecond)
		}
		store := NewStore(meta)
		for i := 0; i < 20; i++ {
			if err := store.Create(fmt.Sprintf("worker-%s-%d", os.Getenv("AGET_PROFILE_TEST_WORKER"), i), false); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	dir := t.TempDir()
	meta := filepath.Join(dir, "profiles.json")
	gate := filepath.Join(dir, "gate")
	var commands []*exec.Cmd
	for i := 0; i < 8; i++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestStoreConcurrentProcesses$")
		cmd.Env = append(os.Environ(), "AGET_PROFILE_TEST_META="+meta, "AGET_PROFILE_TEST_GATE="+gate, fmt.Sprintf("AGET_PROFILE_TEST_WORKER=%d", i))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		commands = append(commands, cmd)
	}
	if err := os.WriteFile(gate, []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	records, err := NewStore(meta).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 160 {
		t.Fatalf("retained %d profiles, want 160", len(records))
	}
}

func TestExportRecoveryAfterPartialWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	s := NewStore(path)
	t.Setenv("AGET_ENCRYPTION_KEY", "")
	if err := s.SaveExport("work", []byte("old"), []byte("old"), false); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(path+".pending", []byte(`{"Name":"work","Cookies":"bmV3","Storage":"bmV3"}`)); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(filepath.Join(dir, "work.cookies"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(path).Get("work"); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".storage", ".cookies"} {
		if data, err := ReadSidecar(filepath.Join(dir, "work"+ext)); err != nil || string(data) != "new" {
			t.Fatal(ext, err)
		}
	}
	if _, err := os.Stat(path + ".pending"); !os.IsNotExist(err) {
		t.Fatal("pending journal not cleared")
	}
}

func TestConcurrentCreateOnlyExport(t *testing.T) {
	t.Setenv("AGET_ENCRYPTION_KEY", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	type result struct {
		value string
		err   error
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for _, value := range []string{"first", "second"} {
		go func() {
			<-start
			err := NewStore(path).SaveExport("work", []byte(value), []byte(value), true)
			done <- result{value, err}
		}()
	}
	close(start)
	a, b := <-done, <-done
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || !errors.Is(b.err, ErrExists) {
		t.Fatalf("create-only outcomes: %v, %v", a.err, b.err)
	}
	records, err := NewStore(path).List()
	if err != nil || len(records) != 1 || records[0].Name != "work" {
		t.Fatalf("registry after restart: %v %v", records, err)
	}
	for _, ext := range []string{".storage", ".cookies"} {
		got, err := ReadSidecar(filepath.Join(dir, "work"+ext))
		if err != nil || string(got) != a.value {
			t.Fatalf("%s overwritten by losing export: %q, %v", ext, got, err)
		}
	}
}

func TestExportRetriesAfterStorageWriteFails(t *testing.T) {
	t.Setenv("AGET_ENCRYPTION_KEY", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	storage := filepath.Join(dir, "work.storage")
	// A directory at the storage destination makes the rename fail even as root.
	if err := os.Mkdir(storage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(path+".pending", []byte(`{"Name":"work","Cookies":"bmV3","Storage":"bmV3"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(path).List(); err == nil {
		t.Fatal("reported success while storage write was blocked")
	}
	if _, err := os.Stat(path + ".pending"); err != nil {
		t.Fatalf("lost journal on failure: %v", err)
	}
	if err := os.Remove(storage); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		records, err := NewStore(path).List()
		if err != nil || len(records) != 1 || records[0].Name != "work" {
			t.Fatalf("retry: %v %v", records, err)
		}
	}
	for _, ext := range []string{".storage", ".cookies"} {
		data, err := ReadSidecar(filepath.Join(dir, "work"+ext))
		if err != nil || string(data) != "new" {
			t.Fatalf("retry %s: %q %v", ext, data, err)
		}
	}
}

func TestExportUpdatesExistingProfile(t *testing.T) {
	t.Setenv("AGET_ENCRYPTION_KEY", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	if err := NewStore(path).SaveExport("work", []byte("before"), []byte("old"), true); err != nil {
		t.Fatal(err)
	}
	if err := NewStore(path).SaveExport("work", []byte("after"), []byte("updated"), false); err != nil {
		t.Fatalf("update rejected: %v", err)
	}
	records, err := NewStore(path).List()
	if err != nil || len(records) != 1 || records[0].Name != "work" {
		t.Fatalf("updated registry: %v %v", records, err)
	}
	for ext, want := range map[string]string{".cookies": "after", ".storage": "updated"} {
		data, err := ReadSidecar(filepath.Join(dir, "work"+ext))
		if err != nil || string(data) != want {
			t.Fatalf("stale %s after update: %v", ext, err)
		}
	}
}
