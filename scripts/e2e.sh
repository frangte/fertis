#!/usr/bin/env bash
# Acceptance test (docs/SPEC.md §13) against a running stack: `make up` (or make infra + make server).
# Starts its own simulators on hub port 7077 with run-unique ids and its own farm, so it never
# touches dev sims on :7007. Takes ~6 min (real-time jobs, 60 s network loss).
# Usage: scripts/e2e.sh [-only 1,2,3] [-skip-gotest] [-port 7077] [-api http://127.0.0.1:8080]
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; [ -f .env ] && . ./.env; set +a
# The e2e client and its sims log in as this superadmin (created or reset here).
printf '%s\n' "$ADMIN_PASS" | go run ./cmd/server setuser -username "$ADMIN_USER"
go build -o bin/simdevice ./cmd/simdevice
go build -o bin/e2e ./cmd/e2e
# caffeinate: a sleeping laptop pauses the sims and breaks real-time checks.
if command -v caffeinate >/dev/null; then exec caffeinate -i bin/e2e "$@"; else exec bin/e2e "$@"; fi
