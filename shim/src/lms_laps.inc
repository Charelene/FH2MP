/* Last Man Standing in the game's own race machinery: the final lap in the laps end condition, the frozen car of an eliminated racer, and the
 * game's own lap counter, which says nothing while the mode runs (its line is drawn by the HUD layer instead).
 *
 * The final lap (the user, 2026-11-24: the race must end for every player). The race of every client is a laps race of 10 laps, so nobody finishes
 * before the server's eliminations are done. The game copies the lap count out of the options when it builds the end condition and never reads it
 * again [C: decompile; GameMode_CreateEndConditions builds CNumLapsEndCondition, whose +0xc is NumLaps; the options the server rewrote during the
 * race did nothing, 22:12-22:13 UTC of 2026-11-24, the HUD kept saying 2/10 after the server wrote 2]. CNumLapsEndCondition::vfunc_7
 * (game+0x9a1780), the update that runs every frame, finishes each racer whose lap count has reached +0xc: `if (NumLaps <= laps)
 * game->FinishRacer(racer)`, the finish the game's own results, finisher clock and "race ends in" follow. This hook writes the server's final lap
 * count into +0xc before every update, while the server says the race is in its final or over (lms_hud.inc: the state's field that carries it).
 * The first racer to complete the final lap finishes by the game's own rules, the others when they complete it or when the game's end counter runs
 * out. FH2MP_NO_LMSLAPS=1 turns it off.
 *
 * An eliminated racer's car is held still, the way the game's own StopCar state brings a car to rest [C: decompile,
 * States::StopCar::UpdateUntilDone +0x93d2c0: the local player's strong car reference (PlayerManager::GetLocalPlayer(g_ServiceProvider),
 * Player::GetStrongCarReference), the car's dynamics interface at Car+0x4c08, its velocity read through vtable +0x288 and set through vtable +0x290,
 * the reference released through vtable +0x18]. Not finished: the game ranks by finishing order, and the racers that went out come last.
 *
 * The lap counter (the user, 2026-11-24: "why 10, why is it even visible"): HUDRaceProgressControl draws it, fed by HUDRaceProgressComponent's
 * view model. The circuit template draws CurrentLap "/" NumLaps and Units, the game's other template Progress + Units, picked by the IsCircuit
 * switch [C: decompile; the control's own XAML (HUDRaceProgressControl.xaml) picks the template on IsCircuit]. The view model keeps those texts
 * in fields (+0x120 CurrentLap, +0x128 NumLaps, +0x130 Progress, +0x138 Units, +0x148 IsCircuit: a byte); the game's own setters (+0x793b40 for
 * Progress, +0x793f50 for Units, +0xad7930 for IsCircuit) store the field, take one count of the new String (count at +0x10), give the old one
 * back and notify with the static property. This does the same from inside the component's own frame update (game+0x783900), after the game has
 * written its numbers: Progress and Units become one space and IsCircuit goes off, so the counter draws nothing. The list under it (TIME, LAP,
 * BEST) is the game's own and stays. The line itself is drawn by the HUD layer (lms_hud.inc) at the counter's own place and in its own font,
 * because only that text can turn red for the racer in last place. Earlier attempts blanked the end condition's texts and left "/00:00.000 LAPS",
 * then stopped this update and left "00:00.000/00:00.000" (2026-11-24). */
#define LML_UPDATE_RVA 0x9a1780u
#define LML_NUMLAPS_OFF 0xcu
#define LML_SERVICE_PROVIDER_RVA 0x34aba60u
#define LML_GET_LOCAL_PLAYER_RVA 0x21e0c0u
#define LML_GET_CAR_RVA 0x2da060u
#define LML_DYNAMICS_OFF 0x4c08u
#define LML_SET_VELOCITY_SLOT 0x290u
#define LML_RELEASE_SLOT 0x18u

typedef void (*lml_update_fn)(void *self);
static lml_update_fn g_lml_orig;
static volatile LONG g_lmc_skipped;       /* updates of the lap counter skipped for a missing object (guard_counts.inc) */
static lml_update_fn g_lmc_orig;          /* the lap counter component's own update (same signature) */
static const unsigned char *g_lml_img;
static volatile LONG g_lml_laps;          /* the final lap count the server wants, 0: none */
static volatile LONG g_lml_written;
static volatile LONG g_lml_out;           /* this racer was eliminated: its car is held still */
static volatile LONG g_lml_frozen_told;
static volatile LONG g_lml_active;        /* the server runs Last Man Standing for this game (lms_hud.inc) */

