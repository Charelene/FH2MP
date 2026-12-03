/* What the Last Man Standing HUD shows for a state datagram (eventopts_wire.h, lms_state_t): pure text and numbers, no game and no platform calls,
 * so a test can check every phase. lms_hud.inc draws the line at the game's own lap counter (which says nothing during the mode) and the rest on
 * the FH2 Mod Platform's HUD layer (Trinculo54's fh2mod_hud.h). No text explains the UI: the line, the seconds, a name. */
#ifndef FH2MP_LMS_HUD_VIEW_H
#define FH2MP_LMS_HUD_VIEW_H
#define LMH_SILENT_MS 3000u      /* no state for this long: the server's Last Man Standing is over (or the datagrams stopped), hide the HUD */
#define LMH_RING_SECONDS 10u     /* the last placed racer gets the countdown in the middle for the last seconds of the cycle */
#define LMH_LAST_ON_MS 700u      /* a place swap closer than this does not turn the warning on */
#define LMH_LAST_OFF_MS 1500u    /* nor off: two racers close together kept the ring blinking (the user, 2026-11-24) */
typedef struct {
    int shown;                   /* 0: nothing of the HUD */
    int alert;                   /* the line is red: this racer is in last place, or out */
    char t0[24];                 /* the line where the game's own lap counter is: WARMUP LAP, the cycle's clock, ELIMINATED, 0 in the final */
    unsigned ring;               /* 1: the countdown in the middle is up (last place, the last seconds of the cycle) */
    char big[8];                 /* its number, as the game's own countdowns write it: 9.1 */
    char pop[24];                /* a name to show on the elimination banner (the caller fills it, lms_hud.inc), "" none */
} lmh_view_t;

/* The last-place warning, debounced: the server's flag follows the places, and two racers within a car length swap them every state. */
typedef struct {
    int last;
    unsigned long long since;
} lmh_last_t;

static char *lmh_put(char *d, const char *s) { while (*s) *d++ = *s++; *d = 0; return d; }
static char *lmh_uint(char *d, unsigned v)
{
    char t[12]; int n = 0;
    if (v > 999) v = 999;
    do { t[n++] = (char)('0' + v % 10); v /= 10; } while (v);
    while (n) *d++ = t[--n];
    *d = 0;
    return d;
}

/* age_ms: how long ago the state came; its countdown runs on from there. */
static void lmh_view(const lms_state_t *s, unsigned age_ms, lmh_view_t *v)
{
    unsigned left_ms, secs;
    int out, last;
    char *d;

    v->shown = 0; v->alert = 0; v->t0[0] = 0; v->ring = 0; v->big[0] = 0; v->pop[0] = 0;
    if (!s || s->phase < 1 || s->phase > 4 || age_ms > LMH_SILENT_MS) return;
    v->shown = 1;
    out = (s->flags & 1) != 0;
    last = (s->flags & 2) != 0 && !out;
    v->alert = out || last;
    left_ms = (s->tenths * 100u > age_ms) ? s->tenths * 100u - age_ms : 0;
    secs = (left_ms + 999u) / 1000u;
    if (out) {
        lmh_put(v->t0, "ELIMINATED");
        return;
    }
    switch (s->phase) {
    case 1:
        lmh_put(v->t0, "WARMUP LAP");
        break;
    case 2:
        d = lmh_uint(v->t0, secs / 60);
        *d++ = ':'; *d++ = (char)('0' + (secs % 60) / 10); *d++ = (char)('0' + secs % 10); *d = 0;
        if (last && left_ms > 0 && left_ms <= LMH_RING_SECONDS * 1000u) {
            d = lmh_uint(v->big, left_ms / 1000);
            *d++ = '.'; *d++ = (char)('0' + (left_ms % 1000) / 100); *d = 0;
            v->ring = 1;
        }
        break;
    default:                   /* the final lap and the end: the line goes blank, the race is finishing */
        break;
    }
}

/* The debounced last-place flag: on after LMH_LAST_ON_MS of saying so, off after LMH_LAST_OFF_MS of not. */
static int lmh_last_stable(lmh_last_t *d, int raw, unsigned long long now)
{
    if (raw == d->last) {
        d->since = 0;
        return d->last;
    }
    if (!d->since) {
        d->since = now;
    }
    if (now - d->since >= (raw ? LMH_LAST_ON_MS : LMH_LAST_OFF_MS)) {
        d->last = raw;
        d->since = 0;
    }
    return d->last;
}

/* After lmh_view: the warning (the red line, the countdown in the middle) follows the debounced flag, not the raw one. */
static void lmh_last_apply(lmh_view_t *v, const lms_state_t *s, unsigned age_ms, int last)
{
    unsigned left_ms;
    char *d;
    if (!v->shown || !s || (s->flags & 1)) return;      /* out: lmh_view already says ELIMINATED, in red */
    v->alert = last ? 1 : 0;
    v->ring = 0;
    v->big[0] = 0;
    left_ms = (s->tenths * 100u > age_ms) ? s->tenths * 100u - age_ms : 0;
    if (last && s->phase == 2 && left_ms > 0 && left_ms <= LMH_RING_SECONDS * 1000u) {
        d = lmh_uint(v->big, left_ms / 1000);
        *d++ = '.'; *d++ = (char)('0' + (left_ms % 1000) / 100); *d = 0;
        v->ring = 1;
    }
}
#endif
