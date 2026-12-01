#!/usr/bin/env bash
# Runs the perf/README.md measurement procedure end to end: installs the
# frontend from its lockfile, starts both backends, runs every workload, then
# compresses the run into a perf/history record and commits it. See
# `make perf-measure`.
#
#   PERF_MACHINE=workstation-1 perf/measure.sh ENG-<n> [--push]
set -euo pipefail

tag=${1:?usage: PERF_MACHINE=<label> perf/measure.sh ENG-<n> [--push]}
push=${2:-}
: "${PERF_MACHINE:?set PERF_MACHINE, e.g. PERF_MACHINE=workstation-1}"
export PERF_MACHINE

cd "$(git rev-parse --show-toplevel)"
if [ -n "$(git status --porcelain)" ]; then
  echo "worktree is not clean; commit or remove changes first" >&2
  exit 1
fi
head=$(git rev-parse --short HEAD)
echo "measuring $head on $PERF_MACHINE for $tag"

logs=$(mktemp -d)
pids=()
cleanup() {
  for pid in ${pids[@]+"${pids[@]}"}; do kill "$pid" 2>/dev/null || true; done
  wait 2>/dev/null || true
}
trap cleanup EXIT

wait_ready() {
  for _ in $(seq 1 100); do
    curl --noproxy "*" -sf -o /dev/null "http://$1/manifest" && return 0
    sleep 0.1
  done
  echo "backend on $1 did not start; log: $2" >&2
  exit 1
}

for addr in 127.0.0.1:8080 127.0.0.1:8081; do
  if curl --noproxy "*" -s -o /dev/null "http://$addr/"; then
    echo "something is already listening on $addr; stop it first" >&2
    exit 1
  fi
done

run=${PERF_RUN:-perf/runs/$(date -u +%Y%m%dT%H%M%S)}

npm --prefix frontend ci
make build-backend
make perf-content

CONTENT_ROOT=examples/site ./backend/bin/server >"$logs/small.log" 2>&1 &
pids+=($!)
BACKEND_ADDR=127.0.0.1:8081 CONTENT_ROOT=perf/content ./backend/bin/server >"$logs/large.log" 2>&1 &
pids+=($!)
wait_ready 127.0.0.1:8080 "$logs/small.log"
wait_ready 127.0.0.1:8081 "$logs/large.log"

make perf-run PERF_RUN="$run"
cleanup
pids=()

backend/bin/perf compress --tag "$tag" --run "$run"

record=$(git status --porcelain -- perf/history | awk '/^\?\?/ {print $2}')
if [ "$(printf '%s\n' "$record" | grep -c .)" -ne 1 ]; then
  echo "expected exactly one new perf/history record, found: ${record:-none}" >&2
  exit 1
fi
git add -- "$record"
git commit -m "perf(history): record $tag measurement" -- "$record"
echo "committed $record"

if [ "$push" = "--push" ]; then
  git push
else
  echo "review it, then run: git push"
fi
