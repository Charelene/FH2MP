# Operations: where things run, database, backups, restore

Everything server-side lives on one OCI instance (Ubuntu 24.04 aarch64, shared with unrelated services). Only the shim runs on the
player's machine.

| What | Where | Notes |
|---|---|---|
| Game server (NetV2, UDP 5000) | `fh2mp-go.service`, `/opt/fh2mp/go/fh2mp-server` (Go, since v1.2.0; the Python unit `fh2mp.service` / `/opt/fh2mp/server` stays on the host as the rollback until the first Go-only release has run, see `deploy/migrate-go-units.sh`; the Python code left the repo on 2026-11-07) | live worlds stay in process memory on purpose |
| LSP (Turn 10 web services stand-in, TCP 5080) | `fh2mp-lsp-go.service`, `/opt/fh2mp/go/fh2mp-lsp` (Python unit `fh2mp-lsp.service` likewise) | log `/var/log/fh2mp/lsp.log` |
| State + game catalog | PostgreSQL 16, database `fh2mp` | state in `public`, game data in schema `game` |
| Sessions / tickets / lobbies | LSP process memory | leases; moving them to Redis (installed, unused so far) is planned |

The LSP never reads game files. The catalog (cars, tracks, strings, route geometry, request/response schemas, shipped Drivatars) is
built once from a game install and loaded into PostgreSQL:

    python -I tools/gamedata/export_gamedata.py <forza_durango_release_final.exe> --check          # -> <data dir>/gamedata.sqlite (tools/gamedata/paths.py)
    FH2MP_PG_DSN="host=... dbname=fh2mp user=..." python -I tools/gamedata/load_gamedata_pg.py <data dir>/gamedata.sqlite   # loads schema `game`

`--check` compares every call struct read from the exe with the tables and fails if the Go server names a struct that is missing. The car policy,
part tables and Rivals records the Go server embeds are written by `tools/gamedata/make_car_policy.py`, `make_part_ids.py` and `make_rival_records.py`
straight into `native/internal/catalog/data/*.json` (since 2026-11-07; the generators no longer import the Python server). Code deploys:
`release/release-prod.sh <tag> ... --go` (prod) and `deploy/deploy-go.sh dev ...` (dev), nginx and log rotation `deploy/install-web-config.sh`, see the private environment runbook. The services run as user `fh2mp` and
connect over the local socket with peer authentication (no password); `FH2MP_PG_DSN` overrides the connection string.

## Logs

| Log | Where | Written by |
| --- | --- | --- |
| `launcher.log` (`.1` past 200 KB) | the launcher's cache folder; attached to crash reports | launcher, `launcher/fh2mp_launcher/logs.py` |
| `fh2mp.log` (`.1` past 8 MB) | `data/bin` of the Azimuth folder; attached to crash reports | shim |
| `lsp.log`, `server.log`, `events.jsonl` | `/var/log/fh2mp` (dev: `fh2mp-dev`) | LSP, game server, `native/internal/diag` |

**Following one game.** Every Play makes a run id of 8 hex digits, written as `run=` in `launcher.log`. `session: run=...` in `fh2mp.log` is the same id. The LSP logs `run.seen run=... xuid=...` at the game's first signed-in request and tells the game server, which puts it on `*** CONNECTED ***`, `removed (...)` and `session_end`. So `grep <run>` over all five finds that game. In the LSP, request lines and WARN/ERROR lines carry `run=<run>.<n>`, where `<n>` is the shim's `xhr#<n>`; a line with no `run=` shares its `#N` with one that has it. A game connected before the LSP saw its first request has no `run=` on its join line.

**Times.** Launcher lines carry a date and UTC offset. `fh2mp.log` stamps are `GetTickCount`; its `attached` line pairs one with UTC. Server lines are in the server's time zone with a `date` line at each midnight.

