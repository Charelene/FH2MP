/* Heap watch (memory-growth-oom, 2026-11-19). The heap censuses of 7 runaways show the growing heap is the process heap and that it holds almost no
 * objects: in ~129,000 sampled qwords the most common pointer into a module shows up 2 to 103 times, so the 13-32 GB are raw data [C: the census lines on
 * prod]. A pointer census cannot say whose data that is. The heap watch can: during the same window as the slice watch it follows every allocation of
 * HEAP_WATCH_MIN bytes or more on the process heap (RtlAllocateHeap, RtlReAllocateHeap) and every free of one of them (RtlFreeHeap), and at the end
 * logs the bytes still held, by the first caller outside the C runtime and the system DLLs (ntdll, KERNELBASE, kernel32, ucrtbase, msvcrt, vcruntime,
 * msvcp, msvcr110, msvcp110): the module and offset that kept the memory. It only counts; every call goes on unchanged. Off with FH2MP_NO_SLICEWATCH,
 * like the slice watch.
 *
 * Shim 1.5.3 (digest triage 2026-12-06): every 1.5.2 line on prod named FH2MP.dll+0x7a44, the return into heap_watch_alloc_hook from the real
 * RtlAllocateHeap. Those ~258 KB blocks are the heap's own, taken inside an allocation through the exported (hooked) call for the small allocations the
 * watch did not follow. Now a walk that meets one of the watch's own hooks goes on to whoever made the outer allocation and flags the block HW_NESTED
 * ("heap blocks for small allocations"); 1 in HEAP_WATCH_SAMPLE of the smaller allocations is followed (HW_SAMPLED, by address, shown scaled up); an
 * address handed out again while still followed replaces its entry (its free happened where the watch does not see it); game addresses read game+0x...
 *
 * The part above the #ifndef has no Windows calls: shim/tests/test_heap_watch.sh runs it natively. */
#define HEAP_WATCH_MIN 4096u
#define HEAP_WATCH_SLOTS 262144u       /* live allocations followed at once (a power of two): the slot is bits 40-57 of the address hash */
#define HEAP_WATCH_TOMB (~0ull)
#define HEAP_WATCH_TOP 8u
#define HEAP_WATCH_SAMPLE_BITS 6u      /* the sample is bits 58-63 of the same hash, so the sampled blocks spread over all slots */
#define HEAP_WATCH_SAMPLE (1u << HEAP_WATCH_SAMPLE_BITS)
#define HW_NESTED (1ull << 63)         /* caller flags (user addresses are below 2^47): a block taken inside another allocation, */
#define HW_SAMPLED (1ull << 62)        /* a sampled allocation under HEAP_WATCH_MIN */
#define HW_ADDR(c) ((c) & ~(HW_NESTED | HW_SAMPLED))

typedef struct {
    unsigned long long ptr, size, caller;       /* ptr 0 = never used, HEAP_WATCH_TOMB = freed; size as asked (a sampled one is not scaled here) */
} heap_watch_ent;

typedef struct {
    heap_watch_ent e[HEAP_WATCH_SLOTS];
    unsigned long long alloc_bytes, freed_bytes;  /* of the followed allocations of HEAP_WATCH_MIN or more, in the window */
    unsigned long long small_bytes, small_freed;  /* of the sampled smaller ones, as asked */
    unsigned long allocs, frees, dropped;         /* dropped: no free slot found (the table was full there) */
    unsigned long small_allocs, small_frees;
    unsigned long unseen;                         /* followed addresses handed out again: freed where the hooks do not see it */
} heap_watch_table;

typedef struct {
    unsigned long long bytes, small_bytes;        /* still held at the end: HEAP_WATCH_MIN or more as counted, the sampled ones scaled up */
    unsigned long count, small_count;
} heap_watch_held;

static unsigned long long heap_watch_mix(unsigned long long p)
{
    return p * 0x9e3779b97f4a7c15ull;
}

static unsigned heap_watch_hash(unsigned long long p)
{
    return (unsigned)(heap_watch_mix(p) >> 40) & (HEAP_WATCH_SLOTS - 1);
}

