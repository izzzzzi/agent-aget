#!/bin/bash
# Template: Authenticated Session
# Save a logged-in session (cookies + localStorage) and reuse it later.
# For SPA sites (Vue/React) that store auth tokens in localStorage.
#
# Usage:
#   First run (login manually):
#     ./01-auth-session.sh save mysite https://example.com/login
#
#   Subsequent runs:
#     ./01-auth-session.sh load mysite https://example.com/dashboard
#
# Requires: aget (npm i -g agent-aget)
# Optional: configure AGET_ENCRYPTION_KEY externally (64 hex characters) before save/load.
# Only exported cookies/localStorage are encrypted; the working profile stays sensitive.
# Existing exports can be migrated with: aget profile encrypt PROFILE

set -euo pipefail

ACTION="${1:?Usage: $0 <save|load> <profile-name> <url>}"
NAME="${2:?Usage: $0 <save|load> <profile-name> <url>}"
URL="${3:?Usage: $0 <save|load> <profile-name> <url>}"

case "$ACTION" in
  save)
    echo "Opening $URL in headed mode — log in in the browser, then save the returned SID..."
    aget open "$URL" --headful -n "$NAME"
    echo ""
    echo "SID: run 'aget session list' to find the SID"
    echo "Then run: aget profile save $NAME -s <SID>"
    echo ""
    echo "Close the original session: aget session close -s <SID>"
    echo "Reuse only the same origin; re-save legacy storage if needed."
    echo "After save, run: aget open $URL --profile $NAME --headful"
    ;;

  load)
    echo "Opening $URL with saved profile..."
    aget open "$URL" --profile "$NAME" --headful
    echo "Session SID: check 'aget session list'"
    ;;

  *)
    echo "Usage: $0 <save|load> <profile-name> <url>"
    exit 1
    ;;
esac
