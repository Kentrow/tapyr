#!/usr/bin/env bash
# Writes the state a released Tapyr leaves behind, for TestUpgrade: runs the
# binary of the release for 45 seconds against its own simulators, with
# cmd/tapyr/testdata/upgrade/<version>/config.yaml, and keeps its state store
# (state.sql.gz, a dump of the SQLite database) and its disk buffers.
#
# Usage: scripts/upgrade-fixture.sh vX.Y.Z
#
# config.yaml is written by hand first, from the one of the version before:
# a job for every template of the release, and ports of its own (18900 to
# 18999 for v0.9), which leaves the versions free to run at the same time.
# The addresses are part of the state: they stay as they are in the test.
set -euo pipefail

version="${1:?usage: scripts/upgrade-fixture.sh vX.Y.Z}"
root="$(cd "$(dirname "$0")/.." && pwd)"
fixtures="$root/cmd/tapyr/testdata/upgrade"
dir="$fixtures/$version"
[[ -f "$dir/config.yaml" ]] || { echo "write $dir/config.yaml first" >&2; exit 1; }

tmp="$(mktemp -d)"
sim_pid=""
run_pid=""
cleanup() {
  [[ -n "$run_pid" ]] && kill "$run_pid" 2>/dev/null || true
  [[ -n "$sim_pid" ]] && kill "$sim_pid" 2>/dev/null || true
  rm -rf "$tmp"
}
trap cleanup EXIT
fail() {
  echo "$version: $*" >&2
  tail -n 20 "$tmp"/*.log >&2 || true
  exit 1
}

# The binary of the release, checked against its checksums.
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
case "$arch" in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; esac
archive="tapyr_${version#v}_${os}_${arch}.tar.gz"
url="https://github.com/Kentrow/tapyr/releases/download/$version"
curl -fsSL -o "$tmp/$archive" "$url/$archive"
curl -fsSL -o "$tmp/checksums.txt" "$url/checksums.txt"
(cd "$tmp" && grep " $archive\$" checksums.txt | shasum -a 256 -c - >/dev/null) || fail "checksum of $archive"
mkdir "$tmp/bin" "$tmp/work"
tar -xzf "$tmp/$archive" -C "$tmp/bin"
bin="$tmp/bin/tapyr"

set -a
# shellcheck source=/dev/null
source "$fixtures/env"
set +a
cp "$dir/config.yaml" "$tmp/work/config.yaml"
# The address of the server, NNN00: the simulators listen from NNN01.
ports="$(sed -n 's/.*listen: "127\.0\.0\.1:\([0-9]*\)00".*/\1/p' "$dir/config.yaml")"
[[ -n "$ports" ]] || fail "no listen address in config.yaml"
cd "$tmp/work"

"$bin" sim --all --listen-base "127.0.0.1:${ports}01" --log-format text >"$tmp/sim.log" 2>&1 &
sim_pid=$!
for _ in $(seq 100); do
  curl -fsS "http://127.0.0.1:${ports}01/_sim/status" >/dev/null 2>&1 && break
  sleep 0.1
done
"$bin" run --config config.yaml >"$tmp/run.log" 2>&1 &
run_pid=$!
sleep 45
kill -TERM "$run_pid"
wait "$run_pid" || fail "tapyr run exited with $?"
run_pid=""
kill -TERM "$sim_pid"
wait "$sim_pid" || fail "tapyr sim exited with $?"
sim_pid=""
if grep -q 'run failed' "$tmp/run.log"; then fail "a run failed"; fi

# gzip -n: no name nor date, the same dump gives the same file.
sqlite3 tapyr.db .dump | gzip -9n > "$dir/state.sql.gz"
rm -rf "$dir/buffer"
if [[ -d buffer ]]; then
  cp -R buffer "$dir/buffer"
  find "$dir/buffer" -name lock -delete
fi
echo "$version: $(sqlite3 tapyr.db 'SELECT COUNT(*) FROM runs') runs kept in $dir"
