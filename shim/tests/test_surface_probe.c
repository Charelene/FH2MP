/* Online-surface probe (src/surface_probe.inc): finding the three imports by name in a mapped image, each detour calling the real function
 * unchanged, one line per new (name, interface, result), and the refusal when the import is missing. The platform and the log are
 * stand-ins. With FH2_EXE set to the game executable, the import table of the real exe is mapped section by section and the three slots
 * are looked up in it too (build 1.0.0.64: the activation factory slot is game+0x1dd1330). */
#include <windows.h>
#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "fh2mod.h"

#define FH2MP_DIAG_BUILD 1
#define MAX_LINES 64

static char g_lines[MAX_LINES][320];
static int g_nlines;
static char g_raw[2048];
static unsigned char *g_img;
static FH2ModApi g_fake_api;
static FH2Mod *g_mod;
static const FH2ModApi *g_api = &g_fake_api;

static void grid_line(const char *text)
{
    if (g_nlines < MAX_LINES) strncpy(g_lines[g_nlines], text, sizeof g_lines[0] - 1);
    g_nlines++;
}
static void grid_utc(char *out) { strcpy(out, "12:00:00.000 UTC"); }
static void log_begin(void) {}
static void log_raw(const char *s) { strncat(g_raw, s, sizeof g_raw - strlen(g_raw) - 1); }
static unsigned char *find_fh2_image(void) { return g_img; }
static const char *plat_tag(const char *name) { return name; }
static int code_is(const char *tag, const char *what, const unsigned char *img, unsigned rva, const void *expect, unsigned n)
{
    (void)tag;
    if (!memcmp(img + rva, expect, n)) return 1;
    log_raw("mismatch: ");
    log_raw(what);
    log_raw("\n");
    return 0;
}
static void plat_failed(const char *name, const void *at, const char *step)
{
    (void)at;
    log_raw("failed: ");
    log_raw(name);
    log_raw(" ");
    log_raw(step);
    log_raw("\n");
}

/* the three real functions, as the detours call them */
static int g_afact_calls, g_cci_calls, g_aaia_calls;
static long g_afact_hr, g_cci_hr, g_aaia_hr;
static long fake_afact(const wchar_t *name, void *iid, void **out) { (void)name; (void)iid; g_afact_calls++; *out = (void *)0x1234; return g_afact_hr; }
static long fake_cci(const void *c, void *o, unsigned long x, const void *i, void **out) { (void)c; (void)o; (void)x; (void)i; g_cci_calls++; *out = NULL; return g_cci_hr; }
static long fake_aaia(const wchar_t *p, const void *i, void *a, void *h, void **op) { (void)p; (void)i; (void)a; (void)h; g_aaia_calls++; *op = NULL; return g_aaia_hr; }

static int g_hooked;
static void **g_slot[4];
static FH2Hook *fake_hook_pointer(FH2Mod *mod, const char *name, void **slot, void *detour, void **original)
{
    (void)mod; (void)name;
    g_slot[g_hooked] = slot;
    *original = *slot;
    *slot = detour;
    g_hooked++;
    return (FH2Hook *)(size_t)g_hooked;
}
static int fake_enable(FH2Mod *mod, FH2Hook *h) { (void)mod; (void)h; return 1; }

#include "src/surface_probe.inc"

/* A small PE: headers, one section holding the import directory, the names and the three slots. */
static unsigned char *build_image(int with_names)
{
    unsigned char *img = VirtualAlloc(NULL, 0x1e00000, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    IMAGE_DOS_HEADER *dos = (IMAGE_DOS_HEADER *)img;
    IMAGE_NT_HEADERS64 *nt;
    IMAGE_IMPORT_DESCRIPTOR *d;
    const char *dlls[3] = {"vccorlib110.DLL", "combase.dll", "MMDevAPI.DLL"};
    const char *funcs[3] = {"?GetActivationFactoryByPCWSTR@@YAJPEAXAEAVGuid@Platform@@PEAPEAX@Z", "CoCreateInstance", "ActivateAudioInterfaceAsync"};
    unsigned i, pos = 0x2000;

    assert(img);
    dos->e_magic = IMAGE_DOS_SIGNATURE;
    dos->e_lfanew = 0x80;
    nt = (IMAGE_NT_HEADERS64 *)(img + 0x80);
    nt->Signature = IMAGE_NT_SIGNATURE;
    nt->OptionalHeader.Magic = IMAGE_NT_OPTIONAL_HDR64_MAGIC;
    nt->OptionalHeader.SizeOfImage = 0x10000;
    nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT].VirtualAddress = 0x1000;
    d = (IMAGE_IMPORT_DESCRIPTOR *)(img + 0x1000);
    for (i = 0; i < 3; ++i) {
        unsigned name_rva = pos, by_name = pos + 0x20, ilt = 0x4000 + i * 0x20, iat = 0x5000 + i * 0x20;
        strcpy((char *)img + name_rva, dlls[i]);
        strcpy((char *)img + by_name + 2, funcs[i]);
        *(unsigned long long *)(img + ilt) = by_name;
        d[i].Name = name_rva;
        d[i].OriginalFirstThunk = with_names ? ilt : 0;
        d[i].FirstThunk = iat;
        pos += 0x120;
    }
    return img;
}

