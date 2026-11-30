#!/usr/bin/env bash
# Rolls a published release out to production in one go: deploys the server code (LSP, then game server), then raises the minimum launcher and
# shim versions to the release so older clients are turned away (server/launcher_api.py: minLauncher at sign-in, minShim on every web-service call).
#   release/release-prod.sh v1.0.0-rc4 <user@host> <ssh-key> --yes-prod [--skip-game] [--clients-only] [--min-launcher component|keep|X.Y.Z] [--min-shim component|keep|X.Y.Z]
# component = the release's own version of it (release/versions.sh: the shim's, and since 1.5.0 the launcher pinned in release/launcher.json,
# Encore's); X.Y.Z = that version, which may not be above the release's own (it would lock out the release's own launcher or shim).
# The servers are the Go LSP and game server (v1.2.0 on; --go is accepted and is the only mode): the binaries are built from this checkout, installed next to
# the previous ones (*.prev), a database backup is taken, then the Go LSP and the Go game server are (re)started and enabled for boot. While the Python units
# still exist on the host (until deploy/migrate-go-units.sh and their removal) the Go units carry Conflicts= on them; rollback to the previous binaries:
# sudo cp -a /opt/fh2mp/go/<b>.prev /opt/fh2mp/go/<b> && sudo systemctl restart fh2mp-lsp-go fh2mp-go.
# A hotfix (release/ship-hotfix.sh) carries one component: the minimums go to each component's version (release/versions.sh), or stay where
# they are with keep. --clients-only checks the release and sets the minimums without deploying either service (nobody is disconnected).
# Run it AFTER release/publish.sh and after the GitHub release shows up: raising the minimums before the files exist would lock everybody out,
# so the script refuses unless the release has the signed manifest and the files for this version.
# Restarting the game server drops everyone who is playing (--skip-game deploys the LSP only; the game server then keeps its old code).
# Needs: gh (logged in), Go (the checks of native/cmd/fh2mp-release, release/reltool.sh), ssh access with sudo on the VPS, jq there.
# Config on the VPS: /etc/fh2mp/prod-launcher.json (re-read when it changes, no restart). No Python runs here or on the VPS (since 2026-11-14).
set -euo pipefail
cd "$(dirname "$0")/.."
. release/reltool.sh
tag=${1:?usage: release/release-prod.sh v1.0.0-rc4 user@host ssh-key --yes-prod [--skip-game] [--clients-only] [--min-launcher component|keep|X.Y.Z] [--min-shim component|keep|X.Y.Z]}
host=${2:?user@host}; key=${3:?ssh key}; shift 3
yes=0; skip_game=0; clients_only=0; go=1; min_launcher_mode=component; min_shim_mode=component
while [ $# -gt 0 ]; do
  case $1 in
    --yes-prod) yes=1; shift;; --skip-game) skip_game=1; shift;; --clients-only) clients_only=1; shift;; --go) go=1; shift;;
    --min-launcher|--min-shim)
      [[ "${2:-}" =~ ^(component|keep|[0-9]+\.[0-9]+\.[0-9]+)$ ]] || { echo "$1 takes component, keep or a version X.Y.Z"; exit 2; }
      if [ "$1" = --min-launcher ]; then min_launcher_mode=$2; else min_shim_mode=$2; fi; shift 2;;
    *) echo "unknown option $1"; exit 2;;
  esac
done
[ $yes = 1 ] || { echo "refusing to touch production without --yes-prod"; exit 2; }
ver=${tag#v}
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc[0-9]+)?$ ]] || { echo 'invalid release tag'; exit 2; }
cfg=/etc/fh2mp/prod-launcher.json
ssh_() { ssh -i "$key" "$host" "$@"; }
lsp_unit=fh2mp-lsp-go; game_unit=fh2mp-go

