/* Last Man Standing on the FH2 Mod Platform's HUD layer (the interface "FH2Platform.HudLayer", fh2mod_hud.h by Trinculo54, vendored in
 * third_party/fh2-mod-platform; version 3 for the canvas). What the server says comes in as datagrams on the event options channel
 * (eventopts_sync.inc: a state, type 4, and pop-ups, type 3); what it looks like is decided by lms_hud_view.h.
 *   - the line, at the game's own lap counter (which says nothing during the mode, lms_laps.inc) and in its own font: WARMUP LAP on lap 1, then
 *     the seconds to the next elimination, ELIMINATED for a racer that is out. Red for the racer in last place and for one that is out, the
 *     warning the old card carried;
 *   - the countdown in the middle: the last seconds of the cycle, for the racer in last place only (big number, its label under it);
 *   - the elimination banner: the racer's name in the game's yellow and "ELIMINATED" in white, where the game puts its big centred banner.
 * The game's own HUD stays up: it is not held. All calls are made from the event options worker thread, which the interface allows. The layer is
 * shown while states keep coming (LMH_SILENT_MS) and hidden when they stop; every tick calls hud_status, which is what keeps the layer's lease.
 * Without the interface (a platform older than 2.9.1) the line, the countdown and the banner do not show; the counter is still blank. */
#include "../../third_party/fh2-mod-platform/fh2mod_hud.h"   /* vendored beside the platform headers the Paddock owns: found from here, so no build script needs a second -I */
#include "lms_laps.inc"

#define LMH_PARTS (FH2_HUD_PART_CANVAS)
#define LMH_LEASE_MS 2500u
#define LMH_RING_LABEL "ABOUT TO BE ELIMINATED, FLOOR IT!"

/* The canvas, 1920 x 1080. Only what the platform's check lets through (docs/hud-layer-preview.md: Grid, StackPanel, local:FZTextBlock, the game's
 * own styles). No background: no element of it takes a fill. */
/* the mode's line where the game's lap counter is, in the counter's own style, white (B0) or red when this racer is in last place or out (B1) */
#define LMH_LINE(colour, text, sw) \
    "<Grid HorizontalAlignment=\"Left\" VerticalAlignment=\"Top\" Margin=\"108,86,0,0\" " \
    "Visibility=\"{Binding " sw ", Converter={StaticResource A_FZBooleanToVisibilityConverter}}\">" \
    "<local:FZTextBlock Style=\"{StaticResource A_Style_FZTextBlock_HudVeryLarge}\" Text=\"{Binding " text "}\" Color=\"" colour "\" " \
    "HorizontalAlignment=\"Left\" VerticalAlignment=\"Top\" />" \
    "</Grid>"
/* the countdown of the racer in last place, where the game puts its own (a big number, its label under it), B2 */
#define LMH_COUNTDOWN \
    "<Grid HorizontalAlignment=\"Center\" VerticalAlignment=\"Top\" Margin=\"0,250,0,0\" Width=\"700\" Height=\"150\" " \
    "Visibility=\"{Binding B2, Converter={StaticResource A_FZBooleanToVisibilityConverter}}\">" \
    "<local:FZTextBlock Style=\"{StaticResource A_Style_FZTextBlock_HudLarge}\" Text=\"{Binding T2}\" " \
    "HorizontalAlignment=\"Center\" VerticalAlignment=\"Top\" Margin=\"0,0,0,0\" />" \
    "<local:FZTextBlock Style=\"{StaticResource A_Style_FZTextBlock_HudSmall}\" Text=\"{Binding T3}\" " \
    "HorizontalAlignment=\"Center\" VerticalAlignment=\"Top\" Margin=\"0,80,0,0\" />" \
    "</Grid>"
/* the elimination message in the look of the game's "RACE TO THE DESTINATION" banner: big white capitals in the upper middle of the screen, the racer's name in
 * the game's yellow, B3 */
