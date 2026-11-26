/* Licence plates online, for LicencePlates 1.0.0 by Philipp55112 (github.com/Philipp55112/fh2-licence-plate). Its files are never changed or
 * copied; the shim reads them and calls the mod's own plate generator.
 *
 * - This player's plate ([Plate] Text/Sticker/Hidden in PlateLight.ini) goes to the others in mod state v3 (mods_wire.h).
 * - Another player's car (type 3 at ForzaCar+0x4d08) gets its own plate, the way the mod gives the local car one: its scene's "\hzn\"
 *   becomes a load code, and the file hooks serve plate models, materials and textures made for its owner's text (pulled to a point when
 *   taken off, PlateHide.csv). Owner unknown, no mod there, or generation failed: HORIZON plate. A new plate is written over the old textures in memory (a plate taken off or put back shows on the next car).
 * FH2MP_NO_PLATES=1 turns other players' plates off. [C: the mod's source v1.0.0; G: not yet seen in a running game] */

#define PL_GEN_RVA 0x251f0u             /* PlateLight.dll 1.0.0: bool pled_generate(const std::string &data, const std::string &text, const std::string out[3], std::string &err) */
#define PL_RSM_RVA 0x11adee0u           /* the game's ReadSceneModel (record, reader, context): one model of a car scene */
#define PL_RS_RVA 0x11aecb0u            /* the game's ReadScene (scene, reader, context): the car scene that reads them */
#define PL_CAR_PLAYER 0x4d00u           /* ForzaCar: its CPlayer */
#define PL_CAR_TYPE 0x4d08u             /* ForzaCar: 0 the local player, 3 another player */
#define PL_TYPE_REMOTE 3
#define PL_LOADS 256                    /* other players' car scenes remembered (a ring) */
#define PL_TEXTS 64                     /* distinct plate texts with textures */
#define PL_CODES 12960u                 /* load codes: a digit and two of 0-9a-z */
#define PL_TEXT_CODES 360u              /* text codes: a digit and one of 0-9a-z */
#define PL_INI_MS 1000u
#define PL_OWNER_WAIT_MS 2000u          /* a loader thread waits this long for the owner of an unmapped car, and for its plate */
#define PL_GEN_WAIT_MS 15000u           /* and this long for its textures */
#define PL_SCENE_MS 15000u              /* the models of one car scene read within this time share its code */
#define PL_STACK_SCAN 0x10000u          /* bytes of the loader's stack searched for the loading presentation */
#define PL_HIDE_MAX 512

static const unsigned char g_pl_gen_code[19] = {0x41, 0x57, 0x41, 0x56, 0x41, 0x55, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x81, 0xec, 0x38, 0x0d, 0x00, 0x00};
static const unsigned char g_pl_rsm_code[15] = {0x40, 0x55, 0x56, 0x57, 0x41, 0x54, 0x41, 0x55, 0x41, 0x56, 0x41, 0x57, 0x48, 0x8b, 0xec};
static const unsigned char g_pl_rs_code[11] = {0x48, 0x8b, 0xc4, 0x48, 0x89, 0x50, 0x10, 0x48, 0x89, 0x48, 0x08};
static const char g_pl_dll_sha[] = "d7083b2b4c0b93bffec8f664506f78b6d95bfa8055976db2639a3bf42c391086";
static const char g_pl_b36[] = "0123456789abcdefghijklmnopqrstuvwxyz";
/* the mod's player textures, EU then US, each atlas, normal, gloss (its kSpNames), and the materials naming them */
static const char *const g_pl_tex[2][3] = {{"hzn_plate_atlas2", "hzn_plate_nrml3", "hzn_plate_glos3"}, {"hzn_us_atlas", "hzn_us_nrml", "hzn_us_glos"}};
static const wchar_t *const g_pl_mat[2] = {L"hzn_plate_lp3_sp.materialbin", L"hzn_plate_us_sp.materialbin"};

/* libc++'s std::string as the plugin's build lays it out (zig c++, x86_64-windows-gnu): byte 0 bit 0 set = long, then the size at +8 and the
 * characters at +0x10; short = size << 1 in byte 0 and the characters from byte 1 [C: the generator's disassembly at +0x25264]. */
typedef struct { unsigned long long word, size; const char *data; } pl_lcxx;
typedef unsigned char (*pl_gen_fn)(const pl_lcxx *data, const pl_lcxx *text, const pl_lcxx out[3], pl_lcxx *err);

typedef struct {
    char code[4];                       /* in place of "hzn" in its paths */
    char car[48];                       /* the car's folder name, lower case */
    void *car_obj, *pres;
    unsigned char owner;                /* 0 until told */
    signed char plate_state;            /* 0 not settled, 1 the owner's plate, -1 HORIZON */
    unsigned char plate[MODS_PLATE];
    int text;                           /* g_pl.text index, -1 none */
    ULONGLONG at;
} pl_load;
typedef struct {
    unsigned char fields[MODS_PLATE_FIELDS];
    void *car;                          /* each car its own textures (owners are renumbered between worlds): a new plate is written over them */
    char code[3];
    volatile LONG state[2];             /* EU, US: 0 not asked, 1 asked, 2 made, 3 failed */
    HANDLE done[2];
} pl_text;
static volatile LONG g_pl_live[256];    /* owner -> its plate text changed: wakes the worker's check of every car's textures */
static unsigned char pl_owner_of(void *car);
typedef struct { void *player; unsigned char owner; } pl_player;

static SRWLOCK g_pl_lock = SRWLOCK_INIT;
static struct {
    pl_load load[PL_LOADS];
    unsigned nload, next_code;
    pl_text text[PL_TEXTS];
    unsigned ntext;
    unsigned char owner_plate[256][MODS_PLATE];
    ULONGLONG owner_at[256];
    pl_player players[32];
    unsigned nplayers;
    unsigned scenes, remote, aliased, settled;
} g_pl;
static unsigned char *g_pl_img;
static pl_gen_fn g_pl_gen;
static volatile LONG g_pl_loaded;       /* the pinned plugin is loaded: this player's plate is read and sent */
static volatile LONG g_pl_remote;       /* other players' plates are drawn */
static wchar_t g_pl_ini[MAX_PATH + 40], g_pl_plugins[MAX_PATH + 40], g_pl_cache[MAX_PATH + 40];
static wchar_t g_pl_media[MAX_PATH + 40];   /* LicencePlates' own media folder ("" until the file hooks are in) */
static unsigned char g_pl_local[MODS_PLATE];
static DWORD g_pl_tls = TLS_OUT_OF_INDEXES;        /* set while the shim opens files itself */
static DWORD g_pl_scene_tls = TLS_OUT_OF_INDEXES;  /* the presentation of the car scene this thread reads (inside ReadScene), 1 none */
static HANDLE g_pl_wake;
static void *(*g_pl_rsm_orig)(void *, void *, void *);
static void *(*g_pl_rs_orig)(void *, void *, void *);
static HANDLE (WINAPI *g_pl_cfw)(LPCWSTR, DWORD, DWORD, LPSECURITY_ATTRIBUTES, DWORD, DWORD, HANDLE);
static DWORD (WINAPI *g_pl_gfa)(LPCWSTR);
static BOOL (WINAPI *g_pl_gfax)(LPCWSTR, GET_FILEEX_INFO_LEVELS, LPVOID);
static HANDLE (WINAPI *g_pl_fffx)(LPCWSTR, FINDEX_INFO_LEVELS, LPVOID, FINDEX_SEARCH_OPS, LPVOID, DWORD);
typedef struct { char rel[160]; unsigned long long ioff, icount, posoff; unsigned nr; unsigned long long rr[16][2]; } pl_hide;
static pl_hide *g_pl_hide;
static unsigned g_pl_nhide;

/* ---- small helpers (no C runtime) ---- */
static char pl_lower(char c) { return c >= 'A' && c <= 'Z' ? (char)(c + 32) : c; }
static wchar_t pl_wlower(wchar_t c) { return c >= L'A' && c <= L'Z' ? (wchar_t)(c + 32) : c; }

/* the position of `pat` (lower case ASCII) in `s` ignoring case, -1 none */
static int pl_wfind(const wchar_t *s, const char *pat)
{
    int i, k;
    for (i = 0; s[i]; i++) {
        for (k = 0; pat[k] && s[i + k] && pl_wlower(s[i + k]) == (wchar_t)(unsigned char)pat[k]; k++) {}
        if (!pat[k]) return i;
    }
    return -1;
}

static long long pl_find(const unsigned char *s, SIZE_T n, const char *pat, SIZE_T from)
{
    SIZE_T i, k, m = (SIZE_T)lstrlenA(pat);
    for (i = from; i + m <= n; i++) {
        for (k = 0; k < m && pl_lower((char)s[i + k]) == pat[k]; k++) {}
        if (k == m) return (long long)i;
    }
    return -1;
}

static int pl_tls_busy(void) { return g_pl_tls != TLS_OUT_OF_INDEXES && TlsGetValue(g_pl_tls) != NULL; }
static void pl_tls_set(int on) { if (g_pl_tls != TLS_OUT_OF_INDEXES) TlsSetValue(g_pl_tls, on ? (void *)1 : NULL); }