/* -> 1 for the 1 in HEAP_WATCH_SAMPLE addresses whose small allocations are followed */
static int heap_watch_sampled(unsigned long long p)
{
    return (heap_watch_mix(p) >> (64 - HEAP_WATCH_SAMPLE_BITS)) == 0;
}

static void heap_watch_count_free(heap_watch_table *t, const heap_watch_ent *e)
{
    if (e->caller & HW_SAMPLED) {
        t->small_frees++;
        t->small_freed += e->size;
    } else {
        t->frees++;
        t->freed_bytes += e->size;
    }
}

/* Not thread-safe by itself: the Windows part takes its lock around these. */
static void heap_watch_add(heap_watch_table *t, unsigned long long ptr, unsigned long long size, unsigned long long caller)
{
    unsigned i = heap_watch_hash(ptr), n, at = HEAP_WATCH_SLOTS;

    if (caller & HW_SAMPLED) {
        t->small_allocs++;
        t->small_bytes += size;
    } else {
        t->allocs++;
        t->alloc_bytes += size;
    }
    for (n = 0; n < 64; n++, i = (i + 1) & (HEAP_WATCH_SLOTS - 1)) {
        unsigned long long p = t->e[i].ptr;
        if (p == ptr) {                 /* followed already: the old block was freed out of sight, this one takes its place */
            heap_watch_count_free(t, &t->e[i]);
            t->unseen++;
            at = i;
            break;
        }
        if (p == 0 || p == HEAP_WATCH_TOMB) {
            if (at == HEAP_WATCH_SLOTS) {
                at = i;
            }
            if (p == 0) {
                break;                  /* the end of the run: ptr is not further on */
            }
        }
    }
    if (at == HEAP_WATCH_SLOTS) {
        t->dropped++;
        return;
    }
    t->e[at].ptr = ptr;
    t->e[at].size = size;
    t->e[at].caller = caller;
}

/* -> 1 when ptr is followed. Read without the lock by the free hook, so the lock is taken only for the frees of followed blocks; a block is followed
 * before its own free can come, so a racy read never misses it. */
static int heap_watch_has(const heap_watch_table *t, unsigned long long ptr)
{
    unsigned i = heap_watch_hash(ptr), n;

    for (n = 0; n < 64; n++, i = (i + 1) & (HEAP_WATCH_SLOTS - 1)) {
        unsigned long long p = t->e[i].ptr;
        if (p == 0) {
            return 0;
        }
        if (p == ptr) {
            return 1;
        }
    }
    return 0;
}

/* A free (or the old block of a realloc): -> 1 when ptr was followed. */
static int heap_watch_remove(heap_watch_table *t, unsigned long long ptr)
{
    unsigned i = heap_watch_hash(ptr), n;

    for (n = 0; n < 64; n++, i = (i + 1) & (HEAP_WATCH_SLOTS - 1)) {
        if (t->e[i].ptr == 0) {
            return 0;
        }
        if (t->e[i].ptr == ptr) {
            t->e[i].ptr = HEAP_WATCH_TOMB;
            heap_watch_count_free(t, &t->e[i]);
            return 1;
        }
    }
    return 0;
}

typedef struct {
    unsigned long long caller, bytes;           /* caller with its flags: the same code shows once per kind */
    unsigned long count;                        /* blocks; a sampled caller's bytes and count are scaled up by HEAP_WATCH_SAMPLE */
} heap_watch_sum;

