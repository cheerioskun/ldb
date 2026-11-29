/* Tiny stock-compiled runtime for the two compiler contract tests.
 * The third test uses the real LDB runtime, monitor, logger and preload shim. */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include "test_arch.h"

extern __thread uint64_t __ldb_reserved[50];
int test_init_calls;

void __ldbInit(void) {
  uintptr_t first = (uintptr_t)__ldb_reserved;
  uintptr_t end = first + sizeof(__ldb_reserved);
  if (++test_init_calls != 1 || !test_tls_reservation_valid(first, end)) {
    fputs("LDB initialization/TLS reservation contract failed\n", stderr);
    exit(1);
  }
  uint64_t canary = UINT64_C(0xdeadbeef00000000);
  test_install_canary(canary);
}

void __ldbExit(void) {
  if (test_init_calls != 1) abort();
  puts("HOOKS init=1 exit=1");
}
