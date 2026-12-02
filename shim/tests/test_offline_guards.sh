#!/usr/bin/env bash
# Offline runs make the shim's game-bug guards (offline_guards in src/fh2mp_mod.c): the real DLL on a fake platform and game image, see test_offline_guards.c.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
cleanup() {
  WINEPREFIX="$tmp/prefix" wineserver -k >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
. tests/wine_prefix.sh; wine_prefix "$tmp/prefix"
mkdir -p "$tmp/prefix"
x86_64-w64-mingw32-gcc -O2 -Wall -Wextra -Wno-cast-function-type -municode -I ../third_party/fh2-mod-platform -I . tests/test_offline_guards.c -o "$tmp/test.exe"
x86_64-w64-mingw32-gcc -O2 -shared -nostartfiles -Wl,--entry=DllMain -static-libgcc \
  -DFH2MP_SHIM_VERSION='"offline-guards-test"' -DFH2MOD_PLATFORM_VERSION='"2.9.0"' \
  -I ../third_party/fh2-mod-platform src/fh2mp_mod.c -o "$tmp/FH2MP.dll" -lkernel32
dll="Z:${tmp//\//\\}\\FH2MP.dll"   # Wine's path of it; on Windows the host's own
command -v cygpath >/dev/null 2>&1 && dll=$(cygpath -w "$tmp/FH2MP.dll")
WINEPREFIX="$tmp/prefix" WINEDEBUG=-all wine "$tmp/test.exe" "$dll"
