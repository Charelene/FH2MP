#!/usr/bin/env bash
# Every check, one entry point for GitHub (.github/workflows/ci.yml, release.yml) and for a developer machine.
#
#   release/ci.sh [--container] <lane>...
#
# Lanes: go (the game server, the LSP and the release tool in native/: fmt, vet, tests on a disposable PostgreSQL), unit (release flow, pure
# shim checks), shim (the checks of the shim DLL that run as Windows programs: under Wine on Linux, as they are on Windows), quick (go + unit), all (go +
# unit + shim: the lane CI, the release workflow and the verify host run); go, unit and, on Windows, shim run side by side. The go lane runs every Go test
# in one go test run: with the local data folder (<repo>/data or FH2MP_TEST_DATA_DIR: gamedata.sqlite, trafficcars.txt) that includes the trace replays
# and the tests on the game catalog database, which the lane builds in its PostgreSQL from gamedata.sqlite (native/cmd/catload). The lanes for what is
# not in a plain checkout alone: traces (the replays), catalog (the catalog tests, on an existing fh2mp_cat: FH2MP_TEST_PG_ADMIN_DSN and
# FH2MP_TEST_CATALOG_DSN), release-flow (the release flow test: private ops/). They are not part of quick or all.
# A test that was not executed is not a passing test: a prerequisite that is missing (PostgreSQL, data, catalog, ops/) is reported as
# "unavailable" on stderr, in the summary and in $ENCORE_RESULTS_DIR/summary.tsv, never as pass; it fails the step when it is required
# (CI=true or ENCORE_REQUIRE_<DB|DATA|CATALOG|OPS|TOOLS>=1; =0 overrides CI). The go lane owns the database (it starts one) and requires the data and
# catalog tests when the data folder is there; without it they are reported as unavailable unless required; the other lanes own theirs.
# ENCORE_RESULTS_DIR (an absolute folder) collects the results: <lane>.gotest.jsonl (the go test -json stream of a Go run), summary.tsv (one line
# per step: step, pass|FAIL|skip|unavailable, seconds, reason) and, with ENCORE_COVERAGE=1, <lane>.cover.out (report only). The exit status is
# the same with or without them. The go lane runs go test with -race under CI=true (the CI image has cgo and a C compiler), elsewhere with FH2MP_GO_RACE=1; FH2MP_GO_RACE=0 turns it off.
# The launcher, the in-game Guide and the chat client left for Encore in 1.5.0 (with their lanes launcher, mutations and rust); the Python
# servers in server/ were removed on 2026-11-07, and the Go tests replay their frozen fixtures (native/testdata).
# --container runs the lanes in the image built from release/ci.Containerfile (podman or docker): the same Go, Wine, mingw and PostgreSQL as
# GitHub. Without it the host's tools are used, which can differ (host Wine 10/11 vs Debian's).
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

container=0
lanes=()
for a in "$@"; do
    case "$a" in
        --container) container=1 ;;
        unit|shim|go|traces|catalog|release-flow|quick|all) lanes+=("$a") ;;
        -h|--help) sed -n "2,22p" "$root/release/ci.sh"; exit 0 ;;
        *) echo "unknown lane or option: $a" >&2; exit 2 ;;
    esac
