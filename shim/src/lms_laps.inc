/* Last Man Standing's final lap in the game's own laps end condition (the user, 2026-11-24: the race must end for every player).
 *
 * The race of every client is a laps race of 10 laps, so nobody finishes before the server's eliminations are done. The game copies the lap count out
 * of the options when it builds the end condition and never reads it again [C: decompile; GameMode_CreateEndConditions builds CNumLapsEndCondition, whose
 * +0xc is NumLaps; the options the server rewrote during the race did nothing, 22:12-22:13 UTC of 2026-11-24, the HUD kept saying 2/10 after the server
 * wrote 2]. CNumLapsEndCondition::vfunc_7 (game+0x9a1780), the update that runs every frame, finishes each racer whose lap count has reached +0xc:
 * `if (NumLaps <= laps) game->FinishRacer(racer)`, the finish the game's own results, finisher clock and "race ends in" follow. This hook writes the
 * server's final lap count into +0xc before every update, while the server says the race is in its final or over (lms_hud.inc: the state's field that
 * carries it). The first racer to complete the final lap finishes by the game's own rules, the others when they complete it or when the game's
 * end counter runs out. FH2MP_NO_LMSLAPS=1 turns it off. */
#define LML_UPDATE_RVA 0x9a1780u
#define LML_NUMLAPS_OFF 0xcu
/* An eliminated racer's car is held still, the way the game's own StopCar state brings a car to rest [C: decompile, States::StopCar::UpdateUntilDone
 * +0x93d2c0: the local player's strong car reference (PlayerManager::GetLocalPlayer(g_ServiceProvider), Player::GetStrongCarReference), the car's
 * dynamics interface at Car+0x4c08, its velocity read through vtable +0x288 and set through vtable +0x290, the reference released through vtable
 * +0x18]. Not finished: the game ranks by finishing order, and the racers that went out come last. */
#define LML_SERVICE_PROVIDER_RVA 0x34aba60u
#define LML_GET_LOCAL_PLAYER_RVA 0x21e0c0u
#define LML_GET_CAR_RVA 0x2da060u
#define LML_DYNAMICS_OFF 0x4c08u
#define LML_SET_VELOCITY_SLOT 0x290u
#define LML_RELEASE_SLOT 0x18u

typedef void (*lml_update_fn)(void *self);
static lml_update_fn g_lml_orig;
static const unsigned char *g_lml_img;
static volatile LONG g_lml_laps;          /* the final lap count the server wants, 0: none */
static volatile LONG g_lml_written;
static volatile LONG g_lml_out;           /* this racer was eliminated: its car is held still */
static volatile LONG g_lml_frozen_told;

static void lml_freeze(void)
{
    void *provider = NULL, *player, *car = NULL, *dynamics = NULL;
    float zero[4] __attribute__((aligned(16))) = {0, 0, 0, 0};

    if (!g_lml_img || !read_game_memory(g_lml_img + LML_SERVICE_PROVIDER_RVA, &provider, sizeof provider) || !provider) {
        return;
    }
    player = ((void *(*)(void *))(g_lml_img + LML_GET_LOCAL_PLAYER_RVA))(provider);
    if (!player) {
        return;
    }
    ((void *(*)(void *, void **))(g_lml_img + LML_GET_CAR_RVA))(player, &car);
    if (!car) {
        return;
    }
    if (read_game_memory((unsigned char *)car + LML_DYNAMICS_OFF, &dynamics, sizeof dynamics) && dynamics) {
        void **vtable = *(void ***)dynamics;
        ((void (*)(void *, float *))vtable[LML_SET_VELOCITY_SLOT / 8])(dynamics, zero);
        if (InterlockedIncrement(&g_lml_frozen_told) == 1) {
            log_begin();
            log_raw("lms-laps: this racer is out: its car is held still\n");
        }
    }
    {
        void **vtable = *(void ***)car;
        ((void (*)(void *))vtable[LML_RELEASE_SLOT / 8])(car);
    }
}