static unsigned char *pl_read_file(const wchar_t *path, DWORD *size)
{
    HANDLE f;
    LARGE_INTEGER n;
    unsigned char *d = NULL;
    DWORD got = 0;
    pl_tls_set(1);
    f = (g_pl_cfw ? g_pl_cfw : CreateFileW)(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_DELETE, NULL, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
    pl_tls_set(0);
    if (f == INVALID_HANDLE_VALUE) return NULL;
    if (GetFileSizeEx(f, &n) && n.QuadPart > 0 && n.QuadPart < (256ll << 20) && (d = HeapAlloc(GetProcessHeap(), 0, (SIZE_T)n.QuadPart)) != NULL &&
        (!ReadFile(f, d, (DWORD)n.QuadPart, &got, NULL) || got != (DWORD)n.QuadPart)) {
        HeapFree(GetProcessHeap(), 0, d);
        d = NULL;
    }
    CloseHandle(f);
    if (d) *size = got;
    return d;
}

static int pl_write_file(const wchar_t *path, const unsigned char *d, DWORD n)
{
    HANDLE f;
    DWORD put = 0;
    int ok;
    pl_tls_set(1);
    f = (g_pl_cfw ? g_pl_cfw : CreateFileW)(path, GENERIC_WRITE, 0, NULL, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
    pl_tls_set(0);
    if (f == INVALID_HANDLE_VALUE) return 0;
    ok = WriteFile(f, d, n, &put, NULL) && put == n;
    CloseHandle(f);
    return ok;
}

/* ---- this player's plate ---- */

/* PlateLight.ini's [Plate] as the plugin reads it (plate_text_ini, plate_want_ini) -> the wire state. Text (quotes are taken off) up to eight
 * fields: A-Z (either case), 0-9, space, {0}..{9} a sticker (the generator draws a number past 2 as 0); other characters are skipped. Without
 * a { and shorter than 8, the text is filled with spaces to 7 and [Plate] Sticker (0..2, else 0) goes in the 8th field. Hidden != 0: taken off. */
static void plates_parse(const wchar_t *text, int sticker, int hidden, unsigned char out[MODS_PLATE])
{
    wchar_t t[16];
    unsigned i, n = 0, f = 0, brace = 0, len = 0;
    for (i = 0; i < MODS_PLATE; i++) out[i] = 0;
    while (text[len] && len < 96) {
        if (text[len] == L'{') brace = 1;
        len++;
    }
    out[0] = MODS_PLATE_LOADED | (hidden ? MODS_PLATE_REMOVED : 0);
    if (!brace && len < 8) {
        for (i = 0; i < len; i++) t[i] = text[i];
        while (len < 7) t[len++] = L' ';
        if (sticker < 0 || sticker > 2) sticker = 0;
        t[7] = L'{'; t[8] = (wchar_t)(L'0' + sticker); t[9] = L'}'; t[10] = 0;
        text = t;
        len = 10;
    }
    for (i = 0; i < len && f < MODS_PLATE_FIELDS; i++) {
        wchar_t c = text[i];
        if (c == L'{' && i + 2 < len && text[i + 2] == L'}' && text[i + 1] >= L'0' && text[i + 1] <= L'9') {
            n = (unsigned)(text[i + 1] - L'0');
            out[1 + f++] = (unsigned char)(37 + (n > 2 ? 0 : n));
            i += 2;
            continue;
        }
        if (c >= L'a' && c <= L'z') c = (wchar_t)(c - 32);
        if (c >= L'A' && c <= L'Z') out[1 + f++] = (unsigned char)(1 + (c - L'A'));
        else if (c >= L'0' && c <= L'9') out[1 + f++] = (unsigned char)(27 + (c - L'0'));
        else if (c == L' ') out[1 + f++] = 0;
    }
}

/* The plate as the generator takes it: one character or "{n}" per field. -> its length. */
static unsigned plates_text(const unsigned char fields[MODS_PLATE_FIELDS], char out[32])
{
    unsigned i, n = 0;
    for (i = 0; i < MODS_PLATE_FIELDS; i++) {
        unsigned v = fields[i];
        if (v >= 37) { out[n++] = '{'; out[n++] = (char)('0' + v - 37); out[n++] = '}'; }
        else if (v >= 27) out[n++] = (char)('0' + v - 27);
        else if (v >= 1) out[n++] = (char)('A' + v - 1);
        else out[n++] = ' ';
    }
    out[n] = 0;
    return n;
}

/* This player's plate for the next request (the ini read again when its write time changed, about once a second): all zero without the mod. */
static void plates_local(unsigned char out[MODS_PLATE], ULONGLONG now)
{
    static ULONGLONG checked, stamp;
    static int seen;
    WIN32_FILE_ATTRIBUTE_DATA a;
    ULONGLONG t = 0;
    unsigned i;
    if (!g_pl_loaded) { for (i = 0; i < MODS_PLATE; i++) out[i] = 0; return; }
    if (!seen || now - checked >= PL_INI_MS) {
        checked = now;
        if (GetFileAttributesExW(g_pl_ini, GetFileExInfoStandard, &a)) t = (ULONGLONG)a.ftLastWriteTime.dwHighDateTime << 32 | a.ftLastWriteTime.dwLowDateTime;
        if (!seen || t != stamp) {
            wchar_t text[100];
            unsigned char p[MODS_PLATE];
            char shown[32];
            int changed = 0;
            stamp = t;
            GetPrivateProfileStringW(L"Plate", L"Text", L"HORIZON", text, 100, g_pl_ini);
            plates_parse(text, (int)GetPrivateProfileIntW(L"Plate", L"Sticker", 0, g_pl_ini), GetPrivateProfileIntW(L"Plate", L"Hidden", 0, g_pl_ini) != 0, p);
            for (i = 0; i < MODS_PLATE; i++) changed |= p[i] != g_pl_local[i];
            if (!seen || changed) {
                plates_text(p + 1, shown);
                log_begin();
                log_raw("plates: this player's plate \""); log_raw(shown);
                log_raw(p[0] & MODS_PLATE_REMOVED ? "\" (taken off) is shared\n" : "\" is shared\n");
            }
            for (i = 0; i < MODS_PLATE; i++) g_pl_local[i] = p[i];
            seen = 1;
        }
    }
    for (i = 0; i < MODS_PLATE; i++) out[i] = g_pl_local[i];
    {   /* the model this player drives now, so other games tell this player's car by it while it loads */
        void *car;
        int model = 0;
        AcquireSRWLockShared(&g_light_lock);
        car = g_light.local_hint;
        ReleaseSRWLockShared(&g_light_lock);
        if (car && read_game_memory((unsigned char *)car + 0x118, &model, 4) && model > 0 && model <= 0xffff) {
            out[10] = (unsigned char)model; out[11] = (unsigned char)(model >> 8);
        }
    }
}

/* The other players' plates from a v3 reply (the mod state worker). */
static void plates_store(const mods_record *records, unsigned count, ULONGLONG now)
{
    unsigned k, i, changed;
    int wake = 0;
    AcquireSRWLockExclusive(&g_pl_lock);
    for (k = 0; k < count; k++) {
        unsigned char *old = g_pl.owner_plate[records[k].owner];
        const unsigned char *p = records[k].plate;
        for (i = 1, changed = 0; i <= MODS_PLATE_FIELDS; i++) changed |= old[i] != p[i];
        if (g_pl.owner_at[records[k].owner] && (old[0] & p[0] & MODS_PLATE_LOADED) && changed) {
            InterlockedExchange(&g_pl_live[records[k].owner], 1);
            wake = 1;
        }
        for (i = 0; i < MODS_PLATE; i++) old[i] = p[i];
        g_pl.owner_at[records[k].owner] = now;
    }
    ReleaseSRWLockExclusive(&g_pl_lock);
    if (wake && g_pl_wake) SetEvent(g_pl_wake);
}

/* ---- PlateHide.csv: "rel;index offset;index count;start:count,...;position offset;lamp;shadow ranges" (its v3 header line) ---- */
static unsigned long long pl_num(const char **p)
{
    unsigned long long v = 0;
    while (**p >= '0' && **p <= '9') v = v * 10 + (unsigned)(*(*p)++ - '0');
    return v;
}

static void pl_load_hide(void)
{
    wchar_t path[MAX_PATH + 60];
    DWORD n = 0;
    unsigned char *d;
    const char *p, *end;
    lstrcpyW(path, g_pl_plugins); lstrcatW(path, L"\\PlateHide.csv");
    if (!(d = pl_read_file(path, &n))) return;
    g_pl_hide = HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, sizeof(pl_hide) * PL_HIDE_MAX);
    p = (const char *)d; end = p + n;
    while (g_pl_hide && p < end && g_pl_nhide < PL_HIDE_MAX) {
        const char *line = p;
        pl_hide *h = &g_pl_hide[g_pl_nhide];
        unsigned k = 0;
        while (p < end && *p != '\n') p++;
        if (p < end) p++;
        if (*line == '#') continue;
        while (line < p && *line != ';' && k < sizeof h->rel - 1) h->rel[k++] = pl_lower(*line++);
        h->rel[k] = 0;
        if (line >= p || *line++ != ';') continue;
        h->ioff = pl_num(&line); if (*line++ != ';') continue;
        h->icount = pl_num(&line); if (*line++ != ';') continue;
        while (h->nr < 16) {
            h->rr[h->nr][0] = pl_num(&line);
            if (*line != ':') break;
            line++;
            h->rr[h->nr][1] = pl_num(&line);
            h->nr++;
            if (*line != ',') break;
            line++;
        }
        while (line < p && *line != ';') line++;
        if (line >= p || *line++ != ';') continue;
        h->posoff = pl_num(&line);
        if (h->nr) g_pl_nhide++;
    }
    HeapFree(GetProcessHeap(), 0, d);
}

/* A plate model taken off: every vertex of the plate's index ranges at the first one's position (the plugin's v4.17 way). -> 1 when done. */
static int pl_hide_plate(const char *rel, unsigned char *d, DWORD n)
{
    unsigned i, r;
    SIZE_T rl = (SIZE_T)lstrlenA(rel);
    for (i = 0; i < g_pl_nhide; i++) {
        const pl_hide *h = &g_pl_hide[i];
        SIZE_T hl = (SIZE_T)lstrlenA(h->rel);
        unsigned nvert, first = 0xffffffffu;
        unsigned long long t;
        if (hl > rl || lstrcmpA(rel + rl - hl, h->rel)) continue;
        if (h->posoff < 16 || h->ioff + h->icount * 4 > n || h->posoff > n) return 0;
        mem_copy(&nvert, d + h->posoff - 16, 4);
        if (h->posoff + (unsigned long long)nvert * 12 > n) return 0;
        for (r = 0; r < h->nr; r++)
            for (t = h->rr[r][0]; t < h->rr[r][0] + h->rr[r][1] && t < h->icount; t++) {
                unsigned vi;
                mem_copy(&vi, d + h->ioff + t * 4, 4);
                if (vi >= nvert) continue;
                if (first == 0xffffffffu) first = vi;
                mem_copy(d + h->posoff + (unsigned long long)vi * 12, d + h->posoff + (unsigned long long)first * 12, 12);
            }
        return 1;
    }
    return 0;
}

/* ---- textures: the plugin's generator ---- */
static void pl_lcxx_set(pl_lcxx *s, const char *p)
{
    unsigned long long n = (unsigned long long)lstrlenA(p);
    s->word = ((n + 16) & ~15ull) | 1;
    s->size = n;
    s->data = p;
}

static void pl_tex_path(const pl_text *t, int us, int k, wchar_t *out)
{
    wchar_t name[40];
    wsprintfW(name, L"\\t%c%c_%s_%d.swatchbin", t->code[0], t->code[1], us ? L"us" : L"eu", k);
    lstrcpyW(out, g_pl_cache); lstrcatW(out, name);
}

/* Makes one text's textures of one kind into the cache (the worker). Through fixed work files, so the generator's per-file block cache
 * (plate_editor.cpp g_enc_cache, keyed by the output name) stays three entries per kind and only changed blocks are encoded again. */
static int pl_make(pl_text *t, int us)
{
    char data[3 * MAX_PATH], outs[3][3 * MAX_PATH], text[32];
    wchar_t wdata[MAX_PATH + 60], work[3][MAX_PATH + 60], final[MAX_PATH + 60];
    pl_lcxx sd, st, so[3], err = {0, 0, NULL};
    ULONGLONG t0 = GetTickCount64();
    unsigned char ok;
    int k;
    lstrcpyW(wdata, g_pl_plugins); lstrcatW(wdata, us ? L"\\PlateEditor_us.bin" : L"\\PlateEditor_eu.bin");
    if (!WideCharToMultiByte(CP_UTF8, 0, wdata, -1, data, sizeof data, NULL, NULL)) return 0;
    for (k = 0; k < 3; k++) {
        wchar_t name[32];
        wsprintfW(name, L"\\work_%s_%d.swatchbin", us ? L"us" : L"eu", k);
        lstrcpyW(work[k], g_pl_cache); lstrcatW(work[k], name);
        if (!WideCharToMultiByte(CP_UTF8, 0, work[k], -1, outs[k], sizeof outs[k], NULL, NULL)) return 0;
        pl_lcxx_set(&so[k], outs[k]);
    }
    plates_text(t->fields, text);
    pl_lcxx_set(&sd, data);
    pl_lcxx_set(&st, text);
    ok = g_pl_gen(&sd, &st, so, &err);
    for (k = 0; ok && k < 3; k++) {
        pl_tex_path(t, us, k, final);
        if (!MoveFileExW(work[k], final, MOVEFILE_REPLACE_EXISTING)) ok = 0;
    }
    log_begin();
    log_raw("plates: textures of \""); log_raw(text); log_raw(us ? "\" (US) " : "\" (EU) ");
    if (ok) { log_raw("made in "); log_dec((unsigned long)(GetTickCount64() - t0)); log_raw(" ms\n"); }
    else {
        log_raw("could not be made: ");
        if ((err.word & 1) && err.data && err.size && err.size < 200) {
            char e[201];
            unsigned i;
            for (i = 0; i < err.size; i++) e[i] = err.data[i];
            e[err.size] = 0;
            log_raw(e);
        } else log_raw(err.word ? "the generator's message is short" : "the generator gave no reason, or a file could not be moved");
        log_raw(" (that player's car keeps the HORIZON plate)\n");
    }
    return ok;
}

/* ---- a new plate on a car already on the road ----
 * Azimuth keeps a texture's data in ordinary memory and uploads what is written there (the plugin changes the player's own plate live the
 * same way, its live_scan / live_apply): the old textures' data is found in memory by samples of it, and the blocks that differ are written. */
#define PL_SWHDR 83u                    /* a swatchbin's header before its data */
#define PL_LIVE_COPIES 4
static DWORD g_pl_write_tls = TLS_OUT_OF_INDEXES;

static LONG CALLBACK pl_live_veh(EXCEPTION_POINTERS *ep)
{
    DWORD old;
    void *at;
    if (g_pl_write_tls == TLS_OUT_OF_INDEXES || !TlsGetValue(g_pl_write_tls) || ep->ExceptionRecord->ExceptionCode != EXCEPTION_ACCESS_VIOLATION)
        return EXCEPTION_CONTINUE_SEARCH;
    at = (void *)(ep->ExceptionRecord->ExceptionInformation[1] & ~(ULONG_PTR)4095);
    return VirtualProtect(at, 4096, PAGE_READWRITE, &old) ? EXCEPTION_CONTINUE_EXECUTION : EXCEPTION_CONTINUE_SEARCH;
}

/* 1 when at least 9 in 10 of the 64-byte blocks of [mem, mem+n) are `ref`'s. */
static int pl_mostly(ULONG_PTR mem, const unsigned char *ref, SIZE_T n, unsigned char *tmp)
{
    SIZE_T got = 0, j, same = 0, all = 0;
    if (!ReadProcessMemory(GetCurrentProcess(), (void *)mem, tmp, n, &got) || got != n) return 0;
    for (j = 0; j < n; j += 64, all++) same += mem_equal(tmp + j, ref + j, n - j < 64 ? n - j : 64);
    return same * 10 >= all * 9;
}

/* Where the game keeps `old` (n bytes of texture data): up to PL_LIVE_COPIES addresses. Our own buffers are skipped. */
static unsigned pl_find_copies(const unsigned char *old, SIZE_T n, const unsigned char *mine, SIZE_T mine_n, ULONG_PTR out[PL_LIVE_COPIES])
{
    static const unsigned frac[12] = {2, 10, 20, 30, 40, 50, 60, 70, 80, 88, 94, 98};
    SIZE_T off[12], i, j;
    unsigned ns = 0, found = 0, s;
    unsigned char *buf, *tmp;
    MEMORY_BASIC_INFORMATION mb;
    ULONG_PTR p;
    for (s = 0; s < 12; s++) {          /* a block with many different bytes at each place, so it is not padding */
        SIZE_T o0 = (n * frac[s] / 100) & ~(SIZE_T)63, best = o0, o;
        int bd = -1;
        for (o = o0; o + 64 <= n && o < o0 + 8192; o += 64) {
            unsigned char seen[256];
            int d = 0;
            memset(seen, 0, sizeof seen);
            for (j = 0; j < 64; j++) if (!seen[old[o + j]]) { seen[old[o + j]] = 1; d++; }
            if (d > bd) { bd = d; best = o; }
            if (d >= 40) break;
        }
        if (bd >= 24) off[ns++] = best;
    }
    if (!ns || !(buf = HeapAlloc(GetProcessHeap(), 0, (1 << 20) + 4096))) return 0;
    tmp = buf + (1 << 20);
    for (p = 0x10000; found < PL_LIVE_COPIES && p < 0x7ffffffff000ull && VirtualQuery((void *)p, &mb, sizeof mb); p = (ULONG_PTR)mb.BaseAddress + mb.RegionSize) {
        DWORD pr = mb.Protect & 0xff;
        ULONG_PTR b0 = (ULONG_PTR)mb.BaseAddress, e = b0 + mb.RegionSize, c;
        if (mb.State != MEM_COMMIT || mb.Type == MEM_IMAGE || (mb.Protect & (PAGE_GUARD | PAGE_WRITECOMBINE)) ||
            (pr != PAGE_READWRITE && pr != PAGE_READONLY && pr != PAGE_WRITECOPY && pr != PAGE_EXECUTE_READWRITE)) continue;
        if ((b0 <= (ULONG_PTR)old && (ULONG_PTR)old < e) || (mine && b0 <= (ULONG_PTR)mine && (ULONG_PTR)mine < e) || (b0 <= (ULONG_PTR)buf && (ULONG_PTR)buf < e)) continue;
        for (c = b0; c < e && found < PL_LIVE_COPIES; c += 1 << 20) {
            SIZE_T want = e - c < (1 << 20) ? e - c : (1 << 20), got = 0;
            if (!ReadProcessMemory(GetCurrentProcess(), (void *)c, buf, want, &got) || got < 64) break;
            for (i = 0; i + 64 <= got && found < PL_LIVE_COPIES; i += 64)
                for (s = 0; s < ns; s++) {
                    ULONG_PTR at = c + i, base = at - off[s], k;
                    unsigned f;
                    int dup = 0, all = 1;
                    if (*(const unsigned long long *)(buf + i) != *(const unsigned long long *)(old + off[s]) || !mem_equal(buf + i, old + off[s], 64) ||
                        (base & 0xff)) continue;
                    for (f = 0; f < found; f++) dup |= out[f] == base;
                    if (dup) continue;
                    for (k = 0; k < n && all; k += 4096) all = pl_mostly(base + k, old + k, n - k < 4096 ? n - k : 4096, tmp);
                    (void)mine_n;
                    if (all) out[found++] = base;
                    break;
                }
        }
    }
    HeapFree(GetProcessHeap(), 0, buf);
    return found;
}

/* Writes the blocks of `now` that differ from what is at `at` (n bytes). -> blocks written. */
static unsigned pl_write_blocks(ULONG_PTR at, const unsigned char *now, SIZE_T n)
{
    unsigned char cur[64];
    SIZE_T j, m;
    unsigned w = 0;
    TlsSetValue(g_pl_write_tls, (void *)1);
    for (j = 0; j < n; j += 64) {
        m = n - j < 64 ? n - j : 64;
        if (!read_game_memory((void *)(at + j), cur, m) || mem_equal(cur, now + j, m)) continue;
        mem_copy((void *)(at + j), now + j, m);
        w++;
    }
    TlsSetValue(g_pl_write_tls, NULL);
    return w;
}

static int pl_make(pl_text *t, int us);

/* Every car's textures against its owner's newest plate (its owner looked up now: owners are renumbered between worlds); textures already
 * made for a text that is no longer its owner's are made again for the new text and written over the old in memory. */
static void pl_live_reconcile(void)
{
    unsigned i, k, n;
    int us;
    unsigned char now[MODS_PLATE_FIELDS], owner;
    char shown[32];
    AcquireSRWLockShared(&g_pl_lock);
    n = g_pl.ntext;
    ReleaseSRWLockShared(&g_pl_lock);
    for (i = 0; i < n; i++) {
        pl_text *t = &g_pl.text[i];
        int fresh;
        if (!t->car || (t->state[0] != 2 && t->state[1] != 2) || !(owner = pl_owner_of(t->car))) continue;
        AcquireSRWLockShared(&g_pl_lock);
        fresh = g_pl.owner_at[owner] && GetTickCount64() - g_pl.owner_at[owner] < 10000 && (g_pl.owner_plate[owner][0] & MODS_PLATE_LOADED);
        for (k = 0; k < MODS_PLATE_FIELDS; k++) now[k] = g_pl.owner_plate[owner][1 + k];
        ReleaseSRWLockShared(&g_pl_lock);
        if (!fresh || mem_equal(t->fields, now, MODS_PLATE_FIELDS)) continue;
        plates_text(now, shown);
        for (us = 0; us < 2; us++) {
            unsigned char *old[3] = {NULL, NULL, NULL}, *neu[3] = {NULL, NULL, NULL};
            DWORD on[3] = {0, 0, 0}, nn[3] = {0, 0, 0};
            unsigned copies = 0, blocks = 0;
            wchar_t path[MAX_PATH + 80];
            if (t->state[us] != 2) continue;
            for (k = 0; k < 3; k++) { pl_tex_path(t, us, k, path); old[k] = pl_read_file(path, &on[k]); }
            AcquireSRWLockExclusive(&g_pl_lock);
            mem_copy(t->fields, now, MODS_PLATE_FIELDS);
            ReleaseSRWLockExclusive(&g_pl_lock);
            if (pl_make(t, us))
                for (k = 0; k < 3; k++) {
                    ULONG_PTR at[PL_LIVE_COPIES];
                    unsigned c, f;
                    pl_tex_path(t, us, k, path);
                    neu[k] = pl_read_file(path, &nn[k]);
                    if (!old[k] || !neu[k] || on[k] != nn[k] || on[k] <= PL_SWHDR + 4096) continue;
                    c = pl_find_copies(old[k] + PL_SWHDR, on[k] - PL_SWHDR, neu[k], nn[k], at);
                    for (f = 0; f < c; f++) blocks += pl_write_blocks(at[f], neu[k] + PL_SWHDR, on[k] - PL_SWHDR);
                    copies += c;
                }
            for (k = 0; k < 3; k++) { if (old[k]) HeapFree(GetProcessHeap(), 0, old[k]); if (neu[k]) HeapFree(GetProcessHeap(), 0, neu[k]); }
            log_begin();
            log_raw("plates: owner "); log_dec(owner); log_raw("'s new plate \""); log_raw(shown); log_raw(us ? "\" (US): " : "\" (EU): ");
            log_dec(copies); log_raw(" texture copies found in memory, "); log_dec(blocks);
            log_raw(copies ? " blocks written\n" : " blocks written (not found: it shows on that player's next car)\n");
        }
    }
}

static DWORD WINAPI pl_worker(void *unused)
{
    (void)unused;
    if (g_pl_write_tls == TLS_OUT_OF_INDEXES) g_pl_write_tls = TlsAlloc();
    AddVectoredExceptionHandler(1, pl_live_veh);
    for (;;) {
        unsigned i;
        int us, did = 0;
        WaitForSingleObject(g_pl_wake, 1000);
        {   /* a plate changed (a reply said so), else every 3 s */
            static ULONGLONG last;
            int any = 0;
            for (i = 1; i < 255; i++) any |= InterlockedExchange(&g_pl_live[i], 0) != 0;
            if (any || GetTickCount64() - last >= 3000) { last = GetTickCount64(); pl_live_reconcile(); }
        }
        for (i = 0; i < PL_TEXTS; i++)
            for (us = 0; us < 2; us++) {
                pl_text *t;
                AcquireSRWLockShared(&g_pl_lock);
                t = i < g_pl.ntext ? &g_pl.text[i] : NULL;
                ReleaseSRWLockShared(&g_pl_lock);
                if (!t || InterlockedCompareExchange(&t->state[us], 1, 1) != 1) continue;
                InterlockedExchange(&t->state[us], pl_make(t, us) ? 2 : 3);
                SetEvent(t->done[us]);
                did = 1;
            }
        (void)did;
    }
    return 0;
}

/* The car's textures with these fields (made the first time they are asked): the index, -1 when the table is full. */
static int pl_text_for(void *car, const unsigned char fields[MODS_PLATE_FIELDS])
{
    unsigned i, k;
    int found = -1;
    AcquireSRWLockExclusive(&g_pl_lock);
    for (i = 0; i < g_pl.ntext && found < 0; i++) {
        for (k = 0; k < MODS_PLATE_FIELDS && g_pl.text[i].fields[k] == fields[k]; k++) {}
        if (k == MODS_PLATE_FIELDS && g_pl.text[i].car == car) found = (int)i;
    }
    if (found < 0 && g_pl.ntext < PL_TEXTS && g_pl.ntext < PL_TEXT_CODES) {
        pl_text *t = &g_pl.text[g_pl.ntext];
        t->car = car;
        for (k = 0; k < MODS_PLATE_FIELDS; k++) t->fields[k] = fields[k];
        t->code[0] = g_pl_b36[g_pl.ntext / 36 % 10]; t->code[1] = g_pl_b36[g_pl.ntext % 36]; t->code[2] = 0;
        t->state[0] = t->state[1] = 0;
        t->done[0] = CreateEventW(NULL, TRUE, FALSE, NULL);
        t->done[1] = CreateEventW(NULL, TRUE, FALSE, NULL);
        if (t->done[0] && t->done[1]) found = (int)g_pl.ntext++;
    }
    ReleaseSRWLockExclusive(&g_pl_lock);
    return found;
}

/* Waits for a text's textures of one kind (asking for them first). -> 1 made. */
static int pl_text_ready(int text, int us)
{
    pl_text *t = &g_pl.text[text];
    if (InterlockedCompareExchange(&t->state[us], 1, 0) == 0) SetEvent(g_pl_wake);
    if (t->state[us] == 1) WaitForSingleObject(t->done[us], PL_GEN_WAIT_MS);
    return t->state[us] == 2;
}

/* ---- which car a scene is ---- */

/* The car scene being read: the first CarPresentation pointer that is on the loader's stack twice, 0x90 bytes apart. */
static unsigned char *pl_scene_pres(void)
{
    volatile ULONG_PTR anchor = 0;
    ULONG_PTR sp = (ULONG_PTR)&anchor & ~(ULONG_PTR)7, top = (ULONG_PTR)((NT_TIB *)NtCurrentTeb())->StackBase, end = sp + PL_STACK_SCAN, i;
    if (end > top) end = top;
    for (i = sp; i + 0x98 <= end; i += 8) {
        ULONG_PTR v = *(const ULONG_PTR *)i;
        unsigned char *vt = NULL;
        if (v < 0x10000 || (v & 7) || v != *(const ULONG_PTR *)(i + 0x90)) continue;
        if (read_game_memory((void *)v, &vt, 8) && (vt == g_pl_img + CAR_PRES_VT1 || vt == g_pl_img + CAR_PRES_VT2)) return (unsigned char *)v;
    }
    return NULL;
}

static unsigned char pl_owner_of(void *car);

/* Other players' cars as ForzaCar::Update sees them (nos_flames.inc's hook), so a car is known before its owner's predictions map it. */
#define PL_SEEN 32
#define PL_CAR_MODEL 0x118u            /* ForzaCar: Data_Car.Id */
static SRWLOCK g_pl_seen_lock = SRWLOCK_INIT;
static struct { void *car; ULONGLONG at; } g_pl_seen[PL_SEEN];

static void pl_note_car(void *car)
{
    int type = -1;
    unsigned i, slot = PL_SEEN;
    ULONGLONG now;
    if (!g_pl_remote || !read_game_memory((unsigned char *)car + PL_CAR_TYPE, &type, 4) || type != PL_TYPE_REMOTE ||
        !TryAcquireSRWLockExclusive(&g_pl_seen_lock)) return;
    now = GetTickCount64();
    for (i = 0; i < PL_SEEN; i++) {
        if (g_pl_seen[i].car == car) { slot = i; break; }
        if (slot == PL_SEEN && (!g_pl_seen[i].car || now - g_pl_seen[i].at > 60000)) slot = i;
    }
    if (slot < PL_SEEN) { g_pl_seen[slot].car = car; g_pl_seen[slot].at = now; }
    ReleaseSRWLockExclusive(&g_pl_seen_lock);
}

/* 1 when the car's presentation is `pres`, straight or through its deferred presentation (as the plugin tells a scene's car). */
static int pl_car_has_pres(void *car, unsigned char *pres)
{
    unsigned char *p = NULL, *vt = NULL, *q = NULL;
    if (!read_game_memory((unsigned char *)car + CAR_PRES_OFFSET, &p, 8) || !p) return 0;
    if (p == pres) return 1;
    return read_game_memory(p, &vt, 8) && vt == g_pl_img + CAR_DEFERRED_PRES_VT && read_game_memory(p + 8, &q, 8) && q == pres;
}

/* The only other player whose newest plate (within 10 s) names this car's model; 0 when none or more than one does. */
static unsigned char pl_owner_by_model(void *car)
{
    int model = 0;
    unsigned k, found = 0;
    ULONGLONG now = GetTickCount64();
    if (!read_game_memory((unsigned char *)car + PL_CAR_MODEL, &model, 4) || model <= 0 || model > 0xffff) return 0;
    AcquireSRWLockShared(&g_pl_lock);
    for (k = 1; k < 255; k++) {
        const unsigned char *p = g_pl.owner_plate[k];
        if (!g_pl.owner_at[k] || now - g_pl.owner_at[k] > 10000 || !(p[0] & MODS_PLATE_LOADED) || (p[10] | p[11] << 8) != model) continue;
        found = found ? 255 : k;
    }
    ReleaseSRWLockShared(&g_pl_lock);
    return found == 255 ? 0 : (unsigned char)found;
}

/* Another player's car whose presentation `pres` is: from the remote car table (with its owner), the cars ForzaCar::Update showed, or a
 * ForzaCar pointer in the presentation whose type is another player's (owner 0: not told yet). NULL for any other car. */
static void *pl_remote_car(unsigned char *pres, unsigned char *owner)
{
    unsigned i;
    void *car = NULL;
    *owner = 0;
    AcquireSRWLockShared(&g_pl_seen_lock);
    for (i = 0; i < PL_SEEN && !car; i++)
        if (g_pl_seen[i].car && pl_car_has_pres(g_pl_seen[i].car, pres)) car = g_pl_seen[i].car;
    ReleaseSRWLockShared(&g_pl_seen_lock);
    if (car) {
        int type = -1;
        if (!read_game_memory((unsigned char *)car + PL_CAR_TYPE, &type, 4) || type != PL_TYPE_REMOTE) return NULL;
        *owner = pl_owner_of(car);
        return car;
    }
    AcquireSRWLockShared(&g_light_lock);
    for (i = 0; i < 32 && !car; i++)
        if (g_light_cars[i].car && g_light_cars[i].owner && g_light_cars[i].owner < 255 && car_presentation(g_pl_img, g_light_cars[i].car) == pres) {
            car = g_light_cars[i].car;
            *owner = (unsigned char)g_light_cars[i].owner;
        }
    ReleaseSRWLockShared(&g_light_lock);
    if (car) return car;
    for (i = 0; i < 0x400 / 8; i++) {
        unsigned char *q = NULL, *vt = NULL;
        int type = -1;
        if (!read_game_memory(pres + i * 8, &q, 8) || (ULONG_PTR)q < 0x10000 || ((ULONG_PTR)q & 7) || !read_game_memory(q, &vt, 8) ||
            vt != g_pl_img + NF_FORZACAR_VT_RVA) continue;
        if (read_game_memory(q + PL_CAR_TYPE, &type, 4) && type == PL_TYPE_REMOTE) return q;
        return NULL;
    }
    return NULL;
}

/* The owner of a car: the remote car table, else the owner of its CPlayer (learned from the table: a player keeps it from car to car), else
 * the one player whose plate names its model. 0 not known. */
static unsigned char pl_owner_of(void *car)
{
    unsigned i;
    void *player = NULL;
    unsigned char owner = 0;
    read_game_memory((unsigned char *)car + PL_CAR_PLAYER, &player, 8);
    AcquireSRWLockShared(&g_light_lock);
    for (i = 0; i < 32; i++) {
        void *p = NULL;
        if (!g_light_cars[i].car || !g_light_cars[i].owner || g_light_cars[i].owner > 254) continue;
        if (g_light_cars[i].car == car) owner = (unsigned char)g_light_cars[i].owner;
        if (read_game_memory((unsigned char *)g_light_cars[i].car + PL_CAR_PLAYER, &p, 8) && p) {
            unsigned k;
            AcquireSRWLockExclusive(&g_pl_lock);
            for (k = 0; k < g_pl.nplayers && g_pl.players[k].player != p; k++) {}
            if (k == g_pl.nplayers && k < 32) g_pl.nplayers++;
            if (k < 32) { g_pl.players[k].player = p; g_pl.players[k].owner = (unsigned char)g_light_cars[i].owner; }
            ReleaseSRWLockExclusive(&g_pl_lock);
        }
    }
    ReleaseSRWLockShared(&g_light_lock);
    if (owner) return owner;
    if (player) {
        AcquireSRWLockShared(&g_pl_lock);
        for (i = 0; i < g_pl.nplayers; i++) if (g_pl.players[i].player == player) owner = g_pl.players[i].owner;
        ReleaseSRWLockShared(&g_pl_lock);
    }
    return owner ? owner : pl_owner_by_model(car);
}

/* ---- the scene hooks ---- */

/* A car scene is read: its presentation is found here, from the frames above ReadScene (where the plugin looks), for its models' reads. */
static void *pl_rs(void *scene, void *reader, void *ctx)
{
    void *before, *r;
    unsigned char *pres;
    if (!g_pl_remote || g_pl_scene_tls == TLS_OUT_OF_INDEXES) return g_pl_rs_orig(scene, reader, ctx);
    pres = pl_scene_pres();
    before = TlsGetValue(g_pl_scene_tls);
    TlsSetValue(g_pl_scene_tls, pres ? pres : (void *)1);
    r = g_pl_rs_orig(scene, reader, ctx);
    TlsSetValue(g_pl_scene_tls, before);
    return r;
}

static void *pl_rsm(void *rec, void *reader, void *ctx)
{
    void *r = g_pl_rsm_orig(rec, reader, ctx);
    unsigned char *s = (unsigned char *)rec + 0x18, *txt, *pres;
    unsigned long long len = 0, cap = 0;
    char path[300], car[48];
    long long hz;
    unsigned i, k, c0, c1;
    unsigned char owner = 0;
    void *obj;
    pl_load *ld = NULL;
    int fresh = 0;
    if (!g_pl_remote) return r;
    if (!read_game_memory(s + 0x10, &len, 8) || !read_game_memory(s + 0x18, &cap, 8) || len < 24 || len >= sizeof path) return r;
    txt = s;
    if (cap >= 16 && !read_game_memory(s, &txt, 8)) return r;
    if (!read_game_memory(txt, path, (SIZE_T)len)) return r;
    path[len] = 0;
    if ((hz = pl_find((unsigned char *)path, (SIZE_T)len, "\\scene\\exterior\\hzn\\", 0)) < 0 &&
        (hz = pl_find((unsigned char *)path, (SIZE_T)len, "\\scene\\exterior\\hzp\\", 0)) < 0) return r;
    {
        long long cc = pl_find((unsigned char *)path, (SIZE_T)len, "\\cars\\", 0);
        if (cc < 0) return r;
        c0 = (unsigned)cc + 6;
        for (c1 = c0; c1 < len && path[c1] != '\\'; c1++) {}
        if (c1 - c0 >= sizeof car) return r;
        for (k = 0; c0 + k < c1; k++) car[k] = pl_lower(path[c0 + k]);
        car[k] = 0;
    }
    InterlockedIncrement((volatile LONG *)&g_pl.scenes);
    pres = g_pl_scene_tls != TLS_OUT_OF_INDEXES ? (unsigned char *)TlsGetValue(g_pl_scene_tls) : NULL;
    if (!pres) pres = pl_scene_pres();          /* a model read outside a scene read (not seen in the plugin's logs) */
    else if (pres == (unsigned char *)1) pres = NULL;
    if (!pres || !(obj = pl_remote_car(pres, &owner))) return r;
    {
        ULONGLONG now = GetTickCount64();
        AcquireSRWLockExclusive(&g_pl_lock);
        for (i = 0; i < g_pl.nload && i < PL_LOADS; i++) {
            pl_load *l = &g_pl.load[i];
            if (l->pres == pres && l->car_obj == obj && !lstrcmpA(l->car, car) && now - l->at < PL_SCENE_MS) { ld = l; break; }
        }
        if (!ld && g_pl.next_code < PL_CODES) {
            unsigned code = g_pl.next_code++;
            fresh = 1;
            ld = &g_pl.load[g_pl.nload++ % PL_LOADS];
            memset(ld, 0, sizeof *ld);
            ld->code[0] = g_pl_b36[code / 1296 % 10]; ld->code[1] = g_pl_b36[code / 36 % 36]; ld->code[2] = g_pl_b36[code % 36];
            lstrcpyA(ld->car, car);
            ld->car_obj = obj; ld->pres = pres; ld->owner = owner; ld->text = -1; ld->at = now;
            g_pl.remote++;
        }
        if (ld) {
            for (k = 0; k < 3; k++) {
                char ch = ld->code[k];
                WriteProcessMemory(GetCurrentProcess(), txt + hz + 16 + k, &ch, 1, NULL);
            }
            ld->at = now;
            g_pl.aliased++;
        }
        ReleaseSRWLockExclusive(&g_pl_lock);
    }
    if (ld && fresh && g_pl.remote <= 40) {
        log_begin();
        log_raw("plates: another player's car "); log_raw(car); log_raw(" (owner ");
        if (owner) log_dec(owner); else log_raw("not known yet");
        log_raw(") is read as "); log_raw(ld->code); log_raw(": its plate comes from its owner's state\n");
    } else if (!ld) {
        static volatile LONG told;
        if (!InterlockedExchange(&told, 1)) { log_begin(); log_raw("plates: no load codes left: other players' cars keep the HORIZON plate from now on\n"); }
    }
    return r;
}

/* ---- the file hooks ---- */

/* The load whose code is at path[at..at+3) (a digit and two of 0-9a-z), or NULL. */
static pl_load *pl_load_at(const wchar_t *path, int at)
{
    unsigned i;
    pl_load *found = NULL;
    char c[4];
    for (i = 0; i < 3; i++) c[i] = (char)pl_wlower(path[at + i]);
    c[3] = 0;
    if (c[0] < '0' || c[0] > '9') return NULL;
    AcquireSRWLockShared(&g_pl_lock);
    for (i = 0; i < PL_LOADS && i < g_pl.nload; i++)
        if (g_pl.load[i].code[0] == c[0] && g_pl.load[i].code[1] == c[1] && g_pl.load[i].code[2] == c[2]) { found = &g_pl.load[i]; break; }
    ReleaseSRWLockShared(&g_pl_lock);
    return found;
}

/* Settles a load's plate: its owner (waiting a little for one not told yet) and the owner's newest plate. */
static void pl_settle(pl_load *ld)
{
    ULONGLONG t0 = GetTickCount64();
    unsigned char owner, p[MODS_PLATE];
    unsigned i;
    int have = 0, text, mine = 0;
    if (ld->plate_state) return;
    for (;;) {
        owner = ld->owner ? ld->owner : pl_owner_of(ld->car_obj);
        if (owner) {
            AcquireSRWLockShared(&g_pl_lock);
            if (g_pl.owner_at[owner]) { have = 1; for (i = 0; i < MODS_PLATE; i++) p[i] = g_pl.owner_plate[owner][i]; }
            ReleaseSRWLockShared(&g_pl_lock);
        }
        if (have || GetTickCount64() - t0 >= PL_OWNER_WAIT_MS) break;
        Sleep(50);
    }
    text = have && (p[0] & MODS_PLATE_LOADED) ? pl_text_for(ld->car_obj, p + 1) : -1;
    AcquireSRWLockExclusive(&g_pl_lock);
    if (!ld->plate_state) {
        mine = 1;
        ld->owner = owner;
        if (text >= 0) {
            for (i = 0; i < MODS_PLATE; i++) ld->plate[i] = p[i];
            ld->text = text;
        }
        ld->plate_state = text >= 0 ? 1 : -1;     /* last: the plate and text are there before anyone reads the state */
    }
    ReleaseSRWLockExclusive(&g_pl_lock);
    if (mine && InterlockedIncrement((volatile LONG *)&g_pl.settled) <= 40) {
        char shown[32];
        log_begin();
        log_raw("plates: car "); log_raw(ld->car); log_raw(" ("); log_raw(ld->code); log_raw(") owner ");
        if (owner) log_dec(owner); else log_raw("unknown");
        if (ld->plate_state == 1) {
            plates_text(ld->plate + 1, shown);
            log_raw(": plate \""); log_raw(shown); log_raw(ld->plate[0] & MODS_PLATE_REMOVED ? "\", taken off\n" : "\"\n");
        } else log_raw(!owner ? ": not told while the car loaded, HORIZON plate\n" :
                       have && (p[0] & MODS_PLATE_LOADED) ? ": no room for another plate text, HORIZON plate\n" :
                       have ? ": no LicencePlates there, HORIZON plate\n" : ": no plate from its owner yet (an older server or shim), HORIZON plate\n");
    }
}

/* path with `n` characters at `at` replaced by `with` (ASCII) */
static void pl_swap(const wchar_t *path, int at, const char *with, unsigned n, wchar_t *out, unsigned cap)
{
    unsigned i;
    lstrcpynW(out, path, (int)cap);
    for (i = 0; i < n; i++) out[at + i] = (wchar_t)(unsigned char)with[i];
}

/* path with its file name (after the last \) replaced by `name` */
static void pl_rename(const wchar_t *path, const wchar_t *name, wchar_t *out, unsigned cap)
{
    int i, last = -1;
    lstrcpynW(out, path, (int)cap - 64);
    for (i = 0; out[i]; i++) if (out[i] == L'\\' || out[i] == L'/') last = i;
    out[last + 1] = 0;
    lstrcatW(out, name);
}

enum { PL_NONE, PL_MODEL, PL_MATERIAL, PL_TEXTURE, PL_RELOCATE };
typedef struct { int kind, us, k, text; pl_load *ld; wchar_t real[MAX_PATH + 80]; } pl_file;

/* What a path the game asks for is to us: one of our cars' plate models or materials (real: the file it stands for), or one of our textures
 * (real: the mod's own player texture of that kind, for its size). */
static int pl_classify_ours(const wchar_t *n, pl_file *f)
{
    int at, i, k, us;
    f->kind = PL_NONE;
    if (!g_pl_remote) return PL_NONE;
    if ((at = pl_wfind(n, "\\scene\\exterior\\")) >= 0 && n[at + 19] == L'\\' && (f->ld = pl_load_at(n, at + 16)) != NULL) {
        pl_swap(n, at + 16, "hzn", 3, f->real, MAX_PATH + 80);
        return f->kind = PL_MODEL;
    }
    if ((at = pl_wfind(n, "\\materials\\badges\\")) >= 0 && pl_wfind(n + at + 18, "_plate_") == 3 && (f->ld = pl_load_at(n, at + 18)) != NULL) {
        f->us = pl_wfind(n + at + 18, "_plate_us_") == 3;
        pl_swap(n, at + 18, "hzn", 3, f->real, MAX_PATH + 80);
        return f->kind = PL_MATERIAL;
    }
    if (pl_wfind(n, "\\textures\\hzn\\") >= 0 && (at = pl_wfind(n, ".swatchbin")) >= 4 && n[at - 3] == L'_' && !n[at + 10])
        for (us = 0; us < 2; us++)
            for (k = 0; k < 3; k++) {
                int len = lstrlenA(g_pl_tex[us][k]), start = at - 3 - len;
                char c0 = (char)pl_wlower(n[at - 2]), c1 = (char)pl_wlower(n[at - 1]);
                if (start < 1 || n[start - 1] != L'\\' || pl_wfind(n + start, g_pl_tex[us][k]) != 0) continue;
                AcquireSRWLockShared(&g_pl_lock);
                for (i = 0; i < (int)g_pl.ntext; i++)
                    if (g_pl.text[i].code[0] == c0 && g_pl.text[i].code[1] == c1) break;
                k = i < (int)g_pl.ntext ? k : -1;
                ReleaseSRWLockShared(&g_pl_lock);
                if (k < 0) return PL_NONE;
                f->us = us; f->k = k; f->text = i;
                pl_swap(n, at - 2, "sp", 2, f->real, MAX_PATH + 80);
                return f->kind = PL_TEXTURE;
            }
    return PL_NONE;
}

/* Extra Options finds a mod's files from a list it makes at start, so the plugin's "\hzp\" names and ours are not in it, and it looks for
 * them in plugins' media folders instead (seen: Weather Control's). A "...\media\cars\..." path outside LicencePlates' media folder that is
 * one of those is sent to the same file in LicencePlates' media folder: PL_RELOCATE (the plugin's, real = that path) or one of ours. */
static int pl_classify(const wchar_t *n, pl_file *f)
{
    wchar_t moved[MAX_PATH + 80];
    int i, rest = -1, ml;
    f->kind = PL_NONE;
    if (!n || !g_pl_media[0] || pl_tls_busy()) return PL_NONE;
    for (i = 0; n[i]; i++)
        if (n[i] == L'\\' && pl_wfind(n + i, "\\media\\cars\\") == 0) rest = i + 7;
    ml = lstrlenW(g_pl_media);
    if (rest > 0 && !(rest - 1 == ml && CompareStringOrdinal(n, ml, g_pl_media, ml, TRUE) == CSTR_EQUAL) &&
        ml + lstrlenW(n + rest) + 2 < MAX_PATH + 80) {
        lstrcpyW(moved, g_pl_media); lstrcatW(moved, L"\\"); lstrcatW(moved, n + rest);
        if (pl_classify_ours(moved, f) != PL_NONE) return f->kind;
        if (pl_wfind(moved, "\\scene\\exterior\\hzp\\") >= 0 || pl_wfind(moved, "\\materials\\badges\\hzp_plate_") >= 0) {
            lstrcpyW(f->real, moved);
            return f->kind = PL_RELOCATE;
        }
        return PL_NONE;
    }
    return pl_classify_ours(n, f);
}

/* Opens a file we wrote the way the game asked for its own (deleted when the game closes it, when `once`). */
static HANDLE pl_open_as(const wchar_t *path, DWORD a, DWORD sh, LPSECURITY_ATTRIBUTES sa, DWORD f, HANDLE t, int once)
{
    HANDLE h;
    pl_tls_set(1);
    h = g_pl_cfw(path, a, sh | (once ? FILE_SHARE_DELETE : 0), sa, OPEN_EXISTING, f | (once ? FILE_FLAG_DELETE_ON_CLOSE : 0), t);
    pl_tls_set(0);
    return h;
}

/* The car's plate model: its plate material names turned to the load's, and its plate pulled to a point when its owner took it off. */
static HANDLE pl_open_model(pl_file *f, DWORD a, DWORD sh, LPSECURITY_ATTRIBUTES sa, DWORD fl, HANDLE t)
{
    DWORD n = 0;
    unsigned char *d = pl_read_file(f->real, &n);
    long long at = 0;
    wchar_t out[MAX_PATH + 80], name[80];
    char rel[200];
    int i, hidden = 0;
    static volatile LONG serial;
    HANDLE h;
    if (!d) return INVALID_HANDLE_VALUE;
    pl_settle(f->ld);
    for (i = 0; i < 2; i++)
        for (at = 0; (at = pl_find(d, n, i ? "\\hzn_plate_us_" : "\\hzn_plate_eu_", (SIZE_T)at)) >= 0; at += 14)
            if (f->ld->plate_state == 1) { d[at + 1] = (unsigned char)f->ld->code[0]; d[at + 2] = (unsigned char)f->ld->code[1]; d[at + 3] = (unsigned char)f->ld->code[2]; }
    if (f->ld->plate_state == 1 && (f->ld->plate[0] & MODS_PLATE_REMOVED)) {
        /* the table's paths are relative to media: cars\<car>\scene\exterior\hzn\<file> */
        int c = pl_wfind(f->real, "\\cars\\");
        if (c >= 0 && WideCharToMultiByte(CP_UTF8, 0, f->real + c + 1, -1, rel, sizeof rel, NULL, NULL) > 0) {
            for (i = 0; rel[i]; i++) rel[i] = rel[i] == '/' ? '\\' : pl_lower(rel[i]);
            hidden = pl_hide_plate(rel, d, n);
        }
    }
    wsprintfW(name, L"\\m%S_%ld.modelbin", f->ld->code, (long)InterlockedIncrement(&serial));
    lstrcpyW(out, g_pl_cache); lstrcatW(out, name);
    h = pl_write_file(out, d, n) ? pl_open_as(out, a, sh, sa, fl, t, 1) : INVALID_HANDLE_VALUE;
    HeapFree(GetProcessHeap(), 0, d);
    (void)hidden;
    return h;
}

/* The car's plate material: the mod's player material with its textures turned to the text's, or the car's own HORIZON one. */
static HANDLE pl_open_material(pl_file *f, DWORD a, DWORD sh, LPSECURITY_ATTRIBUTES sa, DWORD fl, HANDLE t)
{
    wchar_t src[MAX_PATH + 80], out[MAX_PATH + 80], name[40];
    DWORD n = 0;
    unsigned char *d;
    long long at;
    pl_text *x;
    HANDLE h;
    pl_settle(f->ld);
    if (f->ld->plate_state != 1 || f->ld->text < 0) return pl_open_as(f->real, a, sh, sa, fl, t, 0);
    x = &g_pl.text[f->ld->text];
    wsprintfW(name, L"\\x%c%c_%s.materialbin", x->code[0], x->code[1], f->us ? L"us" : L"eu");
    lstrcpyW(out, g_pl_cache); lstrcatW(out, name);
    if (GetFileAttributesW(out) == INVALID_FILE_ATTRIBUTES) {
        pl_rename(f->real, g_pl_mat[f->us], src, MAX_PATH + 80);
        if (!(d = pl_read_file(src, &n))) return pl_open_as(f->real, a, sh, sa, fl, t, 0);
        for (at = 0; (at = pl_find(d, n, "_sp.swatchbin", (SIZE_T)at)) >= 0; at += 13) { d[at + 1] = (unsigned char)x->code[0]; d[at + 2] = (unsigned char)x->code[1]; }
        if (!pl_write_file(out, d, n)) { HeapFree(GetProcessHeap(), 0, d); return pl_open_as(f->real, a, sh, sa, fl, t, 0); }
        HeapFree(GetProcessHeap(), 0, d);
    }
    if (InterlockedCompareExchange(&x->state[f->us], 1, 0) == 0) SetEvent(g_pl_wake);   /* the textures are made while the material loads */
    h = pl_open_as(out, a, sh, sa, fl, t, 0);
    return h;
}

/* One of a text's textures: made by the generator (waiting for it), or the mod's stock HORIZON texture of that kind. */
static HANDLE pl_open_texture(pl_file *f, DWORD a, DWORD sh, LPSECURITY_ATTRIBUTES sa, DWORD fl, HANDLE t)
{
    wchar_t path[MAX_PATH + 80], stock[60];
    if (pl_text_ready(f->text, f->us)) {
        pl_tex_path(&g_pl.text[f->text], f->us, f->k, path);
        return pl_open_as(path, a, sh, sa, fl, t, 0);
    }
    wsprintfW(stock, L"%S.swatchbin", g_pl_tex[f->us][f->k]);
    pl_rename(f->real, stock, path, MAX_PATH + 80);
    return pl_open_as(path, a, sh, sa, fl, t, 0);
}

static HANDLE WINAPI pl_cfw(LPCWSTR n, DWORD a, DWORD sh, LPSECURITY_ATTRIBUTES sa, DWORD c, DWORD fl, HANDLE t)
{
    pl_file f;
    HANDLE h = INVALID_HANDLE_VALUE;
    if (pl_classify(n, &f) == PL_RELOCATE) return g_pl_cfw(f.real, a, sh, sa, c, fl, t);     /* the plugin's alias opens it */
    if (f.kind == PL_NONE || c != OPEN_EXISTING || (a & (GENERIC_WRITE | FILE_WRITE_DATA))) return g_pl_cfw(n, a, sh, sa, c, fl, t);
    switch (f.kind) {
    case PL_MODEL: h = pl_open_model(&f, a, sh, sa, fl, t); break;
    case PL_MATERIAL: h = pl_open_material(&f, a, sh, sa, fl, t); break;
    case PL_TEXTURE: h = pl_open_texture(&f, a, sh, sa, fl, t); break;
    }
    if (h == INVALID_HANDLE_VALUE) {
        static volatile LONG told;
        if (InterlockedIncrement(&told) <= 20) { log_begin(); log_raw("plates: could not serve "); log_wide(n); log_raw(": the real file is opened instead\n"); }
        return g_pl_cfw(f.real, a, sh, sa, c, fl, t);
    }
    return h;
}

/* Existence and size questions about our paths are answered for the files they stand for (the same size: every change keeps the length). */
static DWORD WINAPI pl_gfa(LPCWSTR n)
{
    pl_file f;
    if (pl_classify(n, &f) != PL_NONE) {
        if (f.kind == PL_MATERIAL) pl_rename(f.real, g_pl_mat[f.us], f.real, MAX_PATH + 80);
        return g_pl_gfa(f.real);
    }
    return g_pl_gfa(n);
}

static BOOL WINAPI pl_gfax(LPCWSTR n, GET_FILEEX_INFO_LEVELS l, LPVOID d)
{
    pl_file f;
    if (pl_classify(n, &f) != PL_NONE) {
        if (f.kind == PL_MATERIAL) pl_rename(f.real, g_pl_mat[f.us], f.real, MAX_PATH + 80);
        return g_pl_gfax(f.real, l, d);
    }
    return g_pl_gfax(n, l, d);
}

static HANDLE WINAPI pl_fffx(LPCWSTR n, FINDEX_INFO_LEVELS l, LPVOID d, FINDEX_SEARCH_OPS o, LPVOID fi, DWORD fl)
{
    pl_file f;
    if (pl_classify(n, &f) != PL_NONE) {
        if (f.kind == PL_MATERIAL) pl_rename(f.real, g_pl_mat[f.us], f.real, MAX_PATH + 80);
        return g_pl_fffx(f.real, l, d, o, fi, fl);
    }
    return g_pl_fffx(n, l, d, o, fi, fl);
}

/* The plugin's file (its SHA-256) is the pinned build. */
static int pl_dll_pinned(const wchar_t *path)
{
    DWORD n = 0;
    unsigned char *d = pl_read_file(path, &n);
    sha256_ctx c;
    char hex[65];
    if (!d) return 0;
    sha256_init(&c);
    sha256_update(&c, d, n);
    sha256_final_hex(&c, hex);
    HeapFree(GetProcessHeap(), 0, d);
    return !lstrcmpA(hex, g_pl_dll_sha);
}

static void pl_clean_cache(void)
{
    wchar_t pat[MAX_PATH + 60], one[MAX_PATH + 80];
    WIN32_FIND_DATAW fd;
    HANDLE h;
    lstrcpyW(pat, g_pl_cache); lstrcatW(pat, L"\\*");
    if ((h = FindFirstFileW(pat, &fd)) == INVALID_HANDLE_VALUE) return;
    do {
        if (fd.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) continue;
        lstrcpyW(one, g_pl_cache); lstrcatW(one, L"\\"); lstrcatW(one, fd.cFileName);
        DeleteFileW(one);
    } while (FindNextFileW(h, &fd));
    FindClose(h);
}

/* After every mod has started (the mod state worker): finds the plugin, shares this player's plate and, online with the lighting hooks, draws
 * the other players' plates. */
/* The pinned plugin's folders and the file hooks (once): the hooks also send Extra Options' look-ups of the plugin's "\hzp\" files, and of
 * ours, to LicencePlates' own media folder (pl_classify). 1 when the pinned plugin is loaded. */
static int pl_files_setup(void)
{
    static volatile LONG state;     /* 0 not yet, 1 ready, 2 not available */
    static SRWLOCK once = SRWLOCK_INIT;
    HMODULE m, kb;
    wchar_t dll[MAX_PATH + 40];
    int i, last = -1;
    if (state) return state == 1;
    AcquireSRWLockExclusive(&once);
    if (state) { ReleaseSRWLockExclusive(&once); return state == 1; }
    if (g_pl_tls == TLS_OUT_OF_INDEXES) g_pl_tls = TlsAlloc();
    if (g_pl_scene_tls == TLS_OUT_OF_INDEXES) g_pl_scene_tls = TlsAlloc();
    m = GetModuleHandleW(L"PlateLight.dll");
    if (m && GetModuleFileNameW(m, dll, MAX_PATH))
        for (i = 0; dll[i]; i++) if (dll[i] == L'\\' || dll[i] == L'/') last = i;
    if (last > 0 && pl_dll_pinned(dll)) {
        lstrcpynW(g_pl_plugins, dll, last + 1);
        lstrcpyW(g_pl_ini, g_pl_plugins); lstrcatW(g_pl_ini, L"\\PlateLight.ini");
        lstrcpyW(g_pl_media, g_pl_plugins);
        for (i = 0, last = -1; g_pl_media[i]; i++) if (g_pl_media[i] == L'\\' || g_pl_media[i] == L'/') last = i;
        if (last > 0) { g_pl_media[last] = 0; lstrcatW(g_pl_media, L"\\media"); }
        kb = GetModuleHandleW(L"kernelbase.dll");
        if (!kb) kb = GetModuleHandleW(L"kernel32.dll");
        if (last > 0 && kb &&
            plat_hook("plates: file open", (void *)GetProcAddress(kb, "CreateFileW"), (void *)pl_cfw, (void **)&g_pl_cfw) &&
            plat_hook("plates: file attributes", (void *)GetProcAddress(kb, "GetFileAttributesW"), (void *)pl_gfa, (void **)&g_pl_gfa) &&
            plat_hook("plates: file attributes ex", (void *)GetProcAddress(kb, "GetFileAttributesExW"), (void *)pl_gfax, (void **)&g_pl_gfax) &&
            plat_hook("plates: file search", (void *)GetProcAddress(kb, "FindFirstFileExW"), (void *)pl_fffx, (void **)&g_pl_fffx)) {
            InterlockedExchange(&state, 1);
            log_begin(); log_raw("hook: plates: Extra Options' look-ups of LicencePlates' car files go to its own folder (file hooks)\n");
        } else {
            g_pl_media[0] = 0;
            InterlockedExchange(&state, 2);
            log_begin(); log_raw("plates: the file hooks could not be made: LicencePlates' own plate may keep the game loading\n");
        }
    } else if (m) InterlockedExchange(&state, 2);   /* another build; not loaded yet: asked again later */
    ReleaseSRWLockExclusive(&once);
    return state == 1;
}

static void plates_start_hooks(unsigned char *img, const wchar_t *azimuth_dir, int share)
{
    HMODULE m = GetModuleHandleW(L"PlateLight.dll");
    wchar_t env[8];
    HANDLE worker;
    if (!m) {
        log_begin();
        log_raw("plates: LicencePlates is not loaded (not installed, or off in Extra Options' mod list): this player's plate is not shared, other players' cars keep the HORIZON plate\n");
        return;
    }
    if (!pl_files_setup()) {
        log_begin();
        log_raw("plates: PlateLight.dll is not LicencePlates 1.0.0 (its SHA-256 differs), or its file hooks failed: this player's plate is not shared, other players' cars keep the HORIZON plate\n");
        return;
    }
    InterlockedExchange(&g_pl_loaded, 1);
    log_begin();
    log_raw("plates: LicencePlates 1.0.0 (Philipp55112) found: this player's plate is shared");
    if (GetEnvironmentVariableW(L"FH2MP_NO_PLATES", env, 8) != 0) { log_raw("; FH2MP_NO_PLATES is set: other players' cars keep the HORIZON plate\n"); return; }
    if (!share || !img || !azimuth_dir || lstrlenW(azimuth_dir) > MAX_PATH - 20) { log_raw("; without the lighting hooks other players' cars keep the HORIZON plate\n"); return; }
    log_raw("\n");
    if (!mem_equal((const unsigned char *)m + PL_GEN_RVA, g_pl_gen_code, sizeof g_pl_gen_code)) {
        log_begin(); log_raw("plates: the plugin's plate generator is not where the pinned build has it: other players' cars keep the HORIZON plate\n");
        return;
    }
    g_pl_img = img;
    g_pl_gen = (pl_gen_fn)(void *)((unsigned char *)m + PL_GEN_RVA);
    lstrcpyW(g_pl_cache, azimuth_dir); lstrcatW(g_pl_cache, L"\\fh2mp");
    CreateDirectoryW(g_pl_cache, NULL);
    lstrcatW(g_pl_cache, L"\\plates");
    CreateDirectoryW(g_pl_cache, NULL);
    pl_clean_cache();
    pl_load_hide();
    if (!(g_pl_wake = CreateEventW(NULL, FALSE, FALSE, NULL)) || !(worker = CreateThread(NULL, 0, pl_worker, NULL, 0, NULL))) {
        log_begin(); log_raw("plates: the texture thread could not be started: other players' cars keep the HORIZON plate\n");
        return;
    }
    CloseHandle(worker);
    if (!mods_entry_ok(img, PL_RSM_RVA, g_pl_rsm_code, sizeof g_pl_rsm_code, "the car scene's model read") ||
        !mods_entry_ok(img, PL_RS_RVA, g_pl_rs_code, sizeof g_pl_rs_code, "the car scene read") ||
        !plat_hook("plates: car scene model read", img + PL_RSM_RVA, (void *)pl_rsm, (void **)&g_pl_rsm_orig) ||
        !plat_hook("plates: car scene read", img + PL_RS_RVA, (void *)pl_rs, (void **)&g_pl_rs_orig)) {
        log_begin(); log_raw("plates: a hook could not be made: other players' cars keep the HORIZON plate\n");
        return;
    }
    InterlockedExchange(&g_pl_remote, 1);
    log_begin();
    log_raw("hook: plates: other players' cars get their owners' licence plates (game+0x11aecb0, +0x11adee0; plate hiding: ");
    log_dec(g_pl_nhide); log_raw(" models)\n");
}

/* ---- the plugin after the platform ----
 * The plugin starts only when ForzaCar::Update (game+0x2A9400) and the kind getter (game+0xF62280) still have their stock first bytes, read with
 * ReadProcessMemory every 100 ms for 2 minutes. FH2 ANNA, Underglow, NitroSystem and FH2MP hook ForzaCar::Update through the platform, so it is a
 * race: when the platform is first the plugin stays off; when the plugin is first, the platform can switch none of their hooks on there.
 * So its two reads fail until every mod has started and ours are in, then show the stock bytes: its MinHook then goes on top of the
 * platform's hooks. When it already gave up, its start routine (+0x80F0, what its init starts) is run once more. */
#define PL_START_RVA 0x80f0u
#define PL_KIND_RVA 0xf62280u
#define PL_UPDATE_RVA 0x2a9400u
static const unsigned char g_pl_kind_stock[7] = {0x8b, 0x81, 0x08, 0x4d, 0x00, 0x00, 0xc3};
static const unsigned char g_pl_update_stock[12] = {0x48, 0x8b, 0xc4, 0x48, 0x89, 0x58, 0x18, 0x57, 0x48, 0x81, 0xec, 0xa0};
static const unsigned char g_pl_start_code[12] = {0x41, 0x57, 0x41, 0x56, 0x41, 0x55, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53};
static BOOL (WINAPI *g_pl_rpm)(HANDLE, LPCVOID, LPVOID, SIZE_T, SIZE_T *);
static volatile LONG g_pl_gate_open, g_pl_gate_reads, g_pl_gate_passed;
static volatile LONG64 g_pl_gate_last;
static volatile LONG g_pl_hooks_finished;  /* plates_start ran (the mod state worker; offline it never does) */

static BOOL WINAPI pl_rpm(HANDLE p, LPCVOID at, LPVOID out, SIZE_T n, SIZE_T *got)
{
    const unsigned char *stock = NULL;
    unsigned char *img;
    HMODULE caller = NULL, plugin;
    if ((n != 7 && n != 12) || p != GetCurrentProcess() || !(plugin = GetModuleHandleW(L"PlateLight.dll")) ||
        !GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, (LPCWSTR)__builtin_return_address(0), &caller) ||
        caller != plugin || !(img = (unsigned char *)g_api->game_base())) return g_pl_rpm(p, at, out, n, got);
    if (n == 7 && (const unsigned char *)at == img + PL_KIND_RVA) stock = g_pl_kind_stock;
    if (n == 12 && (const unsigned char *)at == img + PL_UPDATE_RVA) stock = g_pl_update_stock;
    if (!stock) return g_pl_rpm(p, at, out, n, got);
    InterlockedIncrement(&g_pl_gate_reads);
    InterlockedExchange64(&g_pl_gate_last, (LONG64)GetTickCount64());
    if (!g_pl_gate_open) {
        if (got) *got = 0;
        SetLastError(ERROR_PARTIAL_COPY);
        return FALSE;
    }
    mem_copy(out, stock, n);
    if (got) *got = n;
    if (n == 12 && !InterlockedExchange(&g_pl_gate_passed, 1)) {
        log_begin(); log_raw("plates: LicencePlates' plugin starts now, its hooks on top of the platform mods' (ForzaCar::Update shown to it as the game's own)\n");
    }
    return TRUE;
}

