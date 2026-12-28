#!/usr/bin/env bash
# Browser end-to-end smoke test for CI. Exercises the paths unit tests cannot
# cover: real browser launch, page interaction, graceful session close with an
# immediate reopen, and device emulation (regression: emulation must not close
# the pinned tab).
#
# Usage: scripts/e2e-smoke.sh [path-to-aget-binary]
set -u

AGET="${1:-aget}"
ROOT="$(mktemp -d)" || exit 1
STATE="$ROOT/aget-state"
export AGET_STATE_DIR="$STATE"
unset CLOAKBROWSER_LICENSE_KEY AGET_CLOAKBROWSER_LICENSE_KEY

fail() { echo "SMOKE FAIL: $1" >&2; exit 1; }

# --- tiny fixture server ---------------------------------------------------
SITE="$ROOT/site"
mkdir "$SITE" || exit 1
cat > "$SITE/labels.html" <<'HTML'
<!doctype html>
<label>Street<input id="street"></label>
<label>Wrapped<input id="city"></label>
<label for="city">City</label><label for="city">Later</label>
<label for="area">City</label><input id="area" aria-label="Region">
<label for="code">City</label><span id="postal">Postal</span><input id="code" aria-labelledby="postal">
<label for="dup">Account</label><input id="dup" data-testid="first"><input id="dup" data-testid="second">
HTML
cat > "$SITE/index.html" <<'HTML'
<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><title>aget smoke</title></head>
<body><h1>smoke ready</h1><button id="b" type="button" onclick="document.getElementById('r').textContent='hit';this.replaceWith(this.cloneNode(true))">Go</button><div id="r"></div><script>
if (location.pathname === "/second.html") localStorage.setItem("fixture", "saved");
else if (localStorage.getItem("fixture") === "saved") document.getElementById("r").textContent = "storage restored";
</script></body></html>
HTML
cp "$SITE/index.html" "$SITE/second.html"
cat > "$SITE/find.html" <<'HTML'
<!doctype html><section id="group" role="group" data-testid="edits">
  <div role="group" data-testid="edits"><span id="one">Edit</span></div>
  <div><span id="two">Edit</span></div>
</section>
HTML
mkfifo "$ROOT/port" || exit 1
python3 - "$SITE" >"$ROOT/port" 2>"$ROOT/http.log" <<'PYTHON' &
from functools import partial
from http.server import ThreadingHTTPServer, SimpleHTTPRequestHandler
import sys
with ThreadingHTTPServer(("127.0.0.1", 0), partial(SimpleHTTPRequestHandler, directory=sys.argv[1])) as server:
    print(server.server_port, flush=True)
    server.serve_forever()
PYTHON
SERVER_PID=$!
cleanup() {
  if [ -n "${ACTIVE:-}" ]; then "$AGET" session close -s "$ACTIVE" >/dev/null 2>&1; fi
  kill "$SERVER_PID" 2>/dev/null
  wait "$SERVER_PID" 2>/dev/null || true
  rm -rf "$ROOT"
}
trap cleanup EXIT
read -r PORT <"$ROOT/port" || fail "fixture server"
URL="http://127.0.0.1:$PORT"

json_field() {
  node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{try{const j=JSON.parse(s);console.log(j[process.argv[1]]??"")}catch(e){}})' "$1" 2>/dev/null
}

# --- session 1: open, read, interact, close --------------------------------
OUT="$("$AGET" open "$URL/" -n smoke1 2>&1)" || fail "open1: $OUT"
SID1="$(echo "$OUT" | json_field sid)"
ACTIVE="$SID1"
[ -n "$SID1" ] || fail "open1 returned no sid: $OUT"

OUT="$("$AGET" page read -s "$SID1" --limit 10 2>&1)" || fail "read: $OUT"
echo "$OUT" | grep -q 'smoke ready' || fail "read missing page text: $OUT"

