# Redis tail requests in Perfetto

This integration uses Redis 7.2.4 built with our LLVM 23 x86-64 compiler and the
standalone [Go exporter](../analysis/exporter/README.md). Redis source is pinned
at `d2c8a4b91e8c0e6aefd1f5bc0bf582cddbe046b7`. The application patch, successful
build recipe and bounded load script are under [apps/redis](https://github.com/cheerioskun/ldb/tree/f4f169f8c1088cc1e49fcbb0865a89b15ed016da/apps/redis).
No LLVM or runtime changes were required for this integration.

The run directory is
`hp006:/mydata/hemantp/ldb-redis-20261130T0006Z/` (November 29 local time,
November 30 UTC). Captures, build logs, exports and validation artifacts remain
on the worker. Retention is the worker reservation's lifetime, not independent
persistent storage. No raw captures or build logs were copied to Mac.

## Request boundary and workload

The small Redis patch brackets synchronous GET/SET dispatch inside
`processCommandAndResetClient` with a process-unique `ldb_tag_set` and
`ldb_tag_clear`. The interval includes command processing and client reset;
it excludes earlier input parsing/queueing and later socket reply delivery.
The tag is not a client request ID. Blocking commands, scripts, modules,
transactions and nested dispatch are outside this fixture's context model.

A stock Redis process prepared and saved a verified 10,000-key RDB with 64-byte
values. Each measured process loaded that RDB before the benchmark. Thus the
instrumented captures contain GET requests without preload SET requests mixed
into the percentile population. Persistence and I/O threading were disabled.

Each point issued 100,000 random-key GETs with pipeline depth 1, at 1, 16 or
64 concurrent clients. This is a closed-loop concurrency sweep: clients issue
new work after replies, not an independent fixed offered-rate experiment.
Server and client exits were zero at all points. Server timeout was 20 seconds,
client timeout 12 seconds, and each capture had a 256 MiB file limit. The three
native captures were approximately 54, 48 and 44 MB, below that limit.

On the xl170, CPUs 0–9 are separate physical cores with SMT siblings 10–19.
The scanner used CPU 0, logger CPU 1, Redis main CPU 2 and load generator CPU 3.
The four existing SigNoz containers were stopped during measurement. Builds,
conversion, Trace Processor and the viewer helper ran outside measurement.

| Server | Clients | Throughput (requests/s) | Client round-trip p99 |
| --- | ---: | ---: | ---: |
| Stock Redis, host Clang 18 | 16 | 86,880.97 | 207 µs |
| LDB Redis, LLVM 23 | 1 | 28,843.38 | 55 µs |
| LDB Redis, LLVM 23 | 16 | 78,369.91 | 263 µs |
| LDB Redis, LLVM 23 | 64 | 80,775.45 | 927 µs |

These are single runs of an integration fixture. Compiler, instrumentation and
observer activity differ between stock and LDB, so the stock point is a sanity
control, not an isolated LDB overhead estimate. Without client utilization or
an open-loop load schedule, the plateau alone does not identify Redis capacity.
Client percentiles are aggregate benchmark results, with no individual
client-request-to-tag join.

The native captures each contain exactly **100,000 complete GET contexts**, with
zero unmatched clears, unclosed/replaced contexts or ambiguous transitions.
Redis `INFO commandstats` independently reports 100,000 GET calls, zero rejected
and zero failed calls at each point. Stack-observation completeness and complete
runtime shutdown draining remain unknown.

| Clients | Server dispatch p50 | Server dispatch p95 | Server dispatch p99 | Longest captured dispatch |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 2.530 µs | 3.535 µs | 7.203 µs | 222.580 µs (tag 98592) |
| 16 | 2.026 µs | 2.626 µs | 4.896 µs | 230.645 µs (tag 26263) |
| 64 | 1.911 µs | 2.589 µs | 5.020 µs | 220.502 µs (tag 24958) |

The 64-client run therefore has client RTT p99 of **927 µs**, while tagged
dispatch p99 is **5.020 µs**. This demonstrates why a slow client response and a
slow server dispatch must be distinguished. It is consistent with substantial
time outside this dispatch boundary; it does not attribute that time to a
specific queue, network operation or scheduler state. The two percentiles are
not paired measurements and must not be subtracted to estimate queueing time.

## What the selected tails show

At 64 clients, the longest tagged dispatch is tag **24958**, RAW interval
`[9388014823377, 9388015043879]` ns, lasting **220.502 µs**. There are no
same-thread function-observation intervals overlapping it. The duration is
captured by the explicit tag pair, but the capture does not identify the stack
or explain the delay. No runtime patch was introduced to hide this limitation.

The p99 threshold has **1,001** candidate segments, including ties; **635** have
at least one wholly contained function observation. Across all 100,000 segments,
**3,977** have such an observation. These are conservative containment counts,
not a measurement of complete stack coverage. The median example, tag 3400,
also has no wholly contained observation.

For a readable example with observed frames, a separate export selects tag
**46036**, the longest dispatch after tag 1000 with at least one contained
observation. Its RAW interval is `[9388270428829, 9388270450601]` ns, lasting
**21.772 µs**. This deliberately selected illustration does not change the
population used to calculate percentiles.

Its six contained observations all cover the same RAW interval
`[9388270433272, 9388270450265]` ns, lasting **16.993 µs**. Caller-site labels are
`readQueryFromClient`, `processInputBuffer`, `processCommandAndResetClient`,
`commandProcessed`, `freeClientArgv` and `decrRefCount`. They show a stack along
the argument-cleanup path. They are overlapping observations of one interval,
not six additive phases or exclusive CPU times. The capture does not isolate
allocator work, scheduling or another underlying cause.

## Export and timing validation

The exporter ranks all complete captured request segments, including ones with
no sampled stack observations. It selects at most 20 segments at or above the
nearest-rank p99 threshold, then includes nearby requests, event points and whole
overlapping observations on all captured threads. It does not clip intervals or
invent call-tree parentage. A separate one-request export is used for readable
browser inspection; the summary also identifies a median request for comparison.

**Time scale is 1.** Native nanoseconds are converted to relative decimal
microseconds only because Chrome Trace Event JSON requires those units.
Exact RAW endpoints, durations and record indices remain in event arguments.
The converter has no synthetic wall-clock epoch or display magnification.
Caller-site observations remain scanner measurements, not exact function
entry/exit timestamps or nanosecond-accurate execution-time claims.

Independent validation uses official Perfetto Trace Processor v59.1, whose
Linux x86-64 binary has SHA256
`2434129a3af4dc9e2034a476f7b76447b490975213e301769310d3bd0d5d6458`.
The validator decodes native records independently, verifies source identity
and interval endpoints, imports the JSON, and compares every imported timestamp
and duration. It also checks separate nonoverlapping lanes, depth zero and
parser errors.

All three Redis tail exports passed native-record identity and exact
nanosecond readback through Trace Processor, with zero parser errors, no
same-lane overlap and depth zero. Their retained interval counts are 13,772,
33,269 and 31,884 at 1, 16 and 64 clients respectively. These counts include
context and neighboring requests, rather than only the 20 selected tail tags.
The separate 64-client worst, median and observed-tail files also passed the
same validation; observed-tail has 109 intervals on 10 lanes.

The pre-Redis proof used the closed demo capture's tag 99489. Its 33,727,095 ns
request duration and 33,722,555 ns mutex caller-site observation survived
raw → JSON → Trace Processor unchanged. Four intervals and three instant points
passed native identity and exact timing validation, with no parser errors.
The additional crossing function observation is deliberately retained by this
exporter, whereas the earlier strict-containment OTLP export omitted it.

Local Go tests and vet passed. An independent synthetic Perfetto import also
preserved 1 ns, 4,119 ns and 33,722,555 ns durations exactly, including a 1 ns
timestamp offset. This validates representation for these captures; it does
not calibrate LDB's scanner accuracy.

## Visual inspection and retained viewer

Browser inspection with Perfetto UI v59.1 confirmed both selected examples:
tag 24958 displays **220 µs 502 ns**, including the empty same-thread observation
region; tag 46036 displays **21 µs 772 ns**, with aligned observations along
Redis's argument-cleanup stack. The properties panel shows the original RAW
endpoints, `duration_ns`, record indices and native TID 36895. Scale remains 1.

The viewer is left at <http://127.0.0.1:19002/> with buttons for the worst,
observed-tail and median examples. A worker-local helper serves only those
selected JSON files and a small host page; a Mac SSH forward connects port
19002 to worker localhost port 9002. The page uses Perfetto's documented
[iframe message API](https://perfetto.dev/docs/visualization/embedding-api-reference),
passing the trace in browser memory and zooming to the selected request.
Sharing and downloading are disabled for this embedded session.

The first browser attempt used the official direct-URL helper. Curl returned
200 with the expected CORS header, but the in-app browser blocked the fetch
before any GET reached the worker. The same-origin host page plus iframe API
resolved that browser transport issue, without changing the exporter, trace,
browser security settings or copying captures to Mac.

The four SigNoz containers were restored healthy afterward. No Redis server,
load generator, build, conversion or Trace Processor job remains running; the
fixture's detached shared-memory segment was removed. Viewer helper and tunnel
remain intentionally active for inspection.

## Source and operational provenance

| Source | SHA256 |
| --- | --- |
| `analysis/exporter/exporter.go` | `dfc09b913f70f7498db7ab14cd7c26b85da093c9e83ce524b7f1b22b6c56c248` |
| Redis `command-tags.patch` | `595848cb51b86e7a1f101afd7b69fd2fccc9bd5a776fbf1cc1923c67d1039b7a` |
| Final `run-sweep.sh` | `5bddb10376215fe8422de09e26f8f50bd74173142b9535131026a2e59a4e8e33` |

The executed sweep script had a wrong shared-memory cleanup key. After the
servers exited, the owner verified the fixture's segment was detached and
removed it manually; the repository script now uses the actual runtime key
`0x000621fc`. Both script versions are retained on the worker. This cleanup-only
correction did not rerun or change any timed capture.

Initial build attempts that incompletely propagated compiler/linker flags into
Redis dependencies failed before measurement. Their logs remain alongside the
successful clean build. The final recipe applies flags to dependencies as well
as Redis itself; no additional Redis source fix was needed.

The versioned [small run receipt](redis-perfetto-receipt.json) contains exact
commands, source/binary/capture/export hashes, all numerical reductions and the
browser checkpoint. The worker's full `integration-receipt.json` has SHA256
`92df8950335dd8711396e1fdd581a402db39848f19b3efa4c1ca26411661a45e`;
`SHA256SUMS` has SHA256
`4486c0575be89be833fbbf62809ea7de42a710e7042c188f0eac659afd8bec14`.
The separate `browser-validation.json` preserves visual evidence and the initial
fetch failure separately from native/Trace Processor validation.

Intentional viewer processes at handoff are worker UV/Python PIDs 41710/41715
and Mac SSH forward PID 42663. The earlier SigNoz forward PID 36810 remains.
Stop the viewer and SigNoz before any future performance measurement.
