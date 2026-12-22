/* The rev gauge guard ("exception 0xc0000005 at game+0xad85c5 reading 0x40", issues #407 and #681, 2 players). FH2 1.0.0.64.
 *
 * The HUD's rev gauge makes its dash objects once, 21 of them (its constructor loops to the count at game+0x34df268, set to 21), and
 * game+0xad8390(gauge, highest revs, redline) places one dash per 1000 revs up to the car's highest revs:
 *     scale  = highest revs, rounded up to a multiple of [game+0x34ddb88] (1000)
 *     dashes = (int)(scale / [game+0x34de470] (1000) + 1)
 *     140ad845d  cmp byte [gauge+0x120],0 ; no dashes are placed while this is 0
 *     140ad85bc  mov r14,[items+rdi*8]    ; dash 0 .. dashes-1
 *     140ad85c5  cmp byte [r14+0x40],1    <- r14 = 0: the crash
 * Nothing compares `dashes` with the number that was made, so a car that revs above 20000 reads past the last one [C: disassembly and decompile].
 * That the two players drove such a car (a mod car or a changed car database) is inferred: the dumps hold no heap [I].
 *
 * The guard hooks 0xad8390: a scale that needs more dashes than there are is cut to the last dash, so the gauge ends there; without any dash the
 * gauge is left as it was. Every other call reaches the game's code as it came. FH2MP_NO_DASHGUARD=1 switches it off. Offline runs too
 * (offline_guards).
 *
 * The part above the #ifndef has no Windows calls: shim/tests/test_gauge_dash_guard.sh runs it natively. */

/* cvttss2si: a value outside an int's range, or none at all, is the lowest int. */
static int gdg_int(float v)
{
    return v > -2147483648.0f && v < 2147483648.0f ? (int)v : -2147483647 - 1;
}

/* The dashes the game places for `revs`, counted as its own code does; 0 or less: none, and nothing is read. */
static int gdg_dashes(float revs, float round_to, float step)
{
    float q = revs / round_to;
    int k = gdg_int(q);
    if (k != -2147483647 - 1 && (float)k != q) {
        q = (float)(k + (q < 0.0f ? 0 : 1));
    }
    return gdg_int(q * round_to / step + 1.0f);
}

/* The highest revs the gauge can show with `made` dashes: `revs` itself when they fit, less when they do not, -1 when not even one dash is there. */
static float gdg_limit(float revs, float round_to, float step, int made)
{
    int k;
    if (gdg_dashes(revs, round_to, step) <= (made > 0 ? made : 0)) {
        return revs;
    }
    for (k = gdg_int((float)(made - 1) * step / round_to); k >= 0; k--) {
        if (gdg_dashes((float)k * round_to, round_to, step) <= made) {
            return (float)k * round_to;
        }
    }
    return -1.0f;
}

#ifndef GAUGE_DASH_GUARD_LOGIC_ONLY
#define GDG_FN 0xad8390u
#define GDG_ROUND_RVA 0x34ddb88u
#define GDG_STEP_RVA 0x34de470u
#define GDG_MADE_RVA 0x34df268u
/* push rbx ; sub rsp,0x80 ; vmovss xmm4,[game+0x34ddb88] ; mov rbx,rcx ; vdivss xmm3,xmm1,xmm4 */
static const unsigned char g_gdg_code[24] = {0x40, 0x53, 0x48, 0x81, 0xec, 0x80, 0x00, 0x00, 0x00, 0xc5, 0xfa, 0x10,
                                             0x25, 0xe7, 0x57, 0xa0, 0x02, 0x48, 0x8b, 0xd9, 0xc5, 0xf2, 0x5e, 0xdc};
/* game+0xad8513: vdivss xmm1,xmm0,[game+0x34de470], the step the dashes are counted with */
static const unsigned char g_gdg_step[8] = {0xc5, 0xfa, 0x5e, 0x0d, 0x55, 0x5f, 0xa0, 0x02};
static void (*g_gdg_orig)(void *gauge, float revs, float redline);
static unsigned char *g_gdg_img;
static volatile LONG g_gdg_hits;

static void gdg_detour(void *gauge, float revs, float redline)
{
    float round_to = *(const float *)(g_gdg_img + GDG_ROUND_RVA), step = *(const float *)(g_gdg_img + GDG_STEP_RVA);
    int made = *(const int *)(g_gdg_img + GDG_MADE_RVA);
    float fits;
    LONG n;

    if (!*((const unsigned char *)gauge + 0x120) || gdg_dashes(revs, round_to, step) <= (made > 0 ? made : 0)) {
        g_gdg_orig(gauge, revs, redline);
        return;
    }
    fits = gdg_limit(revs, round_to, step, made);
    n = InterlockedIncrement(&g_gdg_hits);
    if (n == 1 || n % 10000 == 0) {                   /* the game sets the gauge every frame */
        char line[256];
        wsprintfA(line, "gaugedash: the car's highest revs (%d) need more dashes than the rev gauge has (%d); %s, where the game would read "
                  "address 0x40 at game+0xad85c5 (#%ld)", gdg_int(revs), made,
                  fits >= 0.0f ? "the gauge ends at its last dash" : "the gauge is left as it was", (long)n);
        log_begin();
        log_raw(line);
        log_raw("\n");
    }
    if (fits >= 0.0f) {
        g_gdg_orig(gauge, fits, redline < fits ? redline : fits);
    }
}

static int patch_gauge_dash_guard(void)
{
    unsigned char *img = find_fh2_image();
    if (!img || !code_is("gaugedash", "the rev gauge's scale", img, GDG_FN, g_gdg_code, sizeof g_gdg_code) ||
        !code_is("gaugedash", "the rev gauge's dash step", img, 0xad8513u, g_gdg_step, sizeof g_gdg_step)) {
        return 0;
    }
    g_gdg_img = img;
    if (!plat_hook("gaugedash: rev gauge scale", img + GDG_FN, (void *)gdg_detour, (void **)&g_gdg_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: gaugedash: the rev gauge's scale ends at the last dash there is (game+0xad8390)\n");
    return 1;
}
#endif