"$AGET" page snapshot -s "$SID1" >/dev/null || fail "snapshot"
OUT="$("$AGET" page click -s "$SID1" --ref @e1 2>&1)" || fail "click: $OUT"
OUT="$("$AGET" page wait -s "$SID1" --text hit 2>&1)" || fail "wait: $OUT"

expect_stale() {
  OUT="$("$AGET" page click -s "$SID1" --ref @e1 2>&1)" && fail "stale click succeeded"
  [ "$(echo "$OUT" | json_field code)" = ref_stale ] || fail "expected ref_stale: $OUT"
}
expect_stale
"$AGET" page snapshot -s "$SID1" >/dev/null || fail "fresh snapshot"
"$AGET" page network start -s "$SID1" >/dev/null || fail "network start"
"$AGET" page navigate -s "$SID1" --url "$URL/second.html" >/dev/null || fail "navigate"
expect_stale
"$AGET" page snapshot -s "$SID1" >/dev/null || fail "new document snapshot"
"$AGET" page click -s "$SID1" --ref @e1 >/dev/null || fail "fresh ref"
"$AGET" page network stop -s "$SID1" >/dev/null || fail "network stop"

cat > "$SITE/siblings.html" <<'HTML'
<!doctype html><form><button>One</button>gap<!-- gap --><input name="firstElementChild" id="field">
<textarea></textarea><button>Two</button><button>Three</button></form>
HTML
"$AGET" page navigate -s "$SID1" --url "$URL/siblings.html" >/dev/null || fail "navigate to siblings"
"$AGET" page wait -s "$SID1" --text Three >/dev/null || fail "siblings not ready"
OUT="$("$AGET" page snapshot -s "$SID1" 2>&1)" || fail "snapshot siblings: $OUT"
echo "$OUT" | node -e '
  const {elements} = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
  const p = "html > body > form > ";
  require("node:assert/strict").deepEqual(elements.map(e => e.selector), [
    p + "button:nth-of-type(1)", "#field", p + "textarea", p + "button:nth-of-type(2)", p + "button:nth-of-type(3)",
  ]);
' || fail "unexpected sibling selectors"

"$AGET" profile save smoke -s "$SID1" >/dev/null || fail "profile export"
OUT="$("$AGET" session close -s "$SID1" 2>&1)" || fail "close1: $OUT"
ACTIVE=""

OUT="$("$AGET" page network get -s "$SID1" --id 1)" || fail "network read"
echo "$OUT" | json_field response_body | grep -q 'smoke ready' || fail "missing response body"
"$AGET" page network har -s "$SID1" --path "$ROOT/smoke.har" >/dev/null || fail "HAR"
grep -q 'second.html' "$ROOT/smoke.har" || fail "missing HAR entry"

# --- immediate reopen: validates graceful shutdown -------------------------
OUT="$("$AGET" open "$URL/" -n smoke2 --profile smoke 2>&1)" || fail "reopen after close: $OUT"
SID2="$(echo "$OUT" | json_field sid)"
ACTIVE="$SID2"
[ -n "$SID2" ] || fail "reopen returned no sid: $OUT"
"$AGET" page wait -s "$SID2" --text "storage restored" >/dev/null || fail "profile storage missing after restart"
# Make the next append fail on a real listener, then recover on the same SID.
"$AGET" page network start -s "$SID2" >/dev/null || fail "start before write failure"
LOG="$STATE/network/$SID2.jsonl"
if [ -f "$LOG" ]; then mv "$LOG" "$ROOT/early.jsonl" || fail "move fixture log"; fi
mkdir "$LOG" || fail "block log writes"
"$AGET" page navigate -s "$SID2" --url "$URL/second.html" >/dev/null || fail "navigate with blocked log"
"$AGET" page wait -s "$SID2" --text "smoke ready" >/dev/null || fail "fixture after write failure"
OUT="$("$AGET" page network stop -s "$SID2" 2>&1)" && fail "capture silently lost data"
[ "$(echo "$OUT" | json_field code)" = capture_incomplete ] || fail "missing capture_incomplete: $OUT"
rmdir "$LOG" || fail "restore log destination"
"$AGET" page network start -s "$SID2" >/dev/null || fail "restart after write failure"
"$AGET" page navigate -s "$SID2" --url "$URL/?recovered=1" >/dev/null || fail "navigate after restart"
"$AGET" page network stop -s "$SID2" >/dev/null || fail "stop after restart"
OUT="$("$AGET" page network list -s "$SID2")" || fail "read after restart"
echo "$OUT" | grep -Fq "$URL/?recovered=1" || fail "restart lost request"