static DWORD WINAPI pl_gate_thread(void *unused)
{
    HMODULE m;
    ULONGLONG last;
    int i;
    (void)unused;
    g_api->wait_for_code(0xFFFFFFFFu);   /* the platform mods hook the game once its code is ready, not before */
    g_api->wait_for_mods(0xFFFFFFFFu);
    for (i = 0; i < 400 && !g_pl_hooks_finished; i++) Sleep(50);   /* our own hooks first (the mod state worker); offline 20 s */
    pl_files_setup();   /* the plugin's own car files need them: offline too */
    Sleep(500);
    InterlockedExchange(&g_pl_gate_open, 1);
    last = (ULONGLONG)g_pl_gate_last;
    if (!(m = GetModuleHandleW(L"PlateLight.dll"))) return 0;
    log_begin(); log_raw("plates: every mod has started: LicencePlates' plugin may start (its checks so far: "); log_dec((unsigned long)g_pl_gate_reads); log_raw(")\n");
    if (g_pl_gate_reads && GetTickCount64() - last > 1500 && mem_equal((const unsigned char *)m + PL_START_RVA, g_pl_start_code, sizeof g_pl_start_code)) {
        /* it stopped checking before the gate opened: it gave up ("Unknown FH2 build") and hooked nothing */
        HANDLE t = CreateThread(NULL, 0, (LPTHREAD_START_ROUTINE)(void *)((unsigned char *)m + PL_START_RVA), NULL, 0, NULL);
        log_begin(); log_raw(t ? "plates: the plugin had given up waiting; its start routine runs again\n" : "plates: the plugin had given up waiting and could not be started again\n");
        if (t) CloseHandle(t);
    }
    return 0;
}

/* From fh2mod_init, before the game's code is ready. */
static void plates_gate_start(void)
{
    HMODULE kb = GetModuleHandleW(L"kernelbase.dll");
    HANDLE t;
    wchar_t env[8];
    if (GetEnvironmentVariableW(L"FH2MP_NO_PLATES_GATE", env, 8) != 0) return;
    if (!kb) kb = GetModuleHandleW(L"kernel32.dll");

    if (!kb || !plat_hook("plates: memory read", (void *)GetProcAddress(kb, "ReadProcessMemory"), (void *)pl_rpm, (void **)&g_pl_rpm)) return;
    if ((t = CreateThread(NULL, 0, pl_gate_thread, NULL, 0, NULL)) != NULL) CloseHandle(t);
    else InterlockedExchange(&g_pl_gate_open, 1);
}

static void plates_start(unsigned char *img, const wchar_t *azimuth_dir, int share)
{
    plates_start_hooks(img, azimuth_dir, share);
    InterlockedExchange(&g_pl_hooks_finished, 1);
}
