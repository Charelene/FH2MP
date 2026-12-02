#!/usr/bin/env bash
# Puts the Go binaries on the PRODUCTION stack (next to the Python one while that still exists). It starts nothing and changes nothing that is running:
#   deploy/deploy-go-prod.sh <user@host> <ssh-key> --yes-prod
# Same idea as deploy-go.sh (dev): binaries to /opt/fh2mp/go (root-owned), two extra units fh2mp-lsp-go and fh2mp-go that are not enabled. Prod's settings are
# systemd Environment= lines (and drop-ins) of the Python units, so the Go units are made ON THE HOST from those units: every line is kept, only
# the ExecStart changes (python3 -I .../fh2mp_lsp.py / fh2mp_server.py -> the Go binary, same arguments) and a Conflicts= is added. Nothing about prod's
# configuration is read or copied off the host.
#
# Before switching (a human decision, at a quiet hour: restarting the game server drops everyone who is playing):
#   1. dev has run the Go stack through real play without errors (it has: Free Roam and events, 2026-11-04);
#   2. a fresh database backup:  sudo -u postgres /usr/local/sbin/fh2mp-backup dump daily, and note `curl -s https://api.forza.scuffed.af/v1/status`;
#   3. the LSP first, the game server second, each checked, so a problem is one service:
#        sudo systemctl start fh2mp-lsp-go      # stops fh2mp-lsp; nginx keeps answering from :5080
#        curl -s https://api.forza.scuffed.af/v1/status ; tail /var/log/fh2mp/lsp.log
#        sudo systemctl start fh2mp-go          # stops fh2mp; live worlds end
#   4. rollback at any point:  sudo systemctl start fh2mp-lsp fh2mp   (the Go units stop, the Python ones come back, same ports, same database).
# The Go LSP applies the same schema migrations as the Python one when it starts, so the database stays usable by both.
set -euo pipefail
cd "$(dirname "$0")/.."
host=${1:?user@host}; key=${2:?ssh key}; flag=${3:-}
[ "$flag" = --yes-prod ] || { echo "refusing to touch production without --yes-prod"; exit 2; }
src=${FH2MP_GO_TREE:-.}
[ -d "$src/native" ] || { echo "no Go tree at $src (set FH2MP_GO_TREE)"; exit 2; }
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
(cd "$src/native" && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o "$tmp/fh2mp-lsp" ./cmd/fh2mp-lsp && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o "$tmp/fh2mp-server" ./cmd/fh2mp-server)
ssh -i "$key" "$host" 'rm -rf /tmp/fh2mp-deploy-go && mkdir /tmp/fh2mp-deploy-go'
scp -i "$key" -q "$tmp"/* "$host:/tmp/fh2mp-deploy-go/"
ssh -i "$key" "$host" 'set -e
  root=/opt/fh2mp/go
  sudo mkdir -p $root
  for b in fh2mp-lsp fh2mp-server; do
    [ -f $root/$b ] && sudo cp -a $root/$b $root/$b.prev
    sudo install -o root -g root -m 755 /tmp/fh2mp-deploy-go/$b $root/$b
  done
  # make unit <go> from unit <py>: all its lines (drop-ins included), no comment lines, the ExecStart pointed at the Go binary, a Conflicts= for the Python unit
  make_unit() {
    py=$1; go=$2; from=$3; to=$4
    ( umask 077; sudo -n systemctl cat "$py" | grep -v "^#" | sed -e "s|^ExecStart=.*$from|ExecStart=$to|" > /tmp/fh2mp-deploy-go/$go.service )   # sudo: some drop-ins are root-only (without it the Go unit missed 11 of the 19 settings); 077: the file holds secrets until the rm below
    grep -q "^ExecStart=$to" /tmp/fh2mp-deploy-go/$go.service || { echo "$py: its ExecStart does not look like python3 $from, not making $go"; exit 1; }
    printf "\n[Unit]\nConflicts=%s.service\n" "$py" >> /tmp/fh2mp-deploy-go/$go.service
    sudo install -o root -g root -m 644 /tmp/fh2mp-deploy-go/$go.service /etc/systemd/system/$go.service
  }
  # units made standalone by deploy/migrate-go-units.sh (first line "# standalone") are files of their own and are not regenerated
  if head -1 /etc/systemd/system/fh2mp-lsp-go.service 2>/dev/null | grep -q "^# standalone"; then echo "fh2mp-lsp-go.service is standalone: kept"; else
    make_unit fh2mp-lsp fh2mp-lsp-go "/usr/bin/python3 -I /opt/fh2mp/lsp/fh2mp_lsp.py" /opt/fh2mp/go/fh2mp-lsp; fi
  if head -1 /etc/systemd/system/fh2mp-go.service 2>/dev/null | grep -q "^# standalone"; then echo "fh2mp-go.service is standalone: kept"; else
    make_unit fh2mp fh2mp-go "/usr/bin/python3 -I /opt/fh2mp/server/fh2mp_server.py" /opt/fh2mp/go/fh2mp-server; fi
  sudo systemctl daemon-reload
  sudo systemd-analyze verify /etc/systemd/system/fh2mp-lsp-go.service /etc/systemd/system/fh2mp-go.service || true
  rm -rf /tmp/fh2mp-deploy-go
  systemctl is-active fh2mp-lsp fh2mp || true'
echo "Go binaries and units are on prod, not running. Read the checklist at the top of this script before switching."
