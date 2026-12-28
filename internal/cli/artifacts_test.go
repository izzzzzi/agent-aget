package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/izzzzzi/agent-aget/internal/cdp"
	"github.com/izzzzzi/agent-aget/internal/page"
)

type downloadPolicyDriver struct {
	recordingDriver
	gets   int
	getErr error
}

func (d *downloadPolicyDriver) Get(_ context.Context, opts cdp.GetOptions) (string, error) {
	d.gets++
	d.getOptions = opts
	return "https://frame.test/reports", d.getErr
}

func TestResolveDownloadTargetChecksPolicyWithoutClicking(t *testing.T) {
	const byURL = `{"action":"click","url_pattern":"frame.test/reports","allow":true}`
	const confirm = `{"action":"click","require_confirm":true}`
	for _, tc := range []struct {
		name, rule string
		confirmed  bool
		getErr     error
		wantErr    error
		wantGets   int
	}{
		{"global allow", `{"action":"click","allow":true}`, false, nil, nil, 0},
		{"deny even when confirmed", `{"action":"click"}`, true, nil, page.ErrActionDenied, 0},
		{"needs confirmation", confirm, false, nil, page.ErrActionRequiresConfirmation, 0},
		{"confirmed", confirm, true, nil, nil, 0},
		{"frame URL matches", byURL, false, nil, nil, 1},
		{"default deny", `{"action":"click","url_pattern":"main.test","allow":true}`, false, nil, page.ErrActionDenied, 1},
		{"URL unavailable", byURL, true, context.Canceled, context.Canceled, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestPolicy(t, tc.rule)
			driver := &downloadPolicyDriver{getErr: tc.getErr}
			target := page.ActionTarget{Selector: "#export"}
			got, err := resolveDownloadTarget(context.Background(), page.NewService(driver), target, tc.confirmed)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			want := ""
			if tc.wantErr == nil {
				want = target.Selector
			}
			if got != want || driver.clicked != "" {
				t.Fatalf("resolved %q, want %q, clicked %q", got, want, driver.clicked)
			}
			if driver.gets != tc.wantGets || (driver.gets > 0 && driver.getOptions.Kind != "url") {
				t.Fatalf("Get(%q) called %d times, want %d URL lookups", driver.getOptions.Kind, driver.gets, tc.wantGets)
			}
		})
	}
}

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
