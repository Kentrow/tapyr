#!/usr/bin/env bash
# Runs a command until it succeeds, five times at most: the registry of GitHub
# can answer "not found" for minutes on what it has just received (v0.10.1).
#
# Usage: [RETRY_WAIT=seconds] scripts/retry.sh command [argument...]
set -uo pipefail

[[ $# -gt 0 ]] || { echo "usage: scripts/retry.sh command [argument...]" >&2; exit 2; }
wait="${RETRY_WAIT:-30}"
for attempt in 1 2 3 4 5; do
  "$@" && exit 0
  status=$?
  [[ $attempt -eq 5 ]] && break
  echo "attempt $attempt failed ($status), next one in ${wait}s: $1" >&2
  sleep "$wait"
  wait=$((wait * 2))
done
echo "5 attempts failed: $1" >&2
exit "$status"
