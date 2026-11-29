#include <assert.h>
#include <inttypes.h>
#include <stdint.h>
#include <stdio.h>
#include "test_arch.h"

extern int test_init_calls;

__attribute__((noinline)) uint64_t frame_probe(uintptr_t parent) {
  uintptr_t rbp = test_current_fp();
  uintptr_t published = test_published_fp();
  const uint64_t *frame = (const uint64_t *)rbp;
  assert(published == rbp);
  assert(frame[0] == parent);
  assert(frame[TEST_FRAME_CANARY] >> 32 == UINT64_C(0xdeadbeef));
  uint64_t generation = frame[TEST_FRAME_GENERATION];
  printf("FRAME_SITE=0x%" PRIx64 "\n", frame[TEST_FRAME_SITE]);
  return generation;
}

__attribute__((noinline)) void frame_parent(void) {
  uintptr_t rbp = test_current_fp();
  uint64_t first = frame_probe(rbp);
  uint64_t second = frame_probe(rbp);
  assert(second > first);
  uintptr_t published = test_published_fp();
  assert(published == rbp); /* A child's epilogue restores the caller. */
}

int main(void) {
  assert(test_init_calls == 1);
  frame_parent();
  puts("FRAME OK");
  return 0;
}
