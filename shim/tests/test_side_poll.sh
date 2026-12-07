#!/usr/bin/env bash
# Side-channel poll backoff (src/side_poll_rule.inc): the lighting, mods and horn workers' wait between polls, natively. Expected values from the rule's
# purpose: a worker's own rate while the server answers, every 2 s once it has not answered a valid reply for 60 s, its own rate again at the first reply.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include "side_poll_rule.inc"
#include "side_poll_rule.inc"   /* included by lighting_sync.inc and mods_sync.inc both: once is what counts */
static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

int main(void)
{
    unsigned long long start = 5000000, heard;
    /* polling has not started: nothing to back off from */
    CHECK(!side_quiet(start, 0) && side_poll_gap(100, start, 0) == 100);
    /* polling starts at `start` and nothing valid comes back: the worker's own rate for 60 s, then every 2 s */
    heard = start;
    CHECK(side_poll_gap(100, start + 59999, heard) == 100);
    CHECK(side_quiet(start + 60000, heard) && side_poll_gap(100, start + 60000, heard) == 2000);
    CHECK(side_poll_gap(200, start + 3600000, heard) == 2000);        /* mods idle */
    CHECK(side_poll_gap(50, start + 3600000, heard) == 2000);         /* a NOS or a horn burning elsewhere: still quiet, still 2 s */
    /* the first valid reply: the worker's own rate at once, and a new 60 s from it */
    heard = start + 3600000;
    CHECK(!side_quiet(start + 3600000, heard) && side_poll_gap(100, start + 3600000, heard) == 100);
    CHECK(side_poll_gap(50, start + 3600000 + 59999, heard) == 50);
    CHECK(side_poll_gap(50, start + 3600000 + 60000, heard) == 2000);
    /* a worker gap already longer than the quiet one is not shortened */
    CHECK(side_poll_gap(5000, start + 3600000 + 60000, heard) == 5000);

    if (!failed) puts("side poll backoff: all checks pass");
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
