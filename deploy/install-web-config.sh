#!/usr/bin/env bash
# Installs the host configuration that is not a binary: the nginx site for the LSP (prod only, api.forza.scuffed.af and dev-api.) and the log
# rotation of one environment. It was a step of the Python deploy (ops/deploy.sh, retired with the Python servers on 2026-11-07); run it after
# editing deploy/nginx/forza-api.conf or deploy/fh2mp-logrotate / deploy/fh2mp-dev-logrotate. Restarts nothing; nginx is reloaded only after `nginx -t`
# passes, otherwise the previous site file is put back.
#   deploy/install-web-config.sh dev  <user@host> <ssh-key>              (log rotation of dev only)
#   deploy/install-web-config.sh prod <user@host> <ssh-key> --yes-prod   (nginx site + log rotation of prod)
set -euo pipefail
cd "$(dirname "$0")/.."
env=${1:?dev|prod}; host=${2:?user@host}; key=${3:?ssh key}; flag=${4:-}
case $env in
  dev)  name=fh2mp-dev; src=fh2mp-dev-logrotate ;;
  prod) name=fh2mp;     src=fh2mp-logrotate
        [ "$flag" = --yes-prod ] || { echo "refusing to touch production without --yes-prod"; exit 2; } ;;
  *) echo "env must be dev or prod"; exit 2 ;;
esac
ssh -i "$key" "$host" 'rm -rf /tmp/fh2mp-webconf && mkdir /tmp/fh2mp-webconf'
scp -i "$key" -q deploy/nginx/forza-api.conf "deploy/$src" "$host:/tmp/fh2mp-webconf/"
ssh -i "$key" "$host" "set -e
  chmod -R a+rX /tmp/fh2mp-webconf
  stamp=\$(date +%Y%m%d-%H%M%S)
  if [ '$env' = prod ]; then
    config=/etc/nginx/sites-available/forza-api
    sudo test -f \$config
    sudo cp -a \$config \$config.bak-\$stamp
    sudo install -m 644 /tmp/fh2mp-webconf/forza-api.conf \$config
    if ! sudo nginx -t; then sudo cp -a \$config.bak-\$stamp \$config; echo 'nginx -t refused the new site; the previous one is back'; exit 1; fi
    sudo systemctl reload nginx
  fi
  # one file per environment: dev and prod share this machine, and a dev install must not change what happens to production's logs
  sudo install -o root -g root -m 644 /tmp/fh2mp-webconf/$src /etc/logrotate.d/$name
  if ! sudo logrotate -d /etc/logrotate.d/$name >/dev/null 2>&1; then sudo rm -f /etc/logrotate.d/$name; echo 'logrotate refused the config; not installed'; exit 1; fi
  rm -rf /tmp/fh2mp-webconf"
echo "web config installed on $env"
