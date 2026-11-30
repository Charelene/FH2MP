#!/usr/bin/env bash
# Installs the backup staging setup on prod: fh2mp-backup (staging retention), fh2mp-backup-vm-sync (the copy to the backup VM, which keeps
# the history), its service and timer, and the lock folder's tmpfiles entry. The old /etc/fh2mp/backup-ssh/sync.sh stays where it is as the
# rollback (the unit no longer runs it); every replaced file keeps a .bak-<stamp> copy. Runs one copy at once and prints both sides' state.
#   deploy/install-backup-staging.sh <user@host> <ssh-key>             (dry run: shows the differences)
#   deploy/install-backup-staging.sh <user@host> <ssh-key> --execute
set -euo pipefail
cd "$(dirname "$0")"
host=${1:?user@host}; key=${2:?ssh key}; go=${3:-}
# Check the host-local endpoint before staging any files.
if [ "$go" = --execute ]; then
  ssh -i "$key" "$host" "sudo -n grep -Eq '^FH2MP_BACKUP_REMOTE_DEST=[[:alnum:]_.-]+@[[:alnum:]_.-]+:[^[:space:][:cntrl:]]+$' /etc/fh2mp/backup-ssh/sync.env" ||
    { echo 'Configure FH2MP_BACKUP_REMOTE_DEST=user@host:path in the host-local sync.env first.' >&2; exit 1; }
fi
ssh -i "$key" "$host" 'rm -rf /tmp/fh2mp-staging && mkdir /tmp/fh2mp-staging'
scp -i "$key" -q fh2mp-backup fh2mp-backup-vm-sync fh2mp-backup-vm.service fh2mp-backup-vm.timer fh2mp-backup-lock.conf "$host:/tmp/fh2mp-staging/"
ssh -i "$key" "$host" "set -e
  cd /tmp/fh2mp-staging
  for p in fh2mp-backup:/usr/local/sbin/fh2mp-backup fh2mp-backup-vm-sync:/usr/local/sbin/fh2mp-backup-vm-sync \
           fh2mp-backup-vm.service:/etc/systemd/system/fh2mp-backup-vm.service fh2mp-backup-vm.timer:/etc/systemd/system/fh2mp-backup-vm.timer \
           fh2mp-backup-lock.conf:/etc/tmpfiles.d/fh2mp-backup-lock.conf; do
    echo \"== \${p#*:}\"; sudo diff -u \"\${p#*:}\" \"\${p%%:*}\" || true
  done
  if [ '$go' != --execute ]; then echo 'dry run: nothing installed (add --execute)'; exit 0; fi
  stamp=\$(date +%Y%m%d-%H%M%S)
  for p in fh2mp-backup:/usr/local/sbin/fh2mp-backup:755 fh2mp-backup-vm-sync:/usr/local/sbin/fh2mp-backup-vm-sync:755 \
           fh2mp-backup-vm.service:/etc/systemd/system/fh2mp-backup-vm.service:644 fh2mp-backup-vm.timer:/etc/systemd/system/fh2mp-backup-vm.timer:644 \
           fh2mp-backup-lock.conf:/etc/tmpfiles.d/fh2mp-backup-lock.conf:644; do
    src=\${p%%:*}; rest=\${p#*:}; dst=\${rest%:*}; mode=\${rest##*:}
    if sudo test -f \"\$dst\"; then sudo cp -a \"\$dst\" \"\$dst.bak-\$stamp\"; fi
    sudo install -m \"\$mode\" -o root -g root \"\$src\" \"\$dst\"
  done
  sudo systemd-tmpfiles --create /etc/tmpfiles.d/fh2mp-backup-lock.conf
  sudo chown postgres:postgres /run/lock/fh2mp-backup/backup.lock   # one a root locker made before the f line existed
  ls -l /run/lock/fh2mp-backup/
  sudo systemctl daemon-reload
  sudo systemctl start fh2mp-backup-vm.service
  journalctl -u fh2mp-backup-vm -n 3 --no-pager
  sudo -u postgres /usr/local/sbin/fh2mp-backup prune
  sudo -u postgres /usr/local/sbin/fh2mp-backup list
  df -h /srv/fh2mp | tail -1
"