/* ---- the game's own lap counter ---- */
#define LMC_UPDATE_RVA 0x783900u          /* HUDRaceProgressComponent::Update */
#define LMC_DATA_OBJECT 0xd0u             /* the component's view model */
#define LMC_PROGRESS_OBJECT 0xa8u         /* the component's object that names the unit, read without a check when there is a view model */
#define LMC_PROGRESS_FIELD 0x130u         /* the view model's Progress text */
#define LMC_UNITS_FIELD 0x138u            /* the view model's Units text */
#define LMC_ISCIRCUIT_FIELD 0x148u        /* the view model's IsCircuit switch */
#define LMC_COUNT 0x10u                   /* an AVUI object's reference count */
#define LMC_NOTIFY_RVA 0x7831a0u          /* (object, property): a property changed, the arguments the game passes */
#define LMC_PROP_PROGRESS_RVA 0x7926a0u   /* the static SimpleProperty "Progress" */
#define LMC_PROP_UNITS_RVA 0x792ee0u      /* the static SimpleProperty "Units" */
#define LMC_PROP_ISCIRCUIT_RVA 0xadb260u  /* the static SimpleProperty "IsCircuit" */
#define LMC_MAKE_STRING_RVA 0x323310u     /* MakeDisplayString(out, text, length) */
#define LMC_TEXT_FROM_RVA 0x140af10u      /* (out, &display string): the String a text control shows */
#define LMC_FREE_RVA 0x257730u            /* an object whose count reached 0 */

typedef void (*lmc_notify_fn)(void *object, void *property);
typedef void *(*lmc_property_fn)(void);
static lmc_notify_fn g_lmc_notify;
static lmc_property_fn g_lmc_prop_progress, g_lmc_prop_units, g_lmc_prop_iscircuit;
static void **(*g_lmc_make_string)(void **out, const char *text, int length);
static void **(*g_lmc_text_from)(void **out, void **display);
static void (*g_lmc_free)(void *object);
static void *g_lmc_blank;                  /* the one-space String the counter's two texts hold (a count of its own) */
static void *g_lmc_units_saved;            /* the counter's own unit text while it is blanked, plus one count (the UI thread only) */
static int g_lmc_units_done;               /* the unit text is blanked now (the UI thread only) */
static int g_lmc_mode_forced;              /* IsCircuit is off now (the UI thread only) */
static unsigned char g_lmc_circuit_was = 1; /* what IsCircuit was before the mode took it over (the UI thread only) */
static volatile LONG g_lmc_told;           /* the one log line about the counter */

static void lml_counter_release(void *object)
{
    if (object && InterlockedDecrement((volatile LONG *)((unsigned char *)object + LMC_COUNT)) == 0 && g_lmc_free) {
        g_lmc_free(object);
    }
}

/* One space, made once: an empty String left the control's own "00:00.000" fallback in place (2026-11-24), a space draws nothing. */
static void *lml_counter_blank_string(void)
{
    void *display = NULL, *value = NULL;
    if (g_lmc_blank) {
        return g_lmc_blank;
    }
    if (!g_lmc_make_string || !g_lmc_text_from) {
        return NULL;
    }
    g_lmc_make_string(&display, " ", -1);
    g_lmc_text_from(&value, &display);
    if (display) {
        (*(void (***)(void *))display)[3](display);
    }
    g_lmc_blank = value;
    return g_lmc_blank;
}

/* Puts the blank into one of the view model's text fields the way the game's own setter does: the field takes one count, the old value is given
 * back, and the property's change notice follows. */
static int lml_counter_blank_field(void *object, unsigned field, lmc_property_fn property)
{
    void *blank = lml_counter_blank_string(), *old;
    if (!blank || !g_lmc_notify || !property) {
        return 0;
    }
    old = *(void **)((unsigned char *)object + field);
    if (old == blank) {
        return 1;
    }
    *(void **)((unsigned char *)object + field) = blank;
    InterlockedIncrement((volatile LONG *)((unsigned char *)blank + LMC_COUNT));
    lml_counter_release(old);
    g_lmc_notify(object, property());
    return 1;
}

/* The game's own "LAPS" goes, one space takes its place; the game's text is kept (one count) for when the mode is over. Once. */
static void lml_counter_blank_units(void *object)
{
    void *own;
    if (g_lmc_units_done) {
        return;
    }
    if (g_lmc_units_saved == NULL) {
        own = *(void **)((unsigned char *)object + LMC_UNITS_FIELD);
        if (own) {
            InterlockedIncrement((volatile LONG *)((unsigned char *)own + LMC_COUNT));
        }
        g_lmc_units_saved = own;
    }
    if (lml_counter_blank_field(object, LMC_UNITS_FIELD, g_lmc_prop_units)) {
        g_lmc_units_done = 1;
    }
}

