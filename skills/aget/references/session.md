# aget session — session management

## Lifecycle

1. Open with `aget open URL -n NAME` and keep the returned `sid`.
2. Use page commands with `-s SID`.
3. If network capture is active, stop it with `aget page network stop -s SID`.
4. Close with `aget session close -s SID` when finished.

```bash
aget session close -s SID
```

Closing stops network/console listeners, ends the managed browser session, and removes its session-scoped user-data directory. Persistent named profiles are retained. If you forget, list active sessions and clean up stale ones:

```bash
aget session list
aget session gc
```

Close and stale-session cleanup refresh the timestamps of network and console logs. A later `session gc` can remove orphaned logs after 24 hours. Export evidence you need to retain. A corrupt session record blocks GC and profile ownership checks until repaired.

## Profiles and concurrent sessions

A session opened with `--profile NAME` uses a persistent profile directory. One profile cannot be used by two active sessions at once; close the other session or use a different profile if you see `profile_in_use`. See [Profiles](profiles.md) for create/save/list/show/delete.

## Batch execution

Use `aget batch -s SID --stdin` for known linear page workflows after probing. Batch stops at the first failure and has no branching; supported `cmd` values are `snapshot`, `click`, `fill`, `type`, `select`, `check`, `uncheck`, `navigate`, `read`, `press`, `wait`, `scroll`, `get`. See [Actions](actions.md) for an example.

For state-dependent flows, run commands one at a time and verify between actions.

## Inspect dashboard

```bash
aget inspect
aget inspect --port 9090
```

The dashboard shows active sessions and snapshots locally (HTTP + SSE). Do not expose it publicly.

## Tabs and frames

```bash
aget tab list -s SID
aget tab new -s SID --url https://example.com
aget tab use -s SID --id TARGET
aget tab close -s SID --id TARGET
aget frame list -s SID
aget frame use -s SID --id FRAME
aget frame clear -s SID
aget page snapshot -s SID --tab TARGET --frame FRAME
aget batch -s SID --tab TARGET --frame main --stdin
```

New opens pin their page target. New tabs do not change shared selection; tab use selects exactly that target and clears the shared frame. Closing the selected tab leaves its ID pinned so subsequent operations fail instead of silently switching. Legacy sessions missing a target must use tab list/use before page/batch commands.

Page and batch --tab/--frame overrides apply only to that command, which supports concurrent callers without changing shared selection. A tab override resets any shared frame; --frame main explicitly chooses the top document. Refs/diffs never cross target/frame contexts. Refresh a snapshot after selection changes.

Same-origin and cross-origin frames are enumerated explicitly. Detached frames fail; nested frame actions fail closed when their coordinates cannot be mapped safely. PDF is tab-level and rejects selected subframes. See [Actions](actions.md) for artifacts.

`AGET_CDP_LEGACY=1` is no longer supported and returns an actionable removal error: unset it to use the single native driver. Browser installation is native too; npm's retained Node bootstrap downloads aget and invokes `aget browser install`.