# The Go binaries are built from THIS checkout (the release tag) and installed by deploy/deploy-go-prod.sh. Until deploy/migrate-go-units.sh has run on the host the
# Go units are made there from the Python units; after it they are files of their own. The drop-ins below go to the Go units' own folders either way.
go_prepare() {
  command -v go >/dev/null || { echo "--go needs the Go toolchain on this machine"; exit 1; }
  echo "-- Go: the disk check runs when the game server starts (drop-in), not on a 15-minute timer"
  scp -i "$key" -q deploy/fh2mp-startup-checks.conf "$host:/tmp/fh2mp-startup-checks.conf"
  ssh_ 'sudo -n bash -s' "$game_unit" <<'REMOTE'
set -e
install -d /etc/systemd/system/$1.service.d
install -o root -g root -m 644 /tmp/fh2mp-startup-checks.conf /etc/systemd/system/$1.service.d/startup-checks.conf
rm -f /tmp/fh2mp-startup-checks.conf
systemctl disable --now fh2mp-diskcheck.timer 2>/dev/null || true
rm -f /etc/systemd/system/fh2mp-diskcheck.timer /etc/systemd/system/fh2mp-diskcheck.service
systemctl daemon-reload
REMOTE
  echo "-- Go: binaries and units from $tag (installed, not started)"
  FH2MP_GO_TREE="$PWD" deploy/deploy-go-prod.sh "$host" "$key" --yes-prod
  echo "-- Go: database backup before the first Go start (the Go LSP hides leaderboard rows of cars outside the catalog when it starts; reversible)"
  ssh_ 'sudo -n -u postgres /usr/local/sbin/fh2mp-backup dump daily'
}
# $1 = lsp | game: (re)starts the Go unit with the new binary (a Python unit still present is stopped by Conflicts= and disabled) and enables it for boot
go_switch() {
  if [ "$1" = lsp ]; then pyunit=fh2mp-lsp; gounit=fh2mp-lsp-go; else pyunit=fh2mp; gounit=fh2mp-go; fi
  echo "-- Go: restart $gounit"
  ssh_ "sudo -n systemctl restart $gounit && (systemctl cat $pyunit >/dev/null 2>&1 && sudo -n systemctl disable $pyunit || true) && sudo -n systemctl enable $gounit"
  sleep 3
  [ "$(ssh_ "systemctl is-active $gounit")" = active ] || { echo "$gounit is not active (journalctl -u $gounit). Rollback: sudo cp -a /opt/fh2mp/go/<binary>.prev /opt/fh2mp/go/<binary> && sudo systemctl restart $gounit"; exit 1; }
}

echo "== 1/6 checking the release $tag"
plan=$(release/versions.sh --tag "$tag") || exit 1
shim=$(sed -n 's/^shim=//p' <<<"$plan"); app=$(sed -n 's/^launcher=//p' <<<"$plan")
git diff --quiet HEAD -- native shim proto release deploy .github third_party || { echo "uncommitted release changes: deploy exactly what was released"; exit 1; }
[ -z "$(git ls-files --others --exclude-standard -- native shim proto release deploy .github third_party)" ] || { echo "untracked release files: deploy exactly what was released"; exit 1; }
git rev-parse -q --verify "refs/tags/$tag" >/dev/null || { echo "no local tag $tag"; exit 1; }
[ "$(git rev-parse "$tag^{commit}")" = "$(git rev-parse HEAD)" ] || { echo "HEAD is not the commit tagged $tag: check out the tag first"; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "gh is not logged in"; exit 1; }
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
gh release download "$tag" --pattern manifest.json --pattern manifest.json.sig --dir "$tmp" >/dev/null 2>&1 \
  || { echo "release $tag is not published (or has no manifest yet): wait for the GitHub Actions run to finish"; exit 1; }
gh release view "$tag" --json assets > "$tmp/assets.json"
# the manifest is signed with the release key, names these versions and the launcher files release/launcher.json pins, and every file it
# lists is published at its size
reltool manifest "$tmp" "$tag" "$shim" "$app"
# Enabling sync must never advertise a missing/corrupt database. The canonical file stays on the server;
# the client backs up car-pack overrides before placement and restores them for offline play.
echo "== checking the canonical car database (enforcement will be enabled)"
arch=$(ssh_ 'uname -m')
reltool_for_host "$arch" "$tmp/fh2mp-release-host"
remote_tool=/tmp/fh2mp-release-$$
scp -i "$key" -q "$tmp/fh2mp-release-host" "$host:$remote_tool"
ssh_ "chmod 755 $remote_tool && sudo -n -u fh2mp $remote_tool gamedb /opt/fh2mp/gamedbRC.slt; rc=\$?; rm -f $remote_tool; exit \$rc"

