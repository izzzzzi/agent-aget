#!/bin/bash
# Template: API Sniffing
# Capture API calls a page makes during interaction,
# then generate curl commands to reproduce them.
#
# Usage: ./02-api-sniff.sh <url>
# Requires: aget (npm i -g agent-aget) and python3 (JSON parsing only)

set -euo pipefail

URL="${1:?Usage: $0 <url>}"
NAME="api-sniff-$$"

echo "=== Opening $URL ==="
aget open "$URL" --headful -n "$NAME"
SID=$(aget session list 2>/dev/null | python3 -c "
import json,sys
d=json.load(sys.stdin)
for s in d['sessions']:
    if '$NAME' in s.get('name',''):
        print(s['sid'])
")

echo "SID: $SID"
echo "=== Starting network capture ==="
aget page network start -s "$SID"

echo ""
echo "=== Interact with the page now ==="
echo "Click, fill forms, navigate — then check captured requests:"
echo ""
echo "  aget page network list -s $SID"
echo "  aget page network get -s $SID --id 1"
echo "  aget page network curl -s $SID --id 1"
echo "  aget page network har -s $SID --path /tmp/capture.har"
echo "Default get/curl/HAR redact recognized secrets; raw private logs can still contain them."
echo ""
echo "When done:"
echo "  aget page network stop -s $SID"
echo "  aget session close -s $SID"
echo "Session close stops network and console listeners too."
