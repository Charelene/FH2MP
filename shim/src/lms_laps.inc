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

typedef void (*lml_update_fn)(void *self);
static lml_update_fn g_lml_orig;
static volatile LONG g_lml_laps;          /* the final lap count the server wants, 0: none */
static volatile LONG g_lml_written;

static void lml_update(void *self)
{
    LONG laps = g_lml_laps;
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
    if (!plat_hook("lms-laps: final lap", img + LML_UPDATE_RVA, (void *)lml_update, (void **)&g_lml_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: lms-laps: Last Man Standing's final lap goes into the game's laps end condition (game+0x9a1780)\n");
    return 1;
}