/* The callers holding the most bytes at the end, most first: -> how many (up to n), and the totals of what is still held. */
static unsigned heap_watch_top(const heap_watch_table *t, heap_watch_sum *out, unsigned n, heap_watch_held *held)
{
    static heap_watch_sum sums[1024];
    unsigned nsum = 0, i, k, got = 0;

    held->bytes = held->small_bytes = 0;
    held->count = held->small_count = 0;
    for (i = 0; i < HEAP_WATCH_SLOTS; i++) {
        const heap_watch_ent *e = &t->e[i];
        unsigned long long bytes = e->size;
        unsigned long count = 1;
        if (e->ptr == 0 || e->ptr == HEAP_WATCH_TOMB) {
            continue;
        }
        if (e->caller & HW_SAMPLED) {
            bytes *= HEAP_WATCH_SAMPLE;
            count = HEAP_WATCH_SAMPLE;
            held->small_bytes += bytes;
            held->small_count += count;
        } else {
            held->bytes += bytes;
            held->count++;
        }
        for (k = 0; k < nsum && sums[k].caller != e->caller; k++) {
        }
        if (k == nsum) {
            if (nsum == 1024) {
                continue;               /* more callers than this: they are in the totals only */
            }
            sums[nsum].caller = e->caller, sums[nsum].bytes = 0, sums[nsum].count = 0;
            nsum++;
        }
        sums[k].bytes += bytes;
        sums[k].count += count;
    }
    for (i = 0; i < nsum; i++) {
        for (k = got; k > 0 && sums[i].bytes > out[k - 1].bytes; k--) {
            if (k < n) {
                out[k] = out[k - 1];
            }
        }
        if (k < n) {
            out[k] = sums[i];
            if (got < n) {
                got++;
            }
        }
    }
    return got;
}

#ifndef HEAP_WATCH_LOGIC_ONLY
typedef PVOID (NTAPI *heap_watch_alloc_fn)(PVOID heap, ULONG flags, SIZE_T size);
typedef PVOID (NTAPI *heap_watch_realloc_fn)(PVOID heap, ULONG flags, PVOID p, SIZE_T size);
typedef BOOLEAN (NTAPI *heap_watch_free_fn)(PVOID heap, ULONG flags, PVOID p);
typedef struct { unsigned long long lo, hi; } heap_watch_range;
static heap_watch_alloc_fn g_hw_alloc_orig;
static heap_watch_realloc_fn g_hw_realloc_orig;
static heap_watch_free_fn g_hw_free_orig;
static heap_watch_table *g_hw;                 /* 6 MB, made at the first window only, so a crash dump of a normal game stays as it was */
static SRWLOCK g_hw_lock = SRWLOCK_INIT;
static volatile LONG g_hw_on;
static int g_hw_state;                         /* 0 not tried, 1 hooked, -1 not available */
static PVOID g_hw_heap;
static heap_watch_range g_hw_skip[16], g_hw_self[3];
static unsigned g_hw_nskip, g_hw_nself;

static int heap_watch_in(const heap_watch_range *r, unsigned n, unsigned long long a)
{
    unsigned i;
    for (i = 0; i < n; i++) {
        if (a >= r[i].lo && a < r[i].hi) {
            return 1;
        }
    }
    return 0;
}

/* [lo, hi) of the function at fn, from its unwind data: -> 0 when it has none */
static int heap_watch_fn_range(const void *fn, heap_watch_range *out)
{
    DWORD64 base = 0;
    PRUNTIME_FUNCTION f = RtlLookupFunctionEntry((DWORD64)(ULONG_PTR)fn, &base, NULL);
    if (!f) {
        return 0;
    }
    out->lo = base + f->BeginAddress;
    out->hi = base + f->EndAddress;
    return 1;
}

/* 1 when this thread holds the loader lock (x64: the PEB at TEB+0x60, its LoaderLock at PEB+0x110, on Windows and Wine): a stack walk looks up unwind
 * data, which the loader may be changing under that lock, so such an allocation is counted without a caller (0) instead. */
static int heap_watch_in_loader(void)
{
    char *peb = *(char **)((char *)NtCurrentTeb() + 0x60);
    PRTL_CRITICAL_SECTION lock = peb ? *(PRTL_CRITICAL_SECTION *)(peb + 0x110) : NULL;
    return lock && (DWORD)(ULONG_PTR)lock->OwningThread == GetCurrentThreadId();
}

