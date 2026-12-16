# aget page actions — click, fill, type, select, check, and more

Use refs from `aget page snapshot` or semantic locators from `aget page find` before CSS selectors. All actions stay inside `aget`; do not write browser automation scripts or direct protocol calls.

## Click

```bash
aget page click -s SID --ref @e1
aget page find -s SID --role button --name "Submit" --action click
```

Use `--selector` only when refs and semantic locators are not enough:

```bash
aget page click -s SID --selector "button[type=submit]"
```

### Force click

```bash
aget page click -s SID --ref @e1 --force
```

Use `--force` only after inspecting the state. An uncovered target receives a trusted mouse click. An occluded target receives a synthetic DOM click on that target (`isTrusted=false`), leaving its overlay untouched; sites that require trusted events may reject this fallback.

## Fill and type

`fill` clears first, then types. `type` keeps existing text and sends characters.

```bash
aget page fill -s SID --ref @i1 --text "user@example.com"
aget page type -s SID --ref @i1 --text " more text"
```

Responses include `text_len`, not the raw value. Do not try to reveal secrets by reading logs or retrying with debug commands.

## Select, check, and press

```bash
aget page select -s SID --ref @i1 --value option_value
aget page check -s SID --ref @i2
aget page uncheck -s SID --ref @i2
aget page press -s SID --key Enter
```

`check` and `uncheck` are idempotent: they act only when the current state differs.

## Hover, focus, upload, and dialogs

```bash
aget page hover -s SID --ref @e1
aget page focus -s SID --ref @i1
aget page upload -s SID --ref @i3 --file /path/to/file.pdf
aget page dialog-accept -s SID
aget page dialog-accept -s SID --text "response"
aget page dialog-dismiss -s SID
```

## Action policy and confirm

An optional action policy (`AGET_POLICY`, a JSON file path) can deny actions or require confirmation. If set, the file must exist and be readable. A missing configured file stops the operation. Denied actions return `action_denied`; actions needing confirmation return `action_requires_confirmation`.

```bash
aget page click -s SID --ref @e1 --confirm
```

Use `--confirm` only after verifying the action is intended. `--confirm` overrides `RequireConfirm` rules; it does not override a hard deny.

## Many similar elements

Do not write shell loops for browser actions. Probe first, then work through stable refs or `find --nth` values:

```bash
aget page snapshot -s SID
aget page click -s SID --ref @e1
aget page snapshot -s SID --diff
aget page click -s SID --ref @e2
```

```bash
aget page find -s SID --role button --name "Details" --nth 1 --action click
aget page find -s SID --role button --name "Details" --nth 2 --action click
```

If each click changes page state, verify with `read`, `snapshot --diff`, or `wait` before continuing.

## Batch sequences

`aget batch -s SID --stdin` runs a JSON array of steps for known linear workflows after probing. It stops at the first failure and has no branching. See [batch commands](session.md#batch-execution). Verify that the current snapshot assigns `@i1` to the intended field before running this example.

```bash
echo '[
  {"cmd":"fill","ref":"@i1","text":"user@example.com"},
  {"cmd":"press","key":"Enter"},
  {"cmd":"wait","text":"Ready"},
  {"cmd":"get","kind":"url"}
]' | aget batch -s SID --stdin
```

Use `{"cmd":"snapshot","no_links":true}` for a form snapshot. A new snapshot can renumber refs. Batch wait accepts text or URL, not a ref. On failure inspect `failed_index` (zero-based) and `error.code` (top-level `code` if truncated). Check the current state before retrying any action.

Run steps one at a time when the next action depends on page state.

## JavaScript fallback

`aget page js` is a last-resort read/debug fallback. Do **not** use it for navigation, clicking, form filling, keyboard events, or cookie injection. Use real `aget` actions (`click`, `fill`, `type`, `select`, `check`, `press`, `upload`) with refs or semantic locators instead.

Safe examples are read-only diagnostics:

```bash
aget page js -s SID --expr "document.title"
aget page js -s SID --expr "location.href"
aget page js -s SID --file /tmp/probe.js
```

`--file` must resolve under `/tmp`, the temp dir, or the aget artifacts dir.

## Occlusion recovery

If a click returns `element_occluded`, inspect the page and either dismiss the blocker or deliberately use `--force`:

```bash
aget page snapshot -s SID
aget page click -s SID --ref @e4
aget page click -s SID --ref @e1 --force
```

## PDF and download artifacts

```bash
aget page pdf -s SID --frame main --path /tmp/page.pdf
aget page download -s SID --ref @e1 --path /tmp/download.bin --timeout 30s
```

PDF prints the selected tab; a selected subframe is rejected. Downloads arm observation before clicking the selected link once, respect click policy (`--confirm` for an intended RequireConfirm action), and wait for completion/cancellation. --ref and --selector are mutually exclusive. Explicit tab/frame overrides are supported and refs must come from the same context.

Omit --path for a private default artifact. Destinations must remain beneath system temp or aget artifacts/snapshots roots; traversal and symlink escapes are rejected. The remote suggested filename is reported as untrusted metadata and never chooses the destination. Downloads support the selected link’s declared href and its verified redirect chain tied to the same initiating request/frame. Buttons without a declared href are rejected; the short-lived download observer temporarily enables Network. Verify returned bytes and completion; do not assume every server download flow is supported.
