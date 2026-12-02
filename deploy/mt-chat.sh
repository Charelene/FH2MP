#!/usr/bin/env bash
# Turns the MTProto chat server on for one stack's LSP (Encore's chat needs it from 1.5.0): the chat server's RSA key on the host, the
# drop-in 93-mt-chat.conf on the stack's Go LSP unit, the TCP port in the host firewall. It does NOT restart the LSP: the next
# release/release-prod.sh (prod) or deploy/deploy-go.sh (dev) restart does, or `sudo systemctl restart <unit>` with the user present.
#   deploy/mt-chat.sh prod <user@host> <ssh-key>              # plan only, nothing on the host changes
#   deploy/mt-chat.sh prod <user@host> <ssh-key> --execute
#   deploy/mt-chat.sh prod ... --off --execute                                 # the drop-in goes (FH2MP_MT back to off); the key stays
# The key (2048-bit RSA, what native/internal/mt LoadServerKey reads) is made on the host the first time and never leaves it; an existing
# key is kept, because Encore pins its public half per realm (encore-core realm.rs PROD_KEY / DEV_KEY) and a new key locks every Encore
# out of chat until it ships the new one. The script prints that public half (PKCS#1 PEM, as fh2mp-mtproto ServerKey::from_pem reads it)
# and its file's SHA-256 for the Encore side.
# A misconfigured chat server stops the LSP at start (fh2mp-lsp main: StartChat), so the key is checked on the host (openssl, 2048 bits,
# readable by the LSP's user) before the drop-in is written.
# Not done here: the OCI security list must also allow the port (console or `oci` CLI, docs/environments.md).
set -euo pipefail
cd "$(dirname "$0")/.."
env_=${1:?usage: deploy/mt-chat.sh dev|prod user@host ssh-key [--off] [--execute]}; host=${2:?user@host}; key=${3:?ssh key}; shift 3
execute=0; off=0
while [ $# -gt 0 ]; do case $1 in --execute) execute=1;; --off) off=1;; *) echo "unknown option: $1"; exit 2;; esac; shift; done
case $env_ in
  prod) unit=fh2mp-lsp-go; port=5070; keyfile=/etc/fh2mp/mt-prod.pem; name=api.forza.scuffed.af;;
  dev) unit=fh2mp-lsp-dev-go; port=5170; keyfile=/etc/fh2mp/mt-dev.pem; name=dev-api.forza.scuffed.af;;
  *) echo "environment is dev or prod"; exit 2;;
