#pragma once
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <inttypes.h>
#include <unistd.h>
#include <pthread.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <syscall.h>
#if defined(__x86_64__)
#include <asm/prctl.h>
#endif
#include <sys/ipc.h>
#include <sys/shm.h>

#ifndef LDB_CACHE_LINE_SIZE
#if defined(__aarch64__)
#define LDB_CACHE_LINE_SIZE 128
#else
#define LDB_CACHE_LINE_SIZE 64
#endif
#endif

#if defined(__x86_64__)
#define CYCLES_PER_US 2396
#define LDB_TLS_GENERATION_OFFSET (-344)
#define LDB_TLS_FRAME_POINTER_OFFSET (-280)
#define LDB_FRAME_CANARY_WORD 1
#define LDB_FRAME_GENERATION_WORD 2
#define LDB_FRAME_PC_WORD 3
#elif defined(__aarch64__)
/* 128-byte cache-line strides inside __ldb_reserved (TP + 16 .. TP + 416). */
#define LDB_TLS_GENERATION_OFFSET LDB_CACHE_LINE_SIZE
#define LDB_TLS_FRAME_POINTER_OFFSET (LDB_CACHE_LINE_SIZE * 2)
#define LDB_TLS_CANARY_OFFSET (LDB_CACHE_LINE_SIZE * 3)
#define LDB_TLS_THREAD_IDX_OFFSET (LDB_TLS_CANARY_OFFSET + 8)
#define LDB_FRAME_CANARY_WORD (-2)
#define LDB_FRAME_GENERATION_WORD (-1)
#define LDB_FRAME_PC_WORD 1
#else
#error "LDB requires Linux x86-64 or AArch64"
#endif

#define SHM_KEY 401916
#define LDB_MAX_NTHREAD 128
#define LDB_MAX_CALLDEPTH 1024
#define LDB_EVENT_BUF_SIZE 524288
#define LDB_CANARY 0xDEADBEEF

#define LDB_MUTEX_EVENT_THRESH_NS 1000

#define barrier() asm volatile("" ::: "memory")
#define CAS(x,y,z) __sync_bool_compare_and_swap(x,y,z)

#ifndef likely
#define likely(x) __builtin_expect(!!(x), 1)
#endif
#ifndef unlikely
#define unlikely(x) __builtin_expect(!!(x), 0)
#endif

enum ldb_event_type {
  LDB_EVENT_STACK = 1,
  LDB_EVENT_TAG_SET,
  LDB_EVENT_TAG_BLOCK,
  LDB_EVENT_TAG_UNSET,
  LDB_EVENT_TAG_CLEAR,
  LDB_EVENT_MUTEX_WAIT,
  LDB_EVENT_MUTEX_LOCK,
  LDB_EVENT_MUTEX_UNLOCK,
  LDB_EVENT_JOIN_WAIT,
  LDB_EVENT_JOIN_JOINED,
  LDB_EVENT_THREAD_CREATE,
  LDB_EVENT_THREAD_EXIT,
};

typedef struct {
  int event_type; 
  uint32_t sec;
  uint32_t nsec;
  uint32_t tid;
  uint64_t arg1;
  uint64_t arg2;
  uint64_t arg3;
}__attribute__((packed, aligned(8))) ldb_event_entry;

typedef struct {
  uint64_t head;   // current read index
  char pad1[56];
  int tail;   // current write index
  char pad2[56];
  uint64_t nignored;
  ldb_event_entry *events;
} ldb_event_buffer_t;

typedef struct {
  pid_t id;
  char **fsbase;
  char *stackbase;
  char *stackbottom;
  ldb_event_buffer_t *ebuf;
  struct timespec ts_wait;
  struct timespec ts_lock;
  struct timespec ts_scan;
} ldb_thread_info_t;

typedef struct {
  ldb_thread_info_t *ldb_thread_infos;
  int ldb_nthread;
  int ldb_max_idx;
  pthread_spinlock_t ldb_tlock;
} ldb_shmseg;

// Helper functions
inline __attribute__((always_inline)) uint64_t rdtsc(void)
{
#if defined(__x86_64__)
  uint32_t a, d;
  asm volatile("rdtsc" : "=a" (a), "=d" (d));
  return ((uint64_t)a) | (((uint64_t)d) << 32);
#else
  uint64_t ticks;
  asm volatile("isb; mrs %0, cntvct_el0" : "=r" (ticks) :: "memory");
  return ticks;
#endif
}

#if defined(__aarch64__)
inline __attribute__((always_inline)) uint64_t ldb_counter_frequency(void)
{
  uint64_t frequency;
  asm volatile("mrs %0, cntfrq_el0" : "=r" (frequency));
  return frequency;
}
#endif

inline __attribute__((always_inline)) void cpu_relax(void)
{
#if defined(__x86_64__)
  asm volatile("pause");
#else
  asm volatile("yield");
#endif
}