/* The first caller outside the C runtime and the system DLLs. Not inlined, so the two frames skipped are this one and the hook's. A frame inside one of
 * the watch's own hooks means the heap made this allocation inside another one (a block for its small allocations): the walk goes on to whoever made
 * that one, and the result carries HW_NESTED. */
__attribute__((noinline)) static unsigned long long heap_watch_caller(void)
{
    void *frames[24];
    unsigned long long nested = 0;
    USHORT n, i;

    if (heap_watch_in_loader()) {
        return 0;
    }
    n = RtlCaptureStackBackTrace(2, 24, frames, NULL);

    for (i = 0; i < n; i++) {
        unsigned long long a = (unsigned long long)(ULONG_PTR)frames[i];
        if (heap_watch_in(g_hw_self, g_hw_nself, a)) {
            nested = HW_NESTED;
        } else if (!heap_watch_in(g_hw_skip, g_hw_nskip, a)) {
            return a | nested;
        }
    }
    return n ? HW_ADDR((unsigned long long)(ULONG_PTR)frames[n - 1]) | nested : 0;
}

/* -> 1 when the block at p is followed: HEAP_WATCH_MIN or more, or a smaller one at a sampled address */
static int heap_watch_follows(unsigned long long p, SIZE_T size)
{
    return size >= HEAP_WATCH_MIN || heap_watch_sampled(p);
}

static PVOID NTAPI heap_watch_alloc_hook(PVOID heap, ULONG flags, SIZE_T size)
{
    PVOID p = g_hw_alloc_orig(heap, flags, size);
    if (g_hw_on && p && heap == g_hw_heap && heap_watch_follows((unsigned long long)(ULONG_PTR)p, size)) {
        unsigned long long caller = heap_watch_caller() | (size >= HEAP_WATCH_MIN ? 0 : HW_SAMPLED);
        AcquireSRWLockExclusive(&g_hw_lock);
        heap_watch_add(g_hw, (unsigned long long)(ULONG_PTR)p, size, caller);
        ReleaseSRWLockExclusive(&g_hw_lock);
    }
    return p;
}

static PVOID NTAPI heap_watch_realloc_hook(PVOID heap, ULONG flags, PVOID old, SIZE_T size)
{
    PVOID p = g_hw_realloc_orig(heap, flags, old, size);
    if (g_hw_on && p && heap == g_hw_heap) {
        int follow = heap_watch_follows((unsigned long long)(ULONG_PTR)p, size);
        unsigned long long caller;
        if (!follow && !(old && heap_watch_has(g_hw, (unsigned long long)(ULONG_PTR)old))) {
            return p;
        }
        caller = follow ? heap_watch_caller() | (size >= HEAP_WATCH_MIN ? 0 : HW_SAMPLED) : 0;
        AcquireSRWLockExclusive(&g_hw_lock);
        if (old) {
            heap_watch_remove(g_hw, (unsigned long long)(ULONG_PTR)old);
        }
        if (follow) {
            heap_watch_add(g_hw, (unsigned long long)(ULONG_PTR)p, size, caller);
        }
        ReleaseSRWLockExclusive(&g_hw_lock);
    }
    return p;
}

static BOOLEAN NTAPI heap_watch_free_hook(PVOID heap, ULONG flags, PVOID p)
{
    if (g_hw_on && p && heap == g_hw_heap && heap_watch_has(g_hw, (unsigned long long)(ULONG_PTR)p)) {
        AcquireSRWLockExclusive(&g_hw_lock);
        heap_watch_remove(g_hw, (unsigned long long)(ULONG_PTR)p);
        ReleaseSRWLockExclusive(&g_hw_lock);
    }
    return g_hw_free_orig(heap, flags, p);
}

/* The watch's own hooks, for heap_watch_caller: -> how many of the three have unwind data (without it a nested block stays on FH2MP.dll) */
static unsigned heap_watch_self_init(void)
{
    const void *fns[3] = {(const void *)heap_watch_alloc_hook, (const void *)heap_watch_realloc_hook, (const void *)heap_watch_free_hook};
    unsigned i;

    g_hw_nself = 0;
    for (i = 0; i < 3; i++) {
        if (heap_watch_fn_range(fns[i], &g_hw_self[g_hw_nself])) {
            g_hw_nself++;
        }
    }
    return g_hw_nself;
}

