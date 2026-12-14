#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <time.h>

constexpr int NSAMPLE = 1000;
constexpr int NEST_LEVEL = 0;

static uint64_t now_ns() {
  timespec t;
  clock_gettime(CLOCK_MONOTONIC, &t);
  return uint64_t(t.tv_sec) * 1000000000 + t.tv_nsec;
}

__attribute__((noinline)) void nested_worker(int level) {
  if (level > 0) {
    nested_worker(level - 1);
    return;
  }
  // Spin for one microsecond.
  const uint64_t start = now_ns();
  while (now_ns() - start < 1000) {}
}

static void *worker(void *) {
  for (int i = 0; i < 10; ++i)
    nested_worker(NEST_LEVEL);

  const uint64_t start = now_ns();
  for (int i = 0; i < NSAMPLE; ++i)
    nested_worker(NEST_LEVEL);

  const double total_us = (now_ns() - start) / 1000.0;
  printf("%d,%f,%f\n", NEST_LEVEL, total_us, total_us / NSAMPLE);
  return nullptr;
}

int main() {
  pthread_t tid;
  return pthread_create(&tid, nullptr, worker, nullptr) ||
         pthread_join(tid, nullptr);
}
