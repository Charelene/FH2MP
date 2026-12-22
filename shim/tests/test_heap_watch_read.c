/* The heap watch of src/heap_watch.inc on the real process heap: its three hooks called the way ntdll's exports would be (the platform is not here to
 * place them), with the real RtlAllocateHeap, RtlReAllocateHeap and RtlFreeHeap behind. What a function of this exe allocates and keeps must be held
 * by this exe in the line, and what it frees must not count. */
#include <windows.h>
#include <stdio.h>
#include <string.h>
#include "fh2mod.h"

static SRWLOCK g_light_lock = SRWLOCK_INIT;
static struct { ULONGLONG prediction_at; } g_light;
static char g_lines[16384];
static char g_cur[2048];
static int g_n;
static CRITICAL_SECTION g_cs;

static void log_begin(void) { EnterCriticalSection(&g_cs); }
static void log_raw(const char *s)
{
    size_t n = strlen(s);
    if (g_n + n >= sizeof g_cur) n = sizeof g_cur - 1 - g_n;
    memcpy(g_cur + g_n, s, n);
    g_n += (int)n;
    g_cur[g_n] = 0;
    if (n && s[n - 1] == '\n') {
        strcat(g_lines, g_cur);
        fputs(g_cur, stdout);
        g_n = 0;
        LeaveCriticalSection(&g_cs);
    }
}
static void log_dec(unsigned long v) { char b[16]; sprintf(b, "%lu", v); log_raw(b); }
static void log_hex(unsigned long long v, int digits)
{
    char buf[17];
    int i;
    for (i = digits - 1; i >= 0; i--) {
        buf[i] = "0123456789abcdef"[v & 0xf];
        v >>= 4;
    }
    buf[digits] = 0;
    log_raw(buf);
}
static volatile LONG g_place_logged = 0;
/* what slice_watch.inc takes from fh2mp_mod.c; the hooks themselves are not made in this test */
#define FH2_SIZE_OF_IMAGE 0x3a18000u
static const FH2ModApi *g_api;
static FH2Mod *g_mod;
static unsigned char *find_fh2_image(void) { return NULL; }
static int bytes_first_diff(const void *a, const void *b, unsigned n) { return memcmp(a, b, n) ? 0 : -1; }
static const char *plat_tag(const char *name) { return name; }
static void plat_failed(const char *name, const void *at, const char *step) { (void)name, (void)at, (void)step; }

#include "src/xhr_stats.inc"
#define HEALTH_SLICE_WATCH
#include "src/health.inc"

static int g_failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); g_failed++; } } while (0)

/* The hooks are called the way ntdll's patched entries reach them, through a pointer: inlined into a caller here, they would leave no frame of their own,
 * and the walk would not be the one a game sees. */
static heap_watch_alloc_fn volatile g_alloc_hook = heap_watch_alloc_hook;
static heap_watch_realloc_fn volatile g_realloc_hook = heap_watch_realloc_hook;
static heap_watch_free_fn volatile g_free_hook = heap_watch_free_hook;

#define BLOCKS 10
static void *g_blocks[BLOCKS];

/* one call site for all ten blocks, however the compiler lays out the loop (unrolled, it gave five call sites of 4 MB each) */
__attribute__((noinline)) static void keep_one(int i)
{
    g_blocks[i] = g_alloc_hook(GetProcessHeap(), 0, 4u << 20);
}

__attribute__((noinline)) static void keep_from_here(void)
{
    int i;
    for (i = 0; i < BLOCKS; i++) {
        keep_one(i);
    }
}

/* The second window. fake_alloc plays ntdll's RtlAllocateHeap behind the hook: for a 200-byte ask it first takes a 2 MB block for itself through the
 * exported (hooked) call, the way the heap's front end takes a block for its small allocations; for 0x5000 bytes it hands out the same address twice
 * (its free happened where the hooks do not see it). */
static heap_watch_alloc_fn g_real_alloc;
static void *g_backing, *g_small, *g_twice[2];
static unsigned char g_fixed[0x5000];
#define SMALLS 16384
static void *g_smalls[SMALLS];

__attribute__((noinline)) static PVOID NTAPI fake_alloc(PVOID heap, ULONG flags, SIZE_T size)
{
    if (size == 200 && !g_backing) {
        g_backing = g_alloc_hook(heap, 0, 2u << 20);
    }
    if (size == sizeof g_fixed) {
        return g_fixed;
    }
    return g_real_alloc(heap, flags, size);
}