**Verbosity.** On the server and in the launcher: `FH2MP_LOG_LEVEL=DEBUG`, or one subsystem with `FH2MP_LOG_SUB="grid=DEBUG,packet=TRACE"`. `packet=TRACE` writes one line per datagram: dev only, for short periods. In the shim, `FH2MP_LOG_KEEP=all` (or words such as `xhr#,arg[`) keeps lines the release build drops; set it in the launcher's developer environment field. `FH2MP_NO_HEALTH=1` turns off the `health:` watcher.

**`health:` lines (fh2mp.log).** `process did not run for N ms`: the whole process stood still. `predictions stopped` / `resumed`: the game stopped or resumed sending its car, which also happens in loading screens. Every 5 minutes, while there was activity: requests by kind, those still in flight and how long the oldest has waited, and when the last Xls call and prediction were.

## Database

`native/internal/db` is the only package that talks to PostgreSQL (pgx pool, `?` placeholders translated). Writes go through `DB.Do()`, which
takes one advisory lock so write transactions run one at a time. Schema changes are the embedded `migrations/01..15.sql`, applied at start and
recorded in `schema_version` (the numbering the removed Python `server/db.py` used, so prod's database carried over unchanged).

Tests (the Go tests make throw-away databases through an admin DSN; nothing touches a real one):

    cd native && FH2MP_TEST_PG_ADMIN_DSN="postgresql://<user>@127.0.0.1:5432/postgres" go test ./internal/db ./internal/lsp ./internal/auth ...   # or release/ci.sh go

`tools/archive/sqlite_to_pg.py` is the one-off importer from the old SQLite state file (done 2026-10-18; row counts and key checksums matched).

## Backups

Installed on the VPS from `deploy/` (scripts to `/usr/local/sbin`, units to `/etc/systemd/system`):

* **WAL archiving** (`archive_command = fh2mp-archive-wal`, `archive_timeout = 5 min`): every finished WAL segment is copied to
  `/var/backups/fh2mp/wal`. Together with a base backup this gives point-in-time recovery to within a few minutes.
* **Base backup** daily 03:30 UTC (`fh2mp-backup base`, `pg_basebackup`): `/var/backups/fh2mp/base/<UTC>/`; WAL older than the
  oldest base backup kept here is pruned.
* **Logical dumps** (`fh2mp-backup dump daily|weekly`, `pg_dump -Fc --schema=public`, state only): daily 03:10, weekly Sun 03:20; no hourly
  dump since 2026-11-03 (PITR covers any point). Dated one-off backup folders beside the dumps go after 7 days. Each dump is read back with
  `pg_restore --list` before it is accepted and gets a `.sha256`.
* **Backup VM**: the hourly, root-run sync copies finished backups as a restricted rsync account. Its SSH key and pinned host key live in
  /etc/fh2mp/backup-ssh/. The sync, base backups, and dumps share /run/lock/fh2mp-backup/backup.lock so a copy never sees half a backup.
  Install the tmpfiles configuration to keep the lock owned by postgres after reboot. The rsync account must be able to list and prune backups.
  Before installing the tracked sync service, create the root-owned /etc/fh2mp/backup-ssh/sync.env with mode 0600 and a line of the form
  FH2MP_BACKUP_REMOTE_DEST=backup@example.invalid:., using the endpoint from the private operator notes. Keep the verified SSH host key in
  /etc/fh2mp/backup-ssh/known_hosts and the existing key in that directory. Install the notifier script and template unit if absent.
* **Retention (staging, deploy/install-backup-staging.sh, installed 2026-11-29 23:19 UTC):** the VM keeps the history: 2 base backups with the WAL from the older (4 did not fit its disk), 2 daily and
  2 weekly dumps, applied from prod by the sync (a listing, then a filtered delete of exactly those paths). This host keeps only the newest
  of each kind and whatever the VM does not have yet (newer than `/var/backups/fh2mp/.synced`, the start of the last finished copy). Before
  the first finished copy the old local retention applies (4 base backups, the latest daily, weekly 14 days). Test:
  `bash deploy/test_backup_staging.sh` on a Linux host with rsync. Until 2026-11-28 the sync mirrored with `--delete-delay`, so the VM held
  exactly what this host held (36 GB of the 50 GB volume, 85% alerts).
* **Off-site hook**: if `/etc/fh2mp/offsite.sh` exists it is called with every new dump / base backup directory.
* **Failure alert** (since 2026-11-30): the backup services (`fh2mp-backup-vm`, `-base`, `-dump@`) have
  `OnFailure=fh2mp-notify-failure@%N.service`, which runs `/usr/local/sbin/fh2mp-notify-failure` (sh + curl): one Discord message
  per failure to the monitor's webhook (`FH2MP_MONITOR_DISCORD` in `/etc/fh2mp/monitor.env`, or `monitor-host.env` once the Go
  monitor is installed). It does not depend on the monitor, whose watch also reports failed `fh2mp*` units. Test:
  `sudo systemctl start fh2mp-notify-failure@test-alert.service`. Previous units: `/etc/systemd/system/*.bak-20261130-onfailure`.

