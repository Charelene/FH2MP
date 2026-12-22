#!/usr/bin/env bash
# The failed-allocation guard's decision (src/oom_guard.inc, the part without Windows calls): runs natively.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#define OOM_GUARD_LOGIC_ONLY
#include "oom_guard.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { fprintf(stderr, "FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)
int main(void)
{
    const unsigned long long MB = 1ull << 20, GB = 1ull << 30;
    const unsigned long long ram = 16 * GB, limit = 25 * GB;
    const unsigned long long room = 13 * GB;                     /* 13 GB of the 25 GB commit limit free: healthy */
    const unsigned long long used90 = limit * 90 / 100;          /* the commit charge at exactly 90% of its limit */

    /* the reported fault: 16 GB RAM, free RAM 17 MB, system commit at 100% */
    CHECK(oom_fault_is_allocation(0x125D9E8ull, 1, 17 * MB, ram, limit, limit - limit));
    /* healthy play: the same address with RAM free and room in the commit charge is a normal crash to report */
    CHECK(!oom_fault_is_allocation(0x125D9E8ull, 1, 8 * GB, ram, limit, limit - room));
    /* free RAM alone: under a twentieth counts, at a twentieth does not */
    CHECK(oom_fault_is_allocation(0x125D9E8ull, 1, ram / 20 - 1, ram, limit, limit - room));
    CHECK(!oom_fault_is_allocation(0x125D9E8ull, 1, ram / 20, ram, limit, limit - room));
    /* commit alone: 90% counts, one byte under does not */
    CHECK(oom_fault_is_allocation(0x125D9E8ull, 1, 4 * GB, ram, limit, limit - used90));
    CHECK(!oom_fault_is_allocation(0x125D9E8ull, 1, 4 * GB, ram, limit, limit - used90 + 1));
    /* other addresses are someone else's crash */
    CHECK(!oom_fault_is_allocation(0x125D9E7ull, 1, 0, ram, limit, 0));
    CHECK(!oom_fault_is_allocation(0x125D9E9ull, 1, 0, ram, limit, 0));
    CHECK(!oom_fault_is_allocation(0, 0, 0, ram, limit, 0));
    /* what is known still counts when the other reading failed: free RAM 0 of 16 GB is exhausted, a full commit is exhausted */
    CHECK(oom_fault_is_allocation(0x125D9E8ull, 1, 0, ram, 0, 0));
    CHECK(oom_fault_is_allocation(0x125D9E8ull, 1, 0, 0, limit, 0));
    CHECK(!oom_fault_is_allocation(0x125D9E8ull, 1, 0, 0, 0, 0));   /* nothing known: never a silent "clean" quit */
    /* the game's two other stops: XMemAlloc (#618) writes to 2, the small block pages to 0 */
    CHECK(oom_fault_is_allocation(0x125DA99ull, 2, 1800 * MB, ram, limit, 0));
    CHECK(oom_fault_is_allocation(0x125F599ull, 0, 17 * MB, ram, limit, limit - room));
    CHECK(!oom_fault_is_allocation(0x125DA99ull, 2, 8 * GB, ram, limit, limit - room));   /* memory free: a normal crash */
    CHECK(!oom_fault_is_allocation(0x125F599ull, 0, 8 * GB, ram, limit, limit - room));
    /* a stop's instruction only ever writes to its own address; anything else there is another bug */
    CHECK(!oom_fault_is_allocation(0x125D9E8ull, 2, 0, ram, limit, 0));
    CHECK(!oom_fault_is_allocation(0x125DA99ull, 1, 0, ram, limit, 0));
    CHECK(!oom_fault_is_allocation(0x125F599ull, 1, 0, ram, limit, 0));
    CHECK(!oom_fault_is_allocation(0x125DA98ull, 2, 0, ram, limit, 0));
    CHECK(!oom_fault_is_allocation(0x125F59Aull, 0, 0, ram, limit, 0));
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
echo "oom guard: all checks pass"
