#!/usr/bin/env bash
# Online-surface probe (src/surface_probe.inc) against a fake game image and stand-in natives, see tests/test_surface_probe.c.
# FH2_EXE=<path to forza_durango_release_final.exe> also checks the three imports in the real exe's import table.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
cleanup() { if command -v wineserver >/dev/null 2>&1; then WINEPREFIX="$tmp/prefix" wineserver -w || true; fi; rm -rf "$tmp"; }
trap cleanup EXIT
${CC:-x86_64-w64-mingw32-gcc} -O2 -Wall -Wextra -Wno-unused-function -I . -I ../third_party/fh2-mod-platform tests/test_surface_probe.c -o "$tmp/test.exe"
if command -v wine >/dev/null 2>&1; then
    . tests/wine_prefix.sh; wine_prefix "$tmp/prefix"
    WINEPREFIX="$tmp/prefix" WINEDEBUG=-all wine "$tmp/test.exe"
else
    "$tmp/test.exe"
fi
