#!/usr/bin/env bash
# Plan:    release/ship-release.sh v1.1.6 [user@host ssh-key]
# Publish: release/ship-release.sh v1.1.6 [user@host ssh-key] --execute
# Uses the full release workflow (release/ship.sh). Execution requires a clean committed develop tree and the workflow's explicit
# tag confirmation. This replaces the per-version release/notes/vX.Y.Z.deploy.sh copies, which differed only in the tag.
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
usage() {
  cat <<USAGE
Usage: $0 vX.Y.Z [user@host ssh-key] [--go] [--execute]

Without --execute, show the release plan.
With --execute, publish and deploy after the release checks and tag confirmation.
With --go, production is switched to the Go servers (from v1.2.0); without it the Python servers are deployed.

The host and key may be saved in release/operator.local.env as
FH2MP_DEPLOY_HOST and FH2MP_DEPLOY_KEY, or passed as environment variables.
USAGE
}
case "${1:-}" in -h|--help|'') usage; [ -n "${1:-}" ] && exit 0 || exit 2;; esac
tag=$1; shift
host=${FH2MP_DEPLOY_HOST:-}
key=${FH2MP_DEPLOY_KEY:-}
envfile="$root/release/operator.local.env"
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) [ -f "$root/release/operator.windows.env" ] && envfile="$root/release/operator.windows.env";; esac
if [ -f "$envfile" ]; then
  while IFS='=' read -r name value; do
    case "$name" in
      FH2MP_DEPLOY_HOST) host=${host:-$value};;
      FH2MP_DEPLOY_KEY) key=${key:-$value};;
      FH2MP_RELEASE_KEY_FILE) export FH2MP_RELEASE_KEY_FILE=${FH2MP_RELEASE_KEY_FILE:-$value};;
    esac
  done < "$envfile"
fi
if [ "$#" -gt 0 ] && [ "${1#--}" = "$1" ]; then
  if [ "$#" -lt 2 ]; then usage >&2; exit 2; fi
  host=$1; key=$2; shift 2
fi
if [ -z "$host" ] || [ -z "$key" ]; then
  usage >&2
  echo 'Set the deployment host and SSH key before running this release.' >&2
  exit 2
fi
exec "$root/release/ship.sh" "$tag" "$host" "$key" "$@"