__attribute__((noinline)) static void nested_from_here(void)
{
    g_small = g_alloc_hook(GetProcessHeap(), 0, 200);
}

__attribute__((noinline)) static void small_one(int i)
{
    g_smalls[i] = g_alloc_hook(GetProcessHeap(), 0, 256);
}

__attribute__((noinline)) static void twice_one(int i)
{
    g_twice[i] = g_alloc_hook(GetProcessHeap(), 0, sizeof g_fixed);
}

static unsigned long long caller_of(const void *p)
{
    unsigned i;
    for (i = 0; i < HEAP_WATCH_SLOTS; i++) {
        if (g_hw->e[i].ptr == (unsigned long long)(ULONG_PTR)p) {
            return g_hw->e[i].caller;
        }
    }
    return ~0ull;
}

int main(void)
{
    HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
    unsigned long long exe = (unsigned long long)(ULONG_PTR)GetModuleHandleW(NULL);
    heap_watch_range nested_fn, small_fn, twice_fn;
    void *small, *grown;
    char *held, *line2;
    unsigned sampled = 0;
    int i;

    setvbuf(stdout, NULL, _IONBF, 0);
    InitializeCriticalSection(&g_cs);
    g_hw_alloc_orig = (heap_watch_alloc_fn)(void *)GetProcAddress(ntdll, "RtlAllocateHeap");
    g_hw_realloc_orig = (heap_watch_realloc_fn)(void *)GetProcAddress(ntdll, "RtlReAllocateHeap");
    g_hw_free_orig = (heap_watch_free_fn)(void *)GetProcAddress(ntdll, "RtlFreeHeap");
    CHECK(g_hw_alloc_orig && g_hw_realloc_orig && g_hw_free_orig);
    g_hw = (heap_watch_table *)VirtualAlloc(NULL, sizeof *g_hw, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    CHECK(g_hw != NULL);
    g_hw_heap = GetProcessHeap();
    heap_watch_skip_module(L"ntdll.dll");
    heap_watch_skip_module(L"KERNELBASE.dll");
    heap_watch_skip_module(L"kernel32.dll");
    CHECK(heap_watch_self_init() == 3);                                 /* the hooks' own ranges, from this exe's unwind data */
    InterlockedExchange(&g_hw_on, 1);

    keep_from_here();                                                   /* 10 x 4 MB kept */
    for (i = 0; i < 4; i++) {                                           /* 4 of them freed again */
        CHECK(g_free_hook(GetProcessHeap(), 0, g_blocks[i]));
    }
    small = g_alloc_hook(GetProcessHeap(), 0, 100);                     /* under 4 KB: sampled at most, never in the 4 KB counts */
    grown = g_realloc_hook(GetProcessHeap(), 0, g_blocks[4], 8u << 20); /* one kept block grows to 8 MB, from main */
    CHECK(small && grown);
    g_free_hook(GetProcessHeap(), 0, small);
    CHECK(g_hw->allocs == 11 && g_hw->frees == 5 && g_hw->small_allocs == g_hw->small_frees);
    heap_watch_finish();
    /* 10 x 4 MB + 8 MB asked for; 4 x 4 MB freed, and the grown block's old 4 MB; 5 x 4 MB + 8 MB still held */
    CHECK(strstr(g_lines, "health: heap watch over 5 s: 11 process-heap allocations of 4 KB or more, 48 MB, 20 MB of it freed again; still held 28 MB in 6;")
          != NULL);
    held = strstr(g_lines, "held by: ");
    CHECK(held != NULL);
    if (held) {
        unsigned long long off = strtoull(strstr(held, "+0x") + 3, NULL, 16);
        CHECK(strncmp(held + 9, "test.exe+0x", 11) == 0);              /* the first caller outside ntdll and kernel32 is this exe */
        CHECK(off < 0x100000 && exe);
        CHECK(strstr(held, " 20 MB (5), test.exe+0x") != NULL);          /* keep_one's five first, then main's grown block */
        CHECK(strstr(held, " 8 MB (1)") != NULL);
    }

    /* the second window: nested, sampled and handed-out-twice blocks */
    memset(g_hw, 0, sizeof *g_hw);
    g_real_alloc = g_hw_alloc_orig;
    g_hw_alloc_orig = fake_alloc;
    CHECK(heap_watch_fn_range((const void *)fake_alloc, &g_hw_skip[g_hw_nskip]));   /* fake_alloc stands in for ntdll: skipped like it */
    g_hw_nskip++;
    CHECK(heap_watch_fn_range((const void *)nested_from_here, &nested_fn) && heap_watch_fn_range((const void *)small_one, &small_fn) &&
          heap_watch_fn_range((const void *)twice_one, &twice_fn));
    g_lines[0] = 0;
    InterlockedExchange(&g_hw_on, 1);
    nested_from_here();
    {
        unsigned long long c = caller_of(g_backing);                    /* not the hook's own frame: who asked for the 200 bytes, flagged nested */
        CHECK(g_backing && g_small && (c & HW_NESTED) && !(c & HW_SAMPLED));
        CHECK(HW_ADDR(c) >= nested_fn.lo && HW_ADDR(c) < nested_fn.hi);
        CHECK(!heap_watch_in(g_hw_self, g_hw_nself, HW_ADDR(c)));
    }
    for (i = 0; i < SMALLS; i++) {
        small_one(i);
        sampled += heap_watch_sampled((unsigned long long)(ULONG_PTR)g_smalls[i]);
    }
    CHECK(sampled > 0);
    CHECK(g_hw->small_allocs == sampled + heap_watch_sampled((unsigned long long)(ULONG_PTR)g_small));
    for (i = 0; i < SMALLS; i++) {
        unsigned long long c = caller_of(g_smalls[i]);
        if (heap_watch_sampled((unsigned long long)(ULONG_PTR)g_smalls[i])) {
            CHECK((c & HW_SAMPLED) && !(c & HW_NESTED) && HW_ADDR(c) >= small_fn.lo && HW_ADDR(c) < small_fn.hi);
        } else {
            CHECK(c == ~0ull);
        }
    }
    twice_one(0);
    twice_one(1);
    CHECK(g_twice[0] == g_fixed && g_twice[1] == g_fixed);
    CHECK(g_hw->unseen == 1 && g_hw->allocs == 3 && g_hw->frees == 1);  /* the 2 MB block and 2 x 0x5000; the first 0x5000 freed out of sight */
    heap_watch_finish();
    line2 = strstr(g_lines, "health: heap watch over 5 s: 3 process-heap allocations of 4 KB or more, 2 MB, 0 MB of it freed again; still held 2 MB in 2 (1 freed unseen); smaller ones, 1 in 64 followed: ");
    CHECK(line2 != NULL);
    if (line2) {
        CHECK(strstr(line2, " heap blocks for small allocations)") != NULL);
        CHECK(strstr(line2, " small, sampled)") != NULL);
    }

    /* the game image is mapped, not a module: its addresses read game+0x... The stand-in base is one no module uses: under Wine test.exe
       itself loads at the game's 0x140000000 (no ASLR), and an address inside the game's range is the game's. */
    g_lines[0] = 0;
    health_census_modules();
    log_begin();
    heap_watch_where(0x200000000000ull + 0x125d9b1, 0x200000000000ull);
    log_raw(", ");
    heap_watch_where(exe + 0x1234, 0x200000000000ull);
    log_raw("\n");
    CHECK(strstr(g_lines, "game+0x125d9b1, test.exe+0x1234\n") != NULL);

    /* the loader lock check reads the real lock: off here, on while ntdll's LdrLockLoaderLock holds it */
    {
        typedef LONG (NTAPI *lock_fn)(ULONG, PULONG, PULONG_PTR);
        typedef LONG (NTAPI *unlock_fn)(ULONG, ULONG_PTR);
        lock_fn lock = (lock_fn)(void *)GetProcAddress(ntdll, "LdrLockLoaderLock");
        unlock_fn unlock = (unlock_fn)(void *)GetProcAddress(ntdll, "LdrUnlockLoaderLock");
        ULONG_PTR cookie = 0;
        CHECK(!heap_watch_in_loader());
        CHECK(lock && unlock);
        if (lock && unlock && lock(0, NULL, &cookie) >= 0) {
            CHECK(heap_watch_in_loader());
            CHECK(heap_watch_caller() == 0);
            unlock(0, cookie);
        }
        CHECK(!heap_watch_in_loader());
    }
    for (i = 5; i < BLOCKS; i++) HeapFree(GetProcessHeap(), 0, g_blocks[i]);
    HeapFree(GetProcessHeap(), 0, grown);
    HeapFree(GetProcessHeap(), 0, g_backing);
    HeapFree(GetProcessHeap(), 0, g_small);
    for (i = 0; i < SMALLS; i++) HeapFree(GetProcessHeap(), 0, g_smalls[i]);
    if (!g_failed) {
        puts("heap watch read: all checks pass");
    }
    return g_failed != 0;
}