static void heap_watch_skip_module(const wchar_t *name)
{
    HMODULE m = GetModuleHandleW(name);
    MODULEINFO mi;
    if (m && g_hw_nskip < sizeof g_hw_skip / sizeof g_hw_skip[0] && K32GetModuleInformation(GetCurrentProcess(), m, &mi, sizeof mi)) {
        g_hw_skip[g_hw_nskip].lo = (unsigned long long)(ULONG_PTR)mi.lpBaseOfDll;
        g_hw_skip[g_hw_nskip].hi = g_hw_skip[g_hw_nskip].lo + mi.SizeOfImage;
        g_hw_nskip++;
    }
}

/* Hooks the three heap calls once (three thread pauses of the platform, in a game that is already running away). -> 1 when they are in place. */
static int heap_watch_hook(void)
{
    static const wchar_t *const skip[] = {L"ntdll.dll", L"KERNELBASE.dll", L"kernel32.dll", L"ucrtbase.dll", L"msvcrt.dll", L"vcruntime140.dll",
                                          L"msvcp140.dll", L"msvcp_win.dll", L"msvcr110.dll", L"msvcp110.dll"};
    HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
    void *a_fn = ntdll ? (void *)GetProcAddress(ntdll, "RtlAllocateHeap") : NULL, *r_fn = ntdll ? (void *)GetProcAddress(ntdll, "RtlReAllocateHeap") : NULL,
         *f_fn = ntdll ? (void *)GetProcAddress(ntdll, "RtlFreeHeap") : NULL;
    FH2Hook *a, *r, *f;
    wchar_t env[8];
    unsigned i;

    if (g_hw_state) {
        return g_hw_state > 0;
    }
    g_hw_state = -1;
    if (GetEnvironmentVariableW(L"FH2MP_NO_SLICEWATCH", env, 8) != 0 || GetEnvironmentVariableW(L"FH2MP_NO_HEAPWATCH", env, 8) != 0) {
        return 0;
    }
    if (!a_fn || !r_fn || !f_fn || !g_api || !g_mod) {
        log_begin();
        log_raw("health: heap watch: ntdll's heap calls not found, the watch does not run\n");
        return 0;
    }
    g_hw = (heap_watch_table *)VirtualAlloc(NULL, sizeof *g_hw, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    if (!g_hw) {
        log_begin();
        log_raw("health: heap watch: no memory for its table (VirtualAlloc error ");
        log_dec(GetLastError());
        log_raw("), the watch does not run\n");
        return 0;
    }
    if (g_api->api_version >= 9 && g_api->add_dump_memory) {
        g_api->add_dump_memory(g_mod, g_hw, sizeof *g_hw);      /* a game that stops inside the window still leaves the table in its crash dump */
    }
    g_hw_heap = GetProcessHeap();
    for (i = 0; i < sizeof skip / sizeof skip[0]; i++) {
        heap_watch_skip_module(skip[i]);
    }
    if (heap_watch_self_init() < 3) {
        log_begin();
        log_raw("health: heap watch: no unwind data for its own hooks, blocks the heap takes inside an allocation show as FH2MP.dll\n");
    }
    a = g_api->hook_function(g_mod, plat_tag("heapwatch: RtlAllocateHeap"), a_fn, (void *)heap_watch_alloc_hook, (void **)&g_hw_alloc_orig);
    r = a ? g_api->hook_function(g_mod, plat_tag("heapwatch: RtlReAllocateHeap"), r_fn, (void *)heap_watch_realloc_hook, (void **)&g_hw_realloc_orig) : NULL;
    f = r ? g_api->hook_function(g_mod, plat_tag("heapwatch: RtlFreeHeap"), f_fn, (void *)heap_watch_free_hook, (void **)&g_hw_free_orig) : NULL;
    if (!a || !r || !f) {
        plat_failed("heapwatch: ntdll heap call", !a ? a_fn : !r ? r_fn : f_fn, "refused (overlaps another hook, or the code is not hookable)");
        return 0;
    }
    if (!g_api->enable_hooks(g_mod, a) || !g_api->enable_hooks(g_mod, r) || !g_api->enable_hooks(g_mod, f)) {
        plat_failed("heapwatch: ntdll heap call", a_fn, "created but could not be switched on");
        return 0;
    }
    g_hw_state = 1;
    return 1;
}

static int heap_watch_start(void)
{
    if (g_hw_on || !heap_watch_hook()) {
        return 0;
    }
    AcquireSRWLockExclusive(&g_hw_lock);
    memset(g_hw, 0, sizeof *g_hw);
    ReleaseSRWLockExclusive(&g_hw_lock);
    InterlockedExchange(&g_hw_on, 1);
    return 1;
}

/* "game+0x...", "module+0x..." or "?+0x<address>"; the game image is mapped by Azimuth, not loaded as a module, so it is looked up on its own */
static void heap_watch_where(unsigned long long a, unsigned long long game)
{
    const health_module *m = health_module_of(a);
    if (game && a >= game && a < game + FH2_SIZE_OF_IMAGE) {
        log_raw("game");
        a -= game;
    } else if (m) {
        log_raw(m->name[0] ? m->name : "?");
        a -= m->base;
    } else {
        log_raw("?");
    }
    log_raw("+0x");
    health_hex(a);
}

static void heap_watch_finish(void)
{
    heap_watch_sum top[HEAP_WATCH_TOP];
    heap_watch_table *t = g_hw;
    heap_watch_held held;
    unsigned long long game;
    unsigned n, i;

    if (!g_hw_on) {
        return;
    }
    InterlockedExchange(&g_hw_on, 0);
    health_census_modules();
    game = (unsigned long long)(ULONG_PTR)find_fh2_image();
    AcquireSRWLockExclusive(&g_hw_lock);          /* a hook that saw the watch on before this waits here, then changes nothing that matters */
    n = heap_watch_top(t, top, HEAP_WATCH_TOP, &held);
    ReleaseSRWLockExclusive(&g_hw_lock);
    log_begin();
    log_raw("health: heap watch over ");
    log_dec(SLICE_WATCH_S);
    log_raw(" s: ");
    slice_watch_u64(t->allocs);
    log_raw(" process-heap allocations of 4 KB or more, ");
    health_mb(t->alloc_bytes);
    log_raw(", ");
    health_mb(t->freed_bytes);
    log_raw(" of it freed again; still held ");
    health_mb(held.bytes);
    log_raw(" in ");
    slice_watch_u64(held.count);
    if (t->dropped) {
        log_raw(" (");
        log_dec(t->dropped);
        log_raw(" not followed: table full)");
    }
    if (t->unseen) {
        log_raw(" (");
        log_dec(t->unseen);
        log_raw(" freed unseen)");
    }
    if (t->small_allocs) {
        log_raw("; smaller ones, 1 in ");
        log_dec(HEAP_WATCH_SAMPLE);
        log_raw(" followed: ");
        slice_watch_u64(t->small_allocs);
        log_raw(", about ");
        health_mb(t->small_bytes * HEAP_WATCH_SAMPLE);
        log_raw(" made, ");
        health_mb(held.small_bytes);
        log_raw(" still held");
    }
    log_raw(n ? "; held by:" : "\n");
    for (i = 0; i < n; i++) {
        log_raw(i ? ", " : " ");
        heap_watch_where(HW_ADDR(top[i].caller), game);
        log_raw(top[i].caller & HW_SAMPLED ? " about " : " ");
        health_mb(top[i].bytes);
        log_raw(" (");
        slice_watch_u64(top[i].count);
        log_raw(top[i].caller & HW_SAMPLED ? " small, sampled)" : top[i].caller & HW_NESTED ? " heap blocks for small allocations)" : ")");
    }
    if (n) {
        log_raw("\n");
    }
}
#endif
