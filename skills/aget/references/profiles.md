# aget profile — persistent profiles

A profile is a named Chromium directory with persistent cookies and localStorage. Create it once and reuse it across sessions to keep logged-in state.

## Create, list, show, delete

```bash
aget profile create mysite --cookies cookies.txt
aget profile create samokat
aget profile list
aget profile show mysite
aget profile delete mysite
```

`profile create` writes metadata and a cookie sidecar without launching a browser. `--cookies` accepts a JSON/Netscape cookie file or an inline `name=value; ...` string. New sidecars use JSON to preserve domainless inline cookies until `open` assigns the target domain; existing Netscape sidecars remain supported. Cookie paths default to `/`. Without `--cookies`, an empty profile is created that you can log into manually with `aget open --headful --profile NAME`.

- Use 1–64 UTF-8 bytes. Avoid path separators, colons, trailing spaces or dots, eight hexadecimal digits, the suffixes `.cookies` and `.storage`, and the reserved names `profiles.json`, `profiles.json.lock`, `profiles.json.pending`. Case aliases are rejected on creation. Legacy conflicting names remain listed but cannot be opened or modified.
- Save and delete operations record private pending state under the metadata lock. If interrupted, the next profile metadata operation completes the pending changes. Preserve the pending file when recovering a profile directory.
- `profile create` errors with `profile_exists` if the name is taken.
- `profile list` shows `name`, `created_at`, `cookies_imported`, and `active`.
- `profile delete` errors with `profile_in_use` while a session uses it, otherwise `profile_not_found` if missing.

## Use a profile

```bash
aget open https://mysite.com --profile mysite
```

One profile cannot be used by two active sessions at once. Close the other session or use a different profile if you see `profile_in_use`.

## Save auth from a live session

Capture cookies **and** localStorage (for SPAs that store tokens in localStorage) from a running session:

```bash
aget profile save mysite -s SID
```

Returns `cookies_saved` (cookie count), `storage_saved` (saved JSON byte length), `cookie_path`, and `storage_path`. localStorage is saved as `{origin,data}` and restored only on the same scheme, host, and port, followed by a reload so SPA startup reads the restored state. `profile_storage_failed` reports origin mismatch or invalid/legacy storage; open the original origin or re-save legacy flat storage from an authenticated session with `aget profile save NAME -s SID`. Capture and restore errors are reported instead of silently dropping state. The profile is registered automatically if it does not exist.

## Browser path override

Use `aget open URL --browser-path PATH` to launch a session with a specific browser binary.

## Secrets

Cookie files and profile directories are secrets. Never commit, share, or echo their contents.

## Encrypt exported state

Set `AGET_ENCRYPTION_KEY` in the environment through your secret manager or private shell configuration: exactly 64 hexadecimal characters (32 bytes). Do not paste or print a real key. With a valid key, new exported cookie/localStorage sidecars use a versioned authenticated AES-256-GCM envelope with random nonces and private atomic writes.

```bash
aget profile encrypt mysite
```

This migrates existing exported sidecars under the profile lock. Existing plaintext/JSON/Netscape imports remain readable, but encrypted files require the correct key. Missing/wrong/invalid keys and tampered envelopes fail closed without plaintext fallback. Keep the key available for future create/save/open/migration operations. `aget doctor` validates key format without exposing it; unset is allowed for plaintext exports.

Encryption covers exported cookies and localStorage sidecars only. The live Chromium working profile, metadata, network/console evidence, and browser databases are outside this scope. Treat the entire profile directory as sensitive even when export encryption is enabled.
