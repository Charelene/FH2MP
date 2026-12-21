#!/usr/bin/env bash
# The rev gauge guard (src/gauge_dash_guard.inc, issues #407 and #681): how many dashes the game places for a car's highest revs, and what the guard
# makes of revs that need more than there are, natively, with the game's own numbers (21 dashes, 1000 revs each).
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <math.h>
#include <stdio.h>
#define GAUGE_DASH_GUARD_LOGIC_ONLY
#include "gauge_dash_guard.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)
#define DASHES(r) gdg_dashes(r, 1000.0f, 1000.0f)
#define LIMIT(r) gdg_limit(r, 1000.0f, 1000.0f, 21)

int main(void)
{
    float r;

    CHECK(DASHES(8000.0f) == 9 && DASHES(8001.0f) == 10 && DASHES(7999.5f) == 9);   /* 0..8, rounded up to the next thousand */
    CHECK(DASHES(20000.0f) == 21 && DASHES(20001.0f) == 22);                         /* 20000 is the last that fits; the next is the crash */

    /* every car that fits is left exactly as it is */
    for (r = 0.0f; r <= 20000.0f; r += 12.5f) {
        if (LIMIT(r) != r) { CHECK(LIMIT(r) == r); break; }
    }
    /* above it the gauge ends at its last dash */
    CHECK(LIMIT(20001.0f) == 20000.0f && LIMIT(22500.0f) == 20000.0f && LIMIT(1.0e9f) == 20000.0f);
    CHECK(DASHES(LIMIT(22500.0f)) == 21);

    /* what the game itself survives stays with the game: no dash is placed for a number an int does not hold, or below 0 */
    CHECK(LIMIT(-500.0f) == -500.0f && DASHES(-5000.0f) <= 0);
    CHECK(DASHES(NAN) <= 0 && DASHES(INFINITY) <= 0 && DASHES(1.0e20f) <= 0);
    CHECK(LIMIT(INFINITY) == INFINITY);

    /* other numbers in the two constants: a rounding coarser and finer than the step */
    CHECK(gdg_limit(9500.0f, 1000.0f, 500.0f, 21) == 9500.0f && gdg_limit(10500.0f, 1000.0f, 500.0f, 21) == 10000.0f);
    CHECK(gdg_limit(9000.0f, 2500.0f, 1000.0f, 8) == 5000.0f);
    for (r = 0.0f; r < 60000.0f; r += 250.0f) {
        float fits = gdg_limit(r, 2500.0f, 1000.0f, 8);
        if (gdg_dashes(fits, 2500.0f, 1000.0f) > 8 || fits > r) { CHECK(!"the limit fits"); break; }
    }

    /* a gauge without dashes has nothing to show, one dash shows only 0 */
    CHECK(gdg_limit(8000.0f, 1000.0f, 1000.0f, 0) == -1.0f && gdg_limit(0.0f, 1000.0f, 1000.0f, 0) == -1.0f);
    CHECK(gdg_limit(8000.0f, 1000.0f, 1000.0f, 1) == 0.0f);

    if (!failed) puts("gauge dash guard: all checks pass");
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -Wno-unused-function -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
