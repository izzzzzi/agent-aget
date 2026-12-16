# aget open — opening URLs

## Basic open

```bash
aget open https://example.com -n example
```

Returns JSON with `sid`, the pinned `target_id`, and `next_commands`. Use the `sid` for all follow-up page commands and close it when finished.

## Headful mode

For visual debugging, login flows, or pages where seeing the browser matters:

```bash
aget open https://example.com -n example --headful
```

Do not connect to a user’s already-running browser; `aget open` starts the managed browser session.

## Device emulation

```bash
aget open https://m.example.com --device mobile
aget open https://m.example.com --device tablet
aget open https://example.com --device desktop
```

No `--device` flag means no explicit emulation. `desktop` explicitly requests 1280×720 at scale 1 and retains the browser user-agent. `mobile` requests 375×812 at scale 3; `tablet` requests 768×1024 at scale 2. Mobile/tablet set a Safari user-agent and touch after initial navigation. These are Chromium presets, not Safari/iOS emulation; the first request uses the original browser settings. Verify the rendered viewport when it matters.

## Cookies

Use cookie files with `aget`; never inject cookies through raw browser protocols or scripts.

```bash
aget open https://example.com -n example --cookies cookies.txt
```

Inline cookie strings are accepted by the CLI when necessary, but prefer a cookie file because command arguments can appear in shell history, process listings, or logs. Do not paste real cookie values into examples, transcripts, or committed files.

## Profiles

Create a profile once with cookies, then reuse it:

```bash
aget profile create mysite --cookies cookies.txt
aget open https://mysite.com --profile mysite
```

Save auth state from a current `aget` session, including localStorage for SPAs:

```bash
aget profile save mysite -s SID
```

Profiles persist cookies and localStorage. One profile cannot be used by two sessions at the same time. See [Profiles](profiles.md) for the full command set.

## Stealth: proxy, timezone, locale, WebRTC

For protected sites, run through a proxy with a fingerprint consistent with the proxy exit IP:

```bash
aget open https://example.com --proxy http://user:pass@host:port --timezone Europe/Berlin --locale de-DE --webrtc-ip auto
```

- `--proxy URL` — browser proxy; `http://`, `https://` and `socks5://` URLs are accepted (the schemes Chromium `--proxy-server` understands). Proxy credentials in the URL can appear in shell history and process listings — prefer proxies that do not need embedded credentials or accept the exposure deliberately.
- `--timezone TZ` / `--locale LOC` — CloakBrowser fingerprint timezone (IANA name like `Europe/Berlin`) and locale (like `de-DE`). Silently ignored by non-CloakBrowser binaries. Match them to the proxy exit IP region; a mismatch between IP geolocation and timezone/locale is a common detection signal.
- `--webrtc-ip auto` — resolves the proxy exit IP by querying IP echo services *through the same proxy* and passes the literal IP to the browser for WebRTC ICE candidates. Requires `--proxy`; fails with `webrtc_ip_resolution_failed` when the proxy is unreachable. A literal IP (`--webrtc-ip 203.0.113.5`) is also accepted and passed through after validation.

Headless mode is detectable by protected sites even with these flags — use `--headful` plus a residential proxy for hardened targets. Stealth lowers detection; it does not guarantee access, and actively hardened anti-bot systems sometimes detect even upstream CloakBrowser.

## Browser path override

Use a specific browser binary instead of the managed one:

```bash
aget open https://example.com -n example --browser-path /path/to/chromium
```

## Clean reads for a session

```bash
aget open https://example.com --clean
```

This enables `--clean` for all `aget page read` calls in the session. The `AGET_CLEAN` environment variable is honored by `aget page read` itself, not by `open`.

The opened target remains pinned for later commands; if it disappears, actions fail instead of selecting another tab. See [Session](session.md) for tab/frame selection and per-command overrides.
