#!/usr/bin/env bash
# Puts the Go servers (this checkout's native/) on the DEV stack next to the Python one. It starts nothing and changes nothing that is running:
#   deploy/deploy-go.sh dev <user@host> <ssh-key>
# Binaries go to /opt/fh2mp-dev/go (root-owned), two extra units (fh2mp-lsp-dev-go, fh2mp-dev-go) are installed, not enabled. Same ports, same database,
# same /etc/fh2mp/dev.env: the units Conflict with the Python ones, so switching is one command each way:
#   to Go:      sudo systemctl start fh2mp-lsp-dev-go fh2mp-dev-go
#   to Python:  sudo systemctl start fh2mp-lsp-dev fh2mp-dev        (rollback)
# Restarting the game server drops everyone who is playing. Production is not supported here on purpose.
set -euo pipefail
cd "$(dirname "$0")/.."
env=${1:?dev}; host=${2:?user@host}; key=${3:?ssh key}
[ "$env" = dev ] || { echo "only dev"; exit 2; }
src=${FH2MP_GO_TREE:-.}
[ -d "$src/native" ] || { echo "no Go tree at $src (set FH2MP_GO_TREE)"; exit 2; }
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
(cd "$src/native" && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o "$tmp/fh2mp-lsp" ./cmd/fh2mp-lsp && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o "$tmp/fh2mp-server" ./cmd/fh2mp-server)
cp deploy/dev/fh2mp-lsp-dev-go.service deploy/dev/fh2mp-dev-go.service "$tmp/"
ssh -i "$key" "$host" 'rm -rf /tmp/fh2mp-deploy-go && mkdir /tmp/fh2mp-deploy-go'
scp -i "$key" -q "$tmp"/* "$host:/tmp/fh2mp-deploy-go/"
ssh -i "$key" "$host" "set -e
  root=/opt/fh2mp-dev/go
  sudo mkdir -p \$root
  for b in fh2mp-lsp fh2mp-server; do
    [ -f \$root/\$b ] && sudo cp -a \$root/\$b \$root/\$b.prev
    sudo install -o root -g root -m 755 /tmp/fh2mp-deploy-go/\$b \$root/\$b
  done
  for u in fh2mp-lsp-dev-go fh2mp-dev-go; do sudo install -o root -g root -m 644 /tmp/fh2mp-deploy-go/\$u.service /etc/systemd/system/\$u.service; done
  sudo systemctl daemon-reload
  rm -rf /tmp/fh2mp-deploy-go
  systemctl is-active fh2mp-lsp-dev fh2mp-dev || true"
echo "Go binaries are on dev, not running. Switch with: sudo systemctl start fh2mp-lsp-dev-go fh2mp-dev-go"
