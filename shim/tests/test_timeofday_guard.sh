#!/usr/bin/env bash
# The time-of-day guard (src/timeofday_guard.inc, issue #93): the object it answers when the player has none, natively, against a stand-in of the game's
# code after the call (game+0x93ca20: cmp byte [rax+0x27],0 ; jne +3 ; mov [rax+0x24],bl).
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include <string.h>
#define TIMEOFDAY_GUARD_LOGIC_ONLY
#include "timeofday_guard.inc"
static int failed, writes;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

static void after_call(unsigned char *rax, unsigned char bl)
{
    if (rax[0x27] == 0) {
        rax[0x24] = bl;
        writes++;
    }
}

int main(void)
{
    unsigned char object[0x40];

    memset(object, 0, sizeof object);
    CHECK(tod_object(object) == object);                       /* a player with the object: the game's own, and its switch is written */
    after_call((unsigned char *)tod_object(object), 1);
    CHECK(writes == 1 && object[0x24] == 1);
    object[0x27] = 1;                                          /* ... unless the object says no, as before */
    after_call((unsigned char *)tod_object(object), 0);
    CHECK(writes == 1 && object[0x24] == 1);

    CHECK(tod_object(NULL) == g_tod_none);                     /* the crash: the stand-in, which is read-only, is never written */
    after_call((unsigned char *)tod_object(NULL), 1);
    CHECK(writes == 1);

    if (!failed) puts("time of day guard: all checks pass");
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -Wno-unused-function -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
