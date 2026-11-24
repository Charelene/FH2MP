/* Last Man Standing on the FH2 Mod Platform's HUD layer (the interface "FH2Platform.HudLayer", fh2mod_hud.h by Trinculo54, vendored in
 * third_party/fh2-mod-platform; version 3 for the canvas). What the server says comes in as datagrams on the event options channel
 * (eventopts_sync.inc: a state, type 4, and pop-ups, type 3); what it looks like is decided by lms_hud_view.h.
 *   - the canvas: a card where the game's lap counter is (top left), opaque so the counter does not show through. It reads WARMUP LAP on lap 1,
 *     then the seconds to the next elimination; red for the racer in last place and for one that is out. The game's own lap counter says nothing
 *     true in this mode (its race is ten laps long so that nobody finishes it);
 *   - the corner chip (top right): POS p/r among the racers still in, OUT for one that is out;
 *   - the ring in the middle: the last seconds of the cycle, for the racer in last place only;
 *   - the feed: the pop-ups (who is out, the winner), with the platform's sounds.
 * The game's own HUD stays up: it is not held. All calls are made from the event options worker thread, which the interface allows. The layer is
 * shown while states keep coming (LMH_SILENT_MS) and hidden when they stop; every tick calls hud_status, which is what keeps the layer's lease.
 * Without the interface (a platform older than 2.9.1) the pop-ups go back to the platform's toast (event_options.inc lmp_show) and nothing else shows. */
#include "fh2mod_hud.h"

#define LMH_PARTS (FH2_HUD_PART_CANVAS | FH2_HUD_PART_CHIPS | FH2_HUD_PART_FEED)
#define LMH_LEASE_MS 2500u
#define LMH_RING_LABEL "ABOUT TO BE ELIMINATED, FLOOR IT!"

/* The canvas, 1920 x 1080: two cards on the lap counter's place (B0 the calm one, B1 the red one), each with the big line T0 and the small line T1.
 * Only what the platform's check lets through (docs/hud-layer-preview.md: Grid, local:FZMaterial, local:FZTextBlock, the game's own styles). */
#define LMH_CARD(sw, colour) \
    "<Grid HorizontalAlignment=\"Left\" VerticalAlignment=\"Top\" Margin=\"96,84,0,0\" Width=\"330\" Height=\"104\" " \
    "Visibility=\"{Binding " sw ", Converter={StaticResource A_FZBooleanToVisibilityConverter}}\">" \
    "<local:FZTextBlock Style=\"{StaticResource A_Style_FZTextBlock_HudMediumLarge}\" Text=\"{Binding T0}\" Color=\"" colour "\" " \
    "HorizontalAlignment=\"Left\" VerticalAlignment=\"Top\" Margin=\"0,14,0,0\" />" \
    "<local:FZTextBlock Style=\"{StaticResource A_Style_FZTextBlock_HudSmall}\" Text=\"{Binding T1}\" Color=\"" colour "\" " \
    "HorizontalAlignment=\"Left\" VerticalAlignment=\"Top\" Margin=\"0,58,0,0\" />" \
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
static const char g_lmh_xaml[] = LMH_CARD("B0", "#FFFFFFFF") LMH_CARD("B1", "#FFFF3B3B") LMH_COUNTDOWN;

static const FH2HudInterface *g_lmh;                 /* NULL: no layer (older platform, or it was refused) */
static int g_lmh_canvas;
static lms_state_t g_lmh_state;                      /* the newest state, and when it came (the worker thread only) */
static ULONGLONG g_lmh_at;
static int g_lmh_have;
static lmh_view_t g_lmh_view;                        /* what the platform has now */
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
        lmh_log("the platform has no HUD layer with a canvas (older than 2.9.1): Last Man Standing shows pop-ups only");
        return;
    }
    memset(&layer, 0, sizeof layer);
    layer.size = sizeof layer;
    layer.parts = LMH_PARTS;
    layer.lease_ms = LMH_LEASE_MS;
    if (!h->add_hud_layer(g_mod, &layer)) {
        lmh_log("the platform refused the layer (its log says why): Last Man Standing shows pop-ups only");
        return;
    }
    memset(&canvas, 0, sizeof canvas);
    canvas.size = sizeof canvas;
    canvas.xaml = g_lmh_xaml;
    canvas.texts = 4;
    canvas.switches = 3;
    g_lmh_canvas = h->add_hud_canvas(g_mod, &canvas);
    g_lmh = h;
    lmh_log(g_lmh_canvas ? "layer added: card, corner chip, ring and feed" : "layer added, but the canvas was refused: no card (the platform's log says why)");
}