inline __attribute__((always_inline)) void __time_delay_us(uint64_t us)
{
#if defined(__x86_64__)
  uint64_t cycles = us * CYCLES_PER_US;
#else
  uint64_t cycles = us * ldb_counter_frequency() / UINT64_C(1000000);
#endif
  unsigned long start = rdtsc();

  while (rdtsc() - start < cycles)
    cpu_relax();
}

inline __attribute__((always_inline)) void __time_delay_ns(uint64_t ns)
{
#if defined(__x86_64__)
  uint64_t cycles = ns * CYCLES_PER_US / 1000;
#else
  uint64_t cycles = ns * ldb_counter_frequency() / UINT64_C(1000000000);
#endif
  unsigned long start = rdtsc();

  while (rdtsc() - start < cycles)
    cpu_relax();
}

inline __attribute__((always_inline)) char *get_fs_rbp() {
  char *rbp;

#if defined(__x86_64__)
  asm volatile ("movq %%fs:-280, %0 \n\t" : "=r"(rbp) :: "memory");
#else
  rbp = (char *)__atomic_load_n(
      (uint64_t *)((char *)__builtin_thread_pointer() + LDB_TLS_FRAME_POINTER_OFFSET),
      __ATOMIC_ACQUIRE);
#endif

  return rbp;
}

inline __attribute__((always_inline)) char *get_rbp() {
  char *rbp;

#if defined(__x86_64__)
  asm volatile ("movq %%rbp, %0 \n\t" : "=r"(rbp) :: "memory");
#else
  asm volatile ("mov %0, x29" : "=r"(rbp) :: "memory");
#endif

  return rbp;
}

// Query once during thread initialization; the monitor uses the cached base.
// ARCH_GET_FS works on x86-64 CPUs without the FSGSBASE instruction set.
inline __attribute__((always_inline)) char *rdfsbase() {
#if defined(__x86_64__)
  unsigned long fsbase;

  if (syscall(SYS_arch_prctl, ARCH_GET_FS, &fsbase) == -1) {
    perror("LDB: ARCH_GET_FS");
    abort();
  }

  return (char *)fsbase;
#else
  return (char *)__builtin_thread_pointer();
#endif
}

inline __attribute__((always_inline)) uint64_t get_ngen() {
  uint64_t ngen;
#if defined(__x86_64__)
  asm volatile ("movq %%fs:-344, %0 \n\t" : "=r"(ngen) :: "memory");
#else
  ngen = *(volatile uint64_t *)((char *)__builtin_thread_pointer() +
                                LDB_TLS_GENERATION_OFFSET);
#endif
  return ngen;
}

// Address-space randomization does not guarantee any particular stack prefix.
inline __attribute__((always_inline)) char *get_stack_bottom() {
  pthread_attr_t attr;
  void *bottom = NULL;
  size_t size;
  int error = pthread_getattr_np(pthread_self(), &attr);
  if (!error) {
    error = pthread_attr_getstack(&attr, &bottom, &size);
    pthread_attr_destroy(&attr);
  }
  if (error) {
    fprintf(stderr, "LDB: pthread stack bounds: %s\n", strerror(error));
    abort();
  }
  return (char *)bottom;
}

inline __attribute__((always_inline)) void setup_canary() {
  uint64_t tag = ((uint64_t)LDB_CANARY) << 32;
#if defined(__x86_64__)
  __asm volatile ("movq %0, %%fs:-216 \n\t" :: "r"(tag): "memory");
#else
  *(volatile uint64_t *)((char *)__builtin_thread_pointer() +
                         LDB_TLS_CANARY_OFFSET) = tag;
#endif
}

inline __attribute__((always_inline)) void register_thread_info(int idx) {
#if defined(__x86_64__)
  __asm volatile ("mov %0, %%fs:-208 \n\t" :: "r"(idx): "memory");
#else
  *(volatile int *)((char *)__builtin_thread_pointer() +
                    LDB_TLS_THREAD_IDX_OFFSET) = idx;
#endif
}

inline __attribute__((always_inline)) pid_t get_thread_info_idx() {
  int idx;

#if defined(__x86_64__)
  __asm volatile ("mov %%fs:-208, %0 \n\t" : "=r"(idx) :: "memory");
#else
  idx = *(volatile int *)((char *)__builtin_thread_pointer() +
                          LDB_TLS_THREAD_IDX_OFFSET);
#endif

  return idx;
}

/* shared memory related functions */
inline __attribute__((always_inline)) ldb_shmseg *attach_shared_memory() {
  int shmid = shmget(SHM_KEY, sizeof(ldb_shmseg), 0666);
  ldb_shmseg *ldb_shared = shmat(shmid, NULL, 0);

  return ldb_shared;
}

/* Event logging functions */
void event_record(ldb_event_buffer_t *event, int event_type, struct timespec ts,
		uint32_t tid, uint64_t arg1, uint64_t arg2, uint64_t arg3);
void event_record_now(int event_type, uint64_t arg1, uint64_t arg2, uint64_t arg3);
