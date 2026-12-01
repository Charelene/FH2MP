#!/usr/bin/env bash
# One-time step on the PRODUCTION host: the Go units fh2mp-lsp-go / fh2mp-go stop being copies made from the Python units (deploy/deploy-go-prod.sh
# make_unit) and become units of their own, so the Python units and /opt/fh2mp/server can go later (the Python servers are being removed, 2026-11-07).
#   deploy/migrate-go-units.sh <user@host> <ssh-key> --yes-prod            # plan only: shows what would change
#   deploy/migrate-go-units.sh <user@host> <ssh-key> --yes-prod --execute
# What it does, for each pair (fh2mp-lsp -> fh2mp-lsp-go, fh2mp -> fh2mp-go):
#   1. writes /etc/systemd/system/<go>.service from `systemctl cat <go>` (every setting the unit has today, drop-ins folded in), with
#      WorkingDirectory=/opt/fh2mp/go and Environment=FH2MP_DATA_DIR=/opt/fh2mp/data, and a first line "# standalone ..." that tells
#      deploy-go-prod.sh not to regenerate it; the Conflicts= on the Python unit stays until the Python units are removed;
#   2. copies the Python unit's drop-ins (<py>.service.d/*.conf) next to the Go unit (<go>.service.d/), keeping files already there;
#   3. copies /opt/fh2mp/server/data to /opt/fh2mp/data (the Go server's data files: trafficcars.txt, dlc_cars.txt, roadtrip.sqlite, ...);
#      /opt/fh2mp/server stays until the Python units are removed;
#   4. daemon-reload and systemd-analyze verify. Nothing is restarted: the running services keep their settings until the next release
#      restarts them (release-prod.sh), and until then the Go server still finds its data through <exe>/../server/data.
# Rollback: the previous unit files are kept as <go>.service.bak-<stamp>; put one back and daemon-reload.
set -euo pipefail
cd "$(dirname "$0")/.."
host=${1:?user@host}; key=${2:?ssh key}; shift 2
yes=0; execute=0
while [ $# -gt 0 ]; do case $1 in --yes-prod) yes=1;; --execute) execute=1;; *) echo "unknown option $1"; exit 2;; esac; shift; done
[ $yes = 1 ] || { echo "refusing to touch production without --yes-prod"; exit 2; }
[[ "$host" =~ ^[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+$ ]] || { echo 'Expected user@host.'; exit 2; }
echo "Standalone Go units on $host: fh2mp-lsp-go and fh2mp-go get their own unit files (WorkingDirectory=/opt/fh2mp/go, FH2MP_DATA_DIR=/opt/fh2mp/data),"
echo "the Python units' drop-ins are copied next to them, /opt/fh2mp/server/data is copied to /opt/fh2mp/data. No service is restarted."
ssh -i "$key" "$host" 'sudo -n bash -s' "$execute" <<'REMOTE'
set -euo pipefail
execute=$1
stamp=$(date +%Y%m%d-%H%M%S)
say() { printf '%s\n' "$*"; }
for pair in fh2mp-lsp:fh2mp-lsp-go fh2mp:fh2mp-go; do
  py=${pair%%:*}; go=${pair##*:}
  unit=/etc/systemd/system/$go.service
  systemctl cat "$go" >/dev/null 2>&1 || { say "$go: no such unit (deploy-go-prod.sh has not run here)"; exit 1; }
  if head -1 "$unit" 2>/dev/null | grep -q '^# standalone'; then say "$go: already standalone ($(head -1 "$unit"))"; continue; fi
  body=$(systemctl cat "$go" | grep -v '^#' | grep -v '^$')
  # one WorkingDirectory and one FH2MP_DATA_DIR, in [Service]; everything else as it is
  body=$(printf '%s\n' "$body" | grep -v '^WorkingDirectory=' | grep -v '^Environment=FH2MP_DATA_DIR=')
  new=$(printf '# standalone (deploy/migrate-go-units.sh %s): no longer made from %s; edit this file or %s.service.d/\n' "$stamp" "$py" "$go"
        printf '%s\n' "$body" | awk -v wd='WorkingDirectory=/opt/fh2mp/go' -v dd='Environment=FH2MP_DATA_DIR=/opt/fh2mp/data' '
          { print } /^\[Service\]$/ && !done { print wd; print dd; done=1 }')
  say "== $go.service (new):"; printf '%s\n' "$new" | sed 's/^/   /'
  if [ -d /etc/systemd/system/$py.service.d ]; then
    say "== drop-ins to copy from $py.service.d:"; ls -1 /etc/systemd/system/$py.service.d/ | sed 's/^/   /'
  fi
  if [ "$execute" = 1 ]; then
    cp -a "$unit" "$unit.bak-$stamp"
    ( umask 022; printf '%s\n' "$new" > "$unit.new" ); install -o root -g root -m 644 "$unit.new" "$unit"; rm -f "$unit.new"
    if [ -d /etc/systemd/system/$py.service.d ]; then
      install -d -m 755 /etc/systemd/system/$go.service.d
      cp -an /etc/systemd/system/$py.service.d/*.conf /etc/systemd/system/$go.service.d/ 2>/dev/null || true
    fi
  fi
done
say "== data: /opt/fh2mp/server/data -> /opt/fh2mp/data"
ls -1 /opt/fh2mp/server/data 2>/dev/null | sed 's/^/   /' || say "   (no /opt/fh2mp/server/data)"
if [ "$execute" = 1 ]; then
  install -d -m 755 /opt/fh2mp/data
  [ -d /opt/fh2mp/server/data ] && cp -an /opt/fh2mp/server/data/. /opt/fh2mp/data/
  chmod -R a+rX /opt/fh2mp/data
  systemctl daemon-reload
  systemd-analyze verify /etc/systemd/system/fh2mp-lsp-go.service /etc/systemd/system/fh2mp-go.service || true
  for go in fh2mp-lsp-go fh2mp-go; do systemctl show "$go" -p WorkingDirectory; systemctl show "$go" -p Environment --value | tr ' ' '\n' | grep '^FH2MP_DATA_DIR=' || say "$go: FH2MP_DATA_DIR missing"; done
  say "done: the Go units stand alone; settings apply at their next restart (the next release). Python units untouched."
else
  say "plan only: nothing written. Rerun with --execute."
fi
REMOTE