echo "== 2/6 production state before"
ssh_ "systemctl is-active $lsp_unit $game_unit; sudo cat $cfg" || true
current=$(ssh_ 'curl -fsS http://127.0.0.1:5080/v1/launcher/config' | reltool get --default 0.0.0 minLauncher minShim)
min_launcher=$app; min_shim=$shim
[ "$min_launcher_mode" = keep ] && min_launcher=${current%% *}
[ "$min_shim_mode" = keep ] && min_shim=${current##* }
# an explicit version: at most the release's own, which then still passes
not_above() { [ "$(printf '%s\n%s\n' "$1" "${2%%-*}" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)" = "${2%%-*}" ]; }
if [[ $min_launcher_mode =~ ^[0-9] ]]; then not_above "$min_launcher_mode" "$app" || { echo "--min-launcher $min_launcher_mode is above this release's launcher $app"; exit 2; }; min_launcher=$min_launcher_mode; fi
if [[ $min_shim_mode =~ ^[0-9] ]]; then not_above "$min_shim_mode" "$shim" || { echo "--min-shim $min_shim_mode is above this release's shim $shim"; exit 2; }; min_shim=$min_shim_mode; fi
echo
if [ $clients_only = 1 ]; then
  echo "About to roll out the clients of $tag on PRODUCTION (no service is deployed or restarted): minLauncher $min_launcher, minShim $min_shim."
else
  echo "About to deploy $tag to PRODUCTION and set minLauncher $min_launcher, minShim $min_shim."
  [ $skip_game = 1 ] && echo "(game server left alone)" || echo "(the game server restarts: everyone in a lobby is dropped)"
fi
answer=${FH2MP_CONFIRM_TAG:-}          # non-interactive runs: FH2MP_CONFIRM_TAG=<tag> (the ssh calls above would eat piped input)
[ -n "$answer" ] || read -r -p "Type the tag to continue: " answer
[ "$answer" = "$tag" ] || { echo "cancelled"; exit 1; }

echo "== 3/6 account service (LSP)"
if [ $clients_only = 1 ]; then echo "skipped (clients only)"; else
ssh_ 'sudo -n bash -s' "$skip_game" "$lsp_unit" "$game_unit" <<'REMOTE'
set -euo pipefail
dir=/etc/systemd/system/$2.service.d
mkdir -p "$dir"
file=$dir/90-gamedb-sync.conf
if [ -f "$file" ]; then cp -a "$file" "$file.bak-$(date +%Y%m%d-%H%M%S)"; fi
printf '%s\n' '[Service]' 'Environment=FH2MP_SYNC_GAMEDB=/opt/fh2mp/gamedbRC.slt' > "$file"
chmod 644 "$file"
if [ "$1" = 0 ]; then
    file=$dir/91-restricted-tools.conf
    if [ -f "$file" ]; then cp -a "$file" "$file.bak-$(date +%Y%m%d-%H%M%S)"; fi
    printf '%s\n' '[Service]' 'Environment=FH2MP_RESTRICTED_TOOLS=quarantine' > "$file"
    chmod 644 "$file"
    dir=/etc/systemd/system/$3.service.d
    mkdir -p "$dir"
    file=$dir/91-restricted-tools.conf
    if [ -f "$file" ]; then cp -a "$file" "$file.bak-$(date +%Y%m%d-%H%M%S)"; fi
    printf '%s\n' '[Service]' 'Environment=FH2MP_CHEATER_POOL_HOURS=24' > "$file"
    chmod 644 "$file"
fi
systemctl daemon-reload
REMOTE
go_prepare; go_switch lsp
for attempt in $(seq 1 30); do
    if ssh_ 'curl -fsS --max-time 2 http://127.0.0.1:5080/v1/status' >/dev/null 2>&1; then break; fi
    [ "$attempt" -lt 30 ] || { echo "the LSP does not answer after the deploy; the previous binary is /opt/fh2mp/go/fh2mp-lsp.prev"; exit 1; }
    sleep 1
done
fi

echo "== 4/6 game server"
if [ $skip_game = 1 ] || [ $clients_only = 1 ]; then echo "skipped"; else go_switch game; fi

echo "== 5/6 minimum versions ($min_launcher / $min_shim) and Azimuth compatibility"
compatibility=$(reltool compat)     # base64 JSON: latestAzimuth and supportedAzimuth of release/azimuth.json (the launcher's constants up to 1.4.8)
ssh_ "sudo bash -s" "$cfg" "$min_launcher" "$min_shim" "$compatibility" <<'REMOTE'
set -euo pipefail
cfg=$1; min_launcher=$2; min_shim=$3; compatibility=$4
[ -f "$cfg" ] || { echo "$cfg does not exist: set FH2MP_LAUNCHER_CONFIG for the LSP first (docs/environments.md)"; exit 1; }
cp -a "$cfg" "$cfg.bak-$(date +%Y%m%d-%H%M%S)"
# the minimums and the compatibility keys set, everything else as it was; written beside the file, then put in its place
jq --arg l "$min_launcher" --arg s "$min_shim" --argjson c "$(printf '%s' "$compatibility" | base64 -d)" \
   '.minLauncher = $l | .minShim = $s | . + $c' "$cfg" > "$cfg.new"
chmod --reference="$cfg" "$cfg.new"
mv -f "$cfg.new" "$cfg"
ls -t "$cfg".bak-* | tail -n +6 | xargs -r rm -f
REMOTE
# The operator overlay wins over the JSON file. Use the existing local operator API
# too, so a previous website setting cannot keep the old minimum versions active.
# The token stays on the host and goes to curl through stdin, never its argv/output.
ssh_ 'sudo -n bash -s' "$min_launcher" "$min_shim" "$lsp_unit" <<'REMOTE'
set -euo pipefail
release_ops_token=$(systemctl show "$3" -p Environment --value | tr ' ' '\n' | sed -n 's/^FH2MP_OPS_TOKEN=//p')
[ -n "$release_ops_token" ] || { echo 'operator token unavailable; minimum-version overlay was not updated'; exit 1; }
body=$(jq -cn --arg l "$1" --arg s "$2" '{minLauncher: $l, minShim: $s}')
printf 'header = "Authorization: Bearer %s"\n' "$release_ops_token" | curl --config - -fsS -o /dev/null -X PUT \
    -H 'Content-Type: application/json' --data "$body" http://127.0.0.1:5080/ops/v1/config
REMOTE
sleep 2
ssh_ 'curl -fsS http://127.0.0.1:5080/v1/launcher/config' | reltool config-check "$min_launcher" "$min_shim" "$compatibility"

echo "== 6/6 checks"
old=$(ssh_ "curl -s -o /dev/null -w '%{http_code}' -H 'X-FH2MP-Shim: 1.0.0-rc3' -H 'X-ClassName: x' -H 'X-Method: y' http://127.0.0.1:5080/")
new=$(ssh_ "curl -s -o /dev/null -w '%{http_code}' -H 'X-FH2MP-Shim: $shim' -H 'X-ClassName: x' -H 'X-Method: y' http://127.0.0.1:5080/")
none=$(ssh_ "curl -s -o /dev/null -w '%{http_code}' -H 'X-ClassName: x' -H 'X-Method: y' http://127.0.0.1:5080/")
echo "shim rc3 -> $old (want 426), shim $shim -> $new (want anything but 426), no header -> $none (want 426)"
[ "$old" = 426 ] && [ "$new" != 426 ] && [ "$none" = 426 ] || { echo "CHECK FAILED"; exit 1; }
# the sign-in refuses a launcher below minLauncher before anything else (launcher.go requireLauncher: 426 launcher_too_old, which a 1.4.x
# launcher shows with its Update button) and lets the release's own launcher through to the key check (an empty sign-in, so not 426)
login() { ssh_ "curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' --data '{\"client\": \"launcher/$1 windows\"}' http://127.0.0.1:5080/v1/auth/login"; }
below=$(login 1.4.8); ours=$(login "$min_launcher")
echo "sign-in as launcher 1.4.8 -> $below (want 426 while minLauncher is above it), as launcher $min_launcher -> $ours (want anything but 426)"
[ "$ours" != 426 ] || { echo "CHECK FAILED: the release's own launcher is refused"; exit 1; }
[ "$(printf '%s\n%s\n' 1.4.8 "$min_launcher" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)" = 1.4.8 ] || [ "$below" = 426 ] \
  || { echo "CHECK FAILED: a 1.4.8 launcher is not refused"; exit 1; }
ssh_ "systemctl is-active $lsp_unit $game_unit"
# game server load (the send queue, issue 35): CPU of the service and the kernel's UDP receive drops; run this again after ~10 minutes of play
ssh_ 'ps -o pcpu=,etime= -p "$(systemctl show -p MainPID --value '"$game_unit"')" | awk "{print \"game server CPU \" \$1 \" % over \" \$2}";
      awk "/^Udp:/{if(!h){split(\$0,k);h=1}else for(i=1;i<=NF;i++)if(k[i]==\"RcvbufErrors\")print \"udp RcvbufErrors since boot: \" \$i}" /proc/net/snmp'
if [ $clients_only = 1 ]; then echo "done: the clients of $tag are out; production requires launcher $min_launcher, shim $min_shim (services unchanged)."
else echo "done: production runs $tag and requires launcher $min_launcher, shim $min_shim."; fi
echo "Watch: RcvbufErrors should stay flat while lobbies are full. Fallback (one message per datagram): Environment=FH2MP_MAX_PACKET_BYTES=1 for fh2mp."
echo "Rollback of the requirement only: put the old values into $cfg (backup $cfg.bak-*); it is re-read at once."
