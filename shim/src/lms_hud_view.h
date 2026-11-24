/* What the Last Man Standing HUD shows for a state datagram (eventopts_wire.h, lms_state_t): pure text and numbers, no game and no platform calls,
 * so a test can check every phase. src/lms_hud.inc puts the result on the FH2 Mod Platform's HUD layer (Trinculo54's fh2mod_hud.h).
 * Not wanted: the game's own lap counter, which would say "lap 1/10" for the whole race; the card below covers it. */
#ifndef FH2MP_LMS_HUD_VIEW_H
#define FH2MP_LMS_HUD_VIEW_H
#define LMH_SILENT_MS 3000u      /* no state for this long: the server's Last Man Standing is over (or the datagrams stopped), hide the HUD */
#define LMH_RING_SECONDS 10u     /* the last placed racer gets the ring in the middle for the last seconds of the cycle */
typedef struct {
    int shown;                   /* 0: nothing of the HUD */
    int alert;                   /* the card is red: last place about to go, or out */
    char t0[24];                 /* the card's big line, in the lap counter's place */
    char t1[32];                 /* its small line */
    char chip[24];               /* the corner chip: position among the racers still in */
    unsigned ring;               /* 1: the countdown in the middle is up (last place, the last seconds of the cycle) */
    char big[8];                 /* its number, as the game's own countdowns write it: 9.1 */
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

    v->shown = 0; v->alert = 0; v->t0[0] = 0; v->t1[0] = 0; v->chip[0] = 0; v->ring = 0; v->big[0] = 0;
    if (!s || s->phase < 1 || s->phase > 4 || age_ms > LMH_SILENT_MS) return;
    v->shown = 1;
    out = (s->flags & 1) != 0;
    last = (s->flags & 2) != 0 && !out;
    left_ms = (s->tenths * 100u > age_ms) ? s->tenths * 100u - age_ms : 0;
    secs = (left_ms + 999u) / 1000u;
    if (out) {
        v->alert = 1;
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
        v->alert = last;
        if (last && left_ms > 0 && left_ms <= LMH_RING_SECONDS * 1000u) {
            d = lmh_uint(v->big, left_ms / 1000);
            *d++ = '.'; *d++ = (char)('0' + (left_ms % 1000) / 100); *d = 0;
            v->ring = 1;
        }
        break;
    case 3:
        lmh_put(v->t0, "FINAL");
        break;
    default:
        lmh_put(v->t0, "RACE OVER");
        break;
    }
    if (s->place) {
        d = lmh_put(v->chip, "POS ");
        d = lmh_uint(d, s->place);
        *d++ = '/';
        lmh_uint(d, s->in);
    }
}
#endif
