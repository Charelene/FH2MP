/* Online-surface probe, compiled only into the variant built with `shim/build.sh diag`. It answers one question: which parts of the Xbox
 * system does the game ask for, and what does the platform under it (Azimuth, or our own code) answer. The game gets at the system through
 * three imports; each is wrapped here, the real function runs unchanged, and the first time a (name, interface, result) combination is
 * seen one line is written to fh2mp.log. A second call with the same combination writes nothing.
 *
 *   probe: 19:58:08.412 UTC activate Windows.Xbox.Multiplayer.Party iid 3a1b... hr 0x00000000 from +0x363b10
 *   probe: 19:58:08.415 UTC activate Microsoft.Xbox.GameChat.ChatManager iid 35c0... hr 0x80040154 from +0x363aa8
 *   probe: 19:58:09.020 UTC cocreate clsid 00000000-... iid ... hr 0x00000000 from +0x1d4e20
 *   probe: 19:58:09.130 UTC audio device "\\?\SWD#MMDEVAPI#..." iid ... hr 0x00000000 from +0x37cc10
 *
 * An hr other than 0 means the platform had nothing to give for that class; that is the list of what is left to provide.
 * Imports of the exe (build 1.0.0.64, found by name in the import table, the slot is replaced; the same slots are at game+0x1dd1330 for the
 * activation factory): vccorlib110.dll GetActivationFactoryByPCWSTR(name, iid, &factory); combase.dll CoCreateInstance;
 * MMDevAPI.dll ActivateAudioInterfaceAsync. Methods called on an object that was already activated are not seen here. */
#ifdef FH2MP_DIAG_BUILD
#define PROBE_SLOTS 2048u /* distinct combinations; a game session asks for a few hundred at most */

typedef long (*probe_afact_fn)(const wchar_t *, void *, void **);
typedef long (*probe_cci_fn)(const void *, void *, unsigned long, const void *, void **);
typedef long (*probe_aaia_fn)(const wchar_t *, const void *, void *, void *, void **);

static probe_afact_fn g_probe_afact_orig;
static probe_cci_fn g_probe_cci_orig;
static probe_aaia_fn g_probe_aaia_orig;
static unsigned char *g_probe_img;
static unsigned long g_probe_img_size;
static volatile LONGLONG g_probe_keys[PROBE_SLOTS];
static volatile LONG g_probe_full;

static unsigned long long probe_hash(unsigned long long h, const void *p, unsigned n)
{
    const unsigned char *b = (const unsigned char *)p;
    while (n--) {
        h ^= *b++;
        h *= 0x100000001b3ull;
    }
    return h;
}

/* True the first time `key` is seen. Lock-free: the game calls from several threads while it starts. */
static int probe_first(unsigned long long key)
{
    unsigned i, n;

    if (!key) key = 1;
    i = (unsigned)(key % PROBE_SLOTS);
    for (n = 0; n < PROBE_SLOTS; ++n, i = (i + 1) % PROBE_SLOTS) {
        LONGLONG seen = InterlockedCompareExchange64(&g_probe_keys[i], (LONGLONG)key, 0);
        if (seen == 0) return 1;
        if (seen == (LONGLONG)key) return 0;
    }
    if (!InterlockedExchange(&g_probe_full, 1)) {
        char utc[32], line[96];
        grid_utc(utc);
        wsprintfA(line, "probe: %s the table of %u combinations is full, later ones are not written", utc, PROBE_SLOTS);
        grid_line(line);
    }
    return 0;
}

static void probe_ascii(const wchar_t *w, char *out, unsigned max)
{
    unsigned n = 0;

    if (!w) {
        lstrcpyA(out, "(null)");
        return;
    }
    for (; w[n] && n + 1 < max; ++n) out[n] = (w[n] >= 0x20 && w[n] < 0x7f) ? (char)w[n] : '?';
    out[n] = 0;
}

