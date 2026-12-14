# Working on LDB

- For a normal Linux build, run `bazel build //:compiler`. Run
  `bazel test //...` to build and test in one step. No submodule setup is
  needed. See [README.md](README.md#build-and-test-on-linux) for prerequisites.
- Run `bazel run //apps/bench` for a native example with the generated Clang.
- Bazel reads `patches/llvm/series`. For LLVM edits, run `make setup` first,
  then commit inside `third_party/llvm` so the hooks export the patches.
  Keep the submodule pinned to unmodified upstream LLVM. Never stage its
  local HEAD. See [the development guide](docs/development.md).
- Do not create `codex/` branches.
- Keep shared behavioral-test changes separate from toolchain-specific fixes
  so the tests can be cherry-picked from `llvm-14` into `main`.
- For Git workflow changes, run `make test-tooling` and `make check-patches`.
  Preserve user source edits and partial staging; never reset/clean them away.
- Tooling checks are not evidence that the compiler/runtime works. Report
  separately which toolchain builds and behavioral tests actually ran.
- Make observations and uncertainty inspectable. Challenge consequential weak
  assumptions without withholding concrete, authorized execution.
