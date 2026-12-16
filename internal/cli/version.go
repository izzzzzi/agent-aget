package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/izzzzzi/agent-aget/internal/response"
	"github.com/spf13/cobra"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func newVersionCommand() *cobra.Command {
	var checkUpdate bool

	cmd := &cobra.Command{
		Use:           "version",
		Short:         "Print version metadata",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if checkUpdate {
				return runVersionCheck(cmd)
			}
			return writeJSON(cmd, response.OK{
				"ok":      true,
				"version": version,
				"commit":  commit,
				"date":    date,
			})
		},
	}

	cmd.Flags().BoolVar(&checkUpdate, "check", false, "check for newer version on GitHub")
	configureAgentHelp(cmd)
	return cmd
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

func runVersionCheck(cmd *cobra.Command) error {
	ver := version
	if ver == "dev" || strings.HasPrefix(ver, "0.0.0") {
		return writeError(cmd, "version_check_failed", "development build — no update check available", nil)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("https://api.github.com/repos/izzzzzi/agent-aget/releases/latest")
	if err != nil {
		return writeError(cmd, "version_check_failed", "cannot reach GitHub: "+err.Error(), nil)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return writeError(cmd, "version_check_failed", fmt.Sprintf("GitHub API returned HTTP %d", resp.StatusCode), nil)
	}

	var release githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return writeError(cmd, "version_check_failed", "cannot parse release info: "+err.Error(), nil)
	}

	latest := strings.TrimPrefix(release.TagName, "v")
	current := strings.TrimPrefix(ver, "v")

	out := cmd.OutOrStdout()
	if semverNewer(latest, current) {
		_, _ = fmt.Fprintf(out, "Update available: v%s → v%s\n", current, latest)
		_, _ = fmt.Fprintf(out, "Run: npm i -g agent-aget@latest\n")
		_, _ = fmt.Fprintf(out, "Release: %s\n", release.HTMLURL)
	} else {
		_, _ = fmt.Fprintf(out, "v%s is up to date.\n", current)
	}
	return nil
}

// semverNewer reports whether candidate is a strictly newer semantic version
// than current. Build/pre-release suffixes (for example "0.6.2-local") are
// ignored so a local build of the latest release is not reported as outdated,
// and non-semver inputs fall back to a plain string comparison.
func semverNewer(candidate, current string) bool {
	cand, candOK := parseSemver(candidate)
	curr, currOK := parseSemver(current)
	if !candOK || !currOK {
		return candidate != current
	}
	for i := 0; i < 3; i++ {
		if cand[i] != curr[i] {
			return cand[i] > curr[i]
		}
	}
	return false
}

func parseSemver(v string) ([3]int, bool) {
	var out [3]int
	core := v
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
