# LLVM 23 example → LDB data → SigNoz

On November 29, 2026, the unchanged [`apps/demo/demo.cc`](https://github.com/cheerioskun/ldb/blob/f4f169f8c1088cc1e49fcbb0865a89b15ed016da/apps/demo/demo.cc) compiled with our
LLVM 23 x86-64 compiler, ran successfully, and produced a readable native capture.
The existing mahoraga Go exporter converted eight selected requests into
21 spans across eight traces. One send to a fresh local SigNoz backend succeeded;
database readback matched every exported span's ID, trace ID, name, timestamps,
duration, parent ID, service and thread ID.

This is a functional integration check, not an overhead measurement or a claim
of complete stack coverage. The compiler/runtime/example/exporter needed no
source changes for this run. This exporter's named symbolization currently
supports x86-64 non-PIE executables, so this checkpoint uses CloudLab x86-64;
the separate native ARM64 behavior results are in [the port record](llvm23-port.md).

## Reproduce the application capture

Worker: `hemantp@hp006.utah.cloudlab.us`, Ubuntu 24.04 on an xl170
(Xeon E5-2640 v4, 20 logical CPUs). Prepared source: `/users/hemantp/ldb`.
Run directory: `/mydata/hemantp/ldb-e2e/demo-20261129T234207Z`.
All raw captures, logs, exports and backend data remain on that worker.
Their retention is the reservation lifetime; `/mydata` is not independently
persistent storage on this node.

The demo performs 200,000 tagged requests updating a map under a mutex while
a background thread periodically writes a snapshot under the same mutex.
It has complete `ldb_tag_set` / `ldb_tag_clear` pairs, which the exporter accepts.

Executed compiler command, from the run directory:

```sh
/users/hemantp/ldb/build/llvm/bin/clang++ \
  --gcc-install-dir=/usr/lib/gcc/x86_64-linux-gnu/13 \
  -std=c++17 -O3 -g -gdwarf-3 \
  -fno-omit-frame-pointer -fno-optimize-sibling-calls -fno-pie -no-pie \
  -I/users/hemantp/ldb/runtime/include \
  /users/hemantp/ldb/apps/demo/demo.cc \
  /users/hemantp/ldb/runtime/libldb.a -pthread -o demo
```

This uses the available libstdc++ instead of the inherited demo Makefile's
libc++ dependency. GCC 13 is selected because the worker has an incomplete
GCC 14 installation. Debug information supports caller-site symbolization;
non-PIE satisfies the current exporter. The application source is unchanged.
The compiler's prepared LLVM source tree is
`d5edf6e7bd40f2009c79b8e9d1f94de0d408eea3`.

Capture ran with the runtime's `libshim.so` preload, a 20-second timeout and
a 240 MiB file limit. Compilation and execution both exited 0.

```sh
cd /mydata/hemantp/ldb-e2e/demo-20261129T234207Z
(ulimit -f 245760; timeout --signal=TERM --kill-after=2s 20s \
  env LD_PRELOAD=/users/hemantp/ldb/runtime/libshim.so ./demo) \
  > stdout.txt 2> stderr.txt
```

Use a new run directory for another capture; do not overwrite this evidence.

| Native capture fact | Result |
| --- | ---: |
| Bytes / complete 40-byte records | 46,077,800 / 1,151,945 |
| Complete request contexts | 200,000 |
| Sampled function observations | 220,072 |
| Function observations wholly contained in a context | 33,594 |
| Selected requests sent to SigNoz | **8** |
| Selected context / function spans | **8 / 13** |

All request tags 1 through 200,000 appear once as a set/clear pair. Three
worker-thread exit reports printed zero ignored records. The main thread's
ignored count is not printed, so these observations do not establish global
losslessness or a complete shutdown drain.

## Convert a small selection

The reused exporter is in
[`experiments/005-slo-capacity/export`](https://github.com/cheerioskun/mahoraga/tree/hp/hook-benchmarks/experiments/005-slo-capacity/export).
The selected tags are `9031,27392,31688,83046,85478,99489,123393,184115`.
The full 200,000 requests were **not** uploaded to SigNoz.
Selection considered complete segments containing at least one wholly contained
stack observation, prioritized those with a PC symbolized to `request_handler`,
sorted by segment duration descending and took eight. All eight selected
segments have that caller-site label. This is an illustrative subset chosen
for readable request observations, not an unbiased sample or an assertion
that these are the slowest requests in the entire capture.

Conversion used service `ldb-demo-llvm23`, run
`demo-20261129T234207Z/process-1`, RAW origin `7666083568929` ns and explicit
synthetic epoch `1795995943641004707` ns, with time scale 1. Display timestamps
are `epoch + RAW timestamp − origin`; they are not calibrated historical wall
time. Durations are unchanged. Convert, inspect and native/protobuf round-trip
validation all exited 0.

Executed conversion (the output directory must be new):

```sh
/mydata/hemantp/ldb-e2e/tools/ldb-export convert \
  --ldb /mydata/hemantp/ldb-e2e/demo-20261129T234207Z/ldb.data \
  --binary /mydata/hemantp/ldb-e2e/demo-20261129T234207Z/demo \
  --service ldb-demo-llvm23 --run demo-20261129T234207Z/process-1 \
  --origin-ns 7666083568929 --epoch-ns 1795995943641004707 \
  --tags 99489,31688,27392,9031,85478,83046,123393,184115 \
  --out /mydata/hemantp/ldb-e2e/demo-20261129T234207Z/otlp
/mydata/hemantp/ldb-e2e/tools/ldb-export inspect \
  /mydata/hemantp/ldb-e2e/demo-20261129T234207Z/otlp
```

The selected complete archive was sent once using `ldb-export send --dir
/mydata/hemantp/ldb-e2e/demo-20261129T234207Z/otlp --endpoint
http://127.0.0.1:4318`. Do not resend that accepted batch to verify it: replay
has no deduplication guarantee. Inspect the existing stored data instead.

Native records are little-endian `(uint32 kind, sec, nsec, tid; uint64 arg1,
arg2, arg3)`. For function records, the timestamp is the observed interval end;
the arguments are duration, **caller return PC**, and generation. The exporter
symbolizes PC minus one. Consequently, labels identify caller sites, and the
observed intervals are not exact callee execution times.

Only observations wholly contained in a complete active request segment are
included. Each function span's parent is that segment, not an inferred call-tree
edge. Unassigned or straddling observations are omitted; omission does not mean
idle time. Shared-library PCs are not resolved by this prototype. The initial
expectation of a `snapshot` function label was incorrect: a snapshot frame's
return PC names its caller. That negative expectation caused no source patch.

## Interpret one request

Tag **99489**, main TID **20193**, has active RAW interval
`[7672337202386, 7672370929481]` ns, lasting **33.727095 ms**.
Its two contained observations are:

| Caller-site label | Observed duration |
| --- | ---: |
| `request_handler (demo.cc:70)` | 4.119 µs |
| `__gthread_mutex_lock (gthr-default.h:749)` | 33.722555 ms |

The same runtime's native mutex events provide a check using a different event
mechanism. Lock timestamps are recorded after `pthread_mutex_lock` returns;
unlock timestamps are recorded after `pthread_mutex_unlock` returns. These are
observed call boundaries, not exact ownership boundaries:

| Event | RAW interval (ns) | Duration |
| --- | --- | ---: |
| Main thread waits | `[7672337206396, 7672370926955]` | 33.720559 ms |
| Background TID 20196 lock-return → post-unlock | `[7672337201877, 7672370875300]` | 33.673423 ms |

Both reference mutex `0x4071f8`, which `nm` identifies as the demo's global
`lock`. The observed wait and background interval overlap by **33.668904 ms**;
the wait ends 51.655 µs after the recorded post-unlock timestamp. Together with
the source's snapshot critical section, this supports a contention explanation
for this request.
It does not distinguish filesystem time, scheduling and other activity inside
the background hold. No scheduler/perf capture or causal isolation was done.
These mutex intervals were decoded for validation; the 21-span export contains
the selected active contexts and function observations.

## Backend verification and viewer

The reused stack pins Foundry 0.3.0, SigNoz 0.146.0, collector 0.144.14 and
ClickHouse/Keeper 25.12.5. Ports bind only to worker localhost. A static collector
configuration enables OTLP before initial account setup. Before the one selected
send, storage contained zero spans/traces; afterward it contained **21 spans /
8 traces**, with all eight selected tag attributes and exact archive readback.
There was no retry or second ingestion.

The local account was created using user-supplied credentials. Signup displayed
`self-registration is disabled`, but read-only metastore counts showed one
initial user and setup completed. Normal login then succeeded; no registration
configuration change or restart was needed. The browser visibly rendered the
service, trace list and trace `9f70c32c5dcea419e7f7fa7222475806`: one active
segment and two contained observations. Its waterfall shows the 33.73 ms
segment and 33.72 ms mutex caller-site observation; span details retain
`duration_nano = 33722555` and `thread.id = 20193`.

The running viewer is accessible through the Mac SSH forward:

```sh
ssh -fNT -L 127.0.0.1:18080:127.0.0.1:8080 hemantp@hp006.utah.cloudlab.us
```

Open [the verified request trace](http://127.0.0.1:18080/trace/9f70c32c5dcea419e7f7fa7222475806?spanId=7f6b15668f3ab35b&levelUp=0&levelDown=0),
or <http://127.0.0.1:18080>. Filter `service.name = ldb-demo-llvm23` and select
a time range covering the synthetic export epoch (2026-11-29 23:45 UTC).
The backend and tunnel are intentionally left running for inspection. Stop the
viewer before any subsequent performance measurement.

## Evidence identities

Full commands, exit status, counts, hashes and readback remain in the worker run
directory's `integration-receipt.json`, `export-validation.json`,
`export-readback.json` and `SHA256SUMS`.
The later `browser-validation.json` records visual verification separately from
the initial receipt's pre-login state. Its SHA256 is
`3023e5b5724ee9ee9d5be5fbb8dcd4af5e67bf9d4cc0c095470200a456e6cc7d`.
After that checkpoint and the mutex-boundary wording correction, `SHA256SUMS`
has SHA256 `f2aaddd604bb7f1541b84ee0dffc924c4844128e47191c493e557c63d903bb3e`.

| Artifact | SHA256 |
| --- | --- |
| Unchanged `demo.cc` | `718cac5b6c68976f9be7bd3f1ddf0ac2d1145c171a9203f53540194a1d9a6bea` |
| Compiled `demo` | `e421aacea3992168e0948d1e349a90fa4833fa09f1c6b210bbc020923a56c752` |
| Native `ldb.data` | `214f2ec498515766b95ee5202973fbf482627cd0f15d34af29d15e905d3a95de` |
| Selected OTLP request | `8a389bfc479d90359eaa5f3656e45d6a225f0225d26f6a9c0d85eee84f02cfb6` |
| Export manifest | `e7497874c56f3a94c50862cc5248d9edb6b3988e24304168c8849d979c339e05` |
| Reused exporter binary | `b5bda82cd4c4ad3e6fcffb75e2697a6f568e52cc5329e47f9055e4655b570b22` |
