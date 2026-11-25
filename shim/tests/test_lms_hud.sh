#!/usr/bin/env bash
# Last Man Standing's HUD view (src/lms_hud_view.h): the line the game's own lap counter says, the ring in the middle for the racer in last place, and
# the silence that hides it. No game, no platform, no network: the state struct is the wire's (src/eventopts_wire.h lms_state_t). Runs natively.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include <string.h>
typedef struct { unsigned char phase, flags, place, in; unsigned tenths; } lms_state_t;
#include "lms_hud_view.h"
static int failed;
#define CHECK(cond) do { if (!(cond)) { fprintf(stderr, "FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)
static void state(lms_state_t *s, unsigned char phase, unsigned char flags, unsigned tenths)
{
    memset(s, 0, sizeof *s);
    s->phase = phase; s->flags = flags; s->place = 1; s->in = 2; s->tenths = tenths;
}
int main(void)
{
    lms_state_t s;
    lmh_view_t v;

    /* no state, and a state older than the silence: nothing */
    lmh_view(NULL, 0, &v);
    CHECK(!v.shown);
    state(&s, 1, 0, 0);
    lmh_view(&s, LMH_SILENT_MS + 1, &v);
    CHECK(!v.shown);
    /* a bad phase is not a state */
    state(&s, 0, 0, 0);
    lmh_view(&s, 0, &v);
    CHECK(!v.shown);

    /* the warmup lap: the counter says so, no ring */
    state(&s, 1, 0, 0);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && !strcmp(v.t0, "WARMUP LAP") && !v.ring && v.big[0] == 0);

    /* a cycle: the clock counts down from the datagram, from the time it came */
    state(&s, 2, 0, 300);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && !strcmp(v.t0, "0:30") && !v.ring);
    lmh_view(&s, 1000, &v);
    CHECK(!strcmp(v.t0, "0:29"));
    state(&s, 2, 0, 650);
    lmh_view(&s, 0, &v);
    CHECK(!strcmp(v.t0, "1:05"));
    /* the racer in last place gets the ring in the last ten seconds */
    state(&s, 2, 2, 300);
    lmh_view(&s, 0, &v);
    CHECK(!v.ring && !v.big[0]);
    state(&s, 2, 2, 100);
    lmh_view(&s, 0, &v);
    CHECK(v.ring && !strcmp(v.big, "10.0"));
    state(&s, 2, 2, 91);
    lmh_view(&s, 500, &v);
    CHECK(v.ring && !strcmp(v.big, "8.6"));
    /* the racer that is out says so and gets no ring, even with the last flag */
    state(&s, 2, 3, 50);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && !strcmp(v.t0, "ELIMINATED") && !v.ring);

    /* the final: the counter goes blank, the race is finishing */
    state(&s, 3, 0, 2);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && v.t0[0] == 0 && !v.ring);
    state(&s, 4, 0, 0);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && v.t0[0] == 0);
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -Wno-unused-function -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
echo "lms hud view: all checks pass"
