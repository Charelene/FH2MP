#!/usr/bin/env bash
# The Drivatar list guard (src/drivatar_list_guard.inc, issue #627): when it lets the game read a Drivatar record (src/drivatar_list_rule.inc), natively.
# Expected values from the game's own code: DrivatarDataManager's vector holds (end - begin) / 0x2658 records (game+0xa22630), begin is NULL until it
# first holds one and end == begin once it is cleared (DrivatarDataManager::ResetRequest, game+0xa1c8a0); game+0x997a66 reads record ebp without
# checking it against end.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include "drivatar_list_rule.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

int main(void)
{
    const unsigned long long b = 0x20000000ull;
    /* the crash of #627: a vector that never held a record (begin and end NULL); the first profile asks for record 0 */
    CHECK(!dlg_has_record(0, 0, 0));
    /* a cleared vector: end == begin, the old records' memory still there but not records any more */
    CHECK(!dlg_has_record(b, b, 0));
    /* one record: record 0 is read, a second local profile's record 1 is not */
    CHECK(dlg_has_record(b, b + DLG_RECORD, 0));
    CHECK(!dlg_has_record(b, b + DLG_RECORD, 1));
    /* eight records: 0..7 */
    CHECK(dlg_has_record(b, b + 8 * DLG_RECORD, 7));
    CHECK(!dlg_has_record(b, b + 8 * DLG_RECORD, 8));
    /* half a record at the end (not a vector the game makes): not a record to read */
    CHECK(!dlg_has_record(b, b + DLG_RECORD / 2, 0));
    /* end below begin (a torn read): nothing */
    CHECK(!dlg_has_record(b + DLG_RECORD, b, 0));
    /* AL is the game's answer; only it changes */
    CHECK(dlg_rax(0x1234567800000001ull, 1) == 0x1234567800000001ull);
    CHECK(dlg_rax(0x1234567800000001ull, 0) == 0x1234567800000000ull);
    CHECK(dlg_rax(0xffffffffffffffffull, 0) == 0xffffffffffffff00ull);

    if (!failed) puts("drivatar list guard: all checks pass");
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
