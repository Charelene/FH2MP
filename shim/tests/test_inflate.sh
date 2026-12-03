#!/usr/bin/env bash
# Checks src/inflate.inc (the shim's zip reader) against Go's compress/flate: stored, fixed and dynamic blocks at every level, random, text, run
# and repeated data, and streams it must refuse (native/cmd/shimcheck inflate makes them and compares). Needs a C compiler and Go. With a path
# to the game's media/stateflow.zip it also inflates global.xml from it. Usage: shim/tests/test_inflate.sh [stateflow.zip]
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'C'
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifdef _WIN32
#include <fcntl.h>
#include <io.h>
#endif
static void mem_copy(void *d, const void *s, size_t n) { memcpy(d, s, n); }
#define INFLATE_ONLY
#include "inflate.inc"
int main(int argc, char **argv)
{
    FILE *f = fopen(argv[1], "rb");
    size_t want = (size_t)atol(argv[2]), n;
    static unsigned char in[1 << 24];
    unsigned char *allocation = malloc(want + 32), *out = allocation + 16;
    int ok;
    if (!f || !allocation) return 3;
    memset(allocation, 0xa5, want + 32);
    n = fread(in, 1, sizeof in, f);
    fclose(f);
    ok = inflate_raw(in, n, out, want);
    for (size_t i = 0; i < 16; i++) {
        if (allocation[i] != 0xa5 || out[want+i] != 0xa5) return 2;
    }
    if (!ok) { free(allocation); return 1; }
#ifdef _WIN32
    _setmode(_fileno(stdout), _O_BINARY);   /* a Windows stdout is text: it would turn every 0x0a of the output into 0x0d 0x0a */
#endif
    fwrite(out, 1, want, stdout);
    free(allocation);
    return 0;
}
C
${HOSTCC:-cc} -O2 -Wall -I src -o "$tmp/t" "$tmp/t.c"
# the helper's exit status is 0 for a stream it inflated to the exact size, 1 for one it refused, 2 for a write outside its output, anything else
# a crash; shimcheck makes every stream and says what each must give (a path is made absolute here: shimcheck runs in native/)
zip=${1:-}
[ -z "$zip" ] || zip=$(cd "$(dirname "$zip")" && pwd)/$(basename "$zip")
(cd ../native && go run ./cmd/shimcheck inflate "$tmp/t" "$zip")
