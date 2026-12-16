# aget doctor — diagnostics

Run when install, browser resolution, permissions, or startup fails:

```bash
aget doctor
```

Doctor creates missing state directories and writes/removes temporary permission probes. It does not download a browser or remove sessions. Results are JSON on stdout; any failed check yields a non-zero exit.

Returns JSON with per-check results:

```json
{
  "ok": false,
  "checks": [
    {"name": "state_dir", "ok": true, "message": "writable"},
    {"name": "browser", "ok": false, "message": "no browser found", "remediation": "run `aget browser install`, set AGET_BROWSER_PATH, or pass --browser-path to open"}
  ]
}
```

## Checks performed

1. `state_dir` — state directory exists and is writable.
2. `sessions_dir` — sessions directory is writable.
3. `artifacts_dir` — artifacts directory is writable.
4. `snapshots_dir` — snapshots directory is writable.
5. `browser` — managed CloakBrowser or configured browser resolves.
6. `state_permissions` — checks state directory modes and up to five sampled top-level files for group/other access. It does not recursively audit every profile or nested file.
7. `profile_encryption` — validates that a configured `AGET_ENCRYPTION_KEY` is exactly 64 hexadecimal characters without printing it. Unset is allowed for plaintext exported sidecars; a valid key enables exported-state encryption only, not the Chromium working profile.

## License-related failures

`aget browser install` downloads the latest signed build when a license key is configured (`AGET_CLOAKBROWSER_LICENSE_KEY`, `CLOAKBROWSER_LICENSE_KEY`, or `~/.cloakbrowser/license.key`) and falls back to the pinned free keyless v146/v145 build without one. Install fails when:

- the key is invalid or expired — get a free key at [cloakbrowser.dev/free](https://cloakbrowser.dev/free) or check the key for truncation/copy errors (keys start with `cb_`);
- the cloakbrowser.dev API is unreachable — retry later; an already-installed build keeps working offline;
- signature or checksum verification fails — do not retry blindly, this means the download did not match the signed manifest.

The free tier allows 1 concurrent browser session; a second simultaneous `aget open` is denied by the binary itself. Close sessions with `aget session close -s SID` to free the seat.

## Browser management

```bash
aget browser status
aget browser install
aget browser path
```

Use these through `aget`; do not connect to an already-running browser to debug startup.
