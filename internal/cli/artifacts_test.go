package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeArtifactRootsRejectExistingFileSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if isPathUnderSafeRoots(link, []string{dir}) {
		t.Fatal("symlink file accepted as safe artifact")
	}
	if _, err := artifactPath(link, "unused"); err == nil {
		t.Fatal("symlink artifact destination accepted")
	}
}

func TestArtifactWriteCanonicalizesTempAndStaysPrivate(t *testing.T) {
	requested := filepath.Join(t.TempDir(), "new", "result.pdf")
	path, err := artifactPath(requested, "unused")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeArtifact(path, []byte("%PDF-synthetic")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "%PDF-synthetic" {
		t.Fatalf("artifact contents %q error %v", data, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0077 != 0 {
		t.Fatalf("artifact not private: %o", info.Mode().Perm())
	}
	if _, err := artifactPath(filepath.Join(t.TempDir(), "..", "..", "..", "etc", "aget-forbidden"), "unused"); err == nil {
		t.Fatal("escaping artifact path accepted")
	}
}
