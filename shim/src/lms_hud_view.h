/* What the Last Man Standing HUD shows for a state datagram (eventopts_wire.h, lms_state_t): pure text and numbers, no game and no platform calls,
 * so a test can check every phase. lms_hud.inc puts the line into the game's own lap counter (lms_laps.inc) and the rest on the FH2 Mod Platform's
 * HUD layer (Trinculo54's fh2mod_hud.h). No text explains the UI: the line, the seconds, a name. */
#ifndef FH2MP_LMS_HUD_VIEW_H
#define FH2MP_LMS_HUD_VIEW_H
#define LMH_SILENT_MS 3000u      /* no state for this long: the server's Last Man Standing is over (or the datagrams stopped), hide the HUD */
#define LMH_RING_SECONDS 10u     /* the last placed racer gets the ring in the middle for the last seconds of the cycle */
typedef struct {
    int shown;                   /* 0: nothing of the HUD */
    char t0[24];                 /* the line the game's own lap counter says: WARMUP LAP, the cycle's clock, ELIMINATED, 0 in the final */
    unsigned ring;               /* 1: the countdown in the middle is up (last place, the last seconds of the cycle) */
    char big[8];                 /* its number, as the game's own countdowns write it: 9.1 */
    char pop[24];                /* a name to show on the elimination banner (the caller fills it, lms_hud.inc), "" none */
} lmh_view_t;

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

    v->shown = 0; v->t0[0] = 0; v->ring = 0; v->big[0] = 0; v->pop[0] = 0;
    if (!s || s->phase < 1 || s->phase > 4 || age_ms > LMH_SILENT_MS) return;
    v->shown = 1;
    out = (s->flags & 1) != 0;
    last = (s->flags & 2) != 0 && !out;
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
    default:                   /* the final lap and the end: the counter goes blank, the race is finishing */
        break;
    }
}
#endif
