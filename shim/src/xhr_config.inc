/* Publish the complete immutable LSP endpoint before any request can use it. */
static wchar_t g_lsp_host[128] = L"127.0.0.1";
static unsigned g_lsp_port = 5080;
static int g_lsp_secure;
/* 0 = not started, 1 = reading, 2 = complete (including default/failure). */
static volatile LONG g_lsp_cfg_loaded;
/* Why the default endpoint is in use, or NULL when fh2mp-lsp.txt named one (the first request logs it: xhr2.inc). */
static const char *g_lsp_cfg_why;
static DWORD g_lsp_cfg_err;

static void xhr_read_cfg(void)
{
    wchar_t path[MAX_PATH];
    char raw[160];
    DWORD got = 0;
    HANDLE f;
    int i, colon = -1, n;

    lstrcpyW(path, g_dir);
    lstrcatW(path, L"\\fh2mp-lsp.txt");
    f = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
    if (f == INVALID_HANDLE_VALUE) {
        g_lsp_cfg_err = GetLastError();
        g_lsp_cfg_why = g_lsp_cfg_err == ERROR_FILE_NOT_FOUND || g_lsp_cfg_err == ERROR_PATH_NOT_FOUND ? "does not exist" : "could not be opened";
        return;
    }
    if (!ReadFile(f, raw, sizeof raw - 1, &got, NULL)) {
        g_lsp_cfg_err = GetLastError();
        g_lsp_cfg_why = "could not be read";
        got = 0;
    }
    CloseHandle(f);
    raw[got] = '\0';
    {
        const char *r = raw;
        if (r[0] == 'h' && r[1] == 't' && r[2] == 't' && r[3] == 'p') {
            if (r[4] == 's' && r[5] == ':' && r[6] == '/' && r[7] == '/') {
                g_lsp_secure = 1;
                g_lsp_port = 443;
                r += 8;
            } else if (r[4] == ':' && r[5] == '/' && r[6] == '/') {
                g_lsp_port = 80;
                r += 7;
            }
        }
        n = 0;
        while (r[n] && r[n] != '\r' && r[n] != '\n' && r[n] != ' ' && r[n] != '/') {
            if (r[n] == ':') {
                colon = n;
            }
            n++;
        }
        if (n == 0) {
            if (!g_lsp_cfg_why) {
                g_lsp_cfg_why = "names no host";
            }
            return;
        }
        for (i = 0; i < (colon >= 0 ? colon : n) && i < 120; i++) {
            g_lsp_host[i] = (wchar_t)(unsigned char)r[i];
        }
        g_lsp_host[i] = 0;
        if (colon >= 0) {
            unsigned v = 0;
            for (i = colon + 1; i < n; i++) {
                v = v * 10 + (unsigned)(r[i] - '0');
            }
            if (v) {
                g_lsp_port = v;
            }
        }
    }
}

static void xhr_load_cfg(void)
{
    if (InterlockedCompareExchange(&g_lsp_cfg_loaded, 1, 0) == 0) {
        xhr_read_cfg();
        InterlockedExchange(&g_lsp_cfg_loaded, 2);
    } else {
        while (InterlockedCompareExchange(&g_lsp_cfg_loaded, 0, 0) != 2) {
            Sleep(1);
        }
    }
}

/* The dev servers: dev-api.forza.scuffed.af (the launcher's --dev) or a host on the dev LSP's own port 5180 (the test rigs). Anything else, the
 * default included, is prod. Used for what only the dev servers may have (autodrive_rule.inc). */
static int lsp_endpoint_is_dev(const wchar_t *host, unsigned port)
{
    static const wchar_t prefix[] = L"dev-api.";
    unsigned i;
    if (port == 5180) {
        return 1;
    }
    for (i = 0; prefix[i]; i++) {
        if (host[i] != prefix[i]) {
            return 0;
        }
    }
    return 1;
}

static int lsp_is_dev(void)
{
    xhr_load_cfg();
    return lsp_endpoint_is_dev(g_lsp_host, g_lsp_port);
}