static int lmh_same(const lmh_view_t *a, const lmh_view_t *b)
{
    return a->shown == b->shown && a->alert == b->alert && a->ring == b->ring && !lstrcmpA(a->big, b->big) && !lstrcmpA(a->t0, b->t0) && !lstrcmpA(a->t1, b->t1) &&
           !lstrcmpA(a->chip, b->chip);
}

/* A valid state datagram arrived. */
static void lmh_on_state(const lms_state_t *s, ULONGLONG now)
{
    g_lmh_state = *s;
    g_lmh_at = now;
    g_lmh_have = 1;
}

/* Every pass of the worker (about every 20 ms): follow the newest state, or its silence. */
static void lmh_tick(ULONGLONG now)
{
    lmh_view_t v;
    unsigned mask, age;
    uint32_t status;

    if (!g_lmh) {
        return;
    }
    age = g_lmh_have ? (unsigned)(now - g_lmh_at) : LMH_SILENT_MS + 1;
    lmh_view(g_lmh_have ? &g_lmh_state : NULL, age, &v);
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
    mask = FH2_HUD_PART_CHIPS | FH2_HUD_PART_FEED | (g_lmh_canvas ? FH2_HUD_PART_CANVAS : 0) | 0;
    if (lmh_same(&v, &g_lmh_view) && mask == g_lmh_mask) {
        return;
    }
    if (!lmh_same(&v, &g_lmh_view)) {
        FH2HudState st;
        if (g_lmh_canvas) {
            g_lmh->set_hud_canvas_text(g_mod, 0, v.t0);
            g_lmh->set_hud_canvas_text(g_mod, 1, v.t1);
            g_lmh->set_hud_canvas_text(g_mod, 2, v.big);
            g_lmh->set_hud_canvas_text(g_mod, 3, v.ring ? LMH_RING_LABEL : "");
            g_lmh->set_hud_canvas_switches(g_mod, (v.alert ? 2u : 1u) | (v.ring ? 4u : 0u));
        }
        memset(&st, 0, sizeof st);
        st.size = sizeof st;
        st.corner.text = v.chip[0] ? v.chip : NULL;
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
        log_raw(v.t0);
        log_raw(")\n");
    }
    g_lmh_mask = mask;
    g_lmh_view = v;
}

/* A pop-up (event_options.inc lmp_show): on the feed with a sound; 0 when the layer cannot take it (then the platform's toast does). */
static int lmh_feed(const lmp_t *t)
{
    static const unsigned styles[4] = {FH2_HUD_FEED_PLAIN, FH2_HUD_FEED_YELLOW, FH2_HUD_FEED_ORANGE, FH2_HUD_FEED_GREEN};
    FH2HudFeedLine line;
    int posted;

    if (!g_lmh || g_lmh->version < 2 || !(g_lmh->hud_status(g_mod) & FH2_HUD_AVAILABLE)) {
        return 0;
    }
    memset(&line, 0, sizeof line);
    line.size = sizeof line;
    line.name = t->sub[0] ? t->title : NULL;
    line.text = t->sub[0] ? t->sub : t->title;
    line.style = styles[t->kind & 3];
    line.ms = t->kind == 0 ? 6000u : 9000u;
    posted = g_lmh->post_hud_feed(g_mod, &line);
    if (posted && t->kind != 0 && g_api->api_version >= 10 && g_api->play_ui_sound) {
        g_api->play_ui_sound(g_mod, t->kind == 2 ? FH2_SOUND_ERROR : FH2_SOUND_NOTIFY);
    }
    return posted;
}