/* The race is not (or no longer) Last Man Standing: the circuit template and the game's unit text come back. The Progress text is the game's own
 * again with the next update. */
static void lml_counter_restore(void *object)
{
    void *blanked;
    if (g_lmc_mode_forced && g_lmc_prop_iscircuit) {
        *(unsigned char *)((unsigned char *)object + LMC_ISCIRCUIT_FIELD) = g_lmc_circuit_was;
        if (g_lmc_notify) {
            g_lmc_notify(object, g_lmc_prop_iscircuit());
        }
        g_lmc_mode_forced = 0;
    }
    if (g_lmc_units_saved) {
        blanked = *(void **)((unsigned char *)object + LMC_UNITS_FIELD);
        *(void **)((unsigned char *)object + LMC_UNITS_FIELD) = g_lmc_units_saved;   /* the count taken for it goes to the view model */
        g_lmc_units_saved = NULL;
        if (g_lmc_notify && g_lmc_prop_units) {
            g_lmc_notify(object, g_lmc_prop_units());
        }
        lml_counter_release(blanked);
    }
    g_lmc_units_done = 0;
}

/* After the game's own update, once a frame, on the game's UI thread. */
static void lml_counter_apply(void *component)
{
    void *object = NULL;

    if (!read_game_memory((const unsigned char *)component + LMC_DATA_OBJECT, &object, sizeof object) || !object) {
        return;
    }
    if (!g_lml_active) {
        if (g_lmc_mode_forced || g_lmc_units_saved) {
            lml_counter_restore(object);
        }
        return;
    }
    if (!g_lmc_mode_forced) {
        g_lmc_circuit_was = *(unsigned char *)((unsigned char *)object + LMC_ISCIRCUIT_FIELD);
        if (g_lmc_circuit_was != 0) {
            *(unsigned char *)((unsigned char *)object + LMC_ISCIRCUIT_FIELD) = 0;
            if (g_lmc_notify && g_lmc_prop_iscircuit) {
                g_lmc_notify(object, g_lmc_prop_iscircuit());
            }
        }
        g_lmc_mode_forced = 1;
        if (InterlockedIncrement(&g_lmc_told) == 1) {
            log_begin();
            log_raw("lms-laps: the game's lap counter says nothing from here on; the HUD draws the line (game+0x783900)\n");
        }
    }
    lml_counter_blank_field(object, LMC_PROGRESS_FIELD, g_lmc_prop_progress);   /* the game writes it every frame: blank it every frame */
    lml_counter_blank_units(object);
}

/* The game's update reads [component+0xa8] at game+0x78395f whenever the component has a view model, and ends the game when it is NULL ("exception
 * 0xc0000005 at game+0x78395f reading 0x0", issue #599, one report) [C: disassembly]. The counter then keeps what it shows for that frame. */
static int lml_counter_unready(const unsigned char *component)
{
    return *(void *const *)(component + LMC_DATA_OBJECT) && !*(void *const *)(component + LMC_PROGRESS_OBJECT);
}

static void lml_counter_update(void *component)
{
    if (!lml_counter_unready(component)) {
        g_lmc_orig(component);
    } else {
        LONG n = InterlockedIncrement(&g_lmc_skipped);
        if (n == 1 || n % 10000 == 0) {   /* once a frame while it lasts */
            log_begin();
            log_raw("lapcounter: the lap counter has a view but no progress object (component+0xa8); this update is skipped, where the game would read "
                    "address 0 at game+0x78395f (#");
            log_dec((unsigned long)n);
            log_raw(")\n");
        }
    }
    lml_counter_apply(component);
}

