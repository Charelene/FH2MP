/* Isolated tests of src/mods_wire.h, src/ug_status.h, src/ug_effects.h and src/mods_sync.inc (NitroSystem's online rule, Underglow's status through a
 * fake platform command pipe): no game is loaded, no network calls are made, NitroSystem is a recording fake. */
#define WIN32_LEAN_AND_MEAN
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <signal.h>
#include <string.h>
#include "fh2mod.h"
#include "src/sha256.inc"
static unsigned char g_ticket_key[32];
static int g_ticket_ready;
static unsigned long long g_xuid;
#define FH2_SIZE_OF_IMAGE 0x3a18000u
static int (WINAPI *g_r_wsasendto)(UINT_PTR, void *, DWORD, DWORD *, DWORD, const void *, int, void *, void *);
static int read_game_memory(const void *p, void *out, SIZE_T n) { if (!p) return 0; memcpy(out, p, n); return 1; }
static void mem_copy(void *to, const void *from, SIZE_T n) { memcpy(to, from, n); }
/* NULL and refused unless a case sets them (patch_mods without the lighting hooks) */
static unsigned char *g_fake_img;
static int g_hook_ok;
static char g_hooked[512];
static unsigned long long fake_frame_step(void *self, void *flag) { (void)self; (void)flag; return 0; }
static unsigned char *find_fh2_image(void) { return g_fake_img; }
static int plat_hook(const char *name, void *target, void *detour, void **original)
{
    (void)target; (void)detour;
    if (!g_hook_ok) return 0;
    strcat(g_hooked, name); strcat(g_hooked, "|");
    if (original) *original = (void *)fake_frame_step;
    return 1;
}
static char g_log[1 << 16];
static void log_begin(void) {}
/* the newest lines stay: a full log drops its older half (Wine writes more than a native run) */
static void log_raw(const char *s)
{
    size_t have = strlen(g_log), add = strlen(s);
    if (add >= sizeof g_log / 2) return;
    if (have + add >= sizeof g_log) {
        memmove(g_log, g_log + have - sizeof g_log / 4, sizeof g_log / 4 + 1);
        have = strlen(g_log);
    }
    memcpy(g_log + have, s, add + 1);
}
static void log_hex(unsigned long long value, int digits) { (void)value; (void)digits; }
static void log_hexbytes(const unsigned char *p, unsigned n) { (void)p; (void)n; }
static void log_dec(unsigned long value) { char b[24]; sprintf(b, "%lu", value); log_raw(b); }
static void log_wide(const wchar_t *w) { char b[600]; WideCharToMultiByte(CP_UTF8, 0, w, -1, b, sizeof b, NULL, NULL); log_raw(b); }
static int mem_equal(const unsigned char *a, const unsigned char *b, SIZE_T n) { return !memcmp(a, b, n); }
#include "src/lighting_sync.inc"
/* the game state the rule reads (picker_pi.inc, autodrive_rule.inc in the shim) */
#define AD_FREE_ROAM 2
static int g_sess, g_ctx, g_rt;
static int ppi_in_session(const unsigned char *img) { (void)img; return g_sess; }
static int ad_context_type(const unsigned char *img) { (void)img; return g_ctx; }
static int ad_road_trip(const unsigned char *img) { (void)img; return g_rt; }
static const FH2ModApi *g_api;
static int g_ug_loaded;
#define UG_LOADED() g_ug_loaded
#include "src/mods_sync.inc"
#include "src/nos_flames.inc"
#include "src/ug_remote.inc"
static FH2Mod *g_mod;
static const char *plat_tag(const char *name) { return name; }
static void plat_failed(const char *name, const void *at, const char *step) { (void)name; (void)at; (void)step; }
#include "src/lightbars.inc"
#include "src/plates.inc"

/* ---- NitroSystem fake ---- */
static char g_who[64];
static int g_blocked = -1, g_block_calls, g_burning;
static void fake_set_blocked(const char *who, int blocked) { strcpy(g_who, who); g_blocked = blocked; g_block_calls++; }
static int fake_is_blocked(void) { return g_blocked == 1; }
static int fake_is_active(void) { return g_burning; }
static int fake_percent(void) { return 50; }
static const nos_control_v1 g_fake_nos = {sizeof(nos_control_v1), fake_set_blocked, fake_is_blocked, fake_is_active, fake_percent};
static int g_have_nos = 1;
static int fake_wait(uint32_t ms) { (void)ms; return 1; }
static const void *fake_iface(const char *name, uint32_t v) { return g_have_nos && !strcmp(name, "NitroSystem.Control") && v == 1 ? &g_fake_nos : NULL; }
static const char *fake_version(const char *name) { return !strcmp(name, "NitroSystem") ? "2.0.0" : !strcmp(name, "Underglow") ? "1.1.0" : NULL; }

/* ---- the platform's command pipe, answering one request with `g_answer` ---- */
static const char *g_answer;
static char g_asked[256];
static DWORD WINAPI pipe_server(void *unused)
{
    wchar_t name[48]; HANDLE p; char in[256]; DWORD n = 0, w;
    (void)unused;
    wsprintfW(name, L"\\\\.\\pipe\\fh2mod-%lu", GetCurrentProcessId());
    p = CreateNamedPipeW(name, PIPE_ACCESS_DUPLEX, PIPE_TYPE_MESSAGE | PIPE_READMODE_MESSAGE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS, 255, 0x4000, 0x1000, 0, NULL);
    assert(p != INVALID_HANDLE_VALUE);
    if (ConnectNamedPipe(p, NULL) || GetLastError() == ERROR_PIPE_CONNECTED) {
        if (ReadFile(p, in, sizeof in - 1, &n, NULL)) { in[n] = 0; strcpy(g_asked, in); }
        WriteFile(p, g_answer, (DWORD)strlen(g_answer), &w, NULL);
        FlushFileBuffers(p);
        DisconnectNamedPipe(p);
    }
    CloseHandle(p);
    return 0;
}
static int ask_pipe(const char *answer, unsigned char ug[MODS_UG])
{
    HANDLE t; int r;
    g_answer = answer; g_asked[0] = 0;
    t = CreateThread(NULL, 0, pipe_server, NULL, 0, NULL);
    Sleep(100);
    r = ug_read(ug);
    WaitForSingleObject(t, 2000); CloseHandle(t);
    return r;
}

static const char STATUS[] =
    "neon on, primary color Cyan (0 1 1), secondary Pink, brightness 0.25, effects: front Rainbow Wave, right Comet, rear Police, left Static, at 0.3 a second; parts on: front right rear left\n"
    "shape: Side 10 Front 6 Rear 6 Height 0.01 FrontInset 0.5 RearInset 0.7 SideOffset -0.2 SideTrim 0.8 Range 1 Power 4 Inner 60 Outer 170\n"
    "car 2183: half width 0.95 (from its lights), front 2.10, rear -2.00 (from its lights)\n"
    "neon: 48 light(s), lit\n"
    "Underglow Kit on the driven car (garage id 32, car 2183): Front and Sides Lv2, required; colors and effects: this car's own (UnderglowGarage.json)\n"
    "radio: tapped; levels now: bass 0.10, low mids 0.20, high mids 0.30, treble 0.40\n";

static void status_variant(char *out, const char *from, const char *to)
{
    const char *at = strstr(STATUS, from);
    assert(at);
    memcpy(out, STATUS, (size_t)(at - STATUS)); out[at - STATUS] = 0;
    strcat(out, to); strcat(out, at + strlen(from));
}

