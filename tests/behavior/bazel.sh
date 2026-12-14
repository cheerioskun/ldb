#!/bin/sh
set -eu

cp -RL runtime "$TEST_TMPDIR/runtime"
make -C "$TEST_TMPDIR/runtime" LLVM_BUILD="$PWD/compiler"
exec python3 tests/behavior/run.py --clang compiler/bin/clang \
    --symbolizer compiler/bin/llvm-symbolizer --runtime "$TEST_TMPDIR/runtime" \
    --output "$TEST_UNDECLARED_OUTPUTS_DIR"
