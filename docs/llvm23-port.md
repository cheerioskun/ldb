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
