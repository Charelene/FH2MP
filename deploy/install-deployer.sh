#!/usr/bin/env bash
# Sets up fh2mp-deployer (native/cmd/fh2mp-deployer) on the server host, for the website panel's Deploy page: any branch of the public
# repository onto the DEV stack (/opt/fh2mp-dev/go, units fh2mp-lsp-dev-go + fh2mp-dev-go). Prod is never touched by it.
#   deploy/install-deployer.sh <user@host> <ssh-key> --listen 192.0.2.10:5185 --allow 192.0.2.20            # plan only
#   deploy/install-deployer.sh <user@host> <ssh-key> --listen 192.0.2.10:5185 --allow 192.0.2.20 --execute
# --listen is this host's private address (the one the website's FORZA_OPS_URL already uses) with the deployer's port; --allow is the
# website VM's private address (or a CIDR). Rerunning it updates the binary and keeps the token.
# What it does on the host:
#   1. git and golang-go from apt when missing (any Go from 1.21 on fetches the toolchain the branch's go.mod names, GOTOOLCHAIN=auto).
#   2. the system user fh2mpdeploy; /var/lib/fh2mp-deployer (its checkout, caches, job logs and state.json).
#   3. /opt/fh2mp-dev/go group fh2mpdeploy, g+w, setgid (the deployer replaces the binaries there by rename; deploy/deploy-go.sh still works).
#   4. /etc/sudoers.d/fh2mp-deployer: fh2mpdeploy may run exactly `systemctl restart fh2mp-lsp-dev-go fh2mp-dev-go` (checked with visudo).
#   5. /etc/fh2mp/deployer.env (root:fh2mpdeploy 0640): a new 48-hex token the first time, kept after; listen and allow updated.
#   6. /opt/fh2mp-deployer/fh2mp-deployer (built here for linux/arm64) and the unit fh2mp-deployer.service, enabled and (re)started.
#   7. /etc/iptables/rules.v4: ACCEPT tcp <port> from the allowed source before the REJECT line (backup .bak-deployer-<date>).
# Printed at the end: the token, for the website's .env (FORZA_DEPLOY_URL=http://<listen>, FORZA_DEPLOY_TOKEN=<token>).
# Not done here: the OCI security list must allow the port between the two VMs (console or `oci` CLI, docs/environments.md), and the
# website's .env and restart (the website project's own deploy).
set -euo pipefail
cd "$(dirname "$0")/.."
host=${1:?usage: deploy/install-deployer.sh user@host ssh-key --listen ADDR:PORT --allow ADDR[/BITS] [--execute]}; key=${2:?ssh key}; shift 2
execute=0; listen=; allow=
while [ $# -gt 0 ]; do
  case $1 in
    --execute) execute=1;;
    --listen) listen=${2:?--listen ADDR:PORT}; shift;;
    --allow) allow=${2:?--allow ADDR[/BITS]}; shift;;
    *) echo "unknown option: $1"; exit 2;;
  esac
  shift
