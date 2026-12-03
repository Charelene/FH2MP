/*
 * xhr_cap.inc - the response stream each thread read last (included by xhr2.inc; shim/tests/test_xhr_cap.sh runs it on its own).
 *
 * Embedded XSAPI copies a response into a Windows DataWriter and reads it back as text; in this environment that round trip loses the body
 * (docs/matchmaking.md), so patch_xsapi_body() recovers the bytes from the stream its thread read last. The includer defines xhr_stream (with a
 * reference count `ref`) and st_release(), which calls cap_forget() before it frees a stream.
 *
 * A slot is free again once its stream is gone, whichever thread it belonged to: the table used to keep every thread id it ever saw, so after 32
 * reader threads (the thread pools come and go over a long session) no new thread got a slot and its XSAPI responses lost their bodies. A
 * reader takes its own reference under the lock (only while the count is above 0), so a stream released on another thread meanwhile is not
 * freed under it.
 */
#define XHR_CAP_MAX 32

static SRWLOCK g_cap_lock = SRWLOCK_INIT;
static struct {
    DWORD tid;
    xhr_stream *s;
} g_cap[XHR_CAP_MAX];
static volatile LONG g_cap_full; /* cap_set calls that found every slot holding a live stream */

/* Records s as the stream thread tid read last; 0 when every slot holds another thread's live stream. */
static int cap_set(DWORD tid, xhr_stream *s)
{
    int i, free_slot = -1, ok = 1;

    AcquireSRWLockExclusive(&g_cap_lock);
    for (i = 0; i < XHR_CAP_MAX; i++) {
        if (g_cap[i].tid == tid) {
            g_cap[i].s = s;
            ReleaseSRWLockExclusive(&g_cap_lock);
            return 1;
        }
        if (free_slot < 0 && !g_cap[i].s) {
            free_slot = i;
        }
    }
    if (free_slot >= 0) {
        g_cap[free_slot].tid = tid;
        g_cap[free_slot].s = s;
    } else {
        InterlockedIncrement(&g_cap_full);
        ok = 0;
    }
    ReleaseSRWLockExclusive(&g_cap_lock);
    return ok;
}

/* Drops a stream that is being freed (st_release, at reference count 0): its slot is free for any thread. */
static void cap_forget(xhr_stream *s)
{
    int i;

    AcquireSRWLockExclusive(&g_cap_lock);
    for (i = 0; i < XHR_CAP_MAX; i++) {
        if (g_cap[i].s == s) {
            g_cap[i].s = NULL;
            g_cap[i].tid = 0;
        }
    }
    ReleaseSRWLockExclusive(&g_cap_lock);
}

/* The stream thread tid read last, with a reference of the caller's own (give it back with st_release), or NULL. */
static xhr_stream *cap_take(DWORD tid)
{
    xhr_stream *r = NULL;
    int i;

    AcquireSRWLockShared(&g_cap_lock);
    for (i = 0; i < XHR_CAP_MAX; i++) {
        if (g_cap[i].tid == tid && g_cap[i].s) {
            xhr_stream *s = g_cap[i].s;
            LONG n = s->ref;
            while (n > 0) { /* a count of 0 is a stream on its way to st_release's free: not taken */
                LONG was = InterlockedCompareExchange(&s->ref, n + 1, n);
                if (was == n) {
                    r = s;
                    break;
                }
                n = was;
            }
            break;
        }
    }
    ReleaseSRWLockShared(&g_cap_lock);
    return r;
}
