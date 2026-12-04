/* The response stream table of src/xhr_cap.inc: a slot is free again once its stream is gone, whichever thread it belonged to (the table used to
 * keep every thread id, so after 32 reader threads no thread got a slot), and a stream taken by one thread is not freed by another's release. */
#include <windows.h>
#include <stdio.h>

typedef struct {
    const void *const *vtbl;
    volatile LONG ref;
    unsigned magic;
} xhr_stream;

static void cap_forget(xhr_stream *s);
static volatile LONG g_freed;

static ULONG STDMETHODCALLTYPE st_release(void *self)
{
    xhr_stream *s = (xhr_stream *)self;
    LONG r = InterlockedDecrement(&s->ref);
    if (r == 0) {
        cap_forget(s);
        s->magic = 0xdeadu;
        InterlockedIncrement(&g_freed);
        HeapFree(GetProcessHeap(), 0, s);
    }
    return (ULONG)r;
}

#include "src/xhr_cap.inc"

static int failed;
#define CHECK(c) do { if (!(c)) { printf("FAIL line %d: %s\n", __LINE__, #c); failed = 1; } } while (0)

static xhr_stream *stream_new(void)
{
    xhr_stream *s = (xhr_stream *)HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, sizeof *s);
    s->ref = 1;
    s->magic = 0x11feu;
    return s;
}

static volatile LONG g_stop, g_bad, g_taken;

/* takes the stream of thread id 7 over and over and checks it is alive while it holds it */
static DWORD WINAPI taker(void *unused)
{
    (void)unused;
    while (!g_stop) {
        xhr_stream *s = cap_take(7);
        if (s) {
            if (s->magic != 0x11feu || s->ref < 1) {
                InterlockedIncrement(&g_bad);
            }
            InterlockedIncrement(&g_taken);
            st_release(s);
        }
    }
    return 0;
}

int main(void)
{
    int i;
    setvbuf(stdout, NULL, _IONBF, 0);

    /* 100 reader threads one after the other, each with its stream gone before the next: the 101st still gets a slot */
    for (i = 0; i < 100; i++) {
        xhr_stream *s = stream_new();
        CHECK(cap_set(1000 + i, s));
        st_release(s);
    }
    {
        xhr_stream *s = stream_new(), *t;
        CHECK(cap_set(5000, s));
        t = cap_take(5000);
        CHECK(t == s && s->ref == 2);
        if (t) {
            st_release(t);
        }
        st_release(s);
        CHECK(cap_take(5000) == NULL);
    }
    /* 32 live streams fill the table; a 33rd thread is told so instead of overwriting another thread's slot */
    {
        xhr_stream *live[XHR_CAP_MAX], *extra = stream_new();
        for (i = 0; i < XHR_CAP_MAX; i++) {
            live[i] = stream_new();
            CHECK(cap_set(2000 + i, live[i]));
        }
        CHECK(!cap_set(9999, extra) && g_cap_full == 1);
        CHECK(cap_take(2005) == live[5]);
        st_release(live[5]);
        for (i = 0; i < XHR_CAP_MAX; i++) {
            st_release(live[i]);
        }
        CHECK(cap_set(9999, extra));
        st_release(extra);
    }
    /* one thread takes thread 7's stream while this one replaces and releases it 200000 times: a taken stream is never a freed one */
    {
        HANDLE t = CreateThread(NULL, 0, taker, NULL, 0, NULL);
        for (i = 0; i < 200000; i++) {
            xhr_stream *s = stream_new();
            cap_set(7, s);
            st_release(s);
        }
        g_stop = 1;
        WaitForSingleObject(t, INFINITE);
        CloseHandle(t);
        CHECK(g_bad == 0);
        printf("taken %ld times, freed %ld streams\n", (long)g_taken, (long)g_freed);
    }
    puts(failed ? "FAILED" : "ok");
    return failed;
}
