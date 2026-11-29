/* Independent observations of the compiler/runtime frame protocol. */
#ifndef LDB_BEHAVIOR_TEST_ARCH_H
#define LDB_BEHAVIOR_TEST_ARCH_H

#include <stdint.h>

#define TEST_INLINE static inline __attribute__((always_inline))

#if defined(__x86_64__)
enum { TEST_FRAME_CANARY = 1, TEST_FRAME_GENERATION = 2, TEST_FRAME_SITE = 3 };

TEST_INLINE uintptr_t test_current_fp(void) {
  uintptr_t fp;
  __asm__ volatile("movq %%rbp, %0" : "=r"(fp));
  return fp;
}

TEST_INLINE uintptr_t test_published_fp(void) {
  uintptr_t fp;
  __asm__ volatile("movq %%fs:-280, %0" : "=r"(fp) : : "memory");
  return fp;
}

TEST_INLINE int test_tls_reservation_valid(uintptr_t first, uintptr_t end) {
  uintptr_t tp = (uintptr_t)__builtin_thread_pointer();
  return tp - 344 >= first && tp - 208 <= end;
}

TEST_INLINE void test_install_canary(uint64_t canary) {
  __asm__ volatile("movq %0, %%fs:-216" : : "r"(canary) : "memory");
}
#elif defined(__aarch64__)
enum { TEST_FRAME_CANARY = -2, TEST_FRAME_GENERATION = -1, TEST_FRAME_SITE = 1 };

TEST_INLINE uintptr_t test_current_fp(void) {
  uintptr_t fp;
  __asm__ volatile("mov %0, x29" : "=r"(fp));
  return fp;
}

TEST_INLINE uintptr_t test_published_fp(void) {
  uintptr_t tp = (uintptr_t)__builtin_thread_pointer();
  return __atomic_load_n((uintptr_t *)(tp + 136), __ATOMIC_ACQUIRE);
}

TEST_INLINE int test_tls_reservation_valid(uintptr_t first, uintptr_t end) {
  uintptr_t tp = (uintptr_t)__builtin_thread_pointer();
  /* Linux AArch64 reserves 16 bytes before the executable's TLS block. */
  return first == tp + 16 && tp + 72 >= first && tp + 216 <= end;
}

TEST_INLINE void test_install_canary(uint64_t canary) {
  uintptr_t tp = (uintptr_t)__builtin_thread_pointer();
  *(volatile uint64_t *)(tp + 200) = canary;
}
#else
#error "The LDB frame observation test needs an architecture adapter"
#endif

#undef TEST_INLINE
#endif
