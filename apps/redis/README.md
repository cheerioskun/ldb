# Redis integration fixture

This recipe builds Redis 7.2.4 with the LDB LLVM 23 compiler and tags synchronous
GET/SET dispatches. `command-tags.patch` is the only Redis source change. The
existing `src/Makefile` is an inherited historical recipe and is **not used**.

The fixture's tags are unique within one server process. Their intervals cover
`processCommandAndResetClient`, including command dispatch and its immediate
bookkeeping. They exclude socket queueing, parsing before dispatch, and later
reply transmission. They are not client round-trip latency or Redis's narrower
internal command-execution counter. Blocking commands, transactions, nested
scripts and modules are outside this fixture's context model.

## Prepare on Linux x86-64

Requires Git, Make, Clang, Python 3 (Redis's command generator), and an already
built LDB compiler/runtime. Build directories and captures belong outside Git.
This example uses the prepared CloudLab worker paths; substitute your own root.

```sh
LDB=/users/hemantp/ldb
RUN=/mydata/hemantp/ldb-redis-20261130T0006Z
mkdir -p "$RUN"
git clone --depth 1 --branch 7.2.4 https://github.com/redis/redis.git "$RUN/redis-stock"
git -C "$RUN/redis-stock" rev-parse HEAD
# Must be d2c8a4b91e8c0e6aefd1f5bc0bf582cddbe046b7.
cp -a "$RUN/redis-stock" "$RUN/redis-ldb"
git -C "$RUN/redis-ldb" apply --check "$LDB/apps/redis/command-tags.patch"
git -C "$RUN/redis-ldb" apply "$LDB/apps/redis/command-tags.patch"

make -C "$RUN/redis-stock" -j12 CC=clang MALLOC=libc \
  OPTIMIZATION='-O3 -fno-lto'
make -C "$RUN/redis-ldb" -j12 redis-server \
  CC="$LDB/build/llvm/bin/clang --gcc-install-dir=/usr/lib/gcc/x86_64-linux-gnu/13" \
  MALLOC=libc OPTIMIZATION='-O3 -fno-lto' \
  CFLAGS="-gdwarf-3 -fno-omit-frame-pointer -fno-optimize-sibling-calls -fno-pie -I$LDB/runtime/include" \
  LDFLAGS="-no-pie -Wl,--whole-archive,$LDB/runtime/libldb.a,--no-whole-archive"
```

The worker's stock compiler is Clang 18. Explicit GCC 13 selection avoids its
incomplete GCC 14 installation. `-O3 -fno-lto` prevents Redis's Makefile from
enabling LTO automatically, preserving the already tested optimized IR pipeline.
libc allocation avoids adding jemalloc to this initial integration. Propagate
`CFLAGS`/`LDFLAGS` to dependencies: Redis also builds Lua executables, whose
instrumented `main` needs the runtime. A first attempt using only `REDIS_CFLAGS`
and `REDIS_LDFLAGS` failed on dependency compilation/linking; the clean build
above passed. Use fresh directories; if recovering that failed attempt, run
`make -C "$RUN/redis-ldb" distclean` before the successful command.

## Run the bounded fixture

Check CPU topology and change the script's affinity before using another host.
On hp006, CPUs 0/10, 1/11, 2/12 and 3/13 are four different physical cores. The
runtime pins its monitor to CPU 0 and logger to CPU 1; the server uses CPU 2 and
the single load-generator thread uses CPU 3. Stop the disposable SigNoz stack
and other competing work before collection, then restore it afterward. The
script itself does not manage unrelated services.

```sh
bash "$LDB/apps/redis/run-sweep.sh" "$RUN" "$LDB"
```

The script refuses an occupied port, prepares a verified 10,000-key/64-byte-value
RDB using the stock server, then runs GET-only captures. This keeps preload SETs
out of the measured request population. Automatic snapshots and AOF are disabled;
the prepared RDB is loaded before readiness. Each case has 100,000 GETs, pipeline
depth 1, a 12-second client timeout, a 20-second server timeout and a 256 MiB
per-file limit. Instrumented concurrency points are 1, 16 and 64. A stock
concurrency-16 control is also recorded. Workload errors stop the sweep.

This is closed-loop concurrency load: clients wait for responses before sending
the next command. It is not an open-loop arrival-rate experiment, a capacity
limit proof, or a precise instrumentation-overhead comparison. The stock and
instrumented binaries also use different compiler versions. Client CSV p99 is
aggregate round-trip latency; native tag p99 is server dispatch latency. No
individual client-to-server request join is claimed.

Redis exits through its shutdown path rather than the instrumented `main`
return. The script gives the logger idle time, and native complete tag counts
must be compared against `INFO commandstats`. Neither matching counts nor
zero printed worker drops proves loss-free stack sampling or a complete drain.

## Export the tail

```sh
go run "$LDB/analysis/exporter/exporter.go" \
  -ldb "$RUN/ldb-c64/ldb.data" -binary "$RUN/redis-ldb/src/redis-server" \
  -percentile 99 -limit 20 -context 1ms -out "$RUN/ldb-c64/tail.json" \
  2> "$RUN/ldb-c64/summary.json"
```

The exporter ranks all complete request segments, including ones with no stack
observation. Selected time windows retain surrounding activity on all captured
threads. Display tracks represent observed intervals without inventing a call
tree. Time scale is 1; Chrome JSON uses fractional microseconds, while exact
integer nanoseconds remain in the arguments. See
[`analysis/exporter`](../../analysis/exporter) for precision tests and CLI details.
