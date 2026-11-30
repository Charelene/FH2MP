#!/bin/bash
# fh2mp-backup (staging retention) and fh2mp-backup-vm-sync (copy + the VM's retention) against local folders: a fake backup root, a folder
# standing in for the VM, and a pg_archivecleanup stand-in. Needs rsync and GNU coreutils (run it on a Linux host: bash deploy/test_backup_staging.sh).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
root=$t/root vm=$t/vm bin=$t/bin
mkdir -p "$root"/{base,wal,dumps} "$vm" "$bin"
cat > "$bin/pg_archivecleanup" <<'EOS'
#!/bin/bash
# stand-in: -n [-x ext] <dir> <history name>: prints the WAL files before the history file's segment
ext=; n=0
while [ $# -gt 2 ]; do case $1 in -n) n=1; shift ;; -x) ext=$2; shift 2 ;; *) shift ;; esac; done
dir=$1 first=${2:0:24}
for f in "$dir"/*; do b=${f##*/}; [[ $b =~ ^[0-9A-F]{24}${ext//./\\.}$ ]] || [[ -z $ext && $b =~ ^[0-9A-F]{24}\..*\.backup$ ]] || continue
  [[ "${b:0:24}" < "$first" ]] && { [ $n = 1 ] && echo "$f" || rm -f "$f"; }; done
exit 0
EOS
chmod +x "$bin/pg_archivecleanup"
export PATH="$bin:$PATH" FH2MP_BACKUP_ROOT=$root FH2MP_BACKUP_DEST=$vm
fail=0
check() { if ! eval "$1"; then echo "FAIL: $2"; fail=1; fi; }
seg() { printf '000000010000000A%08X' "$1"; }

old='3 days ago'
for i in 1 2 3 4; do
  b=$root/base/2026112${i}T033012Z
  mkdir -p "$b"; echo x > "$b/base.tar.gz"; echo "$(seg $((i * 16))).00000028.backup" > "$b/backup_history_name"
  touch -d "$((8 - i)) days ago" "$b/base.tar.gz" "$b/backup_history_name" "$b"
done
for i in $(seq 8 70); do echo w > "$root/wal/$(seg "$i").zst"; touch -d "$old" "$root/wal/$(seg "$i").zst"; done
for d in daily-20261126T031112Z:30 daily-20261127T031112Z:6 weekly-20261115T032033Z:300 weekly-20261122T032045Z:140; do
  f=$root/dumps/${d%:*}.dump
  echo d > "$f"; echo s > "$f.sha256"; touch -d "${d#*:} hours ago" "$f" "$f.sha256"
done

# First copy: the VM keeps the two newest bases, their WAL, and two dumps of each kind.
bash "$here/fh2mp-backup-vm-sync" >/dev/null
check '[ -f "$root/.synced" ]' "no .synced after a finished copy"
check '[ "$(ls "$vm/base" | tr "\n" " ")" = "20261123T033012Z 20261124T033012Z " ]' "the VM keeps the two newest bases"
check '[ ! -e "$vm/wal/$(seg 47).zst" ] && [ -e "$vm/wal/$(seg 48).zst" ]' "the VM keeps WAL from its oldest base backup on"
check '[ "$(ls "$vm/dumps"/*.dump | wc -l)" = 4 ]' "the VM keeps 2 daily and 2 weekly dumps"

# staging retention here: the newest of each kind, WAL from the newest base backup on
bash "$here/fh2mp-backup" prune >/dev/null
check '[ "$(ls "$root/base")" = 20261124T033012Z ]' "only the newest base backup stays here: $(ls "$root/base" | tr '\n' ' ')"
check '[ ! -e "$root/wal/$(seg 63).zst" ] && [ -e "$root/wal/$(seg 64).zst" ]' "WAL from the newest base backup on stays here"
check '[ "$(ls "$root/dumps"/*.dump | xargs -n1 basename | tr "\n" " ")" = "daily-20261127T031112Z.dump weekly-20261122T032045Z.dump " ]' "the newest dump of each kind stays: $(ls "$root/dumps")"
check '[ ! -e "$root/dumps/daily-20261126T031112Z.dump.sha256" ]' "a removed dump's checksum goes with it"

# a new base backup the VM does not have yet stays, and so does its WAL; the next copy brings it there and the VM drops its oldest
sleep 1
b=$root/base/20261128T033012Z; mkdir -p "$b"; echo x > "$b/base.tar.gz"; echo "$(seg 80).00000028.backup" > "$b/backup_history_name"
for i in $(seq 71 85); do echo w > "$root/wal/$(seg "$i").zst"; done
bash "$here/fh2mp-backup" prune >/dev/null
check '[ -d "$root/base/20261128T033012Z" ] && [ -e "$root/wal/$(seg 71).zst" ]' "what the VM lacks stays here"
bash "$here/fh2mp-backup-vm-sync" >/dev/null
check '[ "$(ls "$vm/base" | tr "\n" " ")" = "20261124T033012Z 20261128T033012Z " ]' "the VM keeps the two newest: $(ls "$vm/base" | tr '\n' ' ')"
check '[ ! -e "$vm/wal/$(seg 63).zst" ] && [ -e "$vm/wal/$(seg 64).zst" ] && [ -e "$vm/wal/$(seg 85).zst" ]' "the VM's WAL follows its oldest base backup"
check '[ -e "$vm/dumps/daily-20261126T031112Z.dump" ]' "the VM keeps a dump this host removed"
# Stub remote transport to check configuration and pinned SSH without contacting a host.
cat > "$bin/rsync" <<'EOS'
#!/bin/bash
printf '%s\n' "$@" > "$FH2MP_RSYNC_ARGS"
exit 23
EOS
chmod +x "$bin/rsync"
export FH2MP_RSYNC_ARGS=$t/rsync-args
if env -u FH2MP_BACKUP_DEST -u FH2MP_BACKUP_REMOTE_DEST bash "$here/fh2mp-backup-vm-sync" >"$t/output" 2>&1; then
  echo 'FAIL: sync succeeded without a destination'; fail=1
fi
check 'grep -q FH2MP_BACKUP_REMOTE_DEST "$t/output" && [ ! -e "$FH2MP_RSYNC_ARGS" ]' "missing configuration fails before rsync"
if env -u FH2MP_BACKUP_DEST FH2MP_BACKUP_REMOTE_DEST=backup@example.invalid:. bash "$here/fh2mp-backup-vm-sync" >"$t/output" 2>&1; then
  echo 'FAIL: failed remote transfer returned success'; fail=1
fi
check 'grep -Fxq "backup@example.invalid:./" "$FH2MP_RSYNC_ARGS"' "remote config supplies the destination"
check 'grep -Fxq -- "-e" "$FH2MP_RSYNC_ARGS" &&
       grep -Fq -- "BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/etc/fh2mp/backup-ssh/known_hosts" "$FH2MP_RSYNC_ARGS"' "remote sync pins SSH host keys"

cat > "$bin/ssh" <<'EOS'
#!/bin/bash
printf '%s\n' "$*" >> "$FH2MP_INSTALL_TRACE"
exit 1
EOS
cat > "$bin/scp" <<'EOS'
#!/bin/bash
echo scp >> "$FH2MP_INSTALL_TRACE"
exit 1
EOS
chmod +x "$bin/ssh" "$bin/scp"
export FH2MP_INSTALL_TRACE=$t/install-trace
if bash "$here/install-backup-staging.sh" deploy@example.invalid "$t/key" --execute >"$t/output" 2>&1; then
  echo 'FAIL: installer accepted missing host configuration'; fail=1
fi
check '[ "$(wc -l < "$FH2MP_INSTALL_TRACE")" = 1 ] &&
       grep -Fq /etc/fh2mp/backup-ssh/sync.env "$FH2MP_INSTALL_TRACE" &&
       grep -Fq "Configure FH2MP_BACKUP_REMOTE_DEST" "$t/output"' "installer fails before staging"

[ $fail = 0 ] && echo "backup staging: all checks pass"
exit $fail