static int hex_value(int c) { return c >= 'a' ? c - 'a' + 10 : c >= 'A' ? c - 'A' + 10 : c - '0'; }
static unsigned read_hex(const char *path, unsigned char *out, unsigned max)
{
    FILE *f = fopen(path, "r"); char line[4096]; unsigned n = 0, i;
    assert(f && fgets(line, sizeof line, f)); fclose(f);
    for (i = 0; line[i] && line[i + 1] && line[i] != '\n' && n < max; i += 2) out[n++] = (unsigned char)(hex_value(line[i]) * 16 + hex_value(line[i + 1]));
    return n;
}
/* the server's vector underglow (native/internal/game/modsync_test.go modsVecUG) */
static void vec_ug(unsigned char ug[MODS_UG])
{
    static const unsigned char v[MODS_UG] = {1, 0x0b, 10, 6, 6, 2, 13, 7, 0, 0, 255, 255, 255, 25, 153, 16, 15, 0x52, 0x03, 0x40, 0x06, 0x88, 0xfa, 80, 1, 0, 0, 0};
    memcpy(ug, v, MODS_UG);
}

/* a failed assert says what the code logged last */
static void on_abort(int sig)
{
    size_t n = strlen(g_log);
    (void)sig;
    fprintf(stderr, "--- log tail ---\n%s\n", g_log + (n > 2000 ? n - 2000 : 0));
}

/* The rule runs at most every NOS_RULE_MS by GetTickCount64, which under a busy Wine can lag behind Sleep: wait until the tick count itself
 * has moved on, then tick. */
static void tick_later(void)
{
    ULONGLONG t0 = GetTickCount64();
    do Sleep(20); while (GetTickCount64() - t0 < NOS_RULE_MS + 10);
    nos_rule_tick();
}

/* The same wait, then the game's frame step through the hook (nf_frame runs the rule). */
static void frame_later(void)
{
    ULONGLONG t0 = GetTickCount64();
    do Sleep(20); while (GetTickCount64() - t0 < NOS_RULE_MS + 10);
    nf_frame(NULL, NULL);
}

