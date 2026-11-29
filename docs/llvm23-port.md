# LLVM 23 port

## Scope

First preserve the existing three optimized Linux x86-64 behavior contracts on
LLVM 23.1.6. Then port to Linux AArch64. Keep each compiler change tied to an
upstream API/layout change or an observed build/test failure. Avoid expanding
the supported configuration while establishing this shape.

LLVM 14 remains on `llvm-14`, with a passing CloudLab replay recorded in
[the baseline evidence](llvm14-baseline.md#cloudlab-replay-2026-11-29).
`main` fast-forwarded to that completed baseline before changing its toolchain.
This preserves the individual test and runtime-fix commits.

## Source and patch boundary

Upstream release: `llvmorg-23.1.6`.
Unmodified upstream pin: `5b10d2d74929eae78912771222c9855af97496f4`.
The parent Git link and `toolchain.json` identify that same commit. Compiler
development commits remain local to the submodule; the existing hooks export
them into `patches/llvm/` for reconstruction.

The intended active delta is the TLS/lifecycle IR pass and x86 frame lowering.
The reserved TLS region, frame metadata, runtime and three test assertions stay
at their baseline semantics. The source adaptations are:

| Adaptation | Reason |
| --- | --- |
| Keep the New Pass Manager pass and optimized-pipeline placement. | LLVM 23 has removed the old optimizer pass-manager path. |
| Use iterator-based instruction insertion. | This is the current API; it preserves the main entry/return insertion points. |
| Remove the legacy IR wrapper and registrations. | Their obsolete optimizer integration is not part of the LLVM 23 port. |
| Retain LLVM 23 push/pop helpers and unwind calculations. | Replacing current frame lowering with old surrounding code would lose upstream behavior. |
| Add the same LDB frame bytes to the current offset formulas. | Metadata must not overlap program data; preserve LLVM 23's tail-call reserve terms. |
| Omit the inactive `X86LatencyDebug` machine pass. | Its LLVM 14 implementation returns before doing any transformation. |
| Omit the LLVM 14 `Signals.h` header workaround. | LLVM 23 already includes the required header. |
| Include `libc` in the sparse checkout. | LLVM 23 configuration unconditionally requires its common utility headers; the first CloudLab configure failed without them. |

## Validation

LLVM 14 replay on CloudLab passed all three unchanged contracts using the
retained CI-built compiler and a freshly rebuilt runtime. The 11 local Git
workflow tests and three-patch LLVM 14 reconstruction also passed.

On 2026-11-29, a fresh LLVM 23.1.6 source build on CloudLab passed all three
unchanged x86-64 behavior contracts: frame protocol, ordinary program behavior,
and tagged runtime events. The runtime and C fixtures were unchanged from
`llvm-14` for this milestone. Patch reconstruction also passed.

The built compiler embeds temporary preparation commit
`27f3ee3df0a1d6fb10b75c21357ad79aaa4ebc2a`. Both the built source and the locally
exported two-patch series reconstruct tree
`9425473331b5a6dbac514c9eb1494c3acbf05ddb`.

```sh
CC=clang CXX=clang++ LDB_BUILD_JOBS=18 ./scripts/build-llvm.sh \
  -DLLVM_USE_LINKER=lld \
  -DCMAKE_CXX_FLAGS=--gcc-install-dir=/usr/lib/gcc/x86_64-linux-gnu/13 \
  -DCMAKE_CXX_FLAGS_RELEASE='-O1 -DNDEBUG' \
  -DCMAKE_C_FLAGS_RELEASE='-O1 -DNDEBUG'
make -C runtime
make test-behavior
make check-patches
```

The compiler has LLVM assertions enabled; the tools use host optimization `-O1`
and the fixtures use `-O3`. The successful preparation/build/runtime/test run
took 865 seconds (21:57:45–22:12:10 UTC), excluding the earlier source-preparation
and configure retries. The local 11 Git workflow tests also passed after the
source dependency update.

Remote evidence is in `/users/hemantp/ldb/build/evidence/llvm23-x86/`, with raw
behavior artifacts in `/users/hemantp/ldb/build/behavior/run-mw9ea91f/`. Copies
are retained locally under `build/evidence/llvm23-x86/`.

On CloudLab's Git 2.43, the initial partial-clone submodule update attempted a
lazy fetch of LLVM history before its explicit shallow fetch. Preparation was
resumed by fetching the exact pin with `--no-tags --depth=1 --filter=blob:none`
and checking it out with the recorded sparse paths. No tooling source change
was made. The host Clang 18 also selected an incomplete GCC installation;
`--gcc-install-dir=/usr/lib/gcc/x86_64-linux-gnu/13` selects the installed C++
headers. These are machine preparation details, not compiler behavior changes.

## Deferred

The initial scope remains optimized C, frame pointers, DWARF 3, no LTO/PIE,
and disabled sibling-call optimization. The known default `-O0` pipeline
omission of TLS/lifecycle setup is deferred. Exceptions, fibers, arbitrary TLS
layouts, lossless shutdown and broader runtime concurrency work are separate
follow-ups unless an observed failure blocks the current contracts.

GitHub Actions stays disabled. Use the existing CMake/Ninja build and local
checks; no build-system migration is part of this port.

## Linux AArch64

The third compiler patch extends normal AArch64 frame lowering. It preserves
the native saved FP/LR pair at FP+0/+8 and reserves one 16-byte callee-save
object for the canary at FP-16 and generation at FP-8. Existing spill/CFI
accounting includes the object; there is no replacement unwinder or shadow
stack. X16/X17 supply ordinary C scratch registers, with the existing
shrink-wrap availability check extended for those clobbers.

| Change | Required reason |
| --- | --- |
| Add and account for the 16-byte frame object. | Metadata must survive locals/callee saves while preserving the native FP/LR pair. |
| Emit ARM TLS loads and release-publish the frame pointer. | x86 FS instructions do not exist on AArch64; metadata must precede publication. |
| Use ARM TLS, x29, counter and relax helpers in the runtime. | The previous helpers used x86 registers and instructions. |
| Select frame offsets in the monitor and root initialization. | Writing x86's FP+8 canary on ARM would corrupt the saved LR. |
| Acquire published frames and use release/acquire event-ring publication. | ARM permits memory reorderings that the previous compiler-only barriers do not prevent. |
| Put target observations in an independent test header. | Keep the same assertions while reading each target's actual frame contract. |
| Request leaf frame pointers explicitly. | On AArch64 the existing flag alone permits leaf-frame omission. |

Native GCC/Clang 18 probes in Linux AArch64 verified that the existing 400-byte
TLS reservation starts at TP+16 in both main and pthread workers. The compiler
and runtime retain its existing array indices: generation/top/canary/index at
TP+72/+136/+200/+208. The independent hooks check this layout. Arbitrary TLS
layouts remain outside the initial scope.

The compiler patch is limited to ordinary little-endian Linux AArch64 frames;
it excludes the conflicting Swift async frame context. Native macOS support is
a separate platform port. Registry lifetime and shutdown behavior are unchanged.

### Initial ARM execution with an x86-hosted cross-compiler

All three shared contracts passed natively in the `ldb-llvm23-arm64` Linux
container on Apple Silicon. The container kernel is AArch64 Linux 7.0.12;
all three fixture executables have ELF machine 183 (AArch64). The runner executes
them directly. The last successful run is `run-00jm6kpe`, with a sampled
`request_handler` return site, tag 42 and the same worker TID.

That initial run used the CloudLab-built x86 compiler through an emulation
wrapper with `--target=aarch64-linux-gnu`; native GCC 13 supplied the
uninstrumented objects and native LLVM 18 supplied symbolization. Only compiler
execution was emulated. The fixture and LDB runtime execution was native ARM.
Its compiler subprocesses also needed the packaged x86 loader at
`/lib64/ld-linux-x86-64.so.2` and its library directory inside the container.
The first launcher attempt failed before a fixture executed; provisioning those
paths resolved it without an LDB code change. The retained wrapper has no extra
frontend-integration flag.

The final three-patch source tree is
`d5edf6e7bd40f2009c79b8e9d1f94de0d408eea3`; the built compiler embeds preparation
commit `2ddeb055186192885d88734e060913035016ebd3`. Enabling the AArch64 backend,
building it, rerunning the shared x86 contracts and packaging the compiler took
99 seconds. A leaf-function assembly probe also shows the expected 32-byte
frame, native FP/LR pair, negative metadata offsets and release publication.

| Toolchain and execution target | Result |
| --- | --- |
| Retained LLVM 14, Linux x86-64, original contracts | All three pass. |
| Fresh LLVM 23.1.6, Linux x86-64, original contracts | All three pass; runtime and C fixtures unchanged at checkpoint `d57b93c`. |
| LLVM 23.1.6, Linux x86-64, shared observers and final runtime | All three pass (`run-mg8jyg3s`). |
| x86-hosted LLVM 23.1.6 cross-compiler; native AArch64 fixture execution | All three pass (`run-00jm6kpe`). |
| ARM64-hosted LLVM 23.1.6, native Linux AArch64 | All three pass (`run-yv91kyjp`); compiler and tools are ARM64 ELF executables. |
| Exported ARM64-hosted toolchain, fresh ARM64 container without an x86 loader/emulator | All three pass (`run-ay92apek`). |
| Retained LLVM 14, Linux x86-64, shared observers and final x86 runtime | All three pass (`run-idh_50hd`), using a separate runtime build. |

Local artifacts are under `build/evidence/llvm23-arm64-native/`, including the
actual compiler wrapper, platform/tool versions, logs, traces and executables.
The CloudLab incremental build/reconstruction logs are copied to
`build/evidence/llvm23-arm64-build/`; shared x86 artifacts are in
`build/evidence/llvm23-x86-shared/`. The original x86 milestone remains separately
recorded above. Three-patch reconstruction passes independently.

For a normal source build on a Linux AArch64 machine, no emulation wrapper is
needed:

```sh
./scripts/build-llvm.sh -DLLVM_TARGETS_TO_BUILD=AArch64
make -C runtime
make test-behavior
```

For the executed cross-target compiler build on CloudLab, the existing script
accepted `-DLLVM_TARGETS_TO_BUILD='X86;AArch64'`. No build-script redesign was
required. This milestone establishes the small optimized contract suite, not
broader exception, lifetime, TLS-layout or performance guarantees.

### ARM64-hosted compiler sanity check

A full native LLVM 23.1.6 build completed on 2026-11-29 in Linux AArch64 on
Apple Silicon, using the installed native Clang 18 bootstrap compiler. The
bootstrap compiler/linker, CMake and Ninja were checked as ARM64 ELF programs.
The resulting Clang, opt, llc, FileCheck and llvm-symbolizer were independently
checked as ELF machine 183 (AArch64). The native compiler's default target is
`aarch64-unknown-linux-gnu`; it was invoked directly, without a compiler wrapper.

The source remained at commit `be7a929b06cb8b3bf12a973089fe9de5b0bdf70b`, tree
`d5edf6e7bd40f2009c79b8e9d1f94de0d408eea3`. No compiler, runtime or test changes
were required for this sanity check. The build used the existing Release `-O1`
tool configuration with LLVM assertions, the AArch64 backend, two compile jobs
and one link job. The VM had 8 GiB RAM shared with other sessions. The complete
driver run, including source checks, configuration, build, runtime rebuild and
tests, took 2,080 seconds (34 minutes 40 seconds).

This native Clang rebuilt LDB and all three behavior contracts passed in
`run-yv91kyjp`. The exported native toolchain then rebuilt LDB and passed all
three again in a fresh `ldb-llvm23-native-check` container. That container had
neither a `qemu-x86_64` executable nor `/lib64/ld-linux-x86-64.so.2`. Its test
executables were also independently checked as ARM64 ELF. This removes the
x86 compiler/loader dependency from the initial ARM test arrangement.

Local evidence:

- `build/evidence/llvm23-arm64-hosted/`: full native build log, exact build
  script, source identity, bootstrap/tool architecture checks and first native
  test run.
- `build/evidence/llvm23-native-clean-check/`: fresh-container environment,
  direct compiler identity, runtime build, traces, executables and final
  `run-ay92apek` result.
- `build/llvm23-arm64-hosted-tools/`: exported native compiler, tools and Clang
  resource headers, ready to run inside Linux AArch64.

The original optimized test scope and deferred limitations remain unchanged.
