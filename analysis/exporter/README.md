# LDB → Perfetto

One standalone Go program, using only the standard library. It converts a
**closed** little-endian `ldb.data` capture into Chrome Trace Event JSON that
opens directly in [Perfetto](https://ui.perfetto.dev/). No collector, backend,
Go module, SDK, or network service is required by the converter.

```sh
go run analysis/exporter/exporter.go \
  -ldb /path/to/run/ldb.data \
  -binary /path/to/run/program \
  -percentile 99 -limit 20 -context 1ms \
  -out /path/to/run/tail.json
```

The output path must be new. Conversion errors return a nonzero exit status;
a file left by a failed write is incomplete. On success the program writes
a compact JSON summary to stderr and embeds it under the output's `ldb` key.
Redirect stderr to a small run summary if useful. Open `tail.json` using
Perfetto's **Open trace file** control. Named symbolization additionally needs
GNU `addr2line` on `PATH`.

## What gets selected

The converter indexes request transitions per native TID and sorts them by
timestamp; logger buffer order is not assumed chronological. It recognizes a
complete nonzero `TAG_SET` → `TAG_CLEAR` segment. Block/unset/lifecycle events,
replaced contexts and tied transition timestamps conservatively censor
attribution; their counts remain in the summary.

The nearest-rank percentile is computed over **all complete nonzero segments**,
including segments with no stack observations. At p99, candidates have duration
at least `sorted[ceil(0.99*N)-1]`. Candidates are sorted longest first, and at
most `-limit` are selected. Ties can yield more candidates than the nominal top
one percent. These are the slowest retained tail segments, not a random sample.

This is a percentile of captured complete server contexts. It is not client
round-trip p99 or proof of a loss-free whole-run population. Missing tag pairs,
sampling gaps and shutdown draining remain capture limitations; completeness
is explicitly unknown.

`-context` expands each selected segment's window on both sides. The exporter
then retains overlapping **whole** intervals and nearby native event points
from every captured thread, including untagged/background observations. It
merges windows and never clips intervals or duplicates a record merely because
it intersects several windows. Neighboring request segments may also appear:
`-limit` limits the **selected** requests, not all context displayed in the file.
Request arguments identify `selected: true` or `false`.

The summary's `median_example` gives one complete segment with p50 duration.
Export that tag separately to compare ordinary work with tails:

```sh
go run analysis/exporter/exporter.go \
  -ldb /path/to/run/ldb.data -binary /path/to/run/program \
  -tags 12345 -limit 1 -context 1ms -out /path/to/run/median.json
```

`-tags` overrides percentile filtering, while the summary still reports
percentiles over the complete population. The limit still applies. Reused tags
can match several segments; `record_index` distinguishes them. The converter
does not claim to join reused request IDs across processes or clients.

## Timing and track meaning

**Scale is always 1.** Internally all times and durations remain integer
nanoseconds from `CLOCK_MONOTONIC_RAW`. The origin is the earliest emitted
interval's start, including intervals crossing the context windows.

Chrome JSON `ts` and `dur` are in **microseconds**. The program subtracts the
integer origin first and formats exact decimal microseconds, so `4119 ns`
becomes `4.119`, and `33722555 ns` becomes `33722.555`. `displayTimeUnit: "ns"`
is a display hint, not a declaration changing the JSON input units. There is no
synthetic wall-clock epoch or duration magnification.

Every emitted interval also retains exact decimal-string arguments
`raw_start_ns`, `raw_end_ns`, `duration_ns`, and `record_index`. Requests retain
their clear event's `end_record_index`. `native_tid` is the original TID;
sample arguments retain `return_pc` and `generation`. The full RAW origin,
selection and summary live in the top-level `ldb` metadata. Integer strings
keep large native values intact in consumers that use JavaScript numbers.

LDB function records are **scanner-observed intervals associated with caller
return PCs**, not exact callee entry/exit measurements. Representing them in
nanoseconds does not establish nanosecond measurement accuracy. A function's
`tag` is set only if its entire interval fits a complete segment on the same
thread; crossing/unassigned observations stay visible without invented context.

Request segments and observations have separate tracks. Overlapping observations
are assigned separate nonoverlapping display lanes, including when one interval
contains another. Thus visual nesting does not fabricate call-tree parentage.
JSON `pid=1` and `tid` values are synthetic display identifiers. Track names say
`TID N / request|observation|event / lane M`; `native_tid` preserves thread identity.

Mutex/join/lifecycle events are emitted as original instant points, with their
native kind and three argument values. Mutex lock/unlock timestamps are recorded
after the real calls return; this version does not infer exact lock ownership
or pair the points into ownership slices. Unknown native event kinds are counted
and omitted. No scheduler state, CPU residency, or causal edge is invented.

## Scope and bounds

The native decoder is independent of host/target instruction set for this
little-endian 40-byte format. Optional named symbolization currently accepts
only x86-64 non-PIE `ET_EXEC` binaries and resolves caller PC minus one, using
cached addresses in batches of at most 4096. Omit `-binary` to retain raw PC
labels, including for ARM64 captures. PIE/shared-library address mapping and
ARM-specific return-PC adjustment remain separate work.

The program makes two native passes: one for the bounded context index, and one
for selected-window observations. It retains the context index, complete
segments and selected events in memory. `-max-edges` defaults to 2,000,000 indexed
transitions; `-max-events` defaults to 1,000,000 retained events. Exceeding either
fails explicitly rather than silently truncating the result. These bounds limit
counts, not a fixed byte budget. Keep captures short and selection narrow.

Decoder, conservative context association and batched symbolization are adapted
from mahoraga's Go native-to-OTLP prototype. This program has no OTLP dependency,
trace/span ID machinery, interface hierarchy or automatic ingestion.

## Validation

```sh
go test analysis/exporter/exporter.go analysis/exporter/exporter_test.go
go vet analysis/exporter/exporter.go analysis/exporter/exporter_test.go
```

The tests cover unsampled requests participating in percentile selection,
explicit median selection, out-of-order context records, censored/tied contexts,
whole cross-boundary and background observations, separate overlap lanes,
decimal nanosecond preservation, malformed/truncated input, count bounds and
output overwrite refusal. Perfetto import/readback is a separate integration
gate: compare imported timestamps/durations/record identities with the native
capture and inspect parser errors plus same-track overlap/depth. Opening a JSON
file successfully alone does not establish a faithful conversion.