int main(int argc, char **argv)
{
    unsigned char packet[MODS_LIMIT], epoch[16], ug[MODS_UG], server = 0;
    mods_record out[MODS_MAX];
    unsigned i, n, count = 0;
    const char *why;
    ug_customs cc;
    static FH2ModApi api;
    signal(SIGABRT, on_abort);
    for (i = 0; i < 32; i++) g_ticket_key[i] = (unsigned char)i;
    for (i = 0; i < 16; i++) epoch[i] = (unsigned char)(16 + i);
    g_xuid = 0x9000123456789ull;
    vec_ug(ug);
    assert(mods_ug_valid(ug));
    mods_request(packet, g_ticket_key, g_xuid, 9, epoch, 6, MODS_NOS_SWITCH | MODS_NOS_ALLOWED | MODS_NOS_BURNING, ug);
    if (argc > 1 && !strcmp(argv[1], "--vector")) { for (i = 0; i < MODS_REQUEST; i++) printf("%02x", packet[i]); puts(""); return 0; }
    if (argc > 1 && !strcmp(argv[1], "--vector2")) {
        /* v2: the same request with a flashing PoliceLightbars bar (tests/vectors/mods_request_v2.hex) */
        mods_request_v(packet, g_ticket_key, g_xuid, 9, epoch, 6, MODS_NOS_SWITCH | MODS_NOS_ALLOWED | MODS_NOS_BURNING, MODS_ADDON_LIGHTS_ON, ug, NULL, MODS_V2);
        for (i = 0; i < MODS_REQUEST; i++) printf("%02x", packet[i]);
        puts("");
        return 0;
    }
    if (argc > 1 && !strcmp(argv[1], "--vector3")) {
        /* v3: NitroSystem with its switch, PoliceLightbars loaded (dark), the plate "FH2MP  {2}" (tests/vectors/mods_request_v3.hex) */
        static const unsigned char plate[MODS_PLATE] = {MODS_PLATE_LOADED, 6, 8, 29, 13, 16, 0, 0, 39, 0, 0x61, 0x08};
        unsigned len = mods_request_v(packet, g_ticket_key, g_xuid, 9, epoch, 6, MODS_NOS_SWITCH, MODS_ADDON_LIGHTBARS, ug, plate, MODS_V3);
        assert(len == MODS_REQUEST_V3);
        for (i = 0; i < len; i++) printf("%02x", packet[i]);
        puts("");
        return 0;
    }
    if (argc > 2 && !strcmp(argv[1], "--reply3")) {
        /* the server's v3 reply (tests/vectors/mods_reply_v3.hex): owner 10, car 5 with that plate */
        static const unsigned char plate[MODS_PLATE] = {MODS_PLATE_LOADED, 6, 8, 29, 13, 16, 0, 0, 39, 0, 0x61, 0x08};
        unsigned char reply[MODS_LIMIT], bad[MODS_PLATE];
        n = read_hex(argv[2], reply, sizeof reply);
        assert(mods_response_v(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count, MODS_V3));
        assert(server == MODS_SERVER_NOS_OK && count == 1 && out[0].owner == 10 && out[0].car == 5 && out[0].addons == MODS_ADDON_LIGHTBARS);
        assert(!memcmp(out[0].ug, ug, MODS_UG) && !memcmp(out[0].plate, plate, MODS_PLATE));
        assert(!mods_response_v(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count, MODS_V2));        /* not the answer to a v2 request */
        reply[MODS_HEAD + MODS_RECORD + 1] = MODS_PLATE_SYMBOLS; hmac_sha256(g_ticket_key, 32, reply, n - 32, reply + n - 32);
        assert(!mods_response_v(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count, MODS_V3));        /* a field past the stickers */
        memset(bad, 0, sizeof bad); assert(mods_plate_valid(bad));
        bad[1] = 1; assert(!mods_plate_valid(bad));                                                                  /* a plate without the mod */
        memcpy(bad, plate, MODS_PLATE); bad[0] |= MODS_PLATE_REMOVED; assert(mods_plate_valid(bad));
        bad[9] = 1; assert(!mods_plate_valid(bad));
        puts("mods v3 reply vector: ok");
        return 0;
    }
    if (argc > 2 && !strcmp(argv[1], "--plates-real")) {
        /* LicencePlates' own files (1.0.0, 1.0.1 or 1.0.2; argv[2]: its unpacked LicencePlates folder): its PlateLight.dll is a build of
         * g_pl_builds with the plate generator where that build has it, the hiding table, one plate model's material names and hiding, the
         * two player materials' texture names */
        wchar_t dir[MAX_PATH], path[MAX_PATH + 200];
        DWORD len = 0;
        unsigned char *d;
        long long at;
        int names = 0, moved = 0, k;
        unsigned char *before;
        const pl_build *b;
        const IMAGE_NT_HEADERS64 *nt;
        const IMAGE_SECTION_HEADER *sec;
        unsigned s, off = 0;
        MultiByteToWideChar(CP_UTF8, 0, argv[2], -1, dir, MAX_PATH);
        lstrcpyW(g_pl_plugins, dir); lstrcatW(g_pl_plugins, L"\\plugins");
        lstrcpyW(path, g_pl_plugins); lstrcatW(path, L"\\PlateLight.dll");
        assert((b = pl_dll_build(path)) != NULL);
        assert((d = pl_read_file(path, &len)) != NULL);
        nt = (const IMAGE_NT_HEADERS64 *)(d + ((const IMAGE_DOS_HEADER *)d)->e_lfanew);
        sec = IMAGE_FIRST_SECTION(nt);
        for (s = 0; s < nt->FileHeader.NumberOfSections; s++)
            if (b->gen_rva >= sec[s].VirtualAddress && b->gen_rva < sec[s].VirtualAddress + sec[s].Misc.VirtualSize)
                off = b->gen_rva - sec[s].VirtualAddress + sec[s].PointerToRawData;
        assert(off && off + sizeof g_pl_gen_code <= len && !memcmp(d + off, g_pl_gen_code, sizeof g_pl_gen_code));
        printf("PlateLight.dll: LicencePlates %s, plate generator at +0x%x\n", b->version, b->gen_rva);
        HeapFree(GetProcessHeap(), 0, d);
        pl_load_hide();
        printf("PlateHide.csv: %u models\n", g_pl_nhide);
        assert(g_pl_nhide > 300);
        lstrcpyW(path, dir); lstrcatW(path, L"\\media\\cars\\ACU_IntegraR_01\\scene\\Exterior\\HZN\\hzn_glassr_a.modelbin");
        assert((d = pl_read_file(path, &len)) != NULL);
        for (at = 0; (at = pl_find(d, len, "\\hzn_plate_", (SIZE_T)at)) >= 0; at += 11) names++;
        printf("hzn_glassr_a.modelbin: %u bytes, %d plate material names\n", (unsigned)len, names);
        assert(names == 2 && pl_find(d, len, "\\hzn_plate_us_acu_integrar_01.materialbin", 0) >= 0 && pl_find(d, len, "\\hzn_plate_eu_", 0) < 0);   /* a US car; the shadow decal (hzn_plate_aodecal_us) is not a plate material */
        before = malloc(len); memcpy(before, d, len);
        assert(pl_hide_plate("cars\\acu_integrar_01\\scene\\exterior\\hzn\\hzn_glassr_a.modelbin", d, len));
        for (k = 0; k < (int)len; k += 12) moved += memcmp(before + k, d + k, k + 12 <= (int)len ? 12 : (int)len - k) != 0;
        printf("taken off: %d positions moved\n", moved);
        assert(moved > 0);
        free(before); HeapFree(GetProcessHeap(), 0, d);
        for (k = 0; k < 2; k++) {
            int n = 0;
            lstrcpyW(path, dir); lstrcatW(path, L"\\media\\cars\\_library\\materials\\badges\\"); lstrcatW(path, g_pl_mat[k]);
            assert((d = pl_read_file(path, &len)) != NULL);
            for (at = 0; (at = pl_find(d, len, "_sp.swatchbin", (SIZE_T)at)) >= 0; at += 13) {
                SIZE_T s = (SIZE_T)at;
                while (s > 0 && d[s - 1] != '\\') s--;
                assert(pl_find(d + s, (SIZE_T)at - s, g_pl_tex[k][n], 0) == 0);   /* atlas, normal, gloss in this order, as g_pl_tex names them */
                n++;
            }
            printf("%ls: %d player textures\n", g_pl_mat[k], n);
            assert(n == 3);
            HeapFree(GetProcessHeap(), 0, d);
        }
        puts("plates real files: ok");
        return 0;
    }
    if (argc > 2 && !strcmp(argv[1], "--reply2")) {
        /* the server's v2 reply (tests/vectors/mods_reply_v2.hex): owner 10, car 5, NitroSystem not burning, its bar flashing */
        unsigned char reply[MODS_LIMIT];
        n = read_hex(argv[2], reply, sizeof reply);
        assert(mods_response_v(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count, 1));
        assert(server == MODS_SERVER_NOS_OK && count == 1 && out[0].owner == 10 && out[0].car == 5 && out[0].nos == MODS_NOS_SWITCH &&
               out[0].addons == (MODS_ADDON_LIGHTBARS | MODS_ADDON_LIGHTS_ON));
        assert(!memcmp(out[0].ug, ug, MODS_UG));
        assert(!mods_response(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count));                   /* not the answer to a v1 request */
        reply[MODS_HEAD + 3] = MODS_ADDON_LIGHTS_ON; hmac_sha256(g_ticket_key, 32, reply, n - 32, reply + n - 32);
        assert(!mods_response_v(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count, 1));             /* flashing without the bar */
        reply[MODS_HEAD + 3] = 0x04; hmac_sha256(g_ticket_key, 32, reply, n - 32, reply + n - 32);
        assert(!mods_response_v(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count, 1));             /* an unknown add-on bit */
        puts("mods v2 reply vector: ok");
        return 0;
    }
    if (argc > 2 && !strcmp(argv[1], "--reply")) {
        /* the server's reply to the request above (tests/vectors/mods_reply.hex): owner 10, car 5 burns NOS with the vector underglow, NOS ok here */
        unsigned char reply[MODS_LIMIT];
        n = read_hex(argv[2], reply, sizeof reply);
        assert(mods_response(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count));
        assert(server == MODS_SERVER_NOS_OK && count == 1 && out[0].owner == 10 && out[0].car == 5 && out[0].nos == (MODS_NOS_SWITCH | MODS_NOS_ALLOWED | MODS_NOS_BURNING));
        assert(!memcmp(out[0].ug, ug, MODS_UG) && out[0].addons == 0);
        assert(!mods_response_v(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count, 1));            /* not the answer to a v2 request */
        assert(!mods_response(reply, n, g_ticket_key, g_xuid, 9, 9, epoch, &server, out, &count));                 /* already received */
        assert(!mods_response(reply, n, g_ticket_key, g_xuid, 9 + MODS_SEQ_WINDOW + 1, 0, epoch, &server, out, &count));   /* too old */
        assert(!mods_response(reply, n, g_ticket_key, g_xuid + 1, 9, 0, epoch, &server, out, &count));
        epoch[0] ^= 1; assert(!mods_response(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count)); epoch[0] ^= 1;
        reply[n - 1] ^= 1; assert(!mods_response(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count)); reply[n - 1] ^= 1;
        reply[MODS_HEAD + 4 + 7] = MODS_UG_EFFECTS; hmac_sha256(g_ticket_key, 32, reply, n - 32, reply + n - 32);
        assert(!mods_response(reply, n, g_ticket_key, g_xuid, 9, 0, epoch, &server, out, &count));                 /* an effect past the list */
        puts("mods reply vector: ok");
        return 0;
    }

    /* the wire rules */
    {
        unsigned char bad[MODS_UG];
        memset(bad, 0, sizeof bad); assert(mods_ug_valid(bad));
        memcpy(bad, ug, MODS_UG); bad[2] = 30; bad[3] = 3; bad[4] = 2; assert(!mods_ug_valid(bad));
        memcpy(bad, ug, MODS_UG); bad[21] = 0x40; bad[22] = 0x06; bad[19] = 0x88; bad[20] = 0xfa; assert(!mods_ug_valid(bad));   /* front < rear */
        memcpy(bad, ug, MODS_UG); bad[27] = 1; assert(!mods_ug_valid(bad));
    }

    /* LicencePlates' [Plate] as its plugin reads it (plate_text_ini), and back to the generator's text */
    {
        unsigned char p[MODS_PLATE];
        char t[32];
        static const unsigned char horizon[MODS_PLATE] = {MODS_PLATE_LOADED, 8, 15, 18, 9, 26, 15, 14, 37, 0};
        plates_parse(L"HORIZON", 0, 0, p);                        /* the release's default: seven letters and the blue sticker */
        assert(!memcmp(p, horizon, MODS_PLATE) && mods_plate_valid(p));
        assert(plates_text(p + 1, t) == 10 && !strcmp(t, "HORIZON{0}"));
        plates_parse(L"HORIZON{0}", 2, 0, p);                     /* a { in the text: no sticker added */
        assert(!memcmp(p, horizon, MODS_PLATE));
        plates_parse(L"FH2MP  {2}", 0, 1, p);                     /* as the editor saves it (quotes already taken off), taken off */
        assert(p[0] == (MODS_PLATE_LOADED | MODS_PLATE_REMOVED) && p[1] == 6 && p[2] == 8 && p[3] == 29 && p[4] == 13 && p[5] == 16 && !p[6] && !p[7] && p[8] == 39);
        plates_text(p + 1, t); assert(!strcmp(t, "FH2MP  {2}"));
        plates_parse(L"ab1", 2, 0, p);                            /* lower case, short: spaces to 7, the gold sticker */
        plates_text(p + 1, t); assert(!strcmp(t, "AB1    {2}"));
        plates_parse(L"ab1", 7, 0, p);                            /* a sticker setting past 2 is blue, as the plugin clamps it */
        plates_text(p + 1, t); assert(!strcmp(t, "AB1    {0}"));
        plates_parse(L"{1}X-Y.Z{9}12345678", 0, 0, p);             /* other characters skipped, {9} drawn as {0}, eight fields at most */
        plates_text(p + 1, t); assert(!strcmp(t, "{1}XYZ{0}123") && mods_plate_valid(p));
        plates_parse(L"", 1, 0, p);
        plates_text(p + 1, t); assert(!strcmp(t, "       {1}"));
    }

    /* another player's car while it loads: its owner is the one player whose plate names its model; two such players, none */
    {
        static unsigned char car[0x200];
        int model = 2145;
        memset(&g_pl, 0, sizeof g_pl);
        memcpy(car + PL_CAR_MODEL, &model, 4);
        g_pl.owner_plate[3][0] = MODS_PLATE_LOADED; g_pl.owner_plate[3][10] = 0x61; g_pl.owner_plate[3][11] = 0x08; g_pl.owner_at[3] = GetTickCount64();
        g_pl.owner_plate[5][0] = MODS_PLATE_LOADED; g_pl.owner_plate[5][10] = 0x62; g_pl.owner_plate[5][11] = 0x08; g_pl.owner_at[5] = GetTickCount64();
        assert(pl_owner_by_model(car) == 3);
        g_pl.owner_plate[5][10] = 0x61;
        assert(pl_owner_by_model(car) == 0);                         /* two players in that model */
        g_pl.owner_at[5] = GetTickCount64() - 20000;
        assert(pl_owner_by_model(car) == 3);                         /* an old plate does not count */
        g_pl.owner_plate[3][0] = 0;
        assert(pl_owner_by_model(car) == 0);                         /* no LicencePlates there */
        memset(&g_pl, 0, sizeof g_pl);
    }

    /* a new plate on a car on the road: the game's copy of the old texture data is found by samples and only the changed blocks are written */
    {
        SIZE_T n = 300000, j;
        unsigned char *old = HeapAlloc(GetProcessHeap(), 0, n), *neu = HeapAlloc(GetProcessHeap(), 0, n);
        unsigned char *game = VirtualAlloc(NULL, n + 4096, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
        ULONG_PTR at[PL_LIVE_COPIES];
        unsigned c, w;
        assert(old && neu && game);
        for (j = 0; j < n; j++) old[j] = (unsigned char)((j * 2654435761u) >> 13);
        memcpy(neu, old, n);
        for (j = 1000; j < 1640; j++) neu[j] ^= 0x5a;                 /* in eleven 64-byte blocks (960..1663) */
        memcpy(game + 256, old, n);
        if (g_pl_write_tls == TLS_OUT_OF_INDEXES) g_pl_write_tls = TlsAlloc();
        c = pl_find_copies(old, n, neu, n, at);
        assert(c >= 1);
        for (j = 0; j < c && at[j] != (ULONG_PTR)(game + 256); j++) {}
        assert(j < c);
        w = pl_write_blocks((ULONG_PTR)(game + 256), neu, n);
        assert(w == 11 && !memcmp(game + 256, neu, n));
        assert(pl_write_blocks((ULONG_PTR)(game + 256), neu, n) == 0);
        VirtualFree(game, 0, MEM_RELEASE); HeapFree(GetProcessHeap(), 0, old); HeapFree(GetProcessHeap(), 0, neu);
    }

    /* a plate taken off: PlateHide.csv's vertices pulled into one point, nothing else touched */
    {
        unsigned char model[256];
        unsigned idx[4] = {3, 1, 2, 0}, nvert = 4;
        float pos[4][3] = {{1, 1, 1}, {2, 2, 2}, {3, 3, 3}, {4, 4, 4}};
        pl_hide h;
        memset(model, 0xee, sizeof model);
        memcpy(model + 32, idx, sizeof idx);                      /* indices at 32 */
        memcpy(model + 64 - 16, &nvert, 4);                       /* the vertex count 16 bytes before the positions */
        memcpy(model + 64, pos, sizeof pos);                      /* positions at 64 */
        memset(&h, 0, sizeof h);
        lstrcpyA(h.rel, "cars\\abc_car_01\\scene\\exterior\\hzn\\hzn_bumperr_a.modelbin");
        h.ioff = 32; h.icount = 4; h.posoff = 64; h.nr = 1; h.rr[0][0] = 1; h.rr[0][1] = 2;    /* triangles' indices 1..2: vertices 1 and 2 */
        g_pl_hide = &h; g_pl_nhide = 1;
        assert(!pl_hide_plate("cars\\abc_car_01\\scene\\exterior\\hzn\\other.modelbin", model, sizeof model));
        assert(pl_hide_plate("x\\cars\\abc_car_01\\scene\\exterior\\hzn\\hzn_bumperr_a.modelbin", model, sizeof model));
        assert(!memcmp(model + 64 + 12, pos[1], 12) && !memcmp(model + 64 + 24, pos[1], 12));     /* vertex 2 at vertex 1 */
        assert(!memcmp(model + 64, pos[0], 12) && !memcmp(model + 64 + 36, pos[3], 12));          /* 0 and 3 kept */
        h.posoff = sizeof model;                                                                   /* a model that is not the table's */
        assert(!pl_hide_plate("cars\\abc_car_01\\scene\\exterior\\hzn\\hzn_bumperr_a.modelbin", model, sizeof model));
        g_pl_hide = NULL; g_pl_nhide = 0;
    }

    /* our paths: a car scene's plate models and materials by its load code, its textures by the text code; anything else is the game's */
    {
        pl_file f;
        static const unsigned char fields[MODS_PLATE_FIELDS] = {6, 8, 29, 13, 16, 0, 0, 39};
        int tx;
        memset(&g_pl, 0, sizeof g_pl);
        g_pl_remote = 1;
        lstrcpyA(g_pl.load[0].code, "0ab"); lstrcpyA(g_pl.load[0].car, "alf_4c_14"); g_pl.nload = 1;
        tx = pl_text_for((void *)4, fields);
        assert(tx == 0 && !strcmp(g_pl.text[0].code, "00") && pl_text_for((void *)4, fields) == 0 && pl_text_for((void *)5, fields) == 1);   /* each car its own */
#define LP L"S:\\az\\mods\\Forza Horizon 2\\LicencePlates\\media"
#define WC L"S:\\az\\mods\\Forza Horizon 2\\Extra Options - Weather Control\\plugins\\EO_WeatherControl\\Media"
        g_pl_media[0] = 0;
        assert(pl_classify(LP L"\\cars\\ALF_4C_14\\scene\\Exterior\\0AB\\hzn_bumperr_a.modelbin", &f) == PL_NONE);     /* no file hooks yet */
        lstrcpyW(g_pl_media, LP);
        assert(pl_classify(LP L"\\cars\\ALF_4C_14\\scene\\Exterior\\0AB\\hzn_bumperr_a.modelbin", &f) == PL_MODEL &&
               f.ld == &g_pl.load[0] && !lstrcmpW(f.real, LP L"\\cars\\ALF_4C_14\\scene\\Exterior\\hzn\\hzn_bumperr_a.modelbin"));
        /* Extra Options looking in another folder's media: ours and the plugin's are sent to LicencePlates' media folder, nothing else */
        assert(pl_classify(WC L"\\cars\\ALF_4C_14\\scene\\Exterior\\0ab\\hzn_bumperr_a.modelbin", &f) == PL_MODEL &&
               !lstrcmpW(f.real, LP L"\\cars\\ALF_4C_14\\scene\\Exterior\\hzn\\hzn_bumperr_a.modelbin"));
        assert(pl_classify(WC L"\\cars\\for_rangert6_14\\scene\\exterior\\hzp\\hzn_glassrf_a.modelbin", &f) == PL_RELOCATE &&
               !lstrcmpW(f.real, LP L"\\cars\\for_rangert6_14\\scene\\exterior\\hzp\\hzn_glassrf_a.modelbin"));
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\materials\\badges\\hzp_plate_us_alf_4c_14.materialbin", &f) == PL_RELOCATE &&
               !lstrcmpW(f.real, LP L"\\cars\\_library\\materials\\badges\\hzp_plate_us_alf_4c_14.materialbin"));
        assert(pl_classify(LP L"\\cars\\for_rangert6_14\\scene\\exterior\\hzp\\hzn_glassrf_a.modelbin", &f) == PL_NONE);   /* already there */
        assert(pl_classify(WC L"\\cars\\ALF_4C_14\\scene\\Exterior\\HZN\\hzn_bumperr_a.modelbin", &f) == PL_NONE);       /* the plate's own dir */
        assert(pl_classify(L"C:\\g\\media\\cars\\ALF_4C_14\\scene\\Exterior\\0zz\\hzn_bumperr_a.modelbin", &f) == PL_NONE);       /* not one of our codes */
        assert(pl_classify(L"C:\\g\\media\\ui\\textures\\x.swatchbin", &f) == PL_NONE);
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\materials\\badges\\0ab_plate_us_alf_4c_14.materialbin", &f) == PL_MATERIAL && f.us == 1 &&
               !lstrcmpW(f.real, LP L"\\cars\\_library\\materials\\badges\\hzn_plate_us_alf_4c_14.materialbin"));
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\materials\\badges\\0ab_plate_eu_alf_4c_14.materialbin", &f) == PL_MATERIAL && f.us == 0);
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\materials\\badges\\hzn_plate_eu_alf_4c_14.materialbin", &f) == PL_NONE);
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\textures\\hzn\\hzn_us_nrml_00.swatchbin", &f) == PL_TEXTURE && f.us == 1 && f.k == 1 && f.text == 0 &&
               !lstrcmpW(f.real, LP L"\\cars\\_library\\textures\\hzn\\hzn_us_nrml_sp.swatchbin"));
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\textures\\hzn\\hzn_plate_atlas2_00.swatchbin", &f) == PL_TEXTURE && f.us == 0 && f.k == 0);
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\textures\\hzn\\hzn_plate_atlas2_sp.swatchbin", &f) == PL_NONE);       /* the plugin's own */
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\textures\\hzn\\hzn_plate_atlas2_09.swatchbin", &f) == PL_NONE);       /* no such text */
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\textures\\hzn\\hzn_plate_atlas2.swatchbin", &f) == PL_NONE);
        /* bounds safety: oversized paths (> MAX_PATH + 80) and truncated \scene\exterior\ paths must return PL_NONE without overflowing */
        {
            wchar_t long_path[MAX_PATH + 160];
            unsigned p;
            for (p = 0; p < MAX_PATH + 90; p++) long_path[p] = L'a';
            long_path[0] = L'C'; long_path[1] = L':'; long_path[2] = L'\\';
            lstrcpyW(long_path + MAX_PATH + 90, L"\\scene\\exterior\\0ab\\hzn_bumperr_a.modelbin");
            assert(pl_classify(long_path, &f) == PL_NONE);
            assert(pl_classify(L"C:\\scene\\exterior\\", &f) == PL_NONE);
            assert(pl_classify(L"C:\\scene\\exterior\\0", &f) == PL_NONE);
            assert(pl_classify(L"C:\\scene\\exterior\\0a", &f) == PL_NONE);
            assert(pl_classify(L"C:\\scene\\exterior\\0ab", &f) == PL_NONE);
            {
                const char raw[3] = {'1', '2', '3'}; /* no trailing NUL */
                const char *cur = raw;
                assert(pl_num(&cur, raw + 3) == 123 && cur == raw + 3);
            }
        }
        g_pl_remote = 0;
        assert(pl_classify(L"C:\\g\\media\\cars\\_library\\textures\\hzn\\hzn_plate_atlas2_00.swatchbin", &f) == PL_NONE);       /* off: nothing is ours */
        assert(pl_classify(WC L"\\cars\\for_rangert6_14\\scene\\exterior\\hzp\\hzn_glassrf_a.modelbin", &f) == PL_RELOCATE);  /* the plugin's still are */
        g_pl_media[0] = 0;
