#!/usr/bin/env bash
# The heap watch's bookkeeping (src/heap_watch.inc, the part without Windows calls): runs natively. Expected values from what the watch is for: what is
# still held at the end of the window, by caller, most bytes first; a freed block no longer counts; a full probe run is counted, not lost silently.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include <string.h>
#define HEAP_WATCH_LOGIC_ONLY
#include "heap_watch.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { fprintf(stderr, "FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)
static heap_watch_table t;
static unsigned long long scan_caller(unsigned long long ptr)
{
    unsigned i;
    for (i = 0; i < HEAP_WATCH_SLOTS; i++) if (t.e[i].ptr == ptr) return t.e[i].caller;
    return ~0ull;
}
int main(void)
{
    heap_watch_sum top[HEAP_WATCH_TOP];
    heap_watch_held held;
    unsigned long long p;
    unsigned n, i;

    /* caller A keeps 100 blocks of 1 MB; caller B makes 200 blocks of 64 KB and frees all but 10; caller C keeps one 8 MB block */
    for (i = 0; i < 100; i++) heap_watch_add(&t, 0x10000000ull + (unsigned long long)i * 0x100000, 1u << 20, 0xA);
    for (i = 0; i < 200; i++) heap_watch_add(&t, 0x80000000ull + (unsigned long long)i * 0x10000, 64u << 10, 0xB);
    for (i = 10; i < 200; i++) CHECK(heap_watch_remove(&t, 0x80000000ull + (unsigned long long)i * 0x10000));
    heap_watch_add(&t, 0xC0000000ull, 8u << 20, 0xC);
    CHECK(t.allocs == 301 && t.frees == 190);
    CHECK(t.alloc_bytes == 100ull * (1u << 20) + 200ull * (64u << 10) + (8u << 20));
    CHECK(t.freed_bytes == 190ull * (64u << 10));
    CHECK(heap_watch_has(&t, 0x10000000ull) && !heap_watch_has(&t, 0x80000000ull + 50 * 0x10000) && heap_watch_has(&t, 0x80000000ull + 9 * 0x10000));
    CHECK(!heap_watch_remove(&t, 0x12345));                          /* never followed: not a free of ours */
    n = heap_watch_top(&t, top, HEAP_WATCH_TOP, &held);
    CHECK(n == 3);
    CHECK(top[0].caller == 0xA && top[0].bytes == 100ull << 20 && top[0].count == 100);
    CHECK(top[1].caller == 0xC && top[1].bytes == 8ull << 20 && top[1].count == 1);
    CHECK(top[2].caller == 0xB && top[2].bytes == 10ull * (64u << 10) && top[2].count == 10);
    CHECK(held.bytes == (100ull << 20) + (8ull << 20) + 10ull * (64u << 10) && held.count == 111);
    CHECK(held.small_bytes == 0 && held.small_count == 0 && t.unseen == 0);
    /* two blocks whose addresses hash to the same slot: freeing the first leaves the second findable, and the freed slot is taken again */
    memset(&t, 0, sizeof t);
    p = 0x5000;
    {
        unsigned long long q = p + 0x1000;
        while (heap_watch_hash(q) != heap_watch_hash(p)) q += 0x1000;
        heap_watch_add(&t, p, 4096, 1);
        heap_watch_add(&t, q, 8192, 2);
        CHECK(heap_watch_has(&t, p) && heap_watch_has(&t, q));
        CHECK(heap_watch_remove(&t, p) && !heap_watch_has(&t, p) && heap_watch_has(&t, q));
        heap_watch_add(&t, p, 4096, 1);
        CHECK(t.e[heap_watch_hash(p)].ptr == p && heap_watch_has(&t, q));
        /* q handed out again while still followed (its free was out of sight): it replaces its entry, past the tomb-free run, and counts as freed */
        CHECK(heap_watch_remove(&t, p));
        heap_watch_add(&t, q, 16384, 3);
        CHECK(t.unseen == 1 && t.frees == 3 && t.freed_bytes == 2 * 4096 + 8192);
        CHECK(scan_caller(q) == 3 && t.e[heap_watch_hash(p)].ptr == HEAP_WATCH_TOMB);
        n = heap_watch_top(&t, top, HEAP_WATCH_TOP, &held);
        CHECK(n == 1 && top[0].caller == 3 && top[0].bytes == 16384 && held.count == 1);
    }
    /* a probe run with no free slot in 64 places: the block is counted as dropped, not lost silently */
    memset(&t, 0, sizeof t);
    for (i = 0; i < 64; i++) t.e[(heap_watch_hash(0x7000) + i) & (HEAP_WATCH_SLOTS - 1)].ptr = 0x100000 + i;
    heap_watch_add(&t, 0x7000, 4096, 1);
    CHECK(t.dropped == 1 && t.allocs == 1 && !heap_watch_has(&t, 0x7000));
    /* the sample: about 1 in 64 of 16-byte-aligned addresses, spread over the slots (the sample bits are not the slot bits) */
    {
        unsigned sampled = 0, low[64] = {0}, spread = 0;
        for (i = 0; i < 1u << 20; i++) {
            unsigned long long a = 0x20000000ull + (unsigned long long)i * 16;
            if (heap_watch_sampled(a)) {
                sampled++;
                low[heap_watch_hash(a) & 63]++;
            }
        }
        for (i = 0; i < 64; i++) spread += low[i] != 0;
        CHECK(sampled > (1u << 20) / 80 && sampled < (1u << 20) / 50);
        CHECK(spread == 64);
    }
    /* sampled small blocks count apart from the 4 KB ones and show scaled up; a nested block of the same code shows apart from its plain ones */
    memset(&t, 0, sizeof t);
    for (i = 0; i < 10; i++) heap_watch_add(&t, 0x30000000ull + i * 0x100, 256, 0xD | HW_SAMPLED);
    CHECK(heap_watch_remove(&t, 0x30000000ull));
    for (i = 0; i < 4; i++) heap_watch_add(&t, 0x40000000ull + i * 0x40000, 256u << 10, 0xD | HW_NESTED);
    heap_watch_add(&t, 0x50000000ull, 64u << 10, 0xD);
    CHECK(t.allocs == 5 && t.frees == 0 && t.small_allocs == 10 && t.small_frees == 1 && t.small_bytes == 2560 && t.small_freed == 256);
    CHECK(t.alloc_bytes == (1u << 20) + (64u << 10));
    n = heap_watch_top(&t, top, HEAP_WATCH_TOP, &held);
    CHECK(n == 3);
    CHECK(top[0].caller == (0xD | HW_NESTED) && top[0].bytes == 1u << 20 && top[0].count == 4);
    CHECK(top[1].caller == (0xD | HW_SAMPLED) && top[1].bytes == 9ull * 256 * HEAP_WATCH_SAMPLE && top[1].count == 9 * HEAP_WATCH_SAMPLE);
    CHECK(top[2].caller == 0xD && top[2].bytes == 64u << 10 && top[2].count == 1);
    CHECK(held.bytes == (1u << 20) + (64u << 10) && held.count == 5);
    CHECK(held.small_bytes == 9ull * 256 * HEAP_WATCH_SAMPLE && held.small_count == 9 * HEAP_WATCH_SAMPLE);
    CHECK(HW_ADDR(0xD | HW_NESTED | HW_SAMPLED) == 0xD);
    if (failed) {
        return 1;
    }
    puts("heap watch: ok");
    return 0;
}
EOT
${CC:-cc} -O2 -Wall -Wextra -Wno-unused-function -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
