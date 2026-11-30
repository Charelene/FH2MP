/* The entity list guard ("exception 0xc0000005 at game+0x551827 reading 0x0", issue #589, report 32674e54cfb048a6, 2026-11-29 01:28 UTC, Free Roam
 * after about 75 min, no mod on the walked stack). FH2 1.0.0.64.
 *
 * game+0x551800 walks a std::list and calls a std::function (its second argument) for the entries of each entry's own list:
 *     14055181e  mov  rax,[rcx]          ; the list's head node (_Myhead)
 *     140551821  mov  r15,rdx            ; the std::function
 *     140551824  mov  r12,rcx
 *     140551827  mov  rdi,[rax]          ; head->_Next                       <- rax = 0: the crash
 *     14055182a  cmp  rdi,rax
 *     14055182d  je   1405518f5          ; next == head: the list is empty
 *     1405518f5  ...                     ; destroys the std::function at r15 and returns (nothing else is read)
 * [C: disassembly of forza_durango_release_final.exe 1.0.0.64, MD5 1bc788c7eee8c0491d574f1b717bea27]. Its caller is
 * EntityModel::WorldManager game+0x1903480 (+0x226: game+0x1903680 loads [node+0x30], adds 0x68 and calls it), the walk of the world's entity groups
 * that the entity group loading module's update (game+0x5025a0, game+0x1902230) runs from CForza::UpdateAndRenderFrame [C: the report's stack and
 * the decompile]. A group whose child list has no head (never made, or already torn down) ends the game there. Which group, and why its list is
 * gone, is not known [I]. One report; the stack frames it shares with game-null-read-93ca20 are only the main frame loop.
 *
 * The guard runs at game+0x551827, before the read: a NULL head is replaced by a head of our own whose _Next is itself, so the game's own test at
 * +0x55182a finds the list empty and takes its own exit, which only destroys the std::function and returns. A list that has a head is not touched.
 * FH2MP_NO_ENTLISTGUARD=1 switches it off. */
#include "entity_list_rule.inc"

#define ELG_SITE 0x551827u
/* +0x55181e .. +0x551832: mov rax,[rcx] ; mov r15,rdx ; mov r12,rcx ; mov rdi,[rax] ; cmp rdi,rax ; je +0xc2 (to +0x5518f5) */
static const unsigned char g_elg_code[21] = {0x48, 0x8b, 0x01, 0x4c, 0x8b, 0xfa, 0x4c, 0x8b, 0xe1, 0x48, 0x8b, 0x38, 0x48, 0x3b, 0xf8,
                                             0x0f, 0x84, 0xc2, 0x00, 0x00, 0x00};
static elg_node g_elg_empty = {&g_elg_empty, &g_elg_empty};
static volatile LONG g_elg_hits;

static void elg_check(FH2Context *ctx, void *user)
{
    LONG n;
    (void)user;
    if (ctx->rax) {
        return;
    }
    ctx->rax = elg_head(ctx->rax, &g_elg_empty);
    n = InterlockedIncrement(&g_elg_hits);
    if (n <= 3 || n % 100 == 0) {
        log_begin();
        log_raw("entlist: an entity group's child list had no head (it would read address 0 at game+0x551827); walked as an empty list (#");
        log_dec((unsigned long)n);
        log_raw(")\n");
    }
}

static int patch_entity_list_guard(void)
{
    unsigned char *img = find_fh2_image();
    FH2Hook *h;
    if (!img || !code_is("entlist", "the entity group child list walk", img, 0x55181eu, g_elg_code, sizeof g_elg_code)) {
        return 0;
    }
    h = g_api->hook_instruction(g_mod, plat_tag("entlist: entity group child list walk"), img + ELG_SITE, elg_check, NULL);
    if (!h) {
        plat_failed("entlist: entity group child list walk", img + ELG_SITE, "refused (overlaps another hook, or the code is not hookable)");
        return 0;
    }
    if (!g_api->enable_hooks(g_mod, h)) {
        plat_failed("entlist: entity group child list walk", img + ELG_SITE, "created but could not be switched on");
        return 0;
    }
    log_begin();
    log_raw("hook: entlist: an entity group whose child list has no head is walked as an empty list instead of reading address 0 (game+0x551827)\n");
    return 1;
}