`fh2mp-backup list` shows what exists; `systemctl list-timers 'fh2mp-*'` shows the schedule.

## Restore (both paths were exercised on 2026-10-18)

* **From a dump**, safest first look: `fh2mp-restore dump <file.dump> <scratch_db>` restores into a new database and prints row counts.
  Replacing production: stop `fh2mp-lsp-go`, take a fresh dump, `fh2mp-restore dump <file> fh2mp --force`, reload the catalog
  (`tools/gamedata/load_gamedata_pg.py <data dir>/gamedata.sqlite`), start `fh2mp-lsp-go`.
* **Point in time**: `fh2mp-restore pitr "2026-10-18 22:43:40+00"` builds a throwaway cluster (socket `/tmp`, port 5499) from the latest
  base backup before that time plus archived WAL, waits until it is promoted, and leaves it for inspection
  (`psql -h /tmp -p 5499 -d fh2mp`). Test result: a row inserted after the target time was absent from the recovered cluster and present
  in the live one. To make recovered data the live data, `pg_dump -Fc` the recovered database and restore that dump as above; then
  `fh2mp-restore drop-pitr`.
* Total loss of the instance: new instance, install PostgreSQL 16 + the `deploy/` files, restore the newest dump (or a base backup plus WAL)
  from the off-site copy. Without an off-site copy this is only possible while the disk survives, which is why the off-site hook matters.

## Not covered by this machine's tooling

* OCI boot-volume backups / the security list (TCP 5080 ingress) need the OCI console or an authenticated `oci` CLI session.
* OS Management Hub only supports Oracle Linux and Windows images, so its tab cannot be made to work on this Ubuntu instance.

## Website lobbies and reported runs

Deploy the website and both FH2MP services for the lobby/reporting feature. The LSP applies migration 11 on startup, adding
`score_reports` and `hidden_scores`; no existing scores or ghosts are changed. The game server answers a `lobbies` control datagram
on the existing private UDP control port. `/ops/v1/lobbies` exposes occupied Free Roam and Road Trip worlds, occupancy and Road Trip
stage. The home page refreshes this list every 30 seconds.

Visitors report a submission through the website with CSRF protection. Django forwards separate salted hashes of a signed browser
cookie and the visitor IP; raw IPs/cookies are not stored by this feature. The reverse proxy must overwrite `X-Real-IP`, as for panel
login throttling. A browser or IP can report a given submission once, and can submit at most 20 reports per hour. Shared IPs share
that allowance. Ten active reports trigger the yellow warning; votes do not hide anything automatically.

