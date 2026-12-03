#!/usr/bin/env bash
# Traffic diagnostics (src/diag_trace.inc) against a fake game image and stand-in natives, see tests/test_diag.c.
# `test_diag.sh --check-lines FILE` runs only the check of the line format on a file of the test's --lines output, without Wine.
set -euo pipefail
cd "$(dirname "$0")/.."

# The lines the hooks wrote must be in the "diag:" format of fh2mp.log: "[tick] diag: HH:MM:SS.mmm UTC <text>" with every kind of text (own, req, warp,
# server take|drop|denied) and the count it was told was dropped (60 lines over the limit). The analysis script that reads these lines
# (tools/analysis/diag_report.py) is local to the maintainer and not in the repository, and Python is not used here, so its patterns are spelled out below.
check_lines() {
    awk '
        { sub(/\r$/, "") }
        match($0, /^\[[0-9]+\] diag: [0-9][0-9]:[0-9][0-9]:[0-9][0-9]\.[0-9]+ UTC /) {
            text = substr($0, RLENGTH + 1)
            if (text ~ /^server (take|drop|denied) car [0-9]+$/) { split(text, w, " "); kinds["server " w[2]]++ }
            else if (text ~ /^authority car [0-9]+ local [0-9] -> [0-9] from \+0x[0-9a-f]+$/) kinds["own"]++
            else if (text ~ /^request car [0-9]+ sent, [0-9]+ ms after the last one, local was [0-9], now [0-9]$/) kinds["req"]++
            else if (text ~ /^warp of a remote traffic car \(object 0x[0-9a-f]+\)$/) kinds["warp"]++
            else if (text ~ /^[0-9]+ lines over the limit/) { split(text, w, " "); lost += w[1] }
        }
        END {
            bad = 0
            split("own,req,warp,server take,server drop,server denied", want, ",")
            for (i = 1; i in want; i++) {
                if (kinds[want[i]] < 1) { printf "the format check found no \"%s\" line\n", want[i] > "/dev/stderr"; bad = 1 }
            }
            if (lost != 60) { printf "the format check read %d dropped lines, the shim wrote 60\n", lost > "/dev/stderr"; bad = 1 }
            exit bad
        }' "$1"
}

if [ "${1:-}" = --check-lines ]; then
    check_lines "$2"
    exit
fi

tmp=$(mktemp -d)
cleanup() { WINEPREFIX="$tmp/prefix" wineserver -w || true; rm -rf "$tmp"; }
trap cleanup EXIT
. tests/wine_prefix.sh; wine_prefix "$tmp/prefix"
${CC:-x86_64-w64-mingw32-gcc} -O2 -Wall -Wextra -Wno-unused-function -I . tests/test_diag.c -o "$tmp/test.exe"
WINEPREFIX="$tmp/prefix" WINEDEBUG=-all wine "$tmp/test.exe"
WINEPREFIX="$tmp/prefix" WINEDEBUG=-all wine "$tmp/test.exe" --lines | tr -d '\r' > "$tmp/lines"
check_lines "$tmp/lines"
WINEPREFIX="$tmp/prefix" wineserver -w
