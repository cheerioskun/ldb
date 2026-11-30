# LDB

Tail-latency debugger: a small LLVM backend patch, an application runtime, and
offline analysis tools. LLVM is an upstream submodule; our compiler changes
are ordinary patch files versioned alongside the runtime and tests.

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
third_party/llvm/     upstream LLVM submodule, pinned to an unmodified commit
patches/llvm/         compiler patches and their application order (series)
runtime/             libldb.a and the libshim.so preload library
analysis/            original event decoding and timeline scripts
analysis/exporter/   standalone Go converter for Perfetto timelines and tail selection
apps/, web/          original example/application recipes and dashboard
scripts/             prepare, build, export, and verify commands
.githooks/           automatic patch export and commit validation
tests/tooling/       tests for repository preparation and hook behavior
tests/behavior/      three compiler/runtime behavior contracts
docs/                development workflow and baseline provenance
```

## Prepare and build

Development/build targets: Linux x86-64 and little-endian Linux AArch64. Setup
and Git-tooling tests also work on macOS; the LDB runtime uses Linux facilities.
The x86-64 build is:

```sh
git clone https://github.com/cheerioskun/ldb.git
cd ldb
git switch main
make setup
make                     # builds the required LLVM tools, then the runtime
make test-behavior
```

Need Git, Python 3.10+, CMake 3.20+, Ninja, and a host C/C++ compiler with its
C++ development library (Ubuntu: `build-essential`). A full
compiler build is substantial. `LDB_BUILD_JOBS=2` is the conservative default;
raise it explicitly if the machine has sufficient memory. Only the X86 target
is built by default, with one link job at a time. On Linux AArch64, select its
backend explicitly, then build the runtime and run the same tests:

```sh
./scripts/build-llvm.sh -DLLVM_TARGETS_TO_BUILD=AArch64
make -C runtime
make test-behavior
```

Setup initializes the upstream submodule, selects the LLVM/Clang/CMake source
directories and upstream `third-party`/`libc` dependencies, applies our patches, and
installs the project hooks. Re-running
it preserves local development edits. Build outputs stay under `build/llvm`.

Pass additional CMake settings through `scripts/build-llvm.sh`, for example
`CC=clang CXX=clang++ ./scripts/build-llvm.sh -DLLVM_USE_LINKER=lld`.

Run the small example after building:

```sh
make -C apps/helloworld
cd apps/helloworld
LD_PRELOAD=../../runtime/libshim.so ./hello
```

Most application recipes in `apps/` are inherited research workloads requiring
their own dependencies/path settings. `apps/demo` additionally requires libc++.
See [provenance](docs/provenance.md) for the exact imported source.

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
git push origin main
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
make test-behavior         # requires the built compiler/runtime; supported Linux target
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
