#!/usr/bin/env bash
# Start N simulators sim-001..sim-00N in the background; logs in data/sim-XXX.log.
# The first one to bind :7007 becomes the hub. Ctrl-C stops all.
set -euo pipefail
cd "$(dirname "$0")/.."
N=${1:-3}
mkdir -p data
pids=()
for i in $(seq 1 "$N"); do
  id=$(printf "sim-%03d" "$i")
  ./bin/simdevice -id "$id" -seed "$i" >"data/$id.log" 2>&1 &
  pids+=($!)
  echo "started $id (pid $!)"
  sleep 0.3
done
echo "hub UI: http://127.0.0.1:7007"
trap 'kill "${pids[@]}" 2>/dev/null' INT TERM EXIT
wait
