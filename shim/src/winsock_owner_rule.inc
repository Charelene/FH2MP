/* A winsock import slot the shim may repoint: one in Azimuth, ws2_32, our own DLL or no module (tests/test_winsock_owner.sh). A slot in
 * any other module is another mod's hook (e.g. Horizon Connect's HorizonConnect.dll) and stays as it is. `mod`: the module's file name. */
static inline int ws2_owner_is_ours(const char *mod)
{
    static const char *const ours[] = {"azimuth.exe", "ws2_32.dll", "fh2mp.dll", "?"};
    unsigned i, j;

    if (!mod || !mod[0]) {
        return 1;
    }
    for (i = 0; i < sizeof ours / sizeof ours[0]; i++) {
        for (j = 0;; j++) {
            char a = mod[j], b = ours[i][j];
            if (a >= 'A' && a <= 'Z') {
                a = (char)(a - 'A' + 'a');
            }
            if (a != b) {
                break;
            }
            if (!a) {
                return 1;
            }
        }
    }
    return 0;
}

/* What the scan does with a slot (tests/test_winsock_owner.sh). `wrapped`: the shim stands a wrapper in this slot (WSASendTo for the UDP
 * ticket, the receive slots for the implicit bind; more in the debug build). `is_want`: the slot already holds what the shim would put there.
 * `ours`: ws2_owner_is_ours() of the slot's current owner. `put_before`: the shim's wrapper was in this slot once already.
 *   WS2_KEEP   leave the slot as it is
 *   WS2_PUT    the wrapper in front of the real function, or the real function for a slot that has no wrapper
 *   WS2_CHAIN  the wrapper in front of another mod's hook: the wrapper's work (the ticket) first, then the other mod's hook. Without it a
 *              mod hooking WSASendTo sent OpenConnection without its ticket, and a server with FH2MP_UDP_AUTH=ticket refuses that.
 * Another mod's hook on a slot without a wrapper stays the only one (#577, Horizon Connect 1.3.0). A hook another mod put over the wrapper
 * after it was there calls the wrapper as its original, so it stays too: chaining to it would call itself. */
enum { WS2_KEEP, WS2_PUT, WS2_CHAIN };
static inline int ws2_slot_action(int wrapped, int is_want, int ours, int put_before)
{
    if (is_want) {
        return WS2_KEEP;
    }
    if (ours) {
        return WS2_PUT;
    }
    if (!wrapped || put_before) {
        return WS2_KEEP;
    }
    return WS2_CHAIN;
}
