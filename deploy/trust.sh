#!/usr/bin/env bash
# Trusted players (never kicked by the speed/flight checks, never put in the cheater pool) through the LSP operator API.
# Usage: deploy/trust.sh <user@host> <ssh key> list
#        deploy/trust.sh <user@host> <ssh key> add <gamertag|xuid>
#        deploy/trust.sh <user@host> <ssh key> remove <xuid>
#        deploy/trust.sh <user@host> <ssh key> flags      (the cheater pool; trusting a player takes them out of it)
# FH2MP_LSP_UNIT=fh2mp-lsp-dev-go and FH2MP_LSP_PORT=5180 for dev (default: prod fh2mp-lsp-go on 5080).
set -euo pipefail
host=${1:?user@host}; key=${2:?ssh key}; cmd=${3:?list, add or remove}; who=${4:-}
unit=${FH2MP_LSP_UNIT:-fh2mp-lsp-go}; port=${FH2MP_LSP_PORT:-5080}
case $cmd in
  list|flags) ;;
  add|remove) [ -n "$who" ] || { echo "$cmd needs a gamertag or xuid"; exit 2; } ;;
  *) echo "unknown command $cmd (list, add, remove, flags)"; exit 2 ;;
esac
[ "$cmd" = remove ] && ! [[ $who =~ ^[0-9]+$ ]] && { echo "remove takes the decimal xuid (see: list)"; exit 2; }
# The token stays on the host and reaches curl through stdin, never argv.
ssh -i "$key" "$host" 'sudo -n bash -s' "$unit" "$port" "$cmd" "$who" <<'REMOTE'
set -euo pipefail
t=$(systemctl show "$1" -p Environment --value | tr ' ' '\n' | sed -n 's/^FH2MP_OPS_TOKEN=//p')
[ -n "$t" ] || { echo "no FH2MP_OPS_TOKEN on $1"; exit 1; }
api() { printf 'header = "Authorization: Bearer %s"\n' "$t" | curl --config - -sS -w '\n' "$@"; }
base=http://127.0.0.1:$2/ops/v1/trusted
case $3 in
  list) api "$base" ;;
  remove) api -X DELETE "$base/$4" ;;
  add)
    if [[ $4 =~ ^[0-9]+$ ]]; then api -X POST "$base/$4"
    elif [[ $4 =~ ^[A-Za-z0-9\ ]{1,15}$ ]]; then api -X POST -H 'Content-Type: application/json' --data "{\"gamertag\": \"$4\"}" "$base"
    else echo "gamertag has characters other than letters, digits and spaces: send the xuid"; exit 2
    fi ;;
  flags) api "http://127.0.0.1:$2/ops/v1/flags" ;;
esac
REMOTE