static void probe_guid(const void *g, char *out)
{
    const unsigned char *b = (const unsigned char *)g;

    if (!g) {
        lstrcpyA(out, "(null)");
        return;
    }
    wsprintfA(out, "%02x%02x%02x%02x-%02x%02x-%02x%02x-%02x%02x-%02x%02x%02x%02x%02x%02x", b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6], b[8],
              b[9], b[10], b[11], b[12], b[13], b[14], b[15]);
}

/* "from +0x363b10" when the caller is in the game image, else the module it is in is not worth a lookup: "from outside the game". */
static void probe_from(void *ret, char *out)
{
    unsigned long long d = (unsigned long long)((unsigned char *)ret - g_probe_img);

    if (g_probe_img && d < g_probe_img_size) wsprintfA(out, "from +0x%lx", (unsigned long)d);
    else lstrcpyA(out, "from outside the game image");
}

static long probe_activate(const wchar_t *name, void *iid, void **out)
{
    void *ret = __builtin_return_address(0);
    long hr = g_probe_afact_orig(name, iid, out);
    unsigned long long key = 0xa1;
    unsigned nlen = 0;

    if (name)
        while (name[nlen] && nlen < 200) nlen++;
    key = probe_hash(key, name, nlen * 2u);
    if (iid) key = probe_hash(key, iid, 16);
    key = probe_hash(key, &hr, 4);
    if (probe_first(key)) {
        char utc[32], cls[120], g[40], from[40], line[300];
        grid_utc(utc);
        probe_ascii(name, cls, sizeof cls);
        probe_guid(iid, g);
        probe_from(ret, from);
        wsprintfA(line, "probe: %s activate %s iid %s hr 0x%08lx %s", utc, cls, g, (unsigned long)hr, from);
        grid_line(line);
    }
    return hr;
}

static long probe_cocreate(const void *clsid, void *outer, unsigned long ctx, const void *iid, void **out)
{
    void *ret = __builtin_return_address(0);
    long hr = g_probe_cci_orig(clsid, outer, ctx, iid, out);
    unsigned long long key = 0xb2;

    if (clsid) key = probe_hash(key, clsid, 16);
    if (iid) key = probe_hash(key, iid, 16);
    key = probe_hash(key, &hr, 4);
    if (probe_first(key)) {
        char utc[32], c[40], g[40], from[40], line[260];
        grid_utc(utc);
        probe_guid(clsid, c);
        probe_guid(iid, g);
        probe_from(ret, from);
        wsprintfA(line, "probe: %s cocreate clsid %s iid %s hr 0x%08lx %s", utc, c, g, (unsigned long)hr, from);
        grid_line(line);
    }
    return hr;
}

static long probe_audio(const wchar_t *path, const void *iid, void *params, void *handler, void **op)
{
    void *ret = __builtin_return_address(0);
    long hr = g_probe_aaia_orig(path, iid, params, handler, op);
    unsigned long long key = 0xc3;
    unsigned nlen = 0;

    if (path)
        while (path[nlen] && nlen < 200) nlen++;
    key = probe_hash(key, path, nlen * 2u);
    if (iid) key = probe_hash(key, iid, 16);
    key = probe_hash(key, &hr, 4);
    if (probe_first(key)) {
        char utc[32], dev[100], g[40], from[40], line[300];
        grid_utc(utc);
        probe_ascii(path, dev, sizeof dev);
        probe_guid(iid, g);
        probe_from(ret, from);
        wsprintfA(line, "probe: %s audio device \"%s\" iid %s hr 0x%08lx %s", utc, dev, g, (unsigned long)hr, from);
        grid_line(line);
    }
    return hr;
}

