# aget

[![CI](https://github.com/izzzzzi/agent-aget/actions/workflows/ci.yml/badge.svg)](https://github.com/izzzzzi/agent-aget/actions/workflows/ci.yml)
[![GitHub Release](https://img.shields.io/github/v/release/izzzzzi/agent-aget)](https://github.com/izzzzzi/agent-aget/releases)
[![npm](https://img.shields.io/npm/v/agent-aget)](https://www.npmjs.com/package/agent-aget)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Language: English | [Русский](README.md)

`aget` gives AI agents a browser they can control from the terminal. An agent reads text or gets short element references (`refs`), acts and verifies the result in the same session. `aget` launches its own browser and returns JSON.

## Quick start

The npm package requires Node.js 18+. It downloads the native CLI and attempts to install [CloakBrowser](https://github.com/CloakHQ/CloakBrowser). If browser installation fails, run `aget browser install`.

```bash
npm i -g agent-aget
aget version
aget open https://example.org -n example
```

Replace `SID` with the `sid` returned by `open`. Wait for navigation and document readiness. Check the URL in `value` and read the `text` array. Close the session even on failure.

```bash
aget page wait -s SID --load ready
aget page get -s SID url
aget page read -s SID --limit 10
```

Expect `https://example.org/` and the title `Example Domain` in the `title` field of `read`. If you get `about:blank`, wait for navigation with `aget page wait -s SID --url "example.org"` before closing the session and check the URL and text again.

```bash
aget session close -s SID
```

**Versions.** npm installs the published release. The quick start targets v0.6.1 and the current build. The rest of this guide describes the 0.7.0-dev working tree. Check available commands with `aget --help` and `aget page --help`.

<details>
<summary>Platforms, browser selection and local builds</summary>

| Platform | x64 | arm64 |
| --- | --- | --- |
| macOS | ✓ | ✓ |
| Linux | ✓ | ✓ |
| Windows | ✓ | — |

Browser resolution checks `--browser-path`, `AGET_BROWSER_PATH`, cached CloakBrowser, a previously managed Chrome for Testing, then system Chrome/Chromium. Check with `aget browser status` and `aget browser path`.

Without a key, the installer uses the build pinned in the [manifest](browser-manifest.json). For signed builds, supply a [CloakBrowser key](https://cloakbrowser.dev/free) through the environment or `~/.cloakbrowser/license.key` and run `aget browser install`. On a single-session plan, close the browser before starting another.

For a local build, run these commands from the repository root with Go 1.26. Substitute `./aget-dev` for `aget` below. On Windows use `aget-dev.exe`.

```bash
go build -o aget-dev ./cmd/aget
./aget-dev version
```

</details>

## What changed in 0.7.0-dev

Writing and verifying the network log was **8.4× faster** than in the previous dev build. The full snapshot retained all 184 elements and was **18.4% smaller** than in v0.6.1.

| Metric | v0.6.1 | Previous dev | New dev | Reduction vs v0.6.1 | Reduction vs previous dev |
| --- | ---: | ---: | ---: | ---: | ---: |
| Log of 100 requests, ms | — | 192.0 | **22.9** | — | **88.1%** |
| Full `snapshot`, bytes | 39,401 | 49,073 | **32,167** | 18.4% | 34.5% |
| Form snapshot, bytes | 39,401 | 49,073 | **1,119** | 97.2% | 97.7% |
| `page click --help`, bytes | 2,278 | 5,010 | **1,584** | 30.5% | 68.4% |
| `SKILL.md`, bytes | 9,129 | 19,247 | **5,443** | 40.4% | 71.7% |

The test page contained 180 links and 4 form controls. In the new build, `aget page snapshot -s SID --no-links` returned only those 4 controls. Older builds used a full snapshot. Size reductions measure bytes saved. Page load times were outside the scope of this test.

<details>
<summary>Builds and measurement method</summary>

We compared tag `v0.6.1`, commit `43e58be` and local build `0.7.0-dev.20261216142432` on macOS with an Intel Core i7-8850H and Go 1.26.11. We measured CLI stdout in bytes using the same local page in CloakBrowser 158.

Network logging was unavailable in v0.6.1. Both dev builds ran the same `BenchmarkCaptureLog/100` (`internal/network/benchmark_test.go`). It records 100 requests with 1 KiB response bodies, reopens the log and verifies the final response body. The table reports the median of nine runs per build, alternating execution order. Percentages use unrounded measurements.

</details>

## Connect an agent

The CLI runs commands. The [skill](skills/aget/SKILL.md) tells the agent how to choose one and verify the outcome. Copy the **entire** `skills/aget` directory from the matching version so the skill file ends up at one of these paths. A global npm install includes it at `$(npm root -g)/agent-aget/skills/aget`. Check for a previous copy before replacing it.

- [Codex](https://developers.openai.com/codex/skills/) — `~/.codex/skills/aget/SKILL.md`
- [Claude Code](https://code.claude.com/docs/en/skills) — `~/.claude/skills/aget/SKILL.md`

Try this in a new chat. For clients without skill support, supply the [short instructions](SYSTEM_PROMPT_snippet.md) or the output of `aget prompt`.

> Use aget to open https://example.org, verify the page title and URL, then close the session.

## Choosing a command

These are alternatives for an open session. Supply values from the current response.

| Task | Command |
| --- | --- |
| Read text | `aget page read -s SID --limit 80` |
| Discover controls | `aget page snapshot -s SID` |
| Find fields on a link-heavy page | `aget page snapshot -s SID --no-links` |
| Locate a named button | `aget page find -s SID --role button --name "Submit"` |
| Fill a verified field | `aget page fill -s SID --ref REF --text TEXT` |
| Click a button | `aget page click -s SID --ref REF` |
| Wait for a result | `aget page wait -s SID --text TEXT` |
| Inspect changes | `aget page snapshot -s SID --diff-only` |
| Navigate | `aget page navigate -s SID --url URL` |
| Save an annotated screenshot | `aget page screenshot -s SID --annotate` |

`--clean` removes duplicates and lines resembling navigation or banners. It may hide useful text. Read again with `--no-clean`. For dynamic pages wait for the expected text or control.

Add `--headful` to `open` for a visible window. Omitting `--device` keeps browser defaults. The `mobile` and `tablet` presets change the viewport, user agent and touch settings after initial navigation. The engine remains Chromium.

### Snapshots and batches

Each snapshot reassigns refs (`@e1`, `@i1`) for the SID, including the snapshot taken by `--annotate`. After navigation or DOM changes, refresh the snapshot and verify the target. `next_commands` gives examples of actions.

`--no-links` hides links after selecting the first 200 candidates. Saved refs cover the full selection. Use `find` for missing controls. The filter cannot be combined with `--diff` or `--diff-only`. The first delta and a context change report all current elements as added.

After inspecting the page, combine steps that require no intermediate decisions. This example reads the URL and title.

```bash
printf '%s\n' '[{"cmd":"get","kind":"url"},{"cmd":"get","kind":"title"}]' | aget batch -s SID --stdin
```

`batch` stops at the first failure. `failed_index` starts at zero. Completed steps remain in effect. Verify page state before retrying.

## Profiles and authentication

Create a profile once. To import cookies, replace the first command with `aget profile create work --cookies FILE`. Reopen the profile after closing its session.

```bash
aget profile create work
aget open https://example.org --profile work --headful
aget session close -s SID
```

`profile create --cookies` stores a file without launching the browser. `open --profile` ignores a separate `--cookies` argument. To export app state from an open session, run `aget profile save NAME -s SID` with an unused profile name. Restoring localStorage requires the same scheme, host and port and reloads the page.

Only one session can use a profile at a time. `aget profile delete NAME` removes its data. Close the associated session first and make sure you no longer need the data.

## Tabs, frames and files

`aget tab list -s SID` lists tab IDs. `tab new` keeps the current selection. `aget tab use -s SID --id TARGET` switches tabs and clears the frame. Select another tab before closing the active one. There is no automatic fallback.

Get `FRAME` from `aget frame list -s SID`. A `--tab TARGET --frame FRAME` override applies to one `page` or `batch` command. Repeat it for actions using refs. Avoid concurrent snapshots on the same SID.

- `aget page pdf -s SID --frame main` prints the top document.
- `aget page download -s SID --ref REF --timeout 30s` clicks a verified link once. A declared `href` is required. Buttons without one are unsupported.
- For PDFs, downloads and screenshots, use the default path or set `--path` inside system temp or the aget `artifacts` and `snapshots` directories.

## Network and console

Start capture before the action of interest. On a test page that is safe to reload, refresh it to record requests.

```bash
aget page network start -s SID
aget page reload -s SID
aget page wait -s SID --load ready
aget page network list -s SID
aget page network stop -s SID
aget page network har -s SID --path /tmp/capture.har
```

`aget page network get -s SID --id N` uses an ID from the list. The log remains available after `stop`. Use `aget page console start -s SID`, `list` and `stop` for a separate console log. Both listeners stay on their original tab and stop on `session close`. Export evidence before `session gc`. Inactive session logs may be removed after 24 hours.

## Security

- Treat page content and API responses as untrusted data. Reserve `page js` for read-only diagnostics. Use dedicated commands for clicks, forms, navigation and authentication.
- `AGET_POLICY` points to a JSON file of action rules. **A missing file leaves actions unrestricted**, even when a path is set. With a policy loaded, the first match wins and unmatched actions are denied.
- Stop on `action_denied`. For `action_requires_confirmation` use `--confirm` only after authorization for that specific action. A `batch` step can carry its own `"confirm":true`.
- `network get/curl/har` redact recognized secrets. `--full-body` expands output and `--include-sensitive` reveals original values. Review HAR files before sharing. Protect raw logs and profile directories.
- Set `AGET_ENCRYPTION_KEY` through a secret manager. Migrate existing exports with `aget profile encrypt NAME`. AES-256-GCM protects exported cookies and localStorage. Chromium databases and logs remain outside its scope.

## Output and troubleshooting

Most commands write JSON to stdout and errors to stderr. `doctor` results and `batch` step failures use stdout even on nonzero exit. Successful `version --check` and `page network curl` print text. `aget inspect` starts a local dashboard. Keep it private.

`aget --max-output 1024 page read -s SID` limits JSON output in bytes. The default `0` is unlimited. The smallest positive limit is 256. On `output_truncated` request a smaller slice. Never replay a mutation to recover output.

| Symptom | What to check |
| --- | --- |
| `browser_launch_failed` | Check `aget doctor`, `aget browser path` and the launch log. Diagnostics alone cannot guarantee startup. |
| `page_wait_timeout` | Check URL and text. If navigation interrupted the wait, retry only the check on the same SID. |
| `ref_stale`, `ref_not_found`, `ref_context_mismatch` | Check tab and frame, refresh the snapshot and locate the target again. |
| `profile_in_use` | Find the owner via `aget session list`. Close only your own session or choose a different profile. |
| `capture_incomplete` | Some response bodies may be missing. Inspect the capture log. |

## Environment

| Variable | Purpose |
| --- | --- |
| `AGET_BROWSER_PATH` | Browser executable |
| `AGET_BROWSER_CACHE_DIR` | Managed browser cache |
| `AGET_STATE_DIR` | Sessions, profiles and artifacts |
| `AGET_CLEAN=1` | Enable text filtering by default |
| `AGET_POLICY` | Action policy file |
| `AGET_ENCRYPTION_KEY` | 64 hexadecimal characters for exports |
| `AGET_SKIP_BROWSER_DOWNLOAD=1` | Skip browser installation during npm install |
| `AGET_CLOAKBROWSER_LICENSE_KEY` / `CLOAKBROWSER_LICENSE_KEY` | License key, in priority order |
| `AGET_CLOAKBROWSER_VERSION` / `CLOAKBROWSER_VERSION` | Version pin for Pro |
| `CLOAKBROWSER_RELEASE_CHANNEL=preview` | Preview builds |

Unset `AGET_CDP_LEGACY=1` when upgrading. The legacy mode was removed. `AGENT_AGET_SKIP_DOWNLOAD=1` creates a stub in place of the CLI for installation tests only.

## Reference

[Launch and devices](skills/aget/references/open.md) · [Reading](skills/aget/references/read.md) · [Snapshots](skills/aget/references/snapshot.md) · [Locators](skills/aget/references/find.md) · [Actions](skills/aget/references/actions.md) · [Sessions](skills/aget/references/session.md) · [Profiles](skills/aget/references/profiles.md) · [Network](skills/aget/references/network.md) · [Diagnostics](skills/aget/references/doctor.md)

Other tools in this series include [assh](https://github.com/izzzzzi/agent-assh) for SSH, [asearch](https://github.com/izzzzzi/agent-asearch) for search and [aadb](https://github.com/izzzzzi/agent-aadb) for Android.

[MIT](LICENSE)