static int patch_lms_counter(void)
{
    static const unsigned char update[16] = {0x40, 0x53, 0x48, 0x83, 0xec, 0x50, 0x48, 0xc7, 0x44, 0x24, 0x30, 0xfe, 0xff, 0xff, 0xff, 0x48};
    static const unsigned char notify[16] = {0x40, 0x57, 0x48, 0x83, 0xec, 0x60, 0x48, 0xc7, 0x44, 0x24, 0x20, 0xfe, 0xff, 0xff, 0xff, 0x48};
    static const unsigned char property[16] = {0x40, 0x57, 0x48, 0x83, 0xec, 0x30, 0x48, 0xc7, 0x44, 0x24, 0x20, 0xfe, 0xff, 0xff, 0xff, 0x48};
    static const unsigned char make_string[16] = {0x40, 0x57, 0x48, 0x83, 0xec, 0x30, 0x48, 0xc7, 0x44, 0x24, 0x28, 0xfe, 0xff, 0xff, 0xff, 0x48};
    static const unsigned char text_from[16] = {0x48, 0x89, 0x4c, 0x24, 0x08, 0x57, 0x48, 0x83, 0xec, 0x30, 0x48, 0xc7, 0x44, 0x24, 0x28, 0xfe};
    static const unsigned char free_object[16] = {0x40, 0x53, 0x48, 0x83, 0xec, 0x20, 0x48, 0x8b, 0xd9, 0xe8, 0xb2, 0xa2, 0x1f, 0x01, 0x48, 0x85};
    unsigned char *img = find_fh2_image();

    if (!img || !code_is("lms-laps", "HUDRaceProgressComponent update", img, LMC_UPDATE_RVA, update, sizeof update) ||
        !code_is("lms-laps", "a view model's change notice", img, LMC_NOTIFY_RVA, notify, sizeof notify) ||
        !code_is("lms-laps", "the IsCircuit property", img, LMC_PROP_ISCIRCUIT_RVA, property, sizeof property) ||
        !code_is("lms-laps", "the Progress property", img, LMC_PROP_PROGRESS_RVA, property, sizeof property) ||
        !code_is("lms-laps", "the Units property", img, LMC_PROP_UNITS_RVA, property, sizeof property) ||
        !code_is("lms-laps", "MakeDisplayString", img, LMC_MAKE_STRING_RVA, make_string, sizeof make_string) ||
        !code_is("lms-laps", "a view model's text", img, LMC_TEXT_FROM_RVA, text_from, sizeof text_from) ||
        !code_is("lms-laps", "free an object", img, LMC_FREE_RVA, free_object, sizeof free_object)) {
        return 0;
    }
    g_lmc_notify = (lmc_notify_fn)(void *)(img + LMC_NOTIFY_RVA);
    g_lmc_prop_progress = (lmc_property_fn)(void *)(img + LMC_PROP_PROGRESS_RVA);
    g_lmc_prop_units = (lmc_property_fn)(void *)(img + LMC_PROP_UNITS_RVA);
    g_lmc_prop_iscircuit = (lmc_property_fn)(void *)(img + LMC_PROP_ISCIRCUIT_RVA);
    g_lmc_make_string = (void **(*)(void **, const char *, int))(void *)(img + LMC_MAKE_STRING_RVA);
    g_lmc_text_from = (void **(*)(void **, void **))(void *)(img + LMC_TEXT_FROM_RVA);
    g_lmc_free = (void (*)(void *))(void *)(img + LMC_FREE_RVA);
    if (!plat_hook("lms-laps: the lap counter", img + LMC_UPDATE_RVA, (void *)lml_counter_update, (void **)&g_lmc_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: lms-laps: the game's own lap counter is blank while Last Man Standing runs (game+0x783900)\n");
    return 1;
}

/* The lap counter's own update, next to the final lap's update. */
static void lml_freeze(void)
{
    void *provider = NULL, *player, *car = NULL, *dynamics = NULL;
    float zero[4] __attribute__((aligned(16))) = {0, 0, 0, 0};

    if (!g_lml_img || !read_game_memory(g_lml_img + LML_SERVICE_PROVIDER_RVA, &provider, sizeof provider) || !provider) {
        return;
    }
    player = ((void *(*)(void *, int))(g_lml_img + LML_GET_LOCAL_PLAYER_RVA))(provider, 0);
    if (!player) {
        return;
    }
    ((void *(*)(void *, void **))(g_lml_img + LML_GET_CAR_RVA))(player, &car);
    if (!car) {
        return;
    }
    if (read_game_memory((unsigned char *)car + LML_DYNAMICS_OFF, &dynamics, sizeof dynamics) && dynamics) {
        void **vtable = NULL;
        void *fn = NULL;
        if (read_game_memory(dynamics, &vtable, sizeof vtable) && vtable &&
            read_game_memory((unsigned char *)vtable + LML_SET_VELOCITY_SLOT, &fn, sizeof fn) && fn) {
            ((void (*)(void *, float *))fn)(dynamics, zero);
            if (InterlockedIncrement(&g_lml_frozen_told) == 1) {
                log_begin();
                log_raw("lms-laps: this racer is out: its car is held still\n");
            }
        }
    }
    {
        void **vtable = NULL;
        void *fn = NULL;
        if (read_game_memory(car, &vtable, sizeof vtable) && vtable &&
            read_game_memory((unsigned char *)vtable + LML_RELEASE_SLOT, &fn, sizeof fn) && fn) {
            ((void (*)(void *))fn)(car);
        }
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