done
[ ${#lanes[@]} -gt 0 ] || { sed -n "2,22p" "$root/release/ci.sh" >&2; exit 2; }

if [ -n "${ENCORE_RESULTS_DIR:-}" ]; then
    case "$ENCORE_RESULTS_DIR" in
        /*|[A-Za-z]:*) ;;   # a path or a drive letter (Git Bash on Windows)
        *) echo "ENCORE_RESULTS_DIR must be an absolute path: $ENCORE_RESULTS_DIR" >&2; exit 2 ;;
    esac
    mkdir -p "$ENCORE_RESULTS_DIR"
fi

if [ "$container" = 1 ]; then
    # The GitHub image action builds/loads Docker's image; use the same engine
    # there even when the runner also happens to have Podman installed.
    if [ "${GITHUB_ACTIONS:-}" = true ]; then
        engine=$(command -v docker || true)
    else
        engine=$(command -v podman || command -v docker || true)
    fi
    [ -n "$engine" ] || { echo "--container needs podman or docker" >&2; exit 2; }
    # the tag names the image's input, so an edited Containerfile builds a new one
    tag=fh2mp-ci:$(sha256sum < release/ci.Containerfile | cut -c1-16)
    "$engine" image exists "$tag" 2>/dev/null || "$engine" image inspect "$tag" >/dev/null 2>&1 \
        || "$engine" build -f release/ci.Containerfile -t "$tag" .
    opts=(--rm -v "$root:/src:Z" -w /src)
    [ "$(basename "$engine")" = podman ] && opts+=(--userns=keep-id)
    # what the checks read from the environment goes in with them; the folders of the results and of the data are the same path inside
    for v in CI ENCORE_RESULTS_DIR ENCORE_COVERAGE ENCORE_REQUIRE_DB ENCORE_REQUIRE_DATA ENCORE_REQUIRE_CATALOG ENCORE_REQUIRE_OPS \
             FH2MP_TEST_DATA_DIR FH2MP_LOCAL_ROOT FH2MP_TEST_PG_ADMIN_DSN FH2MP_TEST_CATALOG_DSN; do
        [ -z "${!v:-}" ] || opts+=(-e "$v")
    done
    for v in ENCORE_RESULTS_DIR FH2MP_TEST_DATA_DIR FH2MP_LOCAL_ROOT; do
        [ -z "${!v:-}" ] || opts+=(-v "${!v}:${!v}:Z")
    done
    exec "$engine" run "${opts[@]}" "$tag" release/ci.sh "${lanes[@]}"
fi

started=$(date +%s)
# every step's result goes to one file: steps that run side by side (a background group is a subshell) all reach the summary and the exit status
notes=$(mktemp)

note() {   # note <step> <pass|FAIL|skip|unavailable> <seconds> [reason]: one step's result, in the summary and in summary.tsv
    local reason=${4:-}
    reason=${reason//[$'\t\r\n']/ }
    printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$reason" >> "$notes"
    [ -z "${ENCORE_RESULTS_DIR:-}" ] || printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$reason" >> "$ENCORE_RESULTS_DIR/summary.tsv"
}

bg_start() {   # bg_start <var> <name> <command...>: run it side by side with what follows; its output waits in a file until bg_finish shows it
    local var=$1 name=$2 log
    shift 2
    log=$(mktemp)
    ( "$@" ) > "$log" 2>&1 &
    printf -v "$var" '%s:%s:%s' "$!" "$name" "$log"
}
bg_finish() {   # bg_finish <the value bg_start set>: wait for the group, show its output; a group that itself exits non-zero (not one of its steps) fails
    local pid=${1%%:*} rest=${1#*:} rc=0
    wait "$pid" || rc=$?
    cat "${rest#*:}"
    rm -f "${rest#*:}"
    [ $rc = 0 ] || note "${rest%%:*}" FAIL 0 "the group exited $rc"
}
unavailable() {   # unavailable <step> <reason>: a prerequisite is missing and not required; the step did not run (or not all of it), which is not a pass
    echo "UNAVAILABLE: $1: $2" >&2
    note "$1" unavailable 0 "$2"
}
require() {   # require <DB|DATA|CATALOG|OPS>: is a missing prerequisite a failure here (CI=true or ENCORE_REQUIRE_<X>=1; =0 overrides CI)
    local v=ENCORE_REQUIRE_$1
    v=${!v:-}
    [ "$v" = 1 ] && return 0
    [ "$v" != 0 ] && [ "${CI:-}" = true ]
}

run() {   # run <name> <command...>: time it and remember the result
    local name=$1 t0 rc
    shift
    t0=$(date +%s)
    [ -z "${GITHUB_ACTIONS:-}" ] || echo "::group::$name"
    set +e
    "$@"
    rc=$?
    set -e
    [ -z "${GITHUB_ACTIONS:-}" ] || echo "::endgroup::"
    if [ $rc = 0 ]; then note "$name" pass $(( $(date +%s) - t0 )); else note "$name" FAIL $(( $(date +%s) - t0 )) "exit $rc"; fi
}

plain_gotest() {   # the text a go test -json stream stands for, as go test prints it (the stream itself goes to the results folder)
    local line
    while IFS= read -r line; do
        case $line in
            *'"Action":"output"'*)
                line=${line#*\"Output\":\"}
                line=${line%\"\}}                 # the closing of the object
                line=${line%\",\"OutputType\":*}  # newer Go adds the field OutputType after Output
                line=${line//\\\"/\"}
                printf '%b' "$line"
                ;;
        esac
    done
}

unavail_kinds() {   # unavail_kinds <file>: "<kind> TAB <tests> TAB <the first reason>" for each kind of prerequisite the Go tests found missing (internal/prereq)
    if [ -s "$1" ]; then
        awk -F'\t' '{ n[$1]++; if (!($1 in why)) why[$1] = $3 } END { for (k in n) printf "%s\t%d\t%s\n", k, n[k], why[k] }' "$1" | sort
    fi
}

go_env=()
go_step() {   # go_step <step> <lane> <own|shared> <go test args...> (in native/, with the variables of go_env)
    # own: the lane exists for what a test needs that is not in a plain checkout, so a test that was skipped makes the step unavailable, not pass.
    # shared: the step passes when what ran passed, and what was unavailable is listed beside it.
    local step=$1 lane=$2 own=$3 t0 rc secs un kinds kind n why text=
    shift 3
    un=$(mktemp)
    t0=$(date +%s)
    [ -z "${GITHUB_ACTIONS:-}" ] || echo "::group::$step"
    set +e
    (
        cd native
        export ENCORE_UNAVAILABLE_FILE=$un
        [ ${#go_env[@]} -eq 0 ] || export "${go_env[@]}"
        if [ -n "${ENCORE_RESULTS_DIR:-}" ]; then
            cover=()
            [ "${ENCORE_COVERAGE:-}" != 1 ] || cover=(-covermode=atomic -coverpkg=./... "-coverprofile=$ENCORE_RESULTS_DIR/$lane.cover.out")
            go test -json "${cover[@]}" "$@" | tee "$ENCORE_RESULTS_DIR/$lane.gotest.jsonl" | plain_gotest
        else
            go test "$@"
        fi
    )
    rc=$?
    set -e
    [ -z "${GITHUB_ACTIONS:-}" ] || echo "::endgroup::"
    secs=$(( $(date +%s) - t0 ))
    kinds=$(unavail_kinds "$un")
    rm -f "$un"
    if [ $rc != 0 ]; then
        note "$step" FAIL "$secs" "exit $rc"
    elif [ "$own" = own ] && [ -n "$kinds" ]; then
        while IFS=$'\t' read -r kind n why; do
            text+="${text:+; }$kind: $n tests skipped, e.g. ${why:0:160}"
        done <<< "$kinds"
        echo "UNAVAILABLE: $step: $text" >&2
        note "$step" unavailable "$secs" "$text"
        return 0
    else
        note "$step" pass "$secs"
    fi
    if [ -n "$kinds" ]; then
        while IFS=$'\t' read -r kind n why; do
            unavailable "$step ($kind)" "$n tests skipped, e.g. ${why:0:160}"
        done <<< "$kinds"
    fi
}

default_env() {   # default_env <VAR> <value>: for the Go tests of a step, unless the caller set it
    [ -n "${!1:-}" ] || go_env+=("$1=$2")
}

race_on() {   # the race detector: on under CI=true (the CI image has cgo and a C compiler), off elsewhere unless FH2MP_GO_RACE=1; FH2MP_GO_RACE=0 turns it off anywhere
    [ "${FH2MP_GO_RACE:-}" = 1 ] && return 0
    [ "${FH2MP_GO_RACE:-}" != 0 ] && [ "${CI:-}" = true ]
}

race_default_check() {   # ci.sh's own check: the switch does what the header says
    local case_ got ci race res
    for case_ in "true  unset 1" "true  0 0" "true  1 1" "false unset 0" "false 1 1" "false 0 0"; do
        read -r ci race got <<< "$case_"
        [ "$race" != unset ] || race=
        if [ "$ci" = true ]; then ci=true; else ci=; fi
        if CI=$ci FH2MP_GO_RACE=$race race_on; then res=1; else res=0; fi
        [ "$res" = "$got" ] || { echo "race_on: CI=$ci FH2MP_GO_RACE=$race gave $res, expected $got" >&2; return 1; }
    done
}

tool_works() {   # tool_works <wine|go>: the tool is here (Wine needs its wineserver too)
    case "$1" in
        wine) command -v wine >/dev/null 2>&1 && command -v wineserver >/dev/null 2>&1 ;;
        winexe) tool_works wine || case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) true ;; *) false ;; esac ;;   # a check that runs a Windows program: Wine, or Windows itself
        *) command -v "$1" >/dev/null 2>&1 ;;
    esac
}

needs_run() {   # needs_run <wine|go> <step> <command...>: run, when the tool is here; unavailable when it is not, a failure where it is required
    local tool=$1
    shift
    if tool_works "$tool" || require TOOLS; then
        run "$@"
    else
        unavailable "$1" "no working $tool here, so this check did not run (ENCORE_REQUIRE_TOOLS=1 or CI=true makes that a failure)"
    fi
}

tool_gate_check() {   # ci.sh's own check: needs_run runs the step, reports it unavailable or lets it fail, as the header says
    local d got case_ dir tool want vars v
    d=$(mktemp -d)
    mkdir "$d/go" "$d/winehalf" "$d/wine" "$d/none"
    printf '#!/bin/sh\nexit 0\n' > "$d/go/go"
    printf '#!/bin/sh\nexit 0\n' > "$d/winehalf/wine"
    printf '#!/bin/sh\nexit 0\n' > "$d/wine/wine"
    printf '#!/bin/sh\nexit 0\n' > "$d/wine/wineserver"
    chmod +x "$d"/*/*
    # <the folder that is the whole PATH> <tool> <what needs_run does> [VAR=value ...]
    for case_ in "go go ran" "none go unavailable" "winehalf wine unavailable" "wine wine ran" "none wine unavailable" \
                 "none go ran CI=true" "none go ran ENCORE_REQUIRE_TOOLS=1" "none go unavailable CI=true ENCORE_REQUIRE_TOOLS=0" \
                 "go go ran CI=true" "none wine ran CI=true"; do
        got=$(
            read -r dir tool want vars <<< "$case_"
            unset CI ENCORE_REQUIRE_TOOLS
            for v in $vars; do export "$v"; done
            run() { echo ran; }
            unavailable() { echo unavailable; }
            PATH="$d/$dir"
            needs_run "$tool" step cmd
        )
        read -r dir tool want vars <<< "$case_"
        [ "$got" = "$want" ] || { echo "needs_run: $case_: gave $got" >&2; rm -rf "$d"; return 1; }
    done
    rm -rf "$d"
}

lane_unit() {
    # the release flow is the longest step (a Git remote and many processes, mostly waiting on the file system) and shares nothing with the rest
    local rf
    bg_start rf "release flow group" run "release flow" release/test_release_flow.sh
    run "backup staging" deploy/test_backup_staging.sh
    run "release versions" release/test_versions.sh
    if command -v cc >/dev/null 2>&1 || require TOOLS; then
        unit_shim_checks
    else
        unavailable "shim unit checks" "no C compiler (cc) here, so the pure shim checks did not run (ENCORE_REQUIRE_TOOLS=1 or CI=true makes that a failure)"
    fi
    run "ci race default" race_default_check
    run "ci tool gate" tool_gate_check
    shim_tests_listed
    bg_finish "$rf"
}

unit_shim_checks() {   # the shim checks that need a C compiler and nothing else (the Wine ones are the shim lane); three also take their expected values from Go (native/cmd/shimcheck)
    needs_run go "shim sha256" shim/tests/test_sha256.sh
    needs_run go "shim inflate" shim/tests/test_inflate.sh
    run "shim winsock owner" shim/tests/test_winsock_owner.sh
    needs_run go "shim gamedb keep" shim/tests/test_gamedb_keep.sh
    run "shim session age" shim/tests/test_session_age.sh
    run "shim session switches" shim/tests/test_session_switches.sh
    run "shim health" shim/tests/test_health.sh
    needs_run winexe "shim activity" shim/tests/test_activity.sh
    run "shim slice watch" shim/tests/test_slice_watch.sh
    run "shim heap watch" shim/tests/test_heap_watch.sh
    run "shim net watch" shim/tests/test_net_watch.sh
    run "shim results wait" shim/tests/test_results_wait.sh
    run "shim guard counts" shim/tests/test_guard_counts.sh
    run "shim eo timelock" shim/tests/test_eo_timelock.sh
    run "shim eo routes" shim/tests/test_eo_routes.sh
    run "shim car list room" shim/tests/test_carlist_room.sh
    run "shim event options" shim/tests/test_event_options.sh
    run "shim identity scope" shim/tests/test_identity_scope.sh
    run "shim tune gate" shim/tests/test_tune_gate.sh
    run "shim travel xp guard" shim/tests/test_travelxp_guard.sh
    run "shim entity list guard" shim/tests/test_entity_list_guard.sh
    run "shim oom guard" shim/tests/test_oom_guard.sh
    run "shim event fix" shim/tests/test_event_fix.sh
    run "shim model unload guard" shim/tests/test_model_unload.sh
    run "shim zip manifest check" shim/tests/test_zipmanifest.sh
    run "shim state machine guard" shim/tests/test_state_machine.sh
    run "shim dtconv guard" shim/tests/test_dtconv.sh
    run "shim blob limit" shim/tests/test_blob_limit.sh
    run "shim garage rating guard" shim/tests/test_garage_rating.sh
    run "shim chat link wire" shim/tests/test_chat_link.sh
    run "shim online setup" shim/tests/test_online_setup.sh
    run "shim contact forecast" shim/tests/test_contact_forecast.sh
    run "shim copy path" shim/tests/test_copy_path.sh
    run "shim dev badge" shim/tests/test_dev_badge.sh
    run "shim dev badge HUD" shim/tests/test_dev_badge_hud.sh
    run "shim lms hud" shim/tests/test_lms_hud.sh   # Last Man Standing's HUD view: native, no Wine; no lane ran it before the "shim checks listed" check found it
}

# the Wine checks of the shim lane (shim/tests/test_<name>.sh), run side by side
wine_checks=(gamedb_files game_image game_memory title_scope xhr_config health_thread session_log torque_scale net_strings torque_load car_physics speed_pb
             restricted_tools lighting honk mods diag party_hud car_pool crash_guards quickchat offline_guards slot_put picker_pi event_stock race_wait
             heap_census slice_watch_read heap_watch_read online_gate zipmanifest_files log net_watch_read carsel race_toast stall)

shim_tests_listed() {   # a check nobody runs proves nothing: every shim/tests/test_*.sh must be in a lane of this file
    local f n missing=
    for f in shim/tests/test_*.sh; do
        n=$(basename "$f" .sh)
        n=${n#test_}
        case " ${wine_checks[*]} " in *" $n "*) continue ;; esac
        grep -q "shim/tests/test_$n\.sh" "$root/release/ci.sh" || missing+=" $n"
    done
    if [ -n "$missing" ]; then
        echo "shim checks that no lane of release/ci.sh runs:$missing" >&2
        note "shim checks listed" FAIL 0 "in no lane:$missing"
    else
        note "shim checks listed" pass 0
    fi
}

release_flow() {   # release_flow <optional|required>: ops/ is private, present on the operator machine only
    if [ -f ops/test_release_flow.sh ]; then
        run "release flow" ops/test_release_flow.sh
    elif [ "$1" = required ] && require OPS; then
        echo "release-flow lane: ops/test_release_flow.sh is not in this checkout (ops/ is private) and ENCORE_REQUIRE_OPS=1 or CI=true" >&2
        note "release flow" FAIL 0 "ops/ (private) is not in this checkout"
    elif [ "$1" = required ]; then
        unavailable "release flow" "ops/ is private and not in this checkout"
    else
        unavailable "release flow" "ops/ is private and not in this checkout; the release-flow lane runs it where it is"
    fi
}

pg_root=
pg_reason=
# The cluster is thrown away after the run, so it never waits for the disk: no fsync, no synchronous commit, no full-page images, a minimal WAL and no
# checkpoints on the way (every test makes a database and migrates it; with fsync that is what the Go tests spent most of their time on).
pg_fast="-c fsync=off -c synchronous_commit=off -c full_page_writes=off -c wal_level=minimal -c max_wal_senders=0 -c autovacuum=off -c checkpoint_timeout=1h -c max_wal_size=4GB"
pg_stop() { [ -z "$pg_root" ] || { pg_ctl -D "$pg_root/data" -m immediate stop >/dev/null 2>&1 || true; rm -rf "$pg_root"; pg_root=; }; }
trap 'pg_stop; rm -f "$notes"' EXIT
pg_start() {   # a disposable cluster on a loopback port; FH2MP_TEST_PG_ADMIN_DSN names it (the Go tests make their own databases through it,
               # native/internal/dbtest). Returns 0 started, 1 PostgreSQL is not installed here, 2 it is installed and did not start (pg_reason says why).
    local bin port= try sockdir
    bin=$(ls /usr/lib/postgresql/*/bin/initdb 2>/dev/null | sort -V | tail -1)
    if ! command -v initdb >/dev/null; then
        if [ -n "$bin" ]; then PATH=$(dirname "$bin"):$PATH; else pg_reason="initdb is not installed"; return 1; fi
    fi
    pg_root=$(mktemp -d)
    if ! initdb -D "$pg_root/data" -A trust -N --no-locale --encoding=UTF8 >"$pg_root/initdb.log" 2>&1; then
        cat "$pg_root/initdb.log" >&2
        pg_reason="initdb failed"
        return 2
    fi
    # a random loopback port; one that is taken makes pg_ctl fail, and the next try takes another
    # Git Bash converts paths in separate arguments but not inside the -o string, and a native Windows postgres cannot use an MSYS path
    # like /tmp/tmp.XXXX as its socket directory, so give it the mixed (C:/...) form there; elsewhere cygpath does not exist and nothing changes.
    sockdir=$pg_root
    if command -v cygpath >/dev/null 2>&1; then sockdir=$(cygpath -m "$pg_root"); fi
    for try in 1 2 3 4 5; do
        port=$(( 20000 + RANDOM % 40000 ))
        pg_ctl -D "$pg_root/data" -l "$pg_root/postgres.log" -o "-h 127.0.0.1 -p $port -k $sockdir $pg_fast" -w start >/dev/null 2>&1 && break
        port=
    done
    if [ -z "$port" ]; then
        echo "go lane: the disposable PostgreSQL did not start on 5 random ports; its log:" >&2
        cat "$pg_root/postgres.log" >&2 || true
        pg_reason="the disposable PostgreSQL did not start on 5 random ports"
        return 2
    fi
    export FH2MP_TEST_PG_ADMIN_DSN="postgresql://$(id -un)@127.0.0.1:$port/postgres"
}

windows_host() { case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) true ;; *) false ;; esac; }

shim_windows_bin() {   # shim_windows_bin <dir>: what the Wine checks call, as programs of their own in <dir>, for a Windows host (the shim is a Windows DLL: its
                       # test programs run as they are there). wine runs its argument, wineserver has nothing to wait for, winepath is cygpath -w, and
                       # the MinGW compiler is the host's gcc when it has no x86_64-w64-mingw32-gcc.
    local d=$1
    printf '#!/bin/sh\nexec "$@"\n' > "$d/wine"
    printf '#!/bin/sh\nexit 0\n' > "$d/wineserver"
    printf '#!/bin/sh\n[ "$1" = -w ] && shift\nexec cygpath -w "$@"\n' > "$d/winepath"
    command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1 || printf '#!/bin/sh\nexec gcc "$@"\n' > "$d/x86_64-w64-mingw32-gcc"
    chmod +x "$d"/*
}

lane_shim() {   # the Wine checks (shim/tests/test_<name>.sh): under Wine on Linux, as they are on Windows
    local tpl= t logs t0 rc
    logs=$(mktemp -d)
    if windows_host; then
        if ! command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1 && ! command -v gcc >/dev/null 2>&1; then
            if require TOOLS; then
                echo "shim lane: no MinGW-w64 gcc here and ENCORE_REQUIRE_TOOLS=1 or CI=true" >&2
                note "shim" FAIL 0 "no MinGW-w64 gcc here"
            else
                unavailable "shim" "no MinGW-w64 gcc here, so the shim checks did not run (ENCORE_REQUIRE_TOOLS=1 or CI=true makes that a failure)"
            fi
            rm -rf "$logs"
            return
        fi
        mkdir "$logs/bin"
        shim_windows_bin "$logs/bin"
        PATH="$logs/bin:$PATH"
    else
        # One booted prefix, copied for each check (shim/tests/wine_prefix.sh); a Wine that cannot start is reported as that, not as a failed check.
        tpl=$logs/prefix
        if ! WINEPREFIX="$tpl" WINEDEBUG=-all wineboot -i >/dev/null 2>&1 || ! WINEPREFIX="$tpl" WINEDEBUG=-all wine cmd /c exit >/dev/null 2>&1; then
            echo "Wine cannot start here ($(wine --version 2>&1)); use --container" >&2
            note "shim wine" FAIL 0 "Wine cannot start here"
            rm -rf "$logs"
            return
        fi
        WINEPREFIX="$tpl" wineserver -w
        export FH2MP_WINE_TEMPLATE="$tpl"
    fi
    # The checks share nothing (own prefix and wineserver under Wine, own folder on Windows), so they run side by side; each one's output is shown only when it fails.
    declare -A pids
    t0=$(date +%s)
    for t in "${wine_checks[@]}"; do
        "shim/tests/test_$t.sh" > "$logs/$t.log" 2>&1 &
        pids[$t]=$!
    done
    for t in "${!pids[@]}"; do
        rc=0
        wait "${pids[$t]}" || rc=$?
        if [ $rc != 0 ]; then
            echo "--- shim $t failed ($rc):" >&2
            cat "$logs/$t.log" >&2
            note "shim $t" FAIL $(( $(date +%s) - t0 )) "exit $rc"
        else
            note "shim $t" pass $(( $(date +%s) - t0 ))
        fi
    done
    unset FH2MP_WINE_TEMPLATE
    rm -rf "$logs"
}

catload() {   # the game catalog database of the tests, from the bundle in the data folder: fh2mp_cat (the template of the catalog tests) and fh2mp_cat_codec
              # (the codec tests open a database themselves; one that others copy from cannot have a connection on it)
    (cd native && go run ./cmd/catload -create fh2mp_cat -copy fh2mp_cat_codec "$1/gamedata.sqlite")
}

lane_go() {   # the servers (native/): format, vet, and every Go test in one go test run, on a disposable PostgreSQL. With the local data folder (<repo>/data or
              # FH2MP_TEST_DATA_DIR: gamedata.sqlite, trafficcars.txt) that run includes the trace replays and, on a fh2mp_cat built from the bundle, the catalog
              # tests (the lanes traces and catalog run those two alone); without it they report unavailable.
    local pgrc=0 race vet d=${FH2MP_TEST_DATA_DIR:-$root/data} have_data=0 catalog_built=0
    if ! command -v go >/dev/null 2>&1; then
        echo "go lane: go is not installed" >&2
        note "go lane" FAIL 0 "go is not installed"
        return
    fi
    run "go fmt" sh -c 'cd native && test -z "$(gofmt -l .)"'
    # vet compiles what the tests compile and shares nothing with the database setup below
    bg_start vet "go vet group" run "go vet" sh -c 'cd native && go vet ./...'
    go_env=()
    if [ -f "$d/trafficcars.txt" ] && [ -f "$d/gamedata.sqlite" ]; then
        have_data=1
        d=$(cd "$d" && pwd)
        default_env FH2MP_TEST_DATA_DIR "$d"
        default_env ENCORE_REQUIRE_DATA 1
    else
        default_env ENCORE_REQUIRE_DATA 0
    fi
    pg_start || pgrc=$?
    case $pgrc in
        0) go_env+=(ENCORE_REQUIRE_DB=1) ;;   # this lane started the database: a test that cannot reach it has failed
        1)
            if require DB; then
                echo "go lane: no PostgreSQL here ($pg_reason) and a database is required (CI=true or ENCORE_REQUIRE_DB=1)" >&2
                note "go postgresql" FAIL 0 "$pg_reason"
                go_env+=(ENCORE_REQUIRE_DB=1)
            else
                echo "go lane: no PostgreSQL here ($pg_reason): the database tests are UNAVAILABLE (reported below), not passed" >&2
            fi
            ;;
        *) note "go postgresql" FAIL 0 "$pg_reason"; go_env+=(ENCORE_REQUIRE_DB=1) ;;
    esac
    if [ $have_data = 1 ] && [ $pgrc = 0 ]; then
        run "catalog database" catload "$d"
        # the catalog tests need it as much as the others need the database: a test that cannot find it has failed
        default_env ENCORE_REQUIRE_CATALOG 1
        # the codec tests name the catalog database on the server the others make their databases on
        [ -n "${FH2MP_TEST_CATALOG_DSN:-}" ] || go_env+=(FH2MP_TEST_CATALOG_DSN="${FH2MP_TEST_PG_ADMIN_DSN%/*}/fh2mp_cat_codec")
    else
        default_env ENCORE_REQUIRE_CATALOG 0
    fi
    bg_finish "$vet"
    race=()
    if race_on; then race=(-race); fi
    # -count=1: a result from the test cache is not a test that ran (the cache keeps the build, which is what makes the second run fast)
    go_step "go test" go shared -count=1 "${race[@]}" ./...
    pg_stop
    unset FH2MP_TEST_PG_ADMIN_DSN
}

lane_traces() {   # the game trace replays (native/internal/game): recorded with the local data files, <repo>/data or FH2MP_TEST_DATA_DIR
    local d=${FH2MP_TEST_DATA_DIR:-$root/data} f missing=
    if ! command -v go >/dev/null 2>&1; then
        note "traces" FAIL 0 "go is not installed"
        return
    fi
    for f in trafficcars.txt gamedata.sqlite; do [ -f "$d/$f" ] || missing+=" $f"; done
    if [ -n "$missing" ]; then
        if require DATA; then
            echo "traces lane: data files missing in $d:$missing (ENCORE_REQUIRE_DATA=1 or CI=true)" >&2
            note "traces" FAIL 0 "data files missing in $d:$missing"
        else
            unavailable "traces" "data files missing in $d:$missing (the local data folder is not in Git; FH2MP_TEST_DATA_DIR names it)"
        fi
        return
    fi
    d=$(cd "$d" && pwd)
    go_env=(FH2MP_TEST_DATA_DIR="$d" ENCORE_REQUIRE_DATA=1 ENCORE_REQUIRE_DB=0 ENCORE_REQUIRE_CATALOG=0)
    go_step "traces" traces own -count=1 -run Trace ./internal/game
}

lane_catalog() {   # the tests on the game catalog database (a PostgreSQL with fh2mp_cat): xls, drivatar, lsp, rivals
    local dsn=${FH2MP_TEST_PG_ADMIN_DSN:-}
    if ! command -v go >/dev/null 2>&1; then
        note "catalog" FAIL 0 "go is not installed"
        return
    fi
    go_env=(ENCORE_REQUIRE_DATA=0)
    # the codec tests name the catalog database on the server the others make their databases on
    if [ -z "${FH2MP_TEST_CATALOG_DSN:-}" ] && [ -n "$dsn" ] && [ "${dsn#*\?}" = "$dsn" ]; then
        go_env+=(FH2MP_TEST_CATALOG_DSN="${dsn%/*}/fh2mp_cat")
    fi
    if require DB; then go_env+=(ENCORE_REQUIRE_DB=1); fi
    if require CATALOG; then go_env+=(ENCORE_REQUIRE_CATALOG=1); fi
    go_step "catalog" catalog own -count=1 ./internal/xls ./internal/drivatar ./internal/lsp ./internal/rivals
}

lane_release_flow() { release_flow required; }

for lane in "${lanes[@]}"; do
    case "$lane" in
        quick|all)
            # the unit checks (release flow, shim checks) and the Go tests share nothing, so they run side by side; so do the Wine checks of all
            # where they are native Windows programs (the host's cores are free for them). Under Wine they run after the others: Wine and the
            # race detector together are too much for a four-core runner.
            bg_start unit "unit group" lane_unit
            shim_group=
            if [ "$lane" = all ] && windows_host; then bg_start shim_group "shim group" lane_shim; fi
            lane_go
            bg_finish "$unit"
            if [ "$lane" = all ]; then
                if [ -n "$shim_group" ]; then bg_finish "$shim_group"; else lane_shim; fi
            fi
            ;;
        release-flow) lane_release_flow ;;
        *) "lane_$lane" ;;
    esac
done

echo
awk -F'\t' '{ printf "%-28s %-11s %4ss%s\n", $1, $2, $3, ($4 == "" ? "" : "  " $4) }' "$notes"
echo "total $(( $(date +%s) - started ))s"
if grep -q "$(printf '\t')FAIL$(printf '\t')" "$notes"; then exit 1; fi
