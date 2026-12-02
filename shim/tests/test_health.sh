#!/usr/bin/env bash
# The watcher's decisions and the run id text (src/health.inc, the part without Windows calls): runs natively. The run ids it writes must pass the server's own
# check (native/internal/diag RunID), or the server would drop them from its lines without a word.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include <string.h>
#define HEALTH_LOGIC_ONLY
#include "health.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { fprintf(stderr, "FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)
static health_state h;
static unsigned long long ms, pause_ms;
static int step(unsigned long long now, unsigned long long last) { ms = pause_ms = 0; return health_step(&h, now, last, &ms, &pause_ms); }
int main(void)
{
    unsigned long long t = 1000000;
    char text[20];
    int i;

    CHECK(step(t, 0) == HEALTH_NOTHING);                         /* no prediction yet: the menus before the first session say nothing */
    for (i = 0; i < 10; i++) {                                   /* never flowed: never "stopped" */
        CHECK(step(t += 1000, 0) == HEALTH_NOTHING);
    }
    t += 1000;
    CHECK(step(t, t - 60000) == HEALTH_NOTHING);                 /* a stale time seen first (the watcher started late): nothing was seen stopping */
    t += 1000;
    CHECK(step(t, t - 61000) == HEALTH_NOTHING);
    for (i = 0; i < 5; i++) {                                    /* flowing */
        t += 1000;
        CHECK(step(t, t - 16) == HEALTH_NOTHING);
    }
    unsigned long long stop = t - 16;
    CHECK(step(t += 1000, stop) == HEALTH_NOTHING);              /* a gap below the limit is not a stop */
    CHECK(step(t += 1000, stop) == HEALTH_NOTHING);
    CHECK(step(t += 1000, stop) == HEALTH_NOTHING);
    CHECK(step(t += 1000, stop) == HEALTH_NOTHING);
    CHECK(step(t += 1000, stop) == HEALTH_PREDICTIONS_STOPPED);  /* once */
    CHECK(ms >= HEALTH_SILENT_MS);
    for (i = 0; i < 60; i++) {
        CHECK(step(t += 1000, stop) == HEALTH_NOTHING);          /* and only once */
    }
    t += 1000;
    CHECK(step(t, t - 10) == HEALTH_PREDICTIONS_RESUMED);
    CHECK(ms == t - 10 - stop);                                  /* the length of the silence */
    t += 1000;
    CHECK(step(t, t - 10) == HEALTH_NOTHING);
    t += 9000;                                                   /* the whole process stood still: this is not a game stop on its own */
    CHECK(step(t, t - 9000) == (HEALTH_PROCESS_PAUSED | HEALTH_PREDICTIONS_STOPPED));
    CHECK(pause_ms == 9000);
    t += 1000;
    CHECK(step(t, t - 5) == HEALTH_PREDICTIONS_RESUMED);
    t += 2999;
    CHECK(!(step(t, t - 5) & HEALTH_PROCESS_PAUSED));            /* just under the limit */

    {   /* memory: one sample a second; GB and MB in bytes */
        const unsigned long long GB = 1ull << 30, MB = 1ull << 20, U = HEALTH_MEM_UNKNOWN;
        static health_mem m;
        unsigned long long d[3], c = 8 * GB, a = 14 * GB, g = 768 * MB;
        int w, jumps = 0, written = 0;

        for (i = 0; i < 30; i++) {                                    /* steady play: a few MB up and down */
            CHECK(health_memory_step(&m, c + (i % 3) * 40 * MB, a - (i % 2) * 300 * MB, g, d, &w) == 0 && !w);
        }
        for (i = 0; i < 20; i++) {                                    /* a slow fill: 300 MB a second never makes 1 GB within 3 s */
            c += 300 * MB;
            a -= 300 * MB;
            CHECK(health_memory_step(&m, c, a, g, d, &w) == 0);
        }
        for (i = 0; i < 4; i++) {                                     /* level again */
            CHECK(health_memory_step(&m, c, a, g, d, &w) == 0);
        }
        c += 600 * MB;
        CHECK(health_memory_step(&m, c, a, g, d, &w) == 0);
        c += 500 * MB;                                                /* 1.1 GB within the window */
        CHECK(health_memory_step(&m, c, a, g, d, &w) == HEALTH_MEM_COMMIT && w && d[0] >= GB);
        CHECK(health_memory_step(&m, c, a, g, d, &w) == 0);           /* one jump, one line */
        a -= 2 * GB + MB;                                             /* free RAM falls while the game's commit stays: another program, still worth a line */
        CHECK(health_memory_step(&m, c, a, g, d, &w) == HEALTH_MEM_AVAIL && d[1] > 2 * GB);
        c += 4 * GB;                                                  /* a burst: VRAM overflowing shows in all three at once */
        a -= 4 * GB;
        g += 3 * GB;
        CHECK(health_memory_step(&m, c, a, g, d, &w) == (HEALTH_MEM_COMMIT | HEALTH_MEM_AVAIL | HEALTH_MEM_GPU) && d[2] == 3 * GB);
        CHECK(health_memory_step(&m, c, a, U, d, &w) == 0 && d[2] == 0);      /* GPU not readable: never a GPU jump */
        for (i = 0; i < 200; i++) {                                   /* a runaway that keeps going: 20 lines, then every 25th */
            c += 2 * GB;
            jumps += health_memory_step(&m, c, a, U, d, &w) != 0;
            written += w;
        }
        CHECK(jumps == 200 && m.lines == 203);
        CHECK(written == 17 + 8);                                     /* lines 4..20, then 25, 50, .. 200 */
        CHECK(health_memory_moved(0, U, 8 * GB, U));                  /* the first level line is always written */
        CHECK(!health_memory_moved(8 * GB, g, 8 * GB + 255 * MB, g + 100 * MB));
        CHECK(health_memory_moved(8 * GB, g, 8 * GB - 256 * MB, g));
        CHECK(health_memory_moved(8 * GB, g, 8 * GB, g + 256 * MB));
        CHECK(!health_memory_moved(8 * GB, U, 8 * GB, 5 * GB));       /* an unknown GPU reading is no move */
    }

    {   /* the heap census: when it is due, what is a heap segment, the tally of pointers */
        const unsigned long long GB = 1ull << 30;
        static health_tally t;
        unsigned char hdr[0x40] = {0};
        unsigned long long heap = 0x1e741a30000ull, base = 0x1f546d60000ull;
        unsigned top[3], n, k;
        int stage = 0;

        CHECK(!health_census_due(19 * GB, 16 * GB, &stage) && stage == 0);       /* 1.19 x RAM: a heavy but healthy game */
        CHECK(health_census_due(20 * GB, 16 * GB, &stage) && stage == 1);        /* 1.25 x */
        CHECK(!health_census_due(30 * GB, 16 * GB, &stage) && stage == 1);       /* once per stage */
        CHECK(health_census_due(40 * GB, 16 * GB, &stage) && stage == 2);        /* 2.5 x */
        CHECK(!health_census_due(61 * GB, 16 * GB, &stage) && stage == 2);       /* twice per game at most */
        stage = 0;
        CHECK(!health_census_due(61 * GB, 0, &stage) && stage == 0);             /* RAM unknown: never */
        /* the watches: past 1.25 x RAM and 14 GB, since a normal boot takes up to ~12 GB and an 8 GB PC passes 1.25 x RAM in a normal boot */
        CHECK(!health_watch_due(11 * GB, 8 * GB, 0));                             /* an 8 GB laptop booting: no hooks */
        CHECK(health_watch_due(14 * GB, 8 * GB, 0));
        CHECK(!health_watch_due(19 * GB, 16 * GB, 0) && health_watch_due(20 * GB, 16 * GB, 0));
        CHECK(!health_watch_due(39 * GB, 16 * GB, 1) && health_watch_due(40 * GB, 16 * GB, 1));
        CHECK(!health_watch_due(61 * GB, 16 * GB, 2));                            /* two windows per game at most */
        CHECK(!health_watch_due(61 * GB, 0, 0));                                  /* RAM unknown: never */
        CHECK(!health_watch_due(39 * GB, 32 * GB, 0) && health_watch_due(40 * GB, 32 * GB, 0));

        /* the segment the 2026-11-13 dump kept: 0xffeeffee at +0x10, heap at +0x28, its own base at +0x30 */
        hdr[0x10] = 0xee, hdr[0x11] = 0xff, hdr[0x12] = 0xee, hdr[0x13] = 0xff, hdr[0x14] = 2;
        for (k = 0; k < 8; k++) {
            hdr[0x28 + k] = (unsigned char)(heap >> (8 * k));
            hdr[0x30 + k] = (unsigned char)(base >> (8 * k));
        }
        CHECK(health_heap_segment(hdr, base) == heap);
        CHECK(health_heap_segment(hdr, base + 0x10000) == 0);                   /* another allocation's copy of a header */
        hdr[0x12] = 0;
        CHECK(health_heap_segment(hdr, base) == 0);                             /* no signature */

        for (k = 0; k < 5; k++) health_tally_add(&t, 0x1406f40f8ull);
        for (k = 0; k < 2; k++) health_tally_add(&t, 0x14017fee0ull);
        for (k = 0; k < 3; k++) health_tally_add(&t, 0x1406f3ec8ull);
        health_tally_add(&t, 0x7ff800001000ull);
        n = health_tally_top(&t, 3, top);
        CHECK(n == 3 && t.key[top[0]] == 0x1406f40f8ull && t.count[top[0]] == 5);
        CHECK(t.key[top[1]] == 0x1406f3ec8ull && t.key[top[2]] == 0x14017fee0ull);
        for (k = 0; k < HEALTH_TALLY_SLOTS + 10; k++) health_tally_add(&t, 0x100000000ull + k * 8);   /* a full table counts what it drops */
        CHECK(t.dropped == 14 && t.count[top[0]] == 5);
    }

    {   /* the census also fires when the system's commit charge is nearly full: a 16 GB PC dies below 1.25 x RAM, so the RAM stages
           never reach it (report 4e561e98e5c73053, 2026-12-02) */
        const unsigned long long GB = 1ull << 30;
        CHECK(health_census_pressure(25 * GB, 23 * GB));              /* 92% */
        CHECK(!health_census_pressure(25 * GB, 22 * GB));             /* 88% */
        CHECK(health_census_pressure(25 * GB, 25 * GB * 90 / 100));   /* exactly 90% */
        CHECK(!health_census_pressure(0, 25 * GB));                   /* the limit is not readable: never */
    }

    CHECK(run_id_ok("ab12cd34"));
    CHECK(!run_id_ok("AB12CD34"));
    CHECK(!run_id_ok("ab12cd3"));
    CHECK(!run_id_ok("ab12cd345"));
    CHECK(!run_id_ok("ab12cd3g"));
    CHECK(!run_id_ok(""));
    run_request_text(text, "ab12cd34", 57);
    CHECK(!strcmp(text, "ab12cd34.57"));
    puts(text);
    run_request_text(text, "ab12cd34", 0);
    CHECK(!strcmp(text, "ab12cd34.0"));
    run_request_text(text, "ab12cd34", 4294967295UL);
    CHECK(!strcmp(text, "ab12cd34.4294967295") && strlen(text) < sizeof text);
    puts(text);
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t" > "$tmp/ids"
# the server's rule for a run id (native/internal/diag RunID, formerly server/diag.py run_id): 8 hex digits, optionally .<request number>
while IFS= read -r line; do
    line=${line%$'\r'}
    [[ "$line" =~ ^[0-9a-f]{8}(\.[0-9]{1,10})?$ ]] || { echo "run id the server would not accept: $line"; exit 1; }
done < "$tmp/ids"
echo "health: all checks pass"