/* The slot of one named import in the mapped image, NULL if the import table has no such name. */
static void **probe_import_slot(const unsigned char *img, const char *dll, const char *func)
{
    const IMAGE_DOS_HEADER *dos = (const IMAGE_DOS_HEADER *)img;
    const IMAGE_NT_HEADERS64 *nt;
    const IMAGE_DATA_DIRECTORY *dir;
    const IMAGE_IMPORT_DESCRIPTOR *d;

    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return NULL;
    nt = (const IMAGE_NT_HEADERS64 *)(img + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR64_MAGIC) return NULL;
    dir = &nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT];
    if (!dir->VirtualAddress) return NULL;
    for (d = (const IMAGE_IMPORT_DESCRIPTOR *)(img + dir->VirtualAddress); d->Name; ++d) {
        const IMAGE_THUNK_DATA64 *names, *slots;
        unsigned i;

        if (lstrcmpiA((const char *)(img + d->Name), dll)) continue;
        if (!d->OriginalFirstThunk) return NULL;
        names = (const IMAGE_THUNK_DATA64 *)(img + d->OriginalFirstThunk);
        slots = (const IMAGE_THUNK_DATA64 *)(img + d->FirstThunk);
        for (i = 0; names[i].u1.AddressOfData; ++i) {
            if (names[i].u1.Ordinal & IMAGE_ORDINAL_FLAG64) continue;
            if (!lstrcmpA((const char *)((const IMAGE_IMPORT_BY_NAME *)(img + names[i].u1.AddressOfData))->Name, func))
                return (void **)&slots[i].u1.Function;
        }
    }
    return NULL;
}

/* The slot of one import: by name in the import table; when the loader left no names (a bound image), at the offset it has in build 1.0.0.64,
 * which is trusted only after the code bytes of the authority setter are found (checked only when a name is missing: the diag trace may already have patched that function). */
static int probe_build_ok(void)
{
    static const unsigned char authority_setter[] = {0x40, 0x53, 0x48, 0x83, 0xec, 0x20, 0x48, 0x8b, 0xd9, 0x88, 0x91, 0x98, 0x00, 0x00, 0x00, 0xc6};
    return code_is("probe", "build 1.0.0.64 check", g_probe_img, 0x726570, authority_setter, 16);
}

static int probe_wrap(const char *dll, const char *func, unsigned slot_rva, const char *name, void *detour, void **original)
{
    void **slot = probe_import_slot(g_probe_img, dll, func);
    FH2Hook *h;

    if (!slot && probe_build_ok()) slot = (void **)(g_probe_img + slot_rva);
    if (!slot) {
        log_begin();
        log_raw("probe: the game image does not import ");
        log_raw(name);
        log_raw(" by name from ");
        log_raw(dll);
        log_raw("; not watched\n");
        return 0;
    }
    h = g_api->hook_pointer(g_mod, plat_tag(name), slot, detour, original);
    if (!h) {
        plat_failed(name, slot, "refused (the import slot is not hookable)");
        return 0;
    }
    if (!g_api->enable_hooks(g_mod, h)) {
        plat_failed(name, slot, "created but could not be switched on");
        return 0;
    }
    return 1;
}

static int patch_surface_probe(void)
{
    const IMAGE_DOS_HEADER *dos;
    unsigned char *img = find_fh2_image();
    int ok = 1;

    if (!img) return 0;
    dos = (const IMAGE_DOS_HEADER *)img;
    g_probe_img = img;
    g_probe_img_size = ((const IMAGE_NT_HEADERS64 *)(img + dos->e_lfanew))->OptionalHeader.SizeOfImage;
    if (!probe_wrap("vccorlib110.dll", "?GetActivationFactoryByPCWSTR@@YAJPEAXAEAVGuid@Platform@@PEAPEAX@Z", 0x1dd1330u,
                    "surfaceprobe: activation factory", (void *)probe_activate, (void **)&g_probe_afact_orig))
        ok = 0;
    if (!probe_wrap("combase.dll", "CoCreateInstance", 0x1dd0ea0u, "surfaceprobe: CoCreateInstance", (void *)probe_cocreate,
                    (void **)&g_probe_cci_orig))
        ok = 0;
    if (!probe_wrap("MMDevAPI.dll", "ActivateAudioInterfaceAsync", 0x1dd00b8u, "surfaceprobe: ActivateAudioInterfaceAsync",
                    (void *)probe_audio, (void **)&g_probe_aaia_orig))
        ok = 0;
    log_begin();
    log_raw(ok ? "probe: system-call probe on, one \"probe:\" line per new class, interface and result\n"
               : "probe: the system-call probe is incomplete, the imports named above are not watched\n");
    return ok;
}
#endif
