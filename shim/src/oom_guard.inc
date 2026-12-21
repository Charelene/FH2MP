/* The game's own out-of-memory stops (report 4e561e98e5c73053, the #91 family; #618). FH2 1.0.0.64.
 *
 * When an allocation fails the game logs it and then writes to an address that is never mapped, to end itself. It does so in three places
 * [C: disassembly]:
 *     14125d9e8  mov [0x1],edi     "Heap alloc failed"               (#91, #480)
 *     14125da99  mov [0x2],edi     "XMemAlloc alloc failed"          (#618: exception 0xc0000005 writing 0x2, system commit 100%)
 *     14125f599  mov [0x0],esi     "Small block page alloc failed"   (no report of it yet)
 * No mod is on the call stack, so the fault is the game's own failed allocation, not one of our hooks. Instead of an access violation the game now
 * ends with STATUS_NO_MEMORY (0xC0000017) after one line naming the figures: a clean quit the launcher reports as an out-of-memory stop rather than
 * a crash to file. Until 2026-12-21 only the first place was known here.
 *
 * Only under memory pressure. The same fault with RAM free is still a normal crash, so an unrelated bug there keeps producing a crash report and a
 * dump. FH2MP_NO_OOMGUARD=1 turns the guard off.
 */
static const struct {
    unsigned long long rva;      /* the writing instruction */
    unsigned long long target;   /* the address it writes to */
} g_oom_stops[] = {{0x125D9E8ull, 1}, {0x125DA99ull, 2}, {0x125F599ull, 0}};
#define OOM_STATUS_NO_MEMORY 0xC0000017u
#define OOM_FREE_FIFTH 20u /* free RAM under a twentieth of RAM counts as exhausted */
#define OOM_COMMIT_PCT 90u /* or the system commit charge at or above 90% of its limit */

/* The decision, without Windows calls: fault_off = ExceptionAddress - image base, target = the address the write faulted on, then the memory
 * figures in bytes (GlobalMemoryStatusEx: ullAvailPhys, ullTotalPhys, ullTotalPageFile, ullAvailPageFile). Any zero figure is "unknown" and never
 * triggers. */
static int oom_fault_is_allocation(unsigned long long fault_off, unsigned long long target, unsigned long long free_bytes,
                                   unsigned long long ram_bytes, unsigned long long commit_limit, unsigned long long commit_avail)
{
    unsigned i;
    for (i = 0; i < sizeof g_oom_stops / sizeof g_oom_stops[0]; i++) {
        if (fault_off == g_oom_stops[i].rva && target == g_oom_stops[i].target) {
            break;
        }
    }
    if (i == sizeof g_oom_stops / sizeof g_oom_stops[0]) {
        return 0;
    }
    if (ram_bytes && free_bytes < ram_bytes / OOM_FREE_FIFTH) {
        return 1;
    }
    if (commit_limit && (commit_limit - commit_avail) * 100u >= commit_limit * OOM_COMMIT_PCT) {
        return 1;
    }
    return 0;
}

#ifndef OOM_GUARD_LOGIC_ONLY
static LONG CALLBACK oom_guard_veh(EXCEPTION_POINTERS *ep)
{
    EXCEPTION_RECORD *er = ep->ExceptionRecord;
    MEMORYSTATUSEX m;
    unsigned char *img;
    unsigned long long off;

    if (er->ExceptionCode != EXCEPTION_ACCESS_VIOLATION || er->NumberParameters < 2 || er->ExceptionInformation[0] != 1) {   /* 1: a write */
        return EXCEPTION_CONTINUE_SEARCH;
    }
    img = find_fh2_image();
    if (!img) {
        return EXCEPTION_CONTINUE_SEARCH;
    }
    off = (unsigned long long)(ULONG_PTR)er->ExceptionAddress - (unsigned long long)(ULONG_PTR)img;
    m.dwLength = sizeof m;
    if (!GlobalMemoryStatusEx(&m)) {
        return EXCEPTION_CONTINUE_SEARCH;
    }
    if (!oom_fault_is_allocation(off, er->ExceptionInformation[1], m.ullAvailPhys, m.ullTotalPhys, m.ullTotalPageFile, m.ullAvailPageFile)) {
        return EXCEPTION_CONTINUE_SEARCH;
    }
    log_begin();
    log_raw("crash: memory exhausted (out of memory): an allocation of the game failed and it stopped itself at game+0x");
    log_hex(off, 7);
    log_raw(" (commit ");
    log_dec((unsigned long)((m.ullTotalPageFile - m.ullAvailPageFile) >> 20));
    log_raw(" MB of ");
    log_dec((unsigned long)(m.ullTotalPageFile >> 20));
    log_raw(" MB, free RAM ");
    log_dec((unsigned long)(m.ullAvailPhys >> 20));
    log_raw(" MB of ");
    log_dec((unsigned long)(m.ullTotalPhys >> 20));
    log_raw(" MB); ending the game with STATUS_NO_MEMORY instead of an access violation\n");
    TerminateProcess(GetCurrentProcess(), OOM_STATUS_NO_MEMORY);
    return EXCEPTION_CONTINUE_SEARCH; /* not reached */
}

static void oom_guard_install(void)
{
    if (!AddVectoredExceptionHandler(1, oom_guard_veh)) {
        log_begin();
        log_raw("crash: the failed-allocation guard could not be installed (AddVectoredExceptionHandler failed)\n");
    }
}
#endif
