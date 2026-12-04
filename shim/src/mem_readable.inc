/* Whether memory can be read, without touching it and copied safely (included by game_image.inc, race_toast.inc and slice_watch.inc; guarded, so
 * any of them may come first). Windows types and functions come from windows.h. */
#ifndef FH2MP_MEM_READABLE_INC
#define FH2MP_MEM_READABLE_INC

static int readable_game_range(const void *address, SIZE_T size)
{
    /* Older Wine can report a successful zero-filled ReadProcessMemory for reserved
     * pages. Reject uncommitted/unreadable ranges first, then still use the safe
     * copy so an unmap between VirtualQuery and the read cannot fault our probe.
     */
    UINT_PTR start = (UINT_PTR)address, cursor = start;
    if (size > (UINT_PTR)-1 - start) return 0;
    while (cursor < start + size) {
        MEMORY_BASIC_INFORMATION info;
        UINT_PTR end;
        if (!VirtualQuery((const void *)cursor, &info, sizeof info) || info.State != MEM_COMMIT ||
            (info.Protect & (PAGE_NOACCESS | PAGE_GUARD)) ||
            !(info.Protect & (PAGE_READONLY | PAGE_READWRITE | PAGE_WRITECOPY |
                              PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY)) ||
            info.RegionSize > (UINT_PTR)-1 - (UINT_PTR)info.BaseAddress) return 0;
        end = (UINT_PTR)info.BaseAddress + info.RegionSize;
        if (end <= cursor) return 0;
        cursor = end;
    }
    return 1;
}

/* VirtualQuery is slow on Windows inside large committed blocks: it works out RegionSize by walking the page tables from
 * the address to the end of the run of pages with the same state, so in the game's memory under Azimuth (GBs committed)
 * one call can take milliseconds (11 ms for an address in a 1 GB block on a test PC, against 0.5 us for
 * ReadProcessMemory). read_game_memory runs per car and per frame in the lighting sync, so two of those calls per read
 * stalled the game's main thread online (free-roam lag with many players). On Windows, ReadProcessMemory already fails
 * cleanly on pages that are not committed or not readable, so the range checks are only made under Wine.
 */
static int game_reads_need_range_check(void)
{
    static volatile LONG state; /* 0 unknown, 1 Windows, 2 Wine */
    LONG s = state;
    if (!s) {
        HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
        s = ntdll && GetProcAddress(ntdll, "wine_get_version") ? 2 : 1;
        InterlockedExchange(&state, s);
    }
    return s == 2;
}

static int read_game_memory(const void *address, void *out, SIZE_T size)
{
    SIZE_T got = 0;
    if (!game_reads_need_range_check()) {
        return ReadProcessMemory(GetCurrentProcess(), address, out, size, &got) && got == size;
    }
    /* Wine 6 can also copy a page revoked after the initial range check.
     * Inspect the mapping again before trusting the copied header/fields.
     */
    return readable_game_range(address, size) &&
           ReadProcessMemory(GetCurrentProcess(), address, out, size, &got) && got == size &&
           readable_game_range(address, size);
}

/* 1 when [p, p+n) is committed, readable memory: what IsBadReadPtr was used for, without touching the memory. IsBadReadPtr reads it under an
 * exception handler, so a guard page it reads loses its guard (a thread stack it belongs to can then no longer grow); VirtualQuery only looks.
 * VirtualQuery can take milliseconds inside the game's large blocks, so this is for code that runs now and then (start-up, a diagnostic);
 * code on the game's threads copies with read_game_memory instead, which also stays safe when the memory goes away right after the check. */
static int mem_readable(const void *p, SIZE_T n)
{
    return (UINT_PTR)p >= 0x10000 && readable_game_range(p, n);
}

#endif