static void lml_update(void *self)
{
    LONG laps = g_lml_laps;
    if (g_lml_out) {
        lml_freeze();
    }
    if (laps > 0 && laps <= 100) {
        unsigned *numlaps = (unsigned *)((unsigned char *)self + LML_NUMLAPS_OFF);
        if (*numlaps != (unsigned)laps) {
            LONG n = InterlockedIncrement(&g_lml_written);
            if (n <= 10) {
                log_begin();
                log_raw("lms-laps: the laps end condition's lap count ");
                log_dec(*numlaps);
                log_raw(" -> ");
                log_dec((unsigned long)laps);
                log_raw(" (the final lap, from the server)\n");
            }
            *numlaps = (unsigned)laps;
        }
    }
    g_lml_orig(self);
}

static int patch_lms_laps(void)
{
    static const unsigned char prologue[16] = {0x40, 0x53, 0x56, 0x41, 0x56, 0x48, 0x83, 0xec, 0x20, 0x48, 0x8b, 0xf1, 0x48, 0x8b, 0x0d, 0xcd};
    unsigned char *img = find_fh2_image();

    if (!img || !code_is("lms-laps", "CNumLapsEndCondition update", img, LML_UPDATE_RVA, prologue, sizeof prologue)) {
        return 0;
    }
    g_lml_img = img;
    if (!plat_hook("lms-laps: final lap", img + LML_UPDATE_RVA, (void *)lml_update, (void **)&g_lml_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: lms-laps: Last Man Standing's final lap goes into the game's laps end condition (game+0x9a1780)\n");
    return 1;
}

/* The game's own lap counter says "lap/10" for the whole race, which means nothing here (the user, 2026-11-24: "why 10, why is it even visible"). While
 * the server runs Last Man Standing the counter's two texts, the current lap and the total, come back empty: CNumLapsEndCondition::GetProgressDisplayText
 * (game+0x99d780) and GetTotalDisplayText (+0x99d960) return the empty string object (`*out = 0`) the way the game's own early returns do [C: decompile]. */
#define LML_PROGRESS_RVA 0x99d780u
#define LML_TOTAL_RVA 0x99d960u
typedef void **(*lml_text_fn)(void *self, void **out, void *a3, void *a4);
static lml_text_fn g_lml_progress_orig, g_lml_total_orig;
static volatile LONG g_lml_active;        /* the server runs Last Man Standing for this game */
static void **(*g_lml_make_string)(void **out, const char *text, int length);   /* MakeDisplayString (game+0x323310), as event_options.inc uses it */
static void **(*g_lml_text_from)(void **out, void **display);                  /* the String a text control shows, made from a display string (game+0x140af10) */

/* a one-space String: nothing to see. The two texts of the lap counter are Strings the way event_options.inc's row titles are (a display string through
 * text_from): a bare display string or null made the control show a time (/00:00.000 LAPS) in its place. */
static void **lml_blank(void **out)
{
    void *display = NULL;
    *out = NULL;
    if (g_lml_make_string && g_lml_text_from) {
        g_lml_make_string(&display, " ", 1);
        g_lml_text_from(out, &display);
        if (display) {
            (*(void (***)(void *))display)[3](display);
        }
    }
    return out;
}

static void **lml_progress(void *self, void **out, void *a3, void *a4)
{
    if (g_lml_active) {
        return lml_blank(out);
    }
    return g_lml_progress_orig(self, out, a3, a4);
}

static void **lml_total(void *self, void **out, void *a3, void *a4)
{
    if (g_lml_active) {
        return lml_blank(out);
    }
    return g_lml_total_orig(self, out, a3, a4);
}

static int patch_lms_counter(void)
{
    static const unsigned char progress[16] = {0x48, 0x89, 0x5c, 0x24, 0x08, 0x48, 0x89, 0x6c, 0x24, 0x10, 0x48, 0x89, 0x74, 0x24, 0x18, 0x57};
    static const unsigned char total[16] = {0x40, 0x53, 0x48, 0x83, 0xec, 0x30, 0x80, 0x79, 0x10, 0x00, 0x48, 0x8b, 0xda, 0xc7, 0x44, 0x24};
    unsigned char *img = find_fh2_image();

    if (!img || !code_is("lms-laps", "CNumLapsEndCondition progress text", img, LML_PROGRESS_RVA, progress, sizeof progress) ||
        !code_is("lms-laps", "CNumLapsEndCondition total text", img, LML_TOTAL_RVA, total, sizeof total)) {
        return 0;
    }
    g_lml_make_string = (void **(*)(void **, const char *, int))(void *)(img + 0x323310u);
    g_lml_text_from = (void **(*)(void **, void **))(void *)(img + 0x140af10u);
    if (!plat_hook("lms-laps: lap counter text", img + LML_PROGRESS_RVA, (void *)lml_progress, (void **)&g_lml_progress_orig) ||
        !plat_hook("lms-laps: lap total text", img + LML_TOTAL_RVA, (void *)lml_total, (void **)&g_lml_total_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: lms-laps: the game's lap counter text is empty while Last Man Standing runs (game+0x99d780, +0x99d960)\n");
    return 1;
}

/* The game's "RACE ENDS IN" at the bottom of the screen: the HUD control shows EndOfRaceCountdown, the getter at game+0x774670 (a reflection lambda that
 * returns the application's end-of-race countdown float, Shared::GetField_0x50 [C: decompile]). While Last Man Standing runs the getter says 0 [guess: a 0
 * hides the control; the screen after a run shows]. The race still ends by the game's own count, which is the component's own field, not this getter. */
#define LML_COUNTDOWN_RVA 0x774670u
typedef float (*lml_countdown_fn)(void *component);
static lml_countdown_fn g_lml_countdown_orig;

static float lml_countdown(void *component)
{
    if (g_lml_active) {
        return 0.0f;
    }
    return g_lml_countdown_orig(component);
}

static int patch_lms_countdown(void)
{
    static const unsigned char prologue[16] = {0x48, 0x83, 0xec, 0x28, 0x48, 0x8b, 0x0d, 0xe5, 0x73, 0xd3, 0x02, 0xe8, 0x40, 0x99, 0xaa, 0xff};
    unsigned char *img = find_fh2_image();

    if (!img || !code_is("lms-laps", "the end-of-race countdown getter", img, LML_COUNTDOWN_RVA, prologue, sizeof prologue) ||
        !plat_hook("lms-laps: end countdown", img + LML_COUNTDOWN_RVA, (void *)lml_countdown, (void **)&g_lml_countdown_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: lms-laps: the game's \"race ends in\" countdown reads 0 while Last Man Standing runs (game+0x774670)\n");
    return 1;
}

/* The lap counter's own update: HUDRaceProgressComponent::Update (game+0x783900) asks the end condition for its two texts every frame and puts them in the
 * counter [C: decompile]. Blanking the texts (above) left "/00:00.000 LAPS": the component formats its own time where a text is empty. So while the server
 * runs Last Man Standing the update does not run at all, and the counter keeps nothing to show. */
#define LML_PROGRESS_UPDATE_RVA 0x783900u
typedef void (*lml_progress_update_fn)(void *component);
static lml_progress_update_fn g_lml_progress_update_orig;

static void lml_progress_update(void *component)
{
    if (g_lml_active) {
        return;
    }
    g_lml_progress_update_orig(component);
}

static int patch_lms_progress(void)
{
    static const unsigned char prologue[16] = {0x40, 0x53, 0x48, 0x83, 0xec, 0x50, 0x48, 0xc7, 0x44, 0x24, 0x30, 0xfe, 0xff, 0xff, 0xff, 0x48};
    unsigned char *img = find_fh2_image();

    if (!img || !code_is("lms-laps", "HUDRaceProgressComponent update", img, LML_PROGRESS_UPDATE_RVA, prologue, sizeof prologue) ||
        !plat_hook("lms-laps: lap counter update", img + LML_PROGRESS_UPDATE_RVA, (void *)lml_progress_update, (void **)&g_lml_progress_update_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: lms-laps: the game's lap counter is not updated while Last Man Standing runs (game+0x783900)\n");
    return 1;
}
