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