#define LMH_POPUP \
    "<Grid HorizontalAlignment=\"Center\" VerticalAlignment=\"Top\" Margin=\"0,270,0,0\" " \
    "Visibility=\"{Binding B3, Converter={StaticResource A_FZBooleanToVisibilityConverter}}\">" \
    "<StackPanel Orientation=\"Horizontal\">" \
    "<local:FZTextBlock Style=\"{StaticResource A_Style_FZTextBlock_HudLarge}\" Text=\"{Binding T4}\" Color=\"#FFF5F63D\" />" \
    "<local:FZTextBlock Style=\"{StaticResource A_Style_FZTextBlock_HudLarge}\" Text=\"ELIMINATED\" Color=\"#FFFFFFFF\" Margin=\"18,0,0,0\" />" \
    "</StackPanel></Grid>"
static const char g_lmh_xaml[] = LMH_LINE("#FFFFFFFF", "T0", "B0") LMH_LINE("#FFFF3B3B", "T1", "B1") LMH_COUNTDOWN LMH_POPUP;

static const FH2HudInterface *g_lmh;                 /* NULL: no layer (older platform, or it was refused) */
static int g_lmh_canvas;
static lms_state_t g_lmh_state;                      /* the newest state, and when it came (the worker thread only) */
static ULONGLONG g_lmh_at;
static char g_lmh_pop[24];                       /* the pop-up's name and when it goes (the worker thread only) */
static ULONGLONG g_lmh_pop_until;
static int g_lmh_have;
static lmh_view_t g_lmh_view;                        /* what the platform has now */
static lmh_last_t g_lmh_last;                        /* the debounced last-place flag (lms_hud_view.h) */
static unsigned g_lmh_mask;                          /* the parts shown now, 0: hidden */

static void lmh_log(const char *what)
{
    log_begin();
    log_raw("lms-hud: ");
    log_raw(what);
    log_raw("\n");
}

/* fh2mod_init only: the layer, with its canvas. */
static void lmh_init(void)
{
    FH2HudLayer layer;
    FH2HudCanvas canvas;
    const FH2HudInterface *h;

    if (!g_api || g_api->api_version < 2 || !g_api->get_interface) {
        return;
    }
    h = (const FH2HudInterface *)g_api->get_interface(FH2_HUD_INTERFACE, FH2_HUD_INTERFACE_VERSION);
    if (!h || h->size < sizeof *h || h->version < 3) {
        lmh_log("the platform has no HUD layer with a canvas (older than 2.9.1): no line, countdown or banner (the lap counter is still blank)");
        return;
    }
    memset(&layer, 0, sizeof layer);
    layer.size = sizeof layer;
    layer.parts = LMH_PARTS;
    layer.lease_ms = LMH_LEASE_MS;
    if (!h->add_hud_layer(g_mod, &layer)) {
        lmh_log("the platform refused the layer (its log says why): no line, countdown or banner (the lap counter is still blank)");
        return;
    }
    memset(&canvas, 0, sizeof canvas);
    canvas.size = sizeof canvas;
    canvas.xaml = g_lmh_xaml;
    canvas.texts = 5;
    canvas.switches = 4;
    g_lmh_canvas = h->add_hud_canvas(g_mod, &canvas);
    g_lmh = h;
    lmh_log(g_lmh_canvas ? "layer added: line, countdown and banner" : "layer added, but the canvas was refused: no line, countdown or banner (the platform's log says why)");
}

static int lmh_same(const lmh_view_t *a, const lmh_view_t *b)
{
    return a->shown == b->shown && a->alert == b->alert && a->ring == b->ring && !lstrcmpA(a->t0, b->t0) && !lstrcmpA(a->big, b->big) &&
           !lstrcmpA(a->pop, b->pop);
}

/* A valid state datagram arrived. */
static void lmh_on_state(const lms_state_t *s, ULONGLONG now)
{
    g_lmh_state = *s;
    InterlockedExchange(&g_lml_laps, s->phase >= 3 ? (LONG)s->tenths : 0);      /* the final lap count rides in the field of the cycle clock (lmtoast.go lmState) */
    InterlockedExchange(&g_lml_active, 1);
    InterlockedExchange(&g_lml_out, (s->flags & 1) != 0);
    g_lmh_at = now;
    g_lmh_have = 1;
}

