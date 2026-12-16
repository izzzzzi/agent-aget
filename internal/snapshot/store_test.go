package snapshot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreSaveLoadAndResolve(t *testing.T) {
	store := NewStore(t.TempDir())
	record := Record{
		SID:       "abc12345",
		TargetID:  "tab-1",
		FrameID:   "frame-1",
		URL:       "https://example.com",
		Title:     "Example",
		CreatedAt: time.Unix(10, 0).UTC(),
		Elements: []Element{
			{Ref: "@e1", Kind: "button", Text: "Submit", Selector: "button[type=submit]", Visible: true, Enabled: true},
			{Ref: "@i1", Kind: "input", Selector: "input[name=email]", Visible: true, Enabled: true},
		},
	}

	if err := store.Save(record); err != nil {
		t.Fatal(err)
	}

	got, err := store.Load("abc12345")
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetID != "tab-1" || got.FrameID != "frame-1" || got.SID != "abc12345" || got.URL != "https://example.com" || len(got.Elements) != 2 {
		t.Fatalf("loaded record = %#v", got)
	}

	element, err := store.Resolve("abc12345", "@i1")
	if err != nil {
		t.Fatal(err)
	}
	if element.Selector != "input[name=email]" || element.Kind != "input" {
		t.Fatalf("resolved element = %#v", element)
	}
}

func TestStoreResolveMissingRef(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Save(Record{SID: "abc12345", Elements: []Element{{Ref: "@e1", Selector: "button"}}}); err != nil {
		t.Fatal(err)
	}
	_, err := store.Resolve("abc12345", "@missing")
	if !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("err = %v, want ErrRefNotFound", err)
	}
}

func TestStoreLoadMissingSnapshot(t *testing.T) {
	store := NewStore(t.TempDir())
	_, err := store.Load("abc12345")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestStoreRejectsInvalidSID(t *testing.T) {
	store := NewStore(t.TempDir())
	invalidSIDs := []string{
		"../bad",
		"abc;rm",
		"abc def",
		"abc$(touch x)",
		"abc|cat",
		"abc/def",
		"",
		"a",
		"abc1234",
		"abc123456",
		"ABC12345",
		"Abc12345",
		"abcdefgh",
	}
	for _, sid := range invalidSIDs {
		t.Run(fmt.Sprintf("%q", sid), func(t *testing.T) {
			err := store.Save(Record{SID: sid, Elements: []Element{{Ref: "@e1", Selector: "button"}}})
			if !errors.Is(err, ErrInvalidSID) {
				t.Fatalf("err = %v, want ErrInvalidSID", err)
			}
		})
	}
}

func TestStoreWritesPrivateFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows permissions do not map to unix private mode")
	}
	dir := t.TempDir()
	store := NewStore(dir)
	if err := store.Save(Record{SID: "abc12345", Elements: []Element{{Ref: "@e1", Selector: "button"}}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "abc12345.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %v, want 0600", got)
	}
}

func TestStoreSaveDoesNotFollowDestinationSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte("outside unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(dir, "abc12345.json")
	if err := os.Symlink(outside, destination); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := NewStore(dir).Save(Record{SID: "abc12345", TargetID: "tab"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "outside unchanged" {
		t.Fatalf("write followed destination symlink: %q, %v", data, err)
	}
	info, err := os.Lstat(destination)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("snapshot did not replace symlink with regular file: %v", err)
	}
}

func TestStoreConcurrentSaveLoadNeverObservesPartialRecord(t *testing.T) {
	store := NewStore(t.TempDir())
	makeRecord := func(id string) Record {
		return Record{SID: "abc12345", TargetID: id, FrameID: id, Elements: []Element{{Ref: "@e1", Selector: "#" + id, Text: strings.Repeat(id, 16000)}}}
	}
	if err := store.Save(makeRecord("a")); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	errors := make(chan error, 3)
	for _, id := range []string{"a", "b"} {
		id := id
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := 0; i < 60; i++ {
				if err := store.Save(makeRecord(id)); err != nil {
					errors <- err
					return
				}
			}
		}()
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		for i := 0; i < 150; i++ {
			record, err := store.Load("abc12345")
			if err != nil {
				errors <- err
				return
			}
			if record.TargetID != record.FrameID || len(record.Elements) != 1 || record.Elements[0].Selector != "#"+record.TargetID || record.Elements[0].Text != strings.Repeat(record.TargetID, 16000) {
				errors <- fmt.Errorf("mixed concurrent snapshot record")
				return
			}
		}
	}()
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
}
