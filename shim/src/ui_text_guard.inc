/* The text control guard ("exception 0xc0000005 at game+0x1411d43 reading 0x0", issue #369, 9 reports from 5 players, launchers 1.1.5 to 2.1.6).
 * FH2 1.0.0.64.
 *
 * game+0x1411d00(control, &text) gives a control a new text object. It allows for a missing one, and then reads it all the same:
 *     141411d18  test rbx,rbx            ; rbx = *text; 0: no reference is taken
 *     141411d2a  mov  [rdi+0x40],rbx     ; the control's text object, after which the old one is released (its vtable +0x18)
 *     141411d39  mov  dword [rdi+0x34],1
 *     141411d40  mov  rcx,[rsi]
 *     141411d43  mov  rax,[rcx]          <- *text = 0: the crash
 *     141411d46  call [rax+0x38]         ; the characters, into control+0x28; their number goes to control+0x30
 * [C: disassembly]. In the last report the text came from a car property the UI asked for (stack 140af4e <- d99a67 <- d74523) [C]; why that car had
 * none is not known.
 *
 * The guard hooks 0x1411d00: a missing text object leaves the control as the game's code would, with an empty text. The characters are ours and
 * are never freed: game+0x1411d80, which gives a control a text of the game's string table, stores characters the control does not own in the same
 * fields [C: decompile]. Any other text goes to the game's code. FH2MP_NO_TEXTGUARD=1 switches it off. Offline runs too (offline_guards).
 *
 * The part above the #ifndef has no Windows calls: shim/tests/test_ui_text_guard.sh runs it natively. */
typedef void (*utg_release_fn)(void *object);

static const unsigned short g_utg_empty[2] = {0, 0};

/* What game+0x1411d00 does with a missing text object, without the read of it. */
static void utg_clear(unsigned char *control)
{
    void **old = *(void ***)(control + 0x40);
    *(void ***)(control + 0x40) = 0;
    if (old) {
        ((utg_release_fn)((void **)old[0])[0x18 / 8])(old);
    }
    *(int *)(control + 0x34) = 1;
    *(const unsigned short **)(control + 0x28) = g_utg_empty;
    *(int *)(control + 0x30) = 0;
}

#ifndef UI_TEXT_GUARD_LOGIC_ONLY
#define UTG_FN 0x1411d00u
/* mov [rsp+8],rbx ; mov [rsp+0x10],rsi ; push rdi ; sub rsp,0x20 ; mov rbx,[rdx] ; mov rsi,rdx ; mov rdi,rcx ; test rbx,rbx */
static const unsigned char g_utg_code[27] = {0x48, 0x89, 0x5c, 0x24, 0x08, 0x48, 0x89, 0x74, 0x24, 0x10, 0x57, 0x48, 0x83, 0xec,
                                             0x20, 0x48, 0x8b, 0x1a, 0x48, 0x8b, 0xf2, 0x48, 0x8b, 0xf9, 0x48, 0x85, 0xdb};
static void (*g_utg_orig)(unsigned char *control, void **text);
static unsigned char *g_utg_img;
static volatile LONG g_utg_hits;

static void utg_detour(unsigned char *control, void **text)
{
    LONG n;
    if (*text) {
        g_utg_orig(control, text);
        return;
    }
    utg_clear(control);
    n = InterlockedIncrement(&g_utg_hits);
    if (n <= 3 || n % 100 == 0) {
        char line[240];
        wsprintfA(line, "uitext: a text control was given no text object, called from game+0x%x; shown empty instead of reading address 0 at "
                  "game+0x1411d43 (#%ld)", (unsigned)((unsigned char *)__builtin_return_address(0) - g_utg_img), (long)n);
        log_begin();
        log_raw(line);
        log_raw("\n");
    }
}

static int patch_ui_text_guard(void)
{
    unsigned char *img = find_fh2_image();
    if (!img || !code_is("uitext", "the text control's setter", img, UTG_FN, g_utg_code, sizeof g_utg_code)) {
        return 0;
    }
    g_utg_img = img;
    if (!plat_hook("uitext: text control setter", img + UTG_FN, (void *)utg_detour, (void **)&g_utg_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: uitext: a text control given no text object is shown empty (game+0x1411d00)\n");
    return 1;
}
#endif
