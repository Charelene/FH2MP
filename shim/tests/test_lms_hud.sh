#!/usr/bin/env bash
# Last Man Standing's HUD view (src/lms_hud_view.h): the line at the game's own lap counter, its red warning, the countdown in the middle for the
# racer in last place, the debounced last-place flag and the silence that hides it. No game, no platform, no network: the state struct is the
# wire's (src/eventopts_wire.h lms_state_t). Runs natively.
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
    lmh_last_t d;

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

    /* the warmup lap: the line says so, white, no countdown */
    state(&s, 1, 0, 0);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && !v.alert && !strcmp(v.t0, "WARMUP LAP") && !v.ring && v.big[0] == 0);

    /* a cycle: the clock counts down from the datagram, from the time it came, white while not last */
    state(&s, 2, 0, 300);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && !v.alert && !strcmp(v.t0, "0:30") && !v.ring);
    lmh_view(&s, 1000, &v);
    CHECK(!strcmp(v.t0, "0:29"));
    state(&s, 2, 0, 650);
    lmh_view(&s, 0, &v);
    CHECK(!strcmp(v.t0, "1:05"));
    /* the line is red for the racer in last place */
    state(&s, 2, 2, 300);
    lmh_view(&s, 0, &v);
    CHECK(v.alert && !v.ring && !v.big[0]);
    /* and gets the countdown in the last ten seconds, in red */
    state(&s, 2, 2, 100);
    lmh_view(&s, 0, &v);
    CHECK(v.alert && v.ring && !strcmp(v.big, "10.0"));
    state(&s, 2, 2, 91);
    lmh_view(&s, 500, &v);
    CHECK(v.alert && v.ring && !strcmp(v.big, "8.6"));
    /* the racer that is out says so, red, no countdown, even with the last flag */
    state(&s, 2, 3, 50);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && v.alert && !strcmp(v.t0, "ELIMINATED") && !v.ring);

    /* the final: the line goes blank, the race is finishing */
    state(&s, 3, 0, 2);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && v.t0[0] == 0 && !v.ring);
    state(&s, 4, 0, 0);
    lmh_view(&s, 0, &v);
    CHECK(v.shown && v.t0[0] == 0);

    /* the last-place flag is debounced: on after 700 ms, off after 1500 ms */
    memset(&d, 0, sizeof d);
    CHECK(lmh_last_stable(&d, 1, 1000) == 0);
    CHECK(lmh_last_stable(&d, 1, 1699) == 0);
    CHECK(lmh_last_stable(&d, 1, 1700) == 1);
    CHECK(lmh_last_stable(&d, 1, 2000) == 1);
    CHECK(lmh_last_stable(&d, 0, 2100) == 1);
    CHECK(lmh_last_stable(&d, 0, 3599) == 1);
    CHECK(lmh_last_stable(&d, 0, 3600) == 0);
    /* a raw flag that flickers while last on stays on */
    CHECK(lmh_last_stable(&d, 1, 4000) == 0);
    CHECK(lmh_last_stable(&d, 1, 4700) == 1);
    CHECK(lmh_last_stable(&d, 0, 4800) == 1);
    CHECK(lmh_last_stable(&d, 1, 4900) == 1);
    CHECK(lmh_last_stable(&d, 0, 5000) == 1);

    /* the debounced flag drives the warning after lmh_view */
    state(&s, 2, 2, 91);
    lmh_view(&s, 0, &v);
    lmh_last_apply(&v, &s, 0, 0);                       /* the server says last, the debounce does not yet: white, no ring */
    CHECK(!v.alert && !v.ring);
    lmh_last_apply(&v, &s, 0, 1);
    CHECK(v.alert && v.ring && !strcmp(v.big, "9.1"));
    state(&s, 2, 0, 91);                                /* the server says not last, the debounce still says last */
    lmh_view(&s, 0, &v);
    lmh_last_apply(&v, &s, 0, 1);
    CHECK(v.alert && v.ring);
    lmh_last_apply(&v, &s, 0, 0);
    CHECK(!v.alert && !v.ring && !v.big[0]);
    state(&s, 2, 1, 91);                                /* out: red and ELIMINATED, never a ring */
    lmh_view(&s, 0, &v);
    lmh_last_apply(&v, &s, 0, 1);
    CHECK(v.alert && !strcmp(v.t0, "ELIMINATED") && !v.ring);
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -Wno-unused-function -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
grep -q '((void \*(\*)(void \*, int))(g_lml_img + LML_GET_LOCAL_PLAYER_RVA))(provider, 0)' src/lms_laps.inc || { echo "FAIL: lms_laps.inc must pass (provider, 0) to LML_GET_LOCAL_PLAYER_RVA" >&2; exit 1; }
grep -q 'read_game_memory(dynamics, &vtable' src/lms_laps.inc || { echo "FAIL: lms_laps.inc must validate dynamics vtable with read_game_memory" >&2; exit 1; }
grep -q 'read_game_memory(car, &vtable' src/lms_laps.inc || { echo "FAIL: lms_laps.inc must validate car vtable with read_game_memory" >&2; exit 1; }
echo "lms hud view: all checks pass"
