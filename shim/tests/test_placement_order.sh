#!/usr/bin/env bash
# The placement fallback is the first change late_init makes once the game's code is ready (issues #651, #668: among the last ones it came after the
# game's first textures, and Azimuth ended the game). late_init needs the whole game, so this reads the source; test_offline_guards.c checks the same
# for offline runs with the real DLL.
set -euo pipefail
cd "$(dirname "$0")/.."
body=$(sed -n '/^static DWORD WINAPI late_init(/,/^}/p' src/fh2mp_mod.c | sed -n '/^    wait_for_executable_game();/,$p')
[ -n "$body" ] || { echo "FAIL: late_init or its wait_for_executable_game() is not where this check looks" >&2; exit 1; }
first=$(grep -o -E '\b(patch|install|start|redirect)_[a-z0-9_]+\(|\boom_guard_install\(' <<<"$body" | head -1)
[ "$first" = "patch_placement_fallback(" ] || { echo "FAIL: late_init's first change is $first), not patch_placement_fallback()" >&2; exit 1; }
[ "$(grep -c 'patch_placement_fallback()' <<<"$body")" = 1 ] || { echo "FAIL: late_init makes the placement fallback more than once" >&2; exit 1; }
echo "placement order: the fallback is late_init's first change"