/* Every pass of the worker (about every 20 ms): follow the newest state, or its silence. */
static void lmh_tick(ULONGLONG now)
{
    lmh_view_t v;
    unsigned mask, age;
    uint32_t status;

    if ((g_lml_laps || g_lml_active) && (!g_lmh_have || now - g_lmh_at > LMH_SILENT_MS)) {
        InterlockedExchange(&g_lml_laps, 0);                        /* the server stopped saying it: the game's own lap count again */
        InterlockedExchange(&g_lml_active, 0);
        InterlockedExchange(&g_lml_out, 0);
    }
    age = g_lmh_have ? (unsigned)(now - g_lmh_at) : LMH_SILENT_MS + 1;
    lmh_view(g_lmh_have ? &g_lmh_state : NULL, age, &v);
    if (v.shown) {
        int last = lmh_last_stable(&g_lmh_last, (g_lmh_state.flags & 2) != 0, now);
        lmh_last_apply(&v, &g_lmh_state, age, last);
        if (g_lmh_pop_until > now) {
            lstrcpynA(v.pop, g_lmh_pop, sizeof v.pop);
        }
    } else {
        g_lmh_last.last = 0;
        g_lmh_last.since = 0;
    }
    if (!g_lmh) {
        return;
    }
    status = g_lmh->hud_status(g_mod);                         /* also keeps the lease */
    if (!v.shown) {
        if (g_lmh_mask) {
            g_lmh->show_hud_layer(g_mod, 0);
            g_lmh_mask = 0;
            memset(&g_lmh_view, 0, sizeof g_lmh_view);
            lmh_log("no state from the server any more: the HUD is hidden");
        }
        g_lmh_have = 0;
        return;
    }
    if (!(status & FH2_HUD_AVAILABLE)) {
        return;
    }
    if (g_lmh_mask && (status & (FH2_HUD_LAPSED | FH2_HUD_TAKEN))) {
        g_lmh_mask = 0;                                         /* the platform hid it (lease, another mod's layer): show it again */
        memset(&g_lmh_view, 0, sizeof g_lmh_view);
    }
    mask = g_lmh_canvas ? FH2_HUD_PART_CANVAS : 0;
    if (lmh_same(&v, &g_lmh_view) && mask == g_lmh_mask) {
        return;
    }
    if (!lmh_same(&v, &g_lmh_view)) {
        FH2HudState st;
        if (g_lmh_canvas) {
            g_lmh->set_hud_canvas_text(g_mod, 0, v.t0);
            g_lmh->set_hud_canvas_text(g_mod, 1, v.t0);
            g_lmh->set_hud_canvas_text(g_mod, 2, v.big);
            g_lmh->set_hud_canvas_text(g_mod, 3, v.ring ? LMH_RING_LABEL : "");
            g_lmh->set_hud_canvas_text(g_mod, 4, v.pop);
            g_lmh->set_hud_canvas_switches(g_mod, (v.alert ? 2u : 1u) | (v.ring ? 4u : 0u) | (v.pop[0] ? 8u : 0u));
        }
        memset(&st, 0, sizeof st);
        st.size = sizeof st;
        if (mask & ~g_lmh_mask) {                               /* parts coming in: the state first, then show (fh2mod_hud.h) */
            g_lmh->set_hud_state(g_mod, &st);
            g_lmh->show_hud_layer(g_mod, mask);
        } else {                                                /* parts going out: show first, then the state */
            if (mask != g_lmh_mask) {
                g_lmh->show_hud_layer(g_mod, mask);
            }
            g_lmh->set_hud_state(g_mod, &st);
        }
    } else {
        g_lmh->show_hud_layer(g_mod, mask);
    }
    if (!g_lmh_mask) {
        log_begin();
        log_raw("lms-hud: shown (");
        log_raw(v.t0[0] ? v.t0 : "no line");
        log_raw(")\n");
    }
    g_lmh_mask = mask;
    g_lmh_view = v;
}

/* An elimination pop-up (event_options.inc lmp_show): "<name> eliminated!" with the name in the game's yellow, for 3.5 s like the game's own
 * notifications. 0 when there is no canvas. */
static int lmh_popup(const char *name, ULONGLONG now)
{
    if (!g_lmh || !g_lmh_canvas) {
        return 0;
    }
    lstrcpynA(g_lmh_pop, name, sizeof g_lmh_pop);
    g_lmh_pop_until = now + 3500;
    return 1;
}
