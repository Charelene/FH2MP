#!/usr/bin/env bash
# The lap counter's guard (lml_counter_unready in src/lms_laps.inc, issue #599): when the game's own update is skipped, natively, on a stand-in component.
# The function is taken from the source as it stands (the rest of the file needs Windows).
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
{
    grep -E '^#define LMC_(DATA|PROGRESS)_OBJECT ' src/lms_laps.inc
    sed -n '/^static int lml_counter_unready(/,/^}/p' src/lms_laps.inc
} > "$tmp/unready.inc"
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include <string.h>
#include "unready.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

static int skipped(void *view, void *progress)
{
    static unsigned char component[0x100];
    memset(component, 0, sizeof component);
    memcpy(component + 0xd0, &view, sizeof view);
    memcpy(component + 0xa8, &progress, sizeof progress);
    return lml_counter_unready(component);
}

int main(void)
{
    int a, b;
    CHECK(skipped(&a, NULL));       /* the crash: a view, no progress object */
    CHECK(!skipped(&a, &b));        /* a race with its counter: the game's update runs */
    CHECK(!skipped(NULL, NULL));    /* no view: the game's update returns at once by itself */
    CHECK(!skipped(NULL, &b));
    if (!failed) puts("lap counter guard: all checks pass");
    return failed != 0;
}
EOT
# the detour asks before it calls the game's update
sed -n '/^static void lml_counter_update(/,/^}/p' src/lms_laps.inc | tr -d '\n' | grep -q 'if (!lml_counter_unready(component)) { *g_lmc_orig(component);' ||
    { echo "FAIL: lml_counter_update calls the game's update without lml_counter_unready" >&2; exit 1; }
${HOSTCC:-cc} -O2 -Wall -Wextra -I "$tmp" -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
