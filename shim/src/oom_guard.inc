/* The failed allocation behind game+0x125D9E8 (report 4e561e98e5c73053, the #91/#369/#437 family).
 *
 * The game writes the value 1 at game+0x125D9E8; once the commit charge is exhausted that write faults (0xc0000005 writing 0x1) and Azimuth
 * stops on out of memory. No mod is on the call stack, so the fault is the game's own unchecked allocation result, not one of our hooks.
 * Instead of an access violation the game now ends with STATUS_NO_MEMORY (0xC0000017) after one line naming the figures: a clean quit
 * the launcher reports as an out-of-memory stop rather than a crash to file.
 *
 * Only under memory pressure. A fault at the same address with RAM free is still a normal crash, so an unrelated bug there keeps
 * producing a crash report and a dump. FH2MP_NO_OOMGUARD=1 turns the guard off.
 */
#define OOM_FAULT_RVA 0x125D9E8ull
#define OOM_STATUS_NO_MEMORY 0xC0000017u
#define OOM_FREE_FIFTH 20u /* free RAM under a twentieth of RAM counts as exhausted */
#define OOM_COMMIT_PCT 90u /* or the system commit charge at or above 90% of its limit */

/* The decision, without Windows calls: fault_off = ExceptionAddress - image base, the memory figures in bytes (GlobalMemoryStatusEx:
 * ullAvailPhys, ullTotalPhys, ullTotalPageFile, ullAvailPageFile). Any zero figure is "unknown" and never triggers. */
static int oom_fault_is_allocation(unsigned long long fault_off, unsigned long long free_bytes, unsigned long long ram_bytes,
                                   unsigned long long commit_limit, unsigned long long commit_avail)
{
    if (fault_off != OOM_FAULT_RVA) {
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

    if (er->ExceptionCode != EXCEPTION_ACCESS_VIOLATION) {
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
    if (!oom_fault_is_allocation(off, m.ullAvailPhys, m.ullTotalPhys, m.ullTotalPageFile, m.ullAvailPageFile)) {
        return EXCEPTION_CONTINUE_SEARCH;
    }
    log_begin();
    log_raw("crash: memory exhausted: the game's write at game+0x125D9E8 hit an unwritable page (commit ");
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
