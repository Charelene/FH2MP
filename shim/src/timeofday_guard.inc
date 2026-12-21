/* The time-of-day guard ("exception 0xc0000005 at game+0x93ca20 reading 0x27", issue #93, 3 reports from 3 players, launchers 1.0.2 to 2.1.0).
 * FH2 1.0.0.64.
 *
 * States::StopTimeOfDay's enter (game+0x93c9c0) asks the local player for an object and writes one switch of it:
 *     14093ca1b  call 0x1402e1f90        ; mov rax,[player+0x480] ; ret
 *     14093ca20  cmp  byte [rax+0x27],0  <- rax = 0: the crash
 *     14093ca24  jne  0x14093ca29        ; +0x27 set: nothing is written
 *     14093ca26  mov  [rax+0x24],bl      ; the state's switch
 * and returns; nothing after that uses rax [C: disassembly]. A player without the object has no switch to write. Why it is missing is not known.
 *
 * The guard hooks that one call: for a missing object it answers a stand-in whose +0x27 is set, so the game's own test skips the write.
 * FH2MP_NO_TODGUARD=1 switches it off. Offline runs too (offline_guards).
 *
 * The part above the #ifndef has no Windows calls: shim/tests/test_timeofday_guard.sh runs it natively. */
static const unsigned char g_tod_none[0x40] = {[0x27] = 1};

/* The object the game goes on with. */
static const unsigned char *tod_object(const unsigned char *object)
{
    return object ? object : g_tod_none;
}

#ifndef TIMEOFDAY_GUARD_LOGIC_ONLY
#define TOD_CALL 0x93ca1bu
/* call 0x1402e1f90 ; cmp byte [rax+0x27],0 ; jne +3 ; mov [rax+0x24],bl */
static const unsigned char g_tod_code[14] = {0xe8, 0x70, 0x55, 0x9a, 0xff, 0x80, 0x78, 0x27, 0x00, 0x75, 0x03, 0x88, 0x58, 0x24};
static const unsigned char *(*g_tod_orig)(void *player);
static volatile LONG g_tod_hits;

static const unsigned char *tod_detour(void *player)
{
    const unsigned char *object = g_tod_orig(player);
    LONG n;
    if (object) {
        return object;
    }
    n = InterlockedIncrement(&g_tod_hits);
    if (n <= 3 || n % 100 == 0) {
        log_begin();
        log_raw("timeofday: the local player has no time-of-day object (player+0x480); its switch is not written, where the game would read "
                "address 0x27 at game+0x93ca20 (#");
        log_dec((unsigned long)n);
        log_raw(")\n");
    }
    return tod_object(object);
}

static int patch_timeofday_guard(void)
{
    unsigned char *img = find_fh2_image();
    if (!img || !code_is("timeofday", "StopTimeOfDay's object call", img, TOD_CALL, g_tod_code, sizeof g_tod_code) ||
        !plat_hook_call("timeofday: StopTimeOfDay's object", img + TOD_CALL, (void *)tod_detour, (void **)&g_tod_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: timeofday: stopping the time of day for a player without its object writes nothing (game+0x93ca1b)\n");
    return 1;
}
#endif
