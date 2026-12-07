#!/usr/bin/env bash
# Read-only live smoke test against the account in your cookie file.
#
# It builds alexa and smokecheck to a temporary directory and runs auth
# status, endpoints, devices list, devices list --alexa, groups list,
# routines list, dnd status and skills list with ALEXA_READ_ONLY=1, so no command can change the
# account. It prints only counts and timings, and keeps the last run's
# counts in ~/.cache/alexa-cli/smoke.json to catch a list that drops to 0.
#
# Run it locally or from launchd. Never run it in CI: it needs your cookies.
# Extra arguments go to smokecheck, such as -state FILE.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/alexa" ./cmd/alexa
go build -o "$tmp/smokecheck" ./internal/tools/smokecheck
export ALEXA_READ_ONLY=1
"$tmp/smokecheck" -bin "$tmp/alexa" "$@"
