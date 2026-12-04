# native/ - the FH2MP game server and LSP

Go module `fh2mp`. It replaced the Python servers (`server/`), which were removed on 2026-11-07, after the 1.2.0 release; they are in the git
history up to that point. A package comment like `(= server/x.py)` names the Python module the package was ported from.

## Build, test, run
    cd native
    go build ./...
    go vet ./...
    gofmt -l .
    go test ./...                 # release/ci.sh go runs it with -race under CI=true (FH2MP_GO_RACE=1 elsewhere, =0 off; needs cgo and a C compiler)
    GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o bin/fh2mp-server ./cmd/fh2mp-server

A test that was not executed is not a passing test. A test that needs what a plain checkout lacks (a PostgreSQL, the game catalog database
`fh2mp_cat`, the local `<repo>/data` folder) calls `internal/prereq`: it fails when the prerequisite is required (`CI=true` or
`ENCORE_REQUIRE_DB`, `_CATALOG`, `_DATA` = 1; `=0` overrides CI) and is otherwise skipped as `UNAVAILABLE(<kind>)`, which `release/ci.sh` lists as
unavailable (never as pass) on stderr and in its summary. `FH2MP_TEST_DATA_DIR` names a data folder elsewhere. The lanes
`release/ci.sh traces` (trace replays), `catalog` (catalog database tests) and `release-flow` (private `ops/`) run those tests where their
prerequisites exist. With the data folder present, `release/ci.sh go` (and so `quick`) runs all of them in one `go test` run: it builds `fh2mp_cat`
in its disposable PostgreSQL from `gamedata.sqlite` with `go run ./cmd/catload` (the Go form of the old `load_gamedata_pg.py`), so no catalog test is
unavailable there.

## Reading guide
- Game server: `cmd/fh2mp-server/main.go` (flags, env), then `internal/game/hub.go` (where a datagram goes), then `internal/game/world.go` (one world).
- LSP: `cmd/fh2mp-lsp/main.go`, then `internal/lsp/front.go` (`Core.handle`: which path goes where) and `internal/lsp/handlers.go` (the Turn 10 service calls).

## Rules
- Every world is owned by exactly one goroutine; the hub goroutine changes shared tables only while the workers are paused (`internal/game/workers.go`).
- Same ports, argv, `FH2MP_*` variables, control protocol, log line shape and database schema as the Python servers had: the players' shims and
  launchers in the field depend on them.
- The recorded fixtures in `testdata/` are frozen: their recorder needed the Python servers. A change that alters one edits the expected output
  by hand and says why in the commit.