esac
[[ "$host" =~ ^[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+$ ]] || { echo 'Expected user@host.'; exit 2; }
dropin=/etc/systemd/system/$unit.service.d/93-mt-chat.conf
if [ $off = 1 ]; then
  echo "MT chat off on $env_ ($host): remove $dropin (backup beside it), daemon-reload; $keyfile stays."
else
  echo "MT chat on for $env_ ($host), unit $unit:"
  echo "1. $keyfile: made with openssl genrsa 2048 if it is not there (root:fh2mp 0640), kept if it is; checked: RSA, 2048 bits, readable by fh2mp."
  echo "2. $dropin: FH2MP_MT=on, FH2MP_MT_RSA_KEY=$keyfile, FH2MP_MT_ADDR=0.0.0.0:$port (backup of an older one beside it); daemon-reload."
  echo "3. /etc/iptables/rules.v4: ACCEPT tcp $port before the REJECT line, if not there (backup .bak-mt-<date>), loaded with iptables-restore."
  echo "4. The public key Encore pins for $name:$port is printed. The LSP is not restarted: the next deploy restarts it with the drop-in."
  echo "Also needed (not done here): the OCI security list allows tcp $port; Encore's realm.rs ${env_^^}_KEY holds the printed key."
fi
if [ $execute = 0 ]; then echo 'Plan only: nothing on the host changed. Rerun with --execute.'; exit 0; fi
[ -f "$key" ] || { echo 'SSH key file not found.'; exit 1; }

if [ $off = 1 ]; then
ssh -i "$key" "$host" 'sudo -n bash -s' "$dropin" <<'REMOTE'
set -euo pipefail
[ -f "$1" ] || { echo "$1 is not there: MT chat is already off"; exit 0; }
cp -a "$1" "$1.bak-$(date +%Y%m%d-%H%M%S)"
rm -f "$1"
systemctl daemon-reload
echo "removed $1; FH2MP_MT is off at the LSP's next restart"
REMOTE
exit 0
fi

ssh -i "$key" "$host" 'sudo -n bash -s' "$unit" "$port" "$keyfile" "$dropin" <<'REMOTE'
set -euo pipefail
unit=$1; port=$2; keyfile=$3; dropin=$4
command -v openssl >/dev/null || { echo "openssl is not installed on this host"; exit 1; }
install -d -m 755 /etc/fh2mp
if [ -f "$keyfile" ]; then
  echo "keeping the existing chat key $keyfile (Encore pins its public half)"
else
  umask 077
  openssl genrsa -out "$keyfile.new" 2048 2>/dev/null
  chown root:fh2mp "$keyfile.new"; chmod 640 "$keyfile.new"
  mv "$keyfile.new" "$keyfile"
  echo "made the chat key $keyfile"
fi
bits=$(openssl rsa -in "$keyfile" -noout -text 2>/dev/null | sed -n 's/^Private-Key: (\([0-9]*\) bit.*/\1/p')
openssl rsa -in "$keyfile" -check -noout >/dev/null 2>&1 || { echo "$keyfile is not a valid RSA key: drop-in not written"; exit 1; }
[ "$bits" = 2048 ] || { echo "$keyfile is a $bits-bit key, the chat server needs 2048: drop-in not written"; exit 1; }
sudo -u fh2mp test -r "$keyfile" || { echo "the LSP's user fh2mp cannot read $keyfile: drop-in not written"; exit 1; }
install -d -m 755 "$(dirname "$dropin")"
[ ! -f "$dropin" ] || cp -a "$dropin" "$dropin.bak-$(date +%Y%m%d-%H%M%S)"
printf '%s\n' '[Service]' 'Environment=FH2MP_MT=on' "Environment=FH2MP_MT_RSA_KEY=$keyfile" "Environment=FH2MP_MT_ADDR=0.0.0.0:$port" > "$dropin"
chmod 644 "$dropin"
systemctl daemon-reload
echo "wrote $dropin (the LSP reads it at its next restart)"
rules=/etc/iptables/rules.v4
if [ -f "$rules" ] && ! grep -qE -- "--dport $port( |$).*ACCEPT|-p tcp .*--dport $port .*-j ACCEPT" "$rules"; then
  cp -a "$rules" "$rules.bak-mt-$(date +%Y%m%d-%H%M%S)"
  # the new rule goes right before the first REJECT of the INPUT chain, as the image's own rules for 22 do
  awk -v p="$port" '!done && /^-A INPUT .*-j REJECT/ {print "-A INPUT -p tcp -m state --state NEW -m tcp --dport " p " -j ACCEPT"; done=1} {print}' "$rules" > "$rules.new"
  iptables-restore --test < "$rules.new" || { echo "the new firewall rules do not load: $rules unchanged"; rm -f "$rules.new"; exit 1; }
  mv "$rules.new" "$rules"
  iptables-restore < "$rules"
  echo "opened tcp $port in $rules"
else
  echo "tcp $port: already allowed in $rules (or the host has no $rules)"
fi
echo "--- the public key Encore pins for this realm (PKCS#1 PEM):"
openssl rsa -in "$keyfile" -RSAPublicKey_out 2>/dev/null
echo "--- its SHA-256: $(openssl rsa -in "$keyfile" -RSAPublicKey_out 2>/dev/null | sha256sum | cut -d' ' -f1)"
REMOTE
echo "done: MT chat is set up for $env_; it starts with the next restart of $unit."