#undef LP
#undef WC
        CloseHandle(g_pl.text[0].done[0]); CloseHandle(g_pl.text[0].done[1]); CloseHandle(g_pl.text[1].done[0]); CloseHandle(g_pl.text[1].done[1]);
        memset(&g_pl, 0, sizeof g_pl);
    }

    /* Underglow's status -> the wire state */
    memset(&cc, 0, sizeof cc);
    for (i = 0; i < UG_CUSTOMS; i++) ug_copy3(cc.rgb[i], ug_custom_defaults[i]);
    assert(ug_status_to_wire(STATUS, &cc, ug, &why) && !why);
    {
        static const unsigned char want[MODS_UG] = {1, 0x0b, 15, 9, 9, 2, 13, 7, 0, 0, 255, 255, 255, 26, 153, 16, 15, 0xee, 0x02, 0x40, 0x06, 0xec, 0xfa, 80, 1, 0, 0, 0};
        for (i = 0; i < MODS_UG; i++) if (ug[i] != want[i]) { printf("status byte %u: %u, want %u\n", i, ug[i], want[i]); return 1; }
        assert(mods_ug_valid(ug));
    }
    {
        char v[2048];
        status_variant(v, "neon: 48 light(s), lit", "neon: 48 light(s), dark");
        assert(ug_status_to_wire(v, &cc, ug, &why) && !ug[0] && !ug[2]);           /* dark: all zero */
        status_variant(v, "neon on,", "neon off,");
        assert(ug_status_to_wire(v, &cc, ug, &why) && !ug[0]);
        status_variant(v, "Front and Sides Lv2, required", "Stock, required");
        assert(ug_status_to_wire(v, &cc, ug, &why) && !ug[0]);                      /* a car on Stock has none */
        status_variant(v, "Front and Sides Lv2, required", "Front, Back and Sides Lv3, required");
        assert(ug_status_to_wire(v, &cc, ug, &why) && ug[1] == 0x0f && ug[2] == 20 && ug[3] == 12 && ug[4] == 12);
        status_variant(v, "Front and Sides Lv2, required", "Back Lv1, not required (Require Underglow Kit is off): every part can light");
        assert(ug_status_to_wire(v, &cc, ug, &why) && ug[1] == 0x0f && ug[2] == 10);   /* the kit decides nothing when it is not required */
        status_variant(v, "Underglow Kit on the driven car (garage id 32, car 2183): Front and Sides Lv2, required", "Underglow Kit: not in the garage (see platform.log)");
        assert(ug_status_to_wire(v, &cc, ug, &why) && ug[1] == 0x0f && ug[2] == 10);
        status_variant(v, "parts on: front right rear left", "parts on: right left");
        assert(ug_status_to_wire(v, &cc, ug, &why) && ug[1] == 0x0a);
        status_variant(v, "(from its lights)\nneon", "(from the game's data)\nneon");
        assert(ug_status_to_wire(v, &cc, ug, &why) && ug[19] == 0x34 && ug[20] == 0x08 && ug[21] == 0x30 && ug[22] == 0xf8);   /* 2100, -2000: no insets */
        status_variant(v, "secondary Pink", "secondary Custom 2");
        assert(ug_status_to_wire(v, &cc, ug, &why) && ug[12] == 255 && ug[13] == 128 && ug[14] == 128);
        status_variant(v, "secondary Pink", "secondary Nobody");
        assert(!ug_status_to_wire(v, &cc, ug, &why) && why && !ug[0]);
        status_variant(v, "right Comet", "right Laser Show");
        assert(!ug_status_to_wire(v, &cc, ug, &why) && why);
        assert(!ug_status_to_wire("Underglow 2.0: on", &cc, ug, &why) && why);
        assert(!ug_status_to_wire(NULL, &cc, ug, &why) && why);
    }
    {
        float rgb[3];
        assert(ug_parse_color("#FF69B4", rgb) && rgb[0] == 1.0f && fabsf(rgb[1] - 105 / 255.0f) < 1e-6f);
        assert(ug_parse_color("255 105 180", rgb) && fabsf(rgb[2] - 180 / 255.0f) < 1e-6f);
        assert(ug_parse_color("0 1 0.5", rgb) && rgb[1] == 1.0f && rgb[2] == 0.5f);
        assert(!ug_parse_color("teal", rgb));
    }

    /* the effects: where the ring's lights sit, and a few colors (the rest match Underglow's own code; see the shim history for that check) */
    {
        ug_style s; ug_pixel px[UG_MAX_NEON]; ug_audio au; float rgb[3], level, p[3];
        unsigned char eff[4] = {UG_STATIC, UG_RAINBOW, UG_POLICE, UG_WAVE};
        memset(&au, 0, sizeof au);
        vec_ug(ug); ug_style_of(ug, &s);
        assert(s.side == 10 && s.front == 6 && fabsf(s.half_width - 0.85f) < 1e-6f && fabsf(s.zf - 1.6f) < 1e-6f && fabsf(s.zr + 1.4f) < 1e-6f);
        ug_edge_point(&s, 0, p);                   /* the front edge's first light: the car's left */
        assert(p[0] < -0.5f && fabsf(p[2] - 1.6f) < 1e-5f && fabsf(p[1] - 0.01f) < 1e-6f);
        ug_edge_point(&s, 6, p);                   /* the right side's first light, clear of the wheel arch */
        assert(fabsf(p[0] - 0.85f) < 1e-6f && p[2] < 1.6f - 0.8f + 1e-5f);
        ug_pixels(&s, eff, 0x0f, px, 32);
        assert(px[0].zone == UG_ZONE_FRONT && px[6].zone == UG_ZONE_RIGHT && px[16].zone == UG_ZONE_REAR && px[22].zone == UG_ZONE_LEFT);
        ug_effect_now(&s, &au, UG_STATIC, &px[0], 10.0, rgb, &level);
        assert(level == 1.0f && rgb[0] == 0.0f && rgb[1] == 1.0f && rgb[2] == 1.0f);
        ug_effect_now(&s, &au, UG_RAINBOW, &px[6], 0.0, rgb, &level);
        assert(level == 1.0f && rgb[0] == 1.0f && rgb[1] == 0.0f && rgb[2] == 0.0f);
        ug_effect_now(&s, &au, UG_POLICE, &px[22], 0.01, rgb, &level);   /* the left side: red, its turn */
        assert(rgb[0] == 1.0f && rgb[2] == 0.0f && level == 1.0f);
        ug_audio_frame(&au, s.speed, 3.0, 1000);
        for (i = 0; i < 4; i++) assert(au.lvl[i] >= 0.0f && au.lvl[i] <= 1.0f && au.peak[i] == au.lvl[i]);
    }

    /* NitroSystem's online rule */
    memset(&api, 0, sizeof api);
    api.size = sizeof api; api.wait_for_mods = fake_wait; api.get_interface = fake_iface; api.mod_version = fake_version;
    g_api = &api;
    nos_find();
    assert(g_nos_kind == NOS_SWITCH && g_blocked == 1 && !strcmp(g_who, "FH2MP") && !g_nos_allowed && strstr(g_log, "NitroSystem 2.0.0 found"));
    assert(nos_flags() == MODS_NOS_SWITCH);
    g_sess = 1; g_ctx = AD_FREE_ROAM; g_rt = 0;
    nos_rule_tick();
    assert(g_blocked == 1 && !g_nos_allowed);                                       /* the server has not said so */
    InterlockedExchange(&g_nos_server_ok, 1); InterlockedExchange64(&g_nos_server_at, (LONG64)GetTickCount64());
    tick_later();
    assert(g_blocked == 0 && g_nos_allowed && strstr(g_log, "nitro: NOS on (online Free Roam"));
    g_burning = 1; assert(nos_flags() == (MODS_NOS_SWITCH | MODS_NOS_ALLOWED | MODS_NOS_BURNING)); g_burning = 0;
    n = (unsigned)g_block_calls; tick_later(); assert(g_block_calls == (int)n);   /* nothing changed: not called again */
    g_ctx = 5; tick_later(); assert(g_blocked == 1 && strstr(g_log, "in a session, and the event context is not free roam"));
    g_ctx = 3; InterlockedExchange64(&g_nos_server_at, (LONG64)GetTickCount64()); tick_later();
    assert(g_blocked == 0 && strstr(g_log, "event context 3"));                     /* an online Free Roam lobby says 3: the server decides */
    g_ctx = AD_FREE_ROAM; InterlockedExchange64(&g_nos_server_at, (LONG64)GetTickCount64()); tick_later(); assert(g_blocked == 0);
    g_rt = 1; tick_later(); assert(g_blocked == 1);
    g_rt = -1; InterlockedExchange64(&g_nos_server_at, (LONG64)GetTickCount64()); tick_later(); assert(g_blocked == 1);   /* unreadable: off */
    g_rt = 0; InterlockedExchange64(&g_nos_server_at, (LONG64)GetTickCount64()); tick_later(); assert(g_blocked == 0);
    g_sess = 0; g_ctx = 3; tick_later(); assert(g_blocked == 1 && strstr(g_log, "solo, and the event context is not free roam"));   /* solo: the context alone */
    g_ctx = AD_FREE_ROAM; InterlockedExchange(&g_nos_server_ok, 0); tick_later();
    assert(g_blocked == 0 && g_nos_allowed && strstr(g_log, "solo Free Roam"));       /* solo Free Roam: no server needed */
    InterlockedExchange(&g_nos_server_ok, 1);
    g_sess = 1; InterlockedExchange(&g_nos_server_ok, 0); InterlockedExchange64(&g_nos_server_at, (LONG64)GetTickCount64()); tick_later();
    assert(g_blocked == 1);                                                         /* the server says event / Road Trip */
    InterlockedExchange(&g_nos_server_ok, 1); InterlockedExchange64(&g_nos_server_at, (LONG64)GetTickCount64() - NOS_SERVER_FRESH_MS - 10); tick_later();
    assert(g_blocked == 1);                                                         /* an old reply says nothing */
    /* No session ticket (a game started from Azimuth itself): the lighting hooks are off. The rule still runs on the frame step, without the
     * server and without sharing: NOS burns in solo Free Roam, not in events or network sessions (it stayed off for the whole game before). */
    {
        static const unsigned char frame[8] = {0x40, 0x56, 0x57, 0x41, 0x54, 0x41, 0x56, 0x41};
        g_fake_img = VirtualAlloc(NULL, NF_FRAME_RVA + 0x1000, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
        assert(g_fake_img);
        memcpy(g_fake_img + NF_FRAME_RVA, frame, sizeof frame);
        g_hook_ok = 1; g_hooked[0] = 0; g_log[0] = 0;
        g_nos_kind = NOS_UNKNOWN; g_nos_set = NULL; g_nos_active = NULL; g_blocked = -1;
        InterlockedExchange(&g_nos_allowed, 0); InterlockedExchange(&g_nos_server_ok, 0); InterlockedExchange64(&g_nos_server_at, 0);
        g_light_enabled = 0; g_ticket_ready = 0;
        patch_mods(NULL);
        assert(strstr(g_log, "no session ticket") && strstr(g_hooked, "mods: logic frame step|") && !strstr(g_hooked, "backfire") && !g_mods_share);
        for (n = 0; n < 200 && g_nos_kind != NOS_SWITCH; n++) Sleep(10);   /* the worker finds the switch once the mods have started */
        assert(g_nos_kind == NOS_SWITCH && g_blocked == 1);
        InterlockedExchange(&g_mods_enabled, 0);
        g_sess = 0; g_ctx = AD_FREE_ROAM; g_rt = 0;
        frame_later();
        assert(g_blocked == 0 && g_nos_allowed);                                    /* solo Free Roam */
        g_ctx = 5; frame_later(); assert(g_blocked == 1);                          /* an event */
        g_ctx = AD_FREE_ROAM; g_sess = 1; frame_later(); assert(g_blocked == 1);   /* a session: no server */
        g_sess = 0; frame_later(); assert(g_blocked == 0);
        assert(!strstr(g_log, "FH2MP_NO_MODSYNC"));                                 /* not set here */
        g_hook_ok = 0; g_fake_img = NULL; g_mods_img = NULL;
        Sleep(250);   /* the worker sees g_mods_enabled 0 within one 100 ms wait */
    }
    /* no NitroSystem: nothing to switch, no flags */
    g_have_nos = 0; g_nos_set = NULL; g_nos_active = NULL; g_log[0] = 0;
    nos_find(); assert(g_nos_kind == NOS_ABSENT && nos_flags() == 0 && strstr(g_log, "not loaded"));

    /* Underglow's status through the platform's command pipe */
    g_ug_loaded = 1;
    assert(ask_pipe(STATUS, ug) && !strcmp(g_asked, "Underglow status") && ug[0] == 1 && ug[1] == 0x0b && ug[2] == 15);
    assert(ask_pipe("info: Underglow\nneon on, primary color Cyan (0 1 1), secondary Pink, brightness 0.25, effects: front Rainbow Wave, right Comet, rear Police, "
                    "left Static, at 0.3 a second; parts on: front right rear left\n"
                    "shape: Side 10 Front 6 Rear 6 Height 0.01 FrontInset 0.5 RearInset 0.7 SideOffset -0.2 SideTrim 0.8 Range 1 Power 4 Inner 60 Outer 170\n"
                    "car 2183: half width 0.95 (from its lights), front 2.10, rear -2.00 (from its lights)\nneon: 48 light(s), lit\n"
                    "Underglow Kit: not in the garage (see platform.log); every part can light\n", ug) && ug[0] == 1 && ug[1] == 0x0f);
    g_log[0] = 0;
    assert(!ask_pipe("error: Underglow's command status crashed\n", ug) && !ug[0] && strstr(g_log, "not shared"));
    {
        wchar_t dir[MAX_PATH]; char text[2048];
        GetTempPathW(MAX_PATH, dir);
        lstrcpyW(g_ug_ini, dir); lstrcatW(g_ug_ini, L"fh2mp_test_Underglow.ini");
        WritePrivateProfileStringW(L"CustomColors", L"Color3", L"#FF69B4", g_ug_ini);
        WritePrivateProfileStringW(L"CustomColors", L"Name3", L"Hot Pink", g_ug_ini);
        status_variant(text, "secondary Pink", "secondary Hot Pink");
        assert(ask_pipe(text, ug) && ug[12] == 255 && ug[13] == 105 && ug[14] == 180);
        DeleteFileW(g_ug_ini);
    }
    g_ug_loaded = 0;
    assert(!ug_read(ug) && !ug[0]);

    /* the other players' states as the renderers see them: fresh, then too old */
    {
        mods_record r[1], got[MODS_MAX];
        memset(r, 0, sizeof r); r[0].owner = 3; r[0].car = 4; r[0].nos = MODS_NOS_BURNING;
        mods_store(r, 1, MODS_SERVER_NOS_OK, GetTickCount64());
        assert(mods_snapshot(got, GetTickCount64()) == 1 && got[0].owner == 3 && g_nos_server_ok);
        assert(mods_snapshot(got, GetTickCount64() + MODS_FRESH_MS + 1) == 0);
    }

    /* PoliceLightbars: the DLL's pattern, this player's switch from its ini, other players' bars by their owners' switches */
    {
        float a, b;
        lb_pattern(0, 1, &a, &b); assert(a == 1.0f && b == 0.0f);                       /* step 0: the first channel */
        lb_pattern(95, 1, &a, &b); assert(a == 0.0f && b == 0.0f);                      /* odd steps dark */
        lb_pattern(4 * 95, 1, &a, &b); assert(a == 0.0f && b == 1.0f);                  /* bit 2: the second */
        lb_pattern(6 * 95 + 94, 1, &a, &b); assert(a == 0.0f && b == 1.0f);
        lb_pattern(8 * 95, 1, &a, &b); assert(a == 1.0f && b == 0.0f);
        lb_pattern(0, 0, &a, &b); assert(a == 0.0f && b == 0.0f);                       /* off: dark */
    }
    {
        wchar_t dir[MAX_PATH];
        HANDLE h;
        FILETIME later;
        ULONGLONG t;
        assert(lb_flags() == 0);                                                        /* no DLL: nothing said */
        GetTempPathW(MAX_PATH, dir);
        lstrcpyW(g_lb_ini, dir); lstrcatW(g_lb_ini, L"fh2mp-test-PoliceLightbars.ini");
        WritePrivateProfileStringW(L"Lighting", L"PoliceLights", L"0", g_lb_ini);
        InterlockedExchange(&g_lb_loaded, 1);
        t = GetTickCount64();
        lb_read_switch(t);
        assert(g_lb_switch == 0 && lb_flags() == MODS_ADDON_LIGHTBARS && strstr(g_log, "Police lights are off"));
        WritePrivateProfileStringW(L"Lighting", L"PoliceLights", L"1", g_lb_ini);
        h = CreateFileW(g_lb_ini, FILE_WRITE_ATTRIBUTES, FILE_SHARE_READ | FILE_SHARE_WRITE, NULL, OPEN_EXISTING, 0, NULL);
        GetSystemTimeAsFileTime(&later); later.dwHighDateTime += 1; SetFileTime(h, NULL, NULL, &later); CloseHandle(h);
        lb_read_switch(t + 10);
        assert(g_lb_switch == 0);                                                       /* looked at about once a second */
        lb_read_switch(t + LB_INI_MS);
        assert(g_lb_switch == 1 && lb_flags() == (MODS_ADDON_LIGHTBARS | MODS_ADDON_LIGHTS_ON));
        DeleteFileW(g_lb_ini);
        InterlockedExchange(&g_lb_loaded, 0);
    }
    {
        /* a remote car (owner 7) whose presentation has one amber bar light, laid out as the game's (lightbars.inc, ug_remote.inc) */
        static unsigned char car[0x4d40], pres[0x2000], context[0x400], manager[0x40], beams[0x60], asset[0x4c00], instance[0x54];
        static unsigned char mapping[24], record[0x40], preset[0xc0], local[0x2000];
        void *instances[1] = {instance};
        ULONG_PTR vec[3];
        unsigned zero = 0;
        unsigned short type = LB_TYPE_A;
        float amber[3] = {0.865f, 0.378f, 0.010f}, range = 8.0625f, one = 1.0f, ch[2];
        unsigned char *img = (unsigned char *)(ULONG_PTR)0x140000000ull, *vt = img + CAR_PRES_VT1;
        mods_record r[1];
        FH2Context ctx;
        int seen_a = 0, seen_b = 0, seen_dark = 0;
        ULONGLONG start;
        memcpy(car + CAR_PRES_OFFSET, &(void *){pres}, 8);
        memcpy(pres, &vt, 8);
        memcpy(local, &vt, 8);
        memcpy(pres + UGR_PRES_CONTEXT, &(void *){context}, 8);
        memcpy(pres + UGR_PRES_ASSET, &(void *){asset}, 8);
        memcpy(context + UGR_CONTEXT_MANAGER, &(void *){manager}, 8);
        memcpy(manager + UGR_MGR_BEAMS, &(void *){beams}, 8);
        vec[0] = (ULONG_PTR)mapping; vec[1] = vec[0] + sizeof mapping; vec[2] = vec[1]; memcpy(manager + UGR_MGR_MAPPING, vec, sizeof vec);
        vec[0] = (ULONG_PTR)record; vec[1] = vec[0] + sizeof record; vec[2] = vec[1]; memcpy(beams, vec, sizeof vec);
        vec[0] = (ULONG_PTR)preset; vec[1] = vec[0] + sizeof preset; vec[2] = vec[1]; memcpy(beams + UGR_PRESET_POOL, vec, sizeof vec);
        vec[0] = (ULONG_PTR)instances; vec[1] = vec[0] + sizeof instances; vec[2] = vec[1]; memcpy(asset + UGR_ASSET_INSTANCES, vec, sizeof vec);
        memcpy(mapping, &zero, 4); memcpy(record + UGR_REC_PRESET, &zero, 4);
        memcpy(preset + UGR_PRE_RGB, amber, 12); memcpy(preset + UGR_PRE_RANGE, &range, 4);
        memcpy(instance + 4, &type, 2); memcpy(instance + 0x50, &zero, 4);
        assert(lb_has_bar(pres));
        g_lb_img = img;
        AcquireSRWLockExclusive(&g_light_lock);
        memset(g_light_cars, 0, sizeof g_light_cars);
        g_light_cars[0].car = car; g_light_cars[0].owner = 7; g_light_cars[0].id = 5; g_light_cars[0].seen = GetTickCount64();
        ReleaseSRWLockExclusive(&g_light_lock);
        memset(r, 0, sizeof r); r[0].owner = 7; r[0].car = 5; r[0].addons = MODS_ADDON_LIGHTBARS | MODS_ADDON_LIGHTS_ON;
        mods_store(r, 1, 0, GetTickCount64());
        memset(&ctx, 0, sizeof ctx);
        g_lb.mapped = 0;
        start = GetTickCount64();
        while (GetTickCount64() - start < 2 * 4 * LB_STEP_MS + 40) {                    /* a whole cycle: both channels lit in turn, dark between */
            mods_store(r, 1, 0, GetTickCount64());                                          /* the replies keep coming (every 50-200 ms) */
            memcpy(pres + LB_CHANNELS + 4 * LB_TYPE_A, &one, 4);                         /* the DLL's write, by this player's switch */
            memcpy(pres + LB_CHANNELS + 4 * LB_TYPE_B, &one, 4);
            ctx.r14 = (ULONG_PTR)pres;
            lb_check(&ctx, NULL);
            memcpy(ch, pres + LB_CHANNELS + 4 * LB_TYPE_A, 8);
            assert((ch[0] == 1.0f && ch[1] == 0.0f) || (ch[0] == 0.0f && ch[1] == 1.0f) || (ch[0] == 0.0f && ch[1] == 0.0f));
            seen_a |= ch[0] == 1.0f; seen_b |= ch[1] == 1.0f; seen_dark |= ch[0] == 0.0f && ch[1] == 0.0f;
            Sleep(5);
        }
        assert(seen_a && seen_b && seen_dark && strstr(g_log, "owner 7's car has a lightbar: flashing"));
        /* its owner turns the lights off: dark, whatever this player's switch made the DLL write */
        r[0].addons = MODS_ADDON_LIGHTBARS;
        mods_store(r, 1, 0, GetTickCount64());
        g_lb.mapped = 0;
        memcpy(pres + LB_CHANNELS + 4 * LB_TYPE_A, &one, 4);
        lb_check(&ctx, NULL);
        memcpy(ch, pres + LB_CHANNELS + 4 * LB_TYPE_A, 8);
        assert(ch[0] == 0.0f && ch[1] == 0.0f && strstr(g_log, "Police lights are off)"));
        /* a car that is not another player's (this player's own, an AI car): the DLL's channels stay */
        memcpy(local + LB_CHANNELS + 4 * LB_TYPE_A, &one, 4);
        ctx.r14 = (ULONG_PTR)local;
        lb_check(&ctx, NULL);
        memcpy(ch, local + LB_CHANNELS + 4 * LB_TYPE_A, 4);
        assert(ch[0] == 1.0f);
        /* a light of the bar's type with another range is not a bar: nothing written */
        range = 5.0f; memcpy(preset + UGR_PRE_RANGE, &range, 4);
        assert(!lb_has_bar(pres));
        memset(g_lb.car, 0, sizeof g_lb.car); g_lb.n = 0; g_lb.mapped = 0;
        memcpy(pres + LB_CHANNELS + 4 * LB_TYPE_A, &one, 4);
        ctx.r14 = (ULONG_PTR)pres;
        lb_check(&ctx, NULL);
        memcpy(ch, pres + LB_CHANNELS + 4 * LB_TYPE_A, 4);
        assert(ch[0] == 1.0f);
        AcquireSRWLockExclusive(&g_light_lock);
        memset(g_light_cars, 0, sizeof g_light_cars);
        ReleaseSRWLockExclusive(&g_light_lock);
    }
    puts("mods: ok");
    return 0;
}
