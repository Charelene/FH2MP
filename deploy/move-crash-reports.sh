#!/usr/bin/env bash
# Moves prod's crash reports off the backup volume: /var/log/fh2mp/crash-reports is a bind mount of /srv/fh2mp/crash-reports (the 50 GB
# backup volume, 5.4 GB of reports on 2026-11-27); afterwards it binds /var/lib/fh2mp/crash-reports on the root disk. The path the LSP,
# fh2mp-prune-crash and the monitor use does not change. Another game's reports are put in their game's folder (fh3/, other/), as the LSP
# files them since 2026-11-28: by report.json's game, else by the last "game: Azimuth started" line of the report's platform.log.
# The LSP is stopped only for the final copy and the remount (a few seconds). The old folder stays until --remove-old.
#   deploy/move-crash-reports.sh <user@host> <ssh-key>                 (dry run: sizes and what would move)
#   deploy/move-crash-reports.sh <user@host> <ssh-key> --execute
#   deploy/move-crash-reports.sh <user@host> <ssh-key> --remove-old    (after checking the new folder)
set -euo pipefail
host=${1:?user@host}; key=${2:?ssh key}; go=${3:-}
ssh -i "$key" "$host" "sudo bash -s -- '$go'" <<'EOS'
set -euo pipefail
go=$1; old=/srv/fh2mp/crash-reports; new=/var/lib/fh2mp/crash-reports; at=/var/log/fh2mp/crash-reports
sort_games() { # sort_games <dir>: other games' reports into <dir>/fh3 and <dir>/other
  local d g n=0
  for d in "$1"/[0-9a-f]*; do
    [ -f "$d/report.json" ] || continue
    g=$(grep -oE '"game": "[^"]*"' "$d/report.json" | head -n1 | cut -d'"' -f4 || true)
    if [ -z "$g" ] && [ -f "$d/platform.log" ]; then
      g=$(grep -h "game: Azimuth started " "$d/platform.log" | tail -n1 | sed -E 's/.*game: Azimuth started (.+) \(.*/\1/' || true)
    fi
    case $g in ""|"Forza Horizon 2") continue ;; "Forza Horizon 3") s=fh3 ;; *) s=other ;; esac
    if [ "$go" = --execute ]; then mkdir -p "$1/$s" && chmod 700 "$1/$s" && chown fh2mp:fh2mp "$1/$s" && mv "$d" "$1/$s/"; fi
    n=$((n + 1))
  done
  echo "crash reports of another game: $n $([ "$go" = --execute ] && echo moved || echo 'would move')"
}
if [ "$go" = --remove-old ]; then
  findmnt -n -o SOURCE "$at" | grep -q "$new" || { echo "$at does not bind $new yet: nothing removed"; exit 1; }
  rm -rf -- "$old"; df -h /srv/fh2mp | tail -1; exit 0
fi
echo "now: $(findmnt -n -o SOURCE "$at"), $(du -sh "$old" | cut -f1) in $old; root disk: $(df -h --output=avail / | tail -1) free"
if [ "$go" != --execute ]; then sort_games "$old"; echo "dry run: nothing changed (add --execute)"; exit 0; fi
mkdir -p "$new"; chown fh2mp:fh2mp "$new"; chmod 700 "$new"
rsync -a "$old/" "$new/"
systemctl stop fh2mp-lsp-go
rsync -a --delete "$old/" "$new/"
cp -a /etc/fstab "/etc/fstab.bak-$(date +%Y%m%d-%H%M%S)"
sed -i "s#^$old $at none bind#$new $at none bind#" /etc/fstab
sed -i "\#^$new #s#,x-systemd.requires-mounts-for=/srv/fh2mp##" /etc/fstab
grep -q "^$new $at none bind" /etc/fstab || { echo "fstab line not changed: LSP started on the old folder"; systemctl start fh2mp-lsp-go; exit 1; }
umount "$at"; systemctl daemon-reload; mount "$at"
sort_games "$at"
systemctl start fh2mp-lsp-go
findmnt "$at"; systemctl is-active fh2mp-lsp-go; df -h /srv/fh2mp / | tail -2
EOS
