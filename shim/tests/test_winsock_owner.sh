#!/usr/bin/env bash
# Whose winsock import slot the shim repoints (src/winsock_owner_rule.inc), natively: Azimuth's, ws2_32's and ours are set; another mod's
# hook is left in place (#577, Horizon Connect 1.3.0).
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include "winsock_owner_rule.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

int main(void)
{
    /* the owners the log of report adc0a923f4d12a19 names */
    CHECK(ws2_owner_is_ours("WS2_32.dll"));
    CHECK(ws2_owner_is_ours("azimuth.exe"));
    CHECK(ws2_owner_is_ours("AZIMUTH.EXE"));
    CHECK(ws2_owner_is_ours("FH2MP.dll"));
    CHECK(ws2_owner_is_ours("?"));
    CHECK(ws2_owner_is_ours(""));
    CHECK(ws2_owner_is_ours(NULL));
    CHECK(!ws2_owner_is_ours("HorizonConnect.dll"));
    CHECK(!ws2_owner_is_ours("WINMM.dll"));
    CHECK(!ws2_owner_is_ours("ws2_32.dll.bak"));
    CHECK(!ws2_owner_is_ours("azimuth"));
    CHECK(!ws2_owner_is_ours("FH2MPGuide.dll"));
    if (!failed) puts("winsock owner: all checks pass");
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