OUT="$("$AGET" profile delete smoke 2>&1)" && fail "deleted active profile"
[ "$(echo "$OUT" | json_field code)" = profile_in_use ] || fail "missing profile protection"

"$AGET" page navigate -s "$SID2" --url "$URL/labels.html" >/dev/null || fail "navigate to labels"
"$AGET" page wait -s "$SID2" --text Account >/dev/null || fail "labels fixture not ready"
expect_textbox_name() {
  local expected="$1"
  shift
  OUT="$("$AGET" page find -s "$SID2" --role textbox --name "$@" 2>&1)" || fail "find textbox $*: $OUT"
  [ "$(echo "$OUT" | json_field selector)" = "$expected" ] || fail "textbox $* expected $expected: $OUT"
}
expect_textbox_name '#city' City
expect_textbox_name '#street' Street
expect_textbox_name '#area' Region
expect_textbox_name '#code' Postal
expect_textbox_name '[data-testid="second"]' Account --nth 2

"$AGET" session close -s "$SID2" >/dev/null 2>&1 || fail "close2"
"$AGET" profile delete smoke >/dev/null || fail "profile delete"
ACTIVE=""

# --- device emulation: tab must survive and viewport must apply ------------
OUT="$("$AGET" open "$URL/" -n smoke3 --device mobile 2>&1)" || fail "open mobile: $OUT"
SID3="$(echo "$OUT" | json_field sid)"
ACTIVE="$SID3"
[ -n "$SID3" ] || fail "open mobile returned no sid: $OUT"

OUT="$("$AGET" tab list -s "$SID3" 2>&1)" || fail "tab list after mobile open: $OUT"
TABS="$(echo "$OUT" | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{try{console.log((JSON.parse(s).tabs||[]).length)}catch(e){console.log(0)}})')"
[ "$TABS" -ge 1 ] || fail "mobile session has no page targets (emulation closed the tab)"

OUT="$("$AGET" page js -s "$SID3" --expr 'window.innerWidth' 2>&1)" || fail "mobile js: $OUT"
[ "$(echo "$OUT" | json_field result)" = 375 ] || fail "mobile viewport width is not 375: $OUT"

"$AGET" page navigate -s "$SID3" --url "$URL/find.html" >/dev/null || fail "navigate to find fixture"
"$AGET" page wait -s "$SID3" --text Edit >/dev/null || fail "find fixture not ready"
OUT="$("$AGET" page find -s "$SID3" --text Edit 2>&1)" && fail "ambiguous text accepted"
[ "$(echo "$OUT" | json_field code)" = locator_ambiguous ] || fail "expected two matching leaves"
expect_find() {
  local expected="$1"
  shift
  OUT="$("$AGET" page find -s "$SID3" "$@" 2>&1)" || fail "find $*: $OUT"
  [ "$(echo "$OUT" | json_field selector)" = "$expected" ] || fail "find $* expected $expected: $OUT"
}
expect_find '#one' --text Edit --nth 1
expect_find '#two' --name Edit --nth 2
expect_find '#group' --role group --text Edit --nth 1
expect_find '#group' --testid edits --text Edit --nth 1

"$AGET" session close -s "$SID3" >/dev/null 2>&1 || fail "close3"
ACTIVE=""

echo "SMOKE OK"