The staff-only Reported runs tab can dismiss reports or permanently hide a submission. Dismissal archives reports, so the same
visitor cannot immediately vote again. Hiding excludes that submission before personal-best selection in both game and website
boards; an older eligible run can become the player's best. Records, podiums, recent runs and car bests also exclude hidden runs.
**Rivals verdicts.** Each uploaded ghost on boards 1, 3 and 6 is judged by `native/internal/ghost` and the score store's plausibility check (`native/internal/scoreboard`), and stored in `score_verdicts` (never deleted). `FH2MP_GHOST_POLICY=log` (default) stores verdicts and hides nothing. `enforce` keeps a time run hidden (`hidden_scores.source = 'pending'`) until its ghost passes, hides hard verdicts (`auto`) and sends flagged runs to the report queue; runs without a ghost stay hidden, and their owner still sees them. `POST /ops/v1/reports/<id>/unhide` restores a run, and `score_overrides` stops a rescan hiding it again. `dismiss` clears a flag. Set the variable to `log` to turn this off without a deploy; pending rows then stay until a ghost arrives or an operator restores them. `tools/analysis/ghost_scan.py` reports what the rules do on a saved corpus. **Games with their own car database** (launcher "Keep my car packs", logon `own_cars=True`, the client sends no or another `X-FH2MP-GameDb` hash; 2026-11-16): the server cannot see their parts or car data, so only a time run on boards 1, 3 and 6 of a car the catalog has is taken (`scoreboard.OwnCarsRefusal`; counters, speed boards and XP stay refused). Such a run is pending until its ghost arrives, and the ghost is judged strictly whatever `FH2MP_GHOST_POLICY` is: a flag hides it like a hard verdict (`hidden_scores.reason` starts "game with its own car database"; `unhide` restores). Not seen by this check: a stock car's numbers or parts changed under the same ids, only the ghost physics limits catch those. XP above `FH2MP_XP_HOUR_BUDGET` per hour (default 3 largest awards) is counted and noted in `xp_awards.reason`, so the limit can be set from real play first.

The source submission, assist flags, ghost, reports and hide timestamp remain available for analysis. Counts and usage statistics
still include retained submissions. Website snapshots reflect moderation as their existing caches refresh (up to five minutes for
slow pages); game board queries use the decision immediately. Staff decisions are audited in Django's AdminAction log.

## Data volume (2026-11-03)
* OCI block volume `fh2mp-data` (50 GB, ext4, UUID in /etc/fstab, `nofail`) is mounted at `/srv/fh2mp`. Two bind mounts put the growing data there without config changes: `/srv/fh2mp/backups` -> `/var/backups/fh2mp` (dumps, base backups, WAL) and `/srv/fh2mp/crash-reports` -> `/var/log/fh2mp/crash-reports` (to be moved to `/var/lib/fh2mp/crash-reports` on the root disk by `deploy/move-crash-reports.sh`; the LSP files another game's reports in `fh3/` and `other/` under it). If the volume is missing at boot the paths fall back to empty folders on the root disk; `fh2mp-diskcheck` reports an unmounted `/srv/fh2mp`.
* `fh2mp-diskcheck.timer` (every 15 min) logs a warning at >= 80% on `/` or `/srv/fh2mp` (`journalctl -t fh2mp-diskcheck`, failed unit shows in `systemctl --failed`). `fh2mp-prune-crash.timer` (04:20 UTC) keeps crash reports 30 days and at most 10 GB.
* OCI volume backups: policy `fh2mp-weekly` (Sunday 08:00 UTC, incremental, kept 14 days) on the 128 GB boot volume and on `fh2mp-data`. Free allowance is 5 backups in total.
* journald is capped at 500 MB (`/etc/systemd/journald.conf.d/fh2mp.conf`), nginx logs rotate 7.
* Not done: a PostgreSQL tablespace for `ugc_*` and `score_ghosts`. Restoring a base backup on the same host would replay `CREATE TABLESPACE` onto the live path, so it needs a rehearsed `fh2mp-restore pitr` change first.
