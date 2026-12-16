# aget page snapshot — element discovery

Snapshot returns interactive elements as refs that agents can use without parsing HTML.

## Basic snapshot

```bash
aget page snapshot -s SID
```

Use the returned `ref` and `kind`. Check `text`, `name`, `type` or `href` to identify the target. False `visible` and `enabled` flags are omitted.

For forms, use `aget page snapshot -s SID --no-links`. This filters links from the response after the 200-candidate limit. `omitted_links` counts hidden links when present. Saved refs and the diff baseline remain complete for those candidates. Do not combine with diff flags.

## Choose one probe

Use `read` for text, `snapshot` for discovery or `find` for a known label or role, including controls missing from the snapshot. Check uncertain state with `aget page is -s SID --ref @i1 enabled`.

For modals or dynamic states, open the state, wait for it, then snapshot again:

```bash
aget page click -s SID --ref @e1
aget page wait -s SID --text "Confirm"
aget page snapshot -s SID
```

Answer these before automating: what state is the page in, what triggers the next state, how completion is detected, what errors can appear, and whether banners/modals occlude the target.

## Snapshot with diff

After an action, add the delta to the full snapshot:

```bash
aget page snapshot -s SID
aget page click -s SID --ref @e1
aget page snapshot -s SID --diff
```

The response retains its full `elements` list and adds `diff` with `added`, `removed`, and `changed`; use that delta to verify state changes.

For compact output use `aget page snapshot -s SID --diff-only`; it omits elements and next_commands but saves the full snapshot for ref actions. The first delta contains all current elements; changing target/frame starts another baseline. Empty deltas use empty arrays. `--max-output 1024` bounds the complete JSON line; 0 is unlimited, positive budgets below 256 are invalid. Oversized responses become valid JSON with output_truncated/original_bytes and a bounded preview.

## Ref types

- `@e1`, `@e2`, ... — interactive elements such as buttons, links, role buttons, and tabindex targets.
- `@i1`, `@i2`, ... — inputs such as text fields, textareas, selects, checkboxes, radios, and file inputs.

## Ref lifecycle

Refs are bound to the selected tab/frame. Use `--tab TARGET --frame FRAME` on snapshot and follow-up actions; `--frame main` uses the top document. A `ref_context_mismatch` requires a fresh snapshot in the intended context. See [Session](session.md).

Refs are generated per snapshot. They are stable for immediate follow-up actions but do not survive navigation or heavy DOM rerenders. Run snapshot again after page changes to get fresh refs.

## Errors

- `ref_stale` means that the document, DOM node or its recorded purpose changed, or the snapshot predates identity checks. Take a fresh snapshot and verify the intended action.
- `ref_not_found` means the current snapshot has no matching ref. Each new snapshot reassigns numbers. Use one snapshot owner per SID.