static int has(const char *line, const char *part) { return strstr(line, part) != NULL; }

/* Maps the exe's sections into one buffer, the way the loader would, and returns it. */
static unsigned char *map_exe(const char *path)
{
    FILE *f = fopen(path, "rb");
    unsigned char *file, *img;
    long size;
    IMAGE_DOS_HEADER *dos;
    IMAGE_NT_HEADERS64 *nt;
    IMAGE_SECTION_HEADER *sec;
    unsigned i;

    if (!f) return NULL;
    fseek(f, 0, SEEK_END);
    size = ftell(f);
    fseek(f, 0, SEEK_SET);
    file = malloc((size_t)size);
    assert(file && fread(file, 1, (size_t)size, f) == (size_t)size);
    fclose(f);
    dos = (IMAGE_DOS_HEADER *)file;
    nt = (IMAGE_NT_HEADERS64 *)(file + dos->e_lfanew);
    img = VirtualAlloc(NULL, nt->OptionalHeader.SizeOfImage, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    assert(img);
    memcpy(img, file, nt->OptionalHeader.SizeOfHeaders);
    sec = IMAGE_FIRST_SECTION(nt);
    for (i = 0; i < nt->FileHeader.NumberOfSections; ++i)
        if (sec[i].SizeOfRawData) memcpy(img + sec[i].VirtualAddress, file + sec[i].PointerToRawData, sec[i].SizeOfRawData);
    free(file);
    return img;
}

int main(void)
{
    static const unsigned char iid_a[16] = {0x35, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 0x46};
    static const unsigned char iid_b[16] = {0x36, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 0x46};
    void *out = NULL;
    const char *exe = getenv("FH2_EXE");
    int i;

    g_fake_api.hook_pointer = fake_hook_pointer;
    g_fake_api.enable_hooks = fake_enable;

    /* no names in the import table (bound image) and not build 1.0.0.64: nothing is watched and the log says so */
    g_img = build_image(0);
    assert(patch_surface_probe() == 0 && g_hooked == 0);
    assert(has(g_raw, "mismatch: build 1.0.0.64 check") && has(g_raw, "does not import") && has(g_raw, "incomplete"));

    /* no names, but the code of build 1.0.0.64: the three slots at their known offsets are replaced */
    g_raw[0] = 0;
    {
        static const unsigned char authority_setter[] = {0x40, 0x53, 0x48, 0x83, 0xec, 0x20, 0x48, 0x8b, 0xd9, 0x88, 0x91, 0x98, 0x00, 0x00, 0x00, 0xc6};
        memcpy(g_img + 0x726570, authority_setter, 16);
    }
    assert(patch_surface_probe() == 1 && g_hooked == 3);
    assert(g_slot[0] == (void **)(g_img + 0x1dd1330) && g_slot[1] == (void **)(g_img + 0x1dd0ea0) && g_slot[2] == (void **)(g_img + 0x1dd00b8));
    g_hooked = 0;

    /* names present: the three slots are found and replaced */
    g_raw[0] = 0;
    g_img = build_image(1);
    g_hooked = 0;
    for (i = 0; i < 3; ++i) *(void **)(g_img + 0x5000 + i * 0x20) = (void *)(size_t)(0x100 + i);
    assert(patch_surface_probe() == 1 && g_hooked == 3);
    assert(g_slot[0] == (void **)(g_img + 0x5000) && g_slot[1] == (void **)(g_img + 0x5020) && g_slot[2] == (void **)(g_img + 0x5040));
    assert(has(g_raw, "probe: system-call probe on"));
    assert(g_probe_afact_orig == (probe_afact_fn)(size_t)0x100 && g_probe_cci_orig == (probe_cci_fn)(size_t)0x101);
    assert(g_probe_aaia_orig == (probe_aaia_fn)(size_t)0x102);

    /* from here the detours call the stand-ins */
    g_probe_afact_orig = fake_afact;
    g_probe_cci_orig = fake_cci;
    g_probe_aaia_orig = fake_aaia;

    /* a new class: one line with the class, the interface, the result; the real function ran and its result came back */
    g_nlines = 0;
    g_afact_hr = 0;
    assert(probe_activate(L"Windows.Xbox.Multiplayer.Party", (void *)iid_a, &out) == 0 && g_afact_calls == 1 && out == (void *)0x1234);
    assert(g_nlines == 1);
    assert(has(g_lines[0], "probe: 12:00:00.000 UTC activate Windows.Xbox.Multiplayer.Party iid 03020135-0504-0706-0809-0a0b0c0d0e46 hr 0x00000000"));
    assert(has(g_lines[0], "from outside the game image"));

    /* the same call again: the game's function runs, nothing is written */
    assert(probe_activate(L"Windows.Xbox.Multiplayer.Party", (void *)iid_a, &out) == 0 && g_afact_calls == 2 && g_nlines == 1);

    /* the same class with another interface, and with another result, are new */
    assert(probe_activate(L"Windows.Xbox.Multiplayer.Party", (void *)iid_b, &out) == 0 && g_nlines == 2);
    g_afact_hr = (long)0x80040154;
    assert(probe_activate(L"Microsoft.Xbox.GameChat.ChatManager", (void *)iid_a, &out) == (long)0x80040154 && g_nlines == 3);
    assert(has(g_lines[2], "activate Microsoft.Xbox.GameChat.ChatManager") && has(g_lines[2], "hr 0x80040154"));
    assert(probe_activate(L"Microsoft.Xbox.GameChat.ChatManager", (void *)iid_a, &out) == (long)0x80040154 && g_nlines == 3);

    /* a caller inside the image is named by its offset */
    g_probe_img = (unsigned char *)(size_t)0x1000;
    g_probe_img_size = 0x2000;
    {
        char from[48];
        probe_from((void *)(size_t)0x1400, from);
        assert(!strcmp(from, "from +0x400"));
        probe_from((void *)(size_t)0x3000, from);
        assert(has(from, "outside"));
        g_probe_img = g_img;
        g_probe_img_size = 0x10000;
    }

    /* odd input: no name, no interface, a name that is not ASCII */
    g_nlines = 0;
    assert(probe_activate(NULL, NULL, &out) == (long)0x80040154 && g_nlines == 1 && has(g_lines[0], "activate (null) iid (null)"));
    assert(probe_activate(L"Café", (void *)iid_a, &out) == (long)0x80040154 && g_nlines == 2 && has(g_lines[1], "activate Caf?"));

    /* CoCreateInstance and the audio activation */
    g_nlines = 0;
    g_cci_hr = 0;
    assert(probe_cocreate(iid_a, NULL, 1, iid_b, &out) == 0 && g_cci_calls == 1 && g_nlines == 1 && has(g_lines[0], "cocreate clsid 03020135-"));
    assert(probe_cocreate(iid_a, NULL, 1, iid_b, &out) == 0 && g_cci_calls == 2 && g_nlines == 1);
    g_aaia_hr = (long)0x80070057;
    assert(probe_audio(L"\\\\?\\SWD#MMDEVAPI#{0.0.1.00000000}", iid_a, NULL, NULL, &out) == (long)0x80070057 && g_aaia_calls == 1 && g_nlines == 2);
    assert(has(g_lines[1], "audio device \"\\\\?\\SWD#MMDEVAPI#{0.0.1.00000000}\" iid") && has(g_lines[1], "hr 0x80070057"));
    assert(probe_audio(NULL, iid_a, NULL, NULL, &out) == (long)0x80070057 && g_nlines == 3 && has(g_lines[2], "audio device \"(null)\""));

    /* a long burst of distinct names is written in full, with no rate limit; the table fills up once and says so */
    g_nlines = 0;
    for (i = 0; i < 1500; ++i) {
        wchar_t n[40];
        wsprintfW(n, L"Windows.Xbox.Burst%d", i);
        probe_activate(n, (void *)iid_a, &out);
    }
    assert(g_nlines == 1500);
    for (i = 1500; i < 2200; ++i) {
        wchar_t n[40];
        wsprintfW(n, L"Windows.Xbox.Burst%d", i);
        probe_activate(n, (void *)iid_a, &out);
    }
    assert(g_probe_full == 1);
    assert(g_nlines < 1500 + 700 + 1);

    /* the real exe, if given: all three imports are found by name */
    if (exe) {
        unsigned char *real = map_exe(exe);
        void **slot;
        assert(real);
        slot = probe_import_slot(real, "vccorlib110.dll", "?GetActivationFactoryByPCWSTR@@YAJPEAXAEAVGuid@Platform@@PEAPEAX@Z");
        assert(slot && (unsigned char *)slot - real == 0x1dd1330);
        slot = probe_import_slot(real, "combase.dll", "CoCreateInstance");
        assert(slot);
        printf("real exe: CoCreateInstance slot game+0x%lx\n", (unsigned long)((unsigned char *)slot - real));
        slot = probe_import_slot(real, "MMDevAPI.dll", "ActivateAudioInterfaceAsync");
        assert(slot);
        printf("real exe: ActivateAudioInterfaceAsync slot game+0x%lx\n", (unsigned long)((unsigned char *)slot - real));
        assert(!probe_import_slot(real, "combase.dll", "NoSuchFunction"));
    } else {
        printf("FH2_EXE not set: the real exe's import table was not checked\n");
    }
    printf("test_surface_probe: ok\n");
    return 0;
}
