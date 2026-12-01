#!/usr/bin/env bash
# Turns reliable delivery (FH2MP_RELIABLE=1, native/internal/reliable) on for the PROD game server, as a drop-in next to 92-world-capacity.conf.
# Dev has run it since 2026-11-03 (/etc/fh2mp/dev.env): every dev session's "delivery:" line, one message resent in total, none given up.
# Why: the race-over flag (SessionHost var 6 = 0) goes out once; a lost datagram may leave a player on the results screen (issue 547).
# It restarts nothing: the drop-in takes effect at the game server's next restart (e.g. ship-hotfix.sh --with-server). Rollback: delete the file,
# daemon-reload, restart.
#   deploy/prod-reliable.sh <user@host> <ssh-key>            # shows what it would do
#   deploy/prod-reliable.sh <user@host> <ssh-key> --execute
set -euo pipefail
host=${1:?user@host}; key=${2:?ssh key}; go=${3:-}
conf=/etc/systemd/system/fh2mp-go.service.d/93-reliable.conf
if [ "$go" != --execute ]; then
  echo "would write $conf with: [Service] Environment=FH2MP_RELIABLE=1, then systemctl daemon-reload (no restart)"
  exit 0
fi
ssh -i "$key" "$host" "set -e
  sudo mkdir -p /etc/systemd/system/fh2mp-go.service.d
  printf '[Service]\nEnvironment=FH2MP_RELIABLE=1\n' | sudo tee $conf >/dev/null
  sudo systemctl daemon-reload
  systemctl show fh2mp-go -p Environment | tr ' ' '\n' | grep RELIABLE"
echo "written; active from the next restart of fh2mp-go"
