#!/usr/bin/env bash
# Prepared worker integration fixture, not an open-loop capacity benchmark.
set -euo pipefail
root=${1:?usage: run-sweep.sh PREPARED_WORK_DIRECTORY LDB_ROOT}
ldb=${2:?usage: run-sweep.sh PREPARED_WORK_DIRECTORY LDB_ROOT}
stock="$root/redis-stock/src"
instrumented="$root/redis-ldb/src"
port=16379
server_job=
cleanup() {
  "$stock/redis-cli" -p "$port" shutdown nosave >/dev/null 2>&1 || true
  if [[ -n "$server_job" ]]; then wait "$server_job" || true; fi
}
trap cleanup EXIT
if "$stock/redis-cli" -p "$port" ping >/dev/null 2>&1; then
  echo "Port $port is already in use; refusing to stop its server" >&2
  trap - EXIT
  exit 1
fi
wait_ready() {
  for ((i=0; i<100; i++)); do
    if "$stock/redis-cli" -p "$port" ping >/dev/null 2>&1; then return; fi
    if ! kill -0 "$server_job" 2>/dev/null; then
      echo "Server exited before readiness" >&2
      return 1
    fi
    sleep .05
  done
  echo "Readiness timeout" >&2
  return 1
}

# Build a complete 10,000-key RDB before instrumented startup. SAVE is synchronous;
# persistence is otherwise disabled. No preload SET command enters GET captures.
mkdir "$root/preload"
taskset -c 2 timeout --signal=TERM --kill-after=2s 20s \
  "$stock/redis-server" --bind 127.0.0.1 --port "$port" --save '' \
  --appendonly no --dir "$root/preload" > "$root/preload/server.stdout" 2>&1 &
server_job=$!
wait_ready
taskset -c 3 timeout 12s "$stock/redis-benchmark" -p "$port" -t set \
  -r 10000 -n 200000 -c 16 -P 1 -d 64 --csv > "$root/preload/client.csv"
"$stock/redis-cli" -p "$port" dbsize > "$root/preload/dbsize.txt"
[[ $(cat "$root/preload/dbsize.txt") == 10000 ]]
"$stock/redis-cli" -p "$port" save > "$root/preload/save.txt"
"$stock/redis-cli" -p "$port" shutdown nosave
wait "$server_job"
server_job=

run_one() {
  local name=$1 binary=$2 concurrency=$3 preload=$4
  local dir="$root/$name"
  mkdir "$dir"
  cp "$root/preload/dump.rdb" "$dir/dump.rdb"
  (
    cd "$dir"
    ulimit -f 262144
    if [[ "$preload" == yes ]]; then export LD_PRELOAD="$ldb/runtime/libshim.so"; fi
    exec taskset -c 2 timeout --signal=TERM --kill-after=2s 20s "$binary" \
      --bind 127.0.0.1 --port "$port" --save '' --appendonly no \
      --dir "$dir" --pidfile "$dir/redis.pid" --io-threads 1
  ) > "$dir/server.stdout" 2> "$dir/server.stderr" &
  server_job=$!
  wait_ready
  "$stock/redis-cli" -p "$port" dbsize > "$dir/dbsize.txt"
  [[ $(cat "$dir/dbsize.txt") == 10000 ]]
  "$stock/redis-cli" -p "$port" info server > "$dir/info-server.txt"
  local pid
  pid=$(sed -n 's/^process_id:\([0-9]*\).*/\1/p' "$dir/info-server.txt" | tr -d '\r')
  for status in /proc/"$pid"/task/*/status; do
    sed -n '/^Name:/p; /^Pid:/p; /^Cpus_allowed_list:/p' "$status"
  done > "$dir/thread-affinity.txt"
  date -u +%FT%TZ > "$dir/benchmark-start.txt"
  taskset -c 3 timeout --signal=TERM --kill-after=2s 12s \
    "$stock/redis-benchmark" -p "$port" -t get -r 10000 \
    -n 100000 -c "$concurrency" -P 1 -d 64 --csv \
    > "$dir/client.csv" 2> "$dir/client.stderr"
  echo 0 > "$dir/client.exit"
  date -u +%FT%TZ > "$dir/benchmark-end.txt"
  # Let logger consume completed records before Redis's exit()-based shutdown.
  # This is not proof of a complete runtime drain; validate complete contexts.
  sleep .25
  "$stock/redis-cli" -p "$port" info commandstats > "$dir/info-commandstats.txt"
  "$stock/redis-cli" -p "$port" shutdown nosave
  wait "$server_job"
  echo 0 > "$dir/server.exit"
  server_job=
  if [[ "$preload" == yes ]]; then
    ipcs -m > "$dir/ipcs-after.txt"
    # The runtime's fixed-key segment belongs to this now-exited fixture only.
    local shmid
    shmid=$(ipcs -m | awk '$1 == "0x000621fc" {print $2}')
    if [[ -n "$shmid" ]]; then ipcrm -m "$shmid"; fi
  fi
}

run_one stock-c16 "$stock/redis-server" 16 no
run_one ldb-c1 "$instrumented/redis-server" 1 yes
run_one ldb-c16 "$instrumented/redis-server" 16 yes
run_one ldb-c64 "$instrumented/redis-server" 64 yes
