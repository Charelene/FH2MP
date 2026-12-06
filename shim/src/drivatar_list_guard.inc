/* The Drivatar list guard ("exception 0xc0000005 at game+0x12467e3 reading 0x0", issue #627: 2 crashes of one player, 2026-12-05 17:48 and 18:12 UTC,
 * each right after the LSP answered GetDrivatarInformationForRace with no Drivatars). game+0x997970 hands the local profiles their Drivatar records:
 *     1409979b7  call 0x140a2aa30              ; DrivatarDataManager::GetDrivatars: this+0x4d00, a vector of 0x2658-byte records
 *     1409979bc  mov  r12,rax                  ;   begin at [r12], end at [r12+8] (game+0xa22630 counts it as (end - begin) / 0x2658)
 *     140997a33  call 0x140a2c510 ; test al,al ; je 0x140997aaa     <- this profile is skipped when AL is 0
 *     140997a66  mov  ecx,ebp ; imul rdi,rcx,0x2658 ; mov rdx,[r12] ; add rdx,rdi ; call 0x14032cb60   <- record ebp, never checked against end
 * so a profile that takes a Drivatar while the vector is empty hands 0x14032cb60 the record at NULL + 0, and a wide-string length under it reads
 * address 0 [C: disassembly and decompile of 1.0.0.64; the crash stack of report 14a96e0bec19ea07: 12467e3 <- 1239862 <- 2917cc <- 32cb8d <- 997a7e,
 * reading 0x0, the vector's begin NULL]. Why the vector was empty for that player and not for the 8
 * others who got the same answer is not known. The guard runs at game+0x997a38 (test al,al): when record ebp is not in the vector, AL is cleared and the
 * game's own je skips the profile, as it does for a profile that takes no Drivatar. FH2MP_NO_DRIVATARGUARD=1 switches it off. Offline runs too
 * (offline_guards). */
#include "drivatar_list_rule.inc"

#define DLG_SITE 0x997a38u
static const unsigned char g_dlg_list[8] = {0xe8, 0x74, 0x30, 0x09, 0x00, 0x4c, 0x8b, 0xe0};              /* +0x9979b7: call GetDrivatars ; mov r12,rax */
static const unsigned char g_dlg_test[9] = {0xe8, 0xd8, 0x4a, 0x09, 0x00, 0x84, 0xc0, 0x74, 0x6e};        /* +0x997a33: call ; test al,al ; je +0x6e */
static const unsigned char g_dlg_index[17] = {0x8b, 0xcd, 0x48, 0x69, 0xf9, 0x58, 0x26, 0x00, 0x00, 0x49, 0x8b, 0x14, 0x24, 0x48, 0x03, 0xd7, 0x49};
                                                                                    /* +0x997a66: mov ecx,ebp ; imul rdi,rcx,0x2658 ; mov rdx,[r12] ; add rdx,rdi */
static volatile LONG g_dlg_hits;

static void dlg_check(FH2Context *ctx, void *user)
{
    unsigned long long list[2] = {0, 0};
    LONG n;
    (void)user;
    if (!(unsigned char)ctx->rax) {
        return;                                     /* the game skips this profile anyway */
    }
    if (ctx->r12 < 0x10000 || !read_game_memory((const void *)(ULONG_PTR)ctx->r12, list, sizeof list)) {
        list[0] = list[1] = 0;                      /* no vector to read: no record either */
    }
    if (dlg_has_record(list[0], list[1], (unsigned)ctx->rbp)) {
        return;
    }
    ctx->rax = dlg_rax(ctx->rax, 0);
    n = InterlockedIncrement(&g_dlg_hits);
    if (n <= 3 || n % 100 == 0) {
        char line[240];
        wsprintfA(line, "drivatarlist: a local profile was given no Drivatar: record %u of a list of %u (it would read address 0 at game+0x12467e3) (#%ld)",
                  (unsigned)ctx->rbp, list[0] && list[1] > list[0] ? (unsigned)((list[1] - list[0]) / DLG_RECORD) : 0u, (long)n);
        log_begin();
        log_raw(line);
        log_raw("\n");
    }
}

static int patch_drivatar_list_guard(void)
{
    unsigned char *img = find_fh2_image();
    FH2Hook *h;
    if (!img || !code_is("drivatarlist", "the Drivatar list load", img, 0x9979b7u, g_dlg_list, sizeof g_dlg_list) ||
        !code_is("drivatarlist", "the profile's Drivatar test", img, 0x997a33u, g_dlg_test, sizeof g_dlg_test) ||
        !code_is("drivatarlist", "the Drivatar record index", img, 0x997a66u, g_dlg_index, sizeof g_dlg_index)) {
        return 0;
    }
    h = g_api->hook_instruction(g_mod, plat_tag("drivatarlist: profile Drivatar test"), img + DLG_SITE, dlg_check, NULL);
    if (!h) {
        plat_failed("drivatarlist: profile Drivatar test", img + DLG_SITE, "refused (overlaps another hook, or the code is not hookable)");
        return 0;
    }
    if (!g_api->enable_hooks(g_mod, h)) {
        plat_failed("drivatarlist: profile Drivatar test", img + DLG_SITE, "created but could not be switched on");
        return 0;
    }
    log_begin();
    log_raw("hook: drivatarlist: a local profile whose Drivatar record is not in the list is skipped instead of reading address 0 (game+0x997a38)\n");
    return 1;
}
