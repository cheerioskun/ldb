# LDB

LDB is a tail-latency debugger with LLVM instrumentation, an application runtime
and offline analysis tools. The compiler patches live alongside the runtime
and tests.

`llvm-14` is the tested LLVM 14 reference, including `ARCH_GET_FS` support for
older x86-64 CPUs and two runtime fixes exposed by the behavior suite. Its three
contracts also passed on CloudLab on 2026-11-29. `main` carries that completed
baseline and passes the same three contracts with native LLVM 23.1.6 compilers
on Linux x86-64 and Linux AArch64. See [the port record](docs/llvm23-port.md) for
source pins, change justifications and executed evidence.

The unchanged C++ demo also passed a complete LLVM 23 x86-64 capture → existing
OTel exporter → SigNoz storage check. Only eight selected requests (21 spans)
were uploaded. See [the example and interpretation](docs/llvm23-example-e2e.md).

## Layout

```text
third_party/llvm/     upstream LLVM submodule for compiler development
patches/llvm/         compiler patches and their application order (series)
runtime/             libldb.a and the libshim.so preload library
analysis/            original event decoding and timeline scripts
analysis/exporter/   standalone Go converter for Perfetto timelines and tail selection
apps/bench/          benchmark compiled with the generated Clang
web/                 original dashboard
scripts/             prepare, build, export, and verify commands
.githooks/           automatic patch export and commit validation
tests/tooling/       tests for repository preparation and hook behavior
tests/behavior/      three compiler/runtime behavior contracts
docs/                development workflow and baseline provenance
```

## Build and test on Linux

Use [Bazelisk](https://github.com/bazelbuild/bazelisk) as `bazel` on Linux
x86-64 or AArch64. The tests need Python 3.10+ and host build tools
(`build-essential` and `file` on Ubuntu). From a plain checkout run

```sh
bazel build //:compiler  # optional, tools only
bazel test //...        # builds the compiler and runs all three contracts
bazel run //apps/bench  # compile and run the example
```

[Hermetic LLVM](https://github.com/hermeticbuild/hermetic-llvm) builds LLVM
23.1.6 with its own patches followed by `patches/llvm/series`. No submodule
checkout or Git hooks are needed. The first build is large. Use `--jobs=2`
on memory-constrained machines.

Find Clang and llvm-symbolizer in `bazel-bin/compiler/bin/`. The
[`//:behavior` test](tests/README.md) builds a private runtime and checks
frame publication, ABI compatibility and event capture on each run.

The [benchmark](apps/bench/bench.cc) runs on the native Linux host. It prints
the nesting depth, total microseconds and mean microseconds per call. The
lightweight test hooks print `HOOKS init=1 exit=1` when the generated Clang
instruments the program. The example does not collect a trace.

## Develop LLVM

Use the submodule for compiler edits. Bazel sees only exported patches.
The existing build needs Git, CMake 3.20+, Ninja, Python and a C/C++ toolchain.

```sh
make setup              # prepare LLVM and install the Git hooks
make                    # x86-64
make test-behavior
```

On AArch64, replace `make` with `./scripts/build-llvm.sh -DLLVM_TARGETS_TO_BUILD=AArch64`
and `make -C runtime`. The script accepts CMake options and defaults to two
compile jobs (`LDB_BUILD_JOBS`) and one link job. Tools go in `build/llvm`.

## Analyze a capture

Convert a closed tagged capture to a Perfetto timeline without a collector:

```sh
go run analysis/exporter/exporter.go -ldb /path/to/ldb.data \
  -binary /path/to/program -percentile 99 -limit 20 -context 1ms \
  -out /path/to/tail.json
```

See [the exporter guide](analysis/exporter/README.md) for timing units,
request selection and the meaning of scanner observations.
The [Redis integration record](docs/redis-perfetto.md) covers a pinned Redis
build, three 100,000-GET captures, server/client p99 and Perfetto validation.

## Edit LLVM and commit LDB

```sh
cd third_party/llvm
git switch -c ldb-work       # once, if starting from setup's detached checkout
# Edit compiler code, build, and test.
git add llvm/path/to/file
git commit -m "Describe compiler change"
cd ../..

# The submodule post-commit hook already exported/staged compiler patches.
# Stage whichever parent-project changes belong in this commit.
git add runtime tests
git commit -m "Describe the LDB change"
git push -u origin HEAD
```

The parent pre-commit hook checks/re-exports the compiler patches. Do not stage
`third_party/llvm` after making local compiler commits: its recorded pin must
remain at upstream. If accidentally staged, use
`git restore --staged third_party/llvm`; local LLVM edits/commits remain intact.
Parent runtime/test files retain their normal partial-staging behavior.
Git may show the prepared submodule as having local commits; that is expected.
The recorded parent pin still identifies upstream, while patches carry our work.

Compiler commits are local working history. Only the exported patch files are
pushed to our repository; an LLVM fork and separate patch branch are unnecessary.
See [the detailed workflow](docs/development.md), including branch changes and
toolchain updates.

## Verify

```sh
make test-tooling          # small real-Git fixtures; no LLVM download/build
make check-patches         # replay staged patches in an isolated temporary index
bazel test //...           # build and run the Linux behavior suite
```

All three LLVM 14 behavior contracts pass on the Emulab and CloudLab Linux x86-64
machines, including 10 fresh-process repeats on Emulab. The shared contracts
pass with LLVM 23.1.6 on CloudLab x86-64 and with an ARM64-hosted LLVM 23.1.6
built and run natively in Linux on Apple Silicon. The native ARM toolchain also
passes in a fresh container without an x86 loader or emulator installed.
They also pass with the retained LLVM 14 compiler after the
test-observer refactor. The 11 Git workflow tests and patch reconstruction pass.
GitHub Actions remains disabled at
the user's request; the workflow file is retained as a build recipe.
See [the test guide](tests/README.md) and [baseline evidence](docs/llvm14-baseline.md).

## Branch sequence

1. Bootstrap `main` with the existing LLVM 14 implementation (done).
2. Create `llvm-14` and establish the minimal LDB behavior suite there (done).
3. Keep shared tests/tooling in commits separate from LLVM 14/runtime fixes.
4. Bring the completed baseline into `main` (done by fast-forward, preserving
   the separate test and fix commits).
5. Upgrade only `main` to LLVM 23; run the same behavioral contracts there (done).
6. Port the LLVM 23 implementation and shared contracts to Linux AArch64 (done).

Keep the shape small: fix demonstrated blockers and required API adaptations;
record other limitations for later. The first port retains optimized C, frame
pointers, no LTO/PIE, and disabled sibling-call optimization. The known `-O0`
TLS/lifecycle-pass omission is deferred.