done
[[ "$host" =~ ^[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+$ ]] || { echo 'Expected user@host.'; exit 2; }
[[ "$listen" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}:[0-9]{2,5}$ ]] || { echo '--listen must be an IPv4 address and port, e.g. 192.0.2.10:5185'; exit 2; }
[[ "$allow" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}(/[0-9]{1,2})?$ ]] || { echo '--allow must be an IPv4 address or CIDR, e.g. 192.0.2.10'; exit 2; }
port=${listen##*:}
echo "fh2mp-deployer on $host, listening on $listen, callable from $allow (and this host's loopback):"
echo "  apt git/golang-go if missing; user fh2mpdeploy; /var/lib/fh2mp-deployer; /opt/fh2mp-dev/go writable by group fh2mpdeploy;"
echo "  sudoers: systemctl restart fh2mp-lsp-dev-go fh2mp-dev-go only; /etc/fh2mp/deployer.env (token kept if there);"
echo "  /opt/fh2mp-deployer/fh2mp-deployer + fh2mp-deployer.service enabled and restarted; iptables: tcp $port from $allow."
echo "Also needed (not done here): the OCI security list allows tcp $port from $allow; the website's FORZA_DEPLOY_URL/TOKEN."
if [ $execute = 0 ]; then echo 'Plan only: nothing on the host changed. Rerun with --execute.'; exit 0; fi
[ -f "$key" ] || { echo 'SSH key file not found.'; exit 1; }

tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
(cd native && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o "$tmp/fh2mp-deployer" ./cmd/fh2mp-deployer)
cp deploy/deployer/fh2mp-deployer.service "$tmp/"
ssh -i "$key" "$host" 'rm -rf /tmp/fh2mp-deployer-install && mkdir /tmp/fh2mp-deployer-install'
scp -i "$key" -q "$tmp"/* "$host:/tmp/fh2mp-deployer-install/"

ssh -i "$key" "$host" 'sudo -n bash -s' "$listen" "$allow" "$port" <<'REMOTE'
set -euo pipefail
listen=$1; allow=$2; port=$3; in=/tmp/fh2mp-deployer-install
missing=
command -v git >/dev/null || missing="$missing git"
command -v go >/dev/null || [ -x /usr/local/go/bin/go ] || missing="$missing golang-go"
if [ -n "$missing" ]; then
  echo "installing:$missing"
  DEBIAN_FRONTEND=noninteractive apt-get install -y -q $missing >/dev/null
fi
gobin=$(command -v go || echo /usr/local/go/bin/go)
gover=$($gobin env GOVERSION)
minor=$(echo "$gover" | sed -n 's/^go1\.\([0-9]*\).*/\1/p')
[ -n "$minor" ] && [ "$minor" -ge 21 ] || { echo "$gobin is $gover; from go1.21 on Go fetches the toolchain a branch needs. Install a newer Go (go.dev/dl) to /usr/local/go and rerun."; exit 1; }
echo "go: $gover ($gobin)"

id fh2mpdeploy >/dev/null 2>&1 || useradd --system --home-dir /var/lib/fh2mp-deployer --shell /usr/sbin/nologin fh2mpdeploy
install -d -o fh2mpdeploy -g fh2mpdeploy -m 750 /var/lib/fh2mp-deployer
touch /var/log/fh2mp-deployer.log; chown fh2mpdeploy:fh2mpdeploy /var/log/fh2mp-deployer.log; chmod 640 /var/log/fh2mp-deployer.log

install -d -m 755 /opt/fh2mp-dev/go
chgrp fh2mpdeploy /opt/fh2mp-dev/go
chmod 2775 /opt/fh2mp-dev/go

systemctl_path=$(command -v systemctl)
sudoers=/etc/sudoers.d/fh2mp-deployer
printf 'fh2mpdeploy ALL=(root) NOPASSWD: %s restart fh2mp-lsp-dev-go fh2mp-dev-go\n' "$systemctl_path" > "$sudoers.new"
chmod 440 "$sudoers.new"
visudo -cf "$sudoers.new" >/dev/null || { echo "the sudoers rule does not parse: not installed"; rm -f "$sudoers.new"; exit 1; }
mv "$sudoers.new" "$sudoers"

install -d -m 755 /etc/fh2mp
envf=/etc/fh2mp/deployer.env
token=
[ -f "$envf" ] && token=$(sed -n 's/^FH2MP_DEPLOY_TOKEN=//p' "$envf")
if [ -z "$token" ]; then
  token=$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')
  echo "made a new token"
else
  echo "keeping the token in $envf"
fi
umask 027
{
  echo "FH2MP_DEPLOY_TOKEN=$token"
  echo "FH2MP_DEPLOY_LISTEN=$listen"
  echo "FH2MP_DEPLOY_ALLOW=$allow,127.0.0.1,::1"
  echo "FH2MP_DEPLOY_GO=$gobin"
} > "$envf.new"
chown root:fh2mpdeploy "$envf.new"; chmod 640 "$envf.new"
mv "$envf.new" "$envf"
umask 022

install -d -m 755 /opt/fh2mp-deployer
[ ! -f /opt/fh2mp-deployer/fh2mp-deployer ] || cp -a /opt/fh2mp-deployer/fh2mp-deployer /opt/fh2mp-deployer/fh2mp-deployer.prev
install -o root -g root -m 755 "$in/fh2mp-deployer" /opt/fh2mp-deployer/fh2mp-deployer
install -o root -g root -m 644 "$in/fh2mp-deployer.service" /etc/systemd/system/fh2mp-deployer.service
systemctl daemon-reload
systemctl enable --quiet fh2mp-deployer
systemctl restart fh2mp-deployer
rm -rf "$in"

rules=/etc/iptables/rules.v4
if [ -f "$rules" ] && ! grep -qE -- "-s $allow(/32)? .*--dport $port .*-j ACCEPT" "$rules"; then
  cp -a "$rules" "$rules.bak-deployer-$(date +%Y%m%d-%H%M%S)"
  awk -v p="$port" -v s="$allow" '!done && /^-A INPUT .*-j REJECT/ {print "-A INPUT -s " s " -p tcp -m state --state NEW -m tcp --dport " p " -j ACCEPT"; done=1} {print}' "$rules" > "$rules.new"
  iptables-restore --test < "$rules.new" || { echo "the new firewall rules do not load: $rules unchanged"; rm -f "$rules.new"; exit 1; }
  mv "$rules.new" "$rules"
  iptables-restore < "$rules"
  echo "opened tcp $port from $allow in $rules"
else
  echo "tcp $port from $allow: already allowed in $rules (or the host has no $rules)"
fi

for i in $(seq 1 10); do
  # this host is not in the allow list (only the website VM is), so the deployer answering 403 here is it running as it should
  code=$(curl -s -o /dev/null -m 3 -w '%{http_code}' -H "Authorization: Bearer $token" "http://$listen/deploy/v1/state" || true)
  if [ "$code" = 200 ] || [ "$code" = 403 ]; then
    echo "fh2mp-deployer answers on $listen (HTTP $code from this host)"
    break
  fi
  [ "$i" = 10 ] && { echo "fh2mp-deployer does not answer; see /var/log/fh2mp-deployer.log and journalctl -u fh2mp-deployer"; exit 1; }
  sleep 1
done
echo "--- for the website's .env:"
echo "FORZA_DEPLOY_URL=http://$listen"
echo "FORZA_DEPLOY_TOKEN=$token"
REMOTE
echo "done: fh2mp-deployer runs on $host."
