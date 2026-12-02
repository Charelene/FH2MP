#!/usr/bin/env bash
# One command from a reviewed develop commit to production: push develop (release/publish.sh: checks and tests), merge it into
# main through a pull request (as every release so far), tag main, wait for the GitHub Actions build of the tag, roll it out
# (release/release-prod.sh: LSP + game server, minimum versions), then lift the maintenance message and go back to develop. It never re-rolls
# the Rivals events. Stops at the first failure; nothing is deployed when the build fails.
#   release/ship.sh v1.1.0 <user@host> <ssh-key>             # local plan only
#   release/ship.sh v1.1.0 <user@host> <ssh-key> --execute   # asks for the tag once
#   The servers are the Go LSP and game server (v1.2.0 on); --go is accepted and changes nothing (the Python deploy path went with the Python servers, 2026-11-07).
# Commit reviewed files before execution. This script never stages or commits.
set -euo pipefail
cd "$(dirname "$0")/.."
tag=${1:?usage: release/ship.sh v1.1.0 user@host ssh-key [--execute]}; host=${2:?user@host}; key=${3:?ssh key}; shift 3
execute=0; go=1
while [ $# -gt 0 ]; do
  case $1 in --execute) execute=1;; --go) go=1;; *) echo "unknown option: $1"; exit 2;; esac
  shift
done
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Use a stable release tag such as v1.1.0.'; exit 2; }
[[ "$host" =~ ^[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+$ ]] || { echo 'Expected user@host.'; exit 2; }
ver=${tag#v}
plan=$(release/versions.sh --tag "$tag" --full) || exit 1
[ -s "release/notes/$tag.md" ] || { echo "Missing release/notes/$tag.md"; exit 1; }
echo "Full production release: $tag -> $host"
echo '1. Check a clean, committed develop tree (its ci.yml run: server, release tool and shim checks).'
echo '2. Push that commit; merge develop into main through a matching-head PR.'
echo '3. Tag main; wait for the exact tag/commit release workflow to succeed.'
echo "4. Verify the signed manifest, the shim zip and the launcher files release/launcher.json pins (Encore $(sed -n 's/^launcher=//p' <<<"$plan"))."
echo '5. Back up the database; build the Go servers from the tag, install them and restart the Go LSP, then the Go game server.'
echo "6. Require launcher $(sed -n 's/^launcher=//p' <<<"$plan") and shim $ver, verify health and version gates, clear maintenance."
echo 'The game-server restart disconnects active players.'
if [ "$execute" = 0 ]; then
  echo 'Plan only: no Git, GitHub or server changes were made.'
  echo 'Review and commit the release files, then rerun with --execute.'
  exit 0
fi
[ -z "$(git status --porcelain)" ] || { echo 'Commit reviewed release files first; nothing was staged.'; exit 1; }
[ -f "$key" ] || { echo 'SSH key file not found.'; exit 1; }
[ "$(git rev-parse --abbrev-ref HEAD)" = develop ] || { echo "run this from the develop branch"; exit 1; }
release_develop_head=$(git rev-parse HEAD)
resume=0
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
  git fetch -q origin
  if [ "$(git ls-remote origin "refs/tags/$tag^{}" | cut -f1)" = "$(git rev-parse "$tag^{commit}")" ] && git merge-base --is-ancestor "$release_develop_head" "$tag^{commit}"; then
    resume=1; echo "tag $tag is already pushed on a commit that contains this develop head: resuming at the release build"
  else echo "tag $tag already exists"; exit 1; fi
fi
answer=${FH2MP_CONFIRM_TAG:-}
[ -n "$answer" ] || read -r -p "Type $tag to publish all clients and deploy production: " answer
[ "$answer" = "$tag" ] || { echo cancelled; exit 1; }
export FH2MP_CONFIRM_TAG="$tag"

if [ $resume = 0 ]; then
FH2MP_PUBLISH_NO_TAG=1 release/publish.sh "$tag"

echo "== merging develop into main"
git fetch -q origin
if git merge-base --is-ancestor "$release_develop_head" origin/main; then
  echo "develop is already merged into main (an earlier run merged the pull request): continuing with the tag"
else
pr=$(gh pr list --head develop --base main --state open --json number -q '.[0].number')
if [ -z "$pr" ]; then
  notes="release/notes/$tag.md"
  gh pr create --base main --head develop --title "Release $tag" --body-file "$notes" >/dev/null
  pr=$(gh pr list --head develop --base main --state open --json number -q '.[0].number')
fi
gh pr merge "$pr" --merge --match-head-commit "$release_develop_head"
fi
git fetch -q origin
git merge-base --is-ancestor "$release_develop_head" origin/main || { echo 'The reviewed develop commit is absent from origin/main; not tagging.'; exit 1; }
git checkout -q -B main origin/main
git tag -a "$tag" -m "FH2MP $tag"
git push origin "$tag"
else
  git checkout -q --detach "$tag^{commit}"
fi

echo "== waiting for the release build of $tag"
id=""
for _ in $(seq 60); do
  id=$(gh run list --workflow release.yml --branch "$tag" --event push --commit "$(git rev-parse HEAD)" --limit 1 --json databaseId -q '.[0].databaseId' 2>/dev/null || true)
  [ -n "$id" ] && break
  sleep 5
done
[ -n "$id" ] || { echo "no release build found for $tag: nothing was deployed"; exit 1; }
gh run watch "$id" --exit-status >/dev/null || { echo "the release build failed (gh run view $id): nothing was deployed"; exit 1; }
ready=0
for _ in $(seq 30); do
  if gh release view "$tag" --json assets -q '.assets[].name' 2>/dev/null | grep -qx manifest.json; then ready=1; break; fi
  sleep 10
done
[ "$ready" = 1 ] || { echo 'No published manifest found; nothing was deployed. Resume with release/release-prod.sh after checking the release.'; exit 1; }

# Older release commits may still use the ignored local helper during cutover.
deploy_script=release/release-prod.sh
[ -x "$deploy_script" ] || deploy_script=ops/release-prod.sh
FH2MP_CONFIRM_TAG="$tag" "$deploy_script" "$tag" "$host" "$key" --yes-prod --go

echo "== lifting the maintenance message"
ssh -i "$key" "$host" 'sudo -n bash -s' <<'REMOTE'
set -euo pipefail
release_ops_token=$(systemctl show fh2mp-lsp-go -p Environment --value | tr ' ' '\n' | sed -n 's/^FH2MP_OPS_TOKEN=//p')
[ -n "$release_ops_token" ] || { echo 'operator token unavailable; maintenance was not cleared'; exit 1; }
printf 'header = "Authorization: Bearer %s"\n' "$release_ops_token" | curl --config - -fsS -o /dev/null -X PUT \
  -H 'Content-Type: application/json' --data '{"maintenance":""}' http://127.0.0.1:5080/ops/v1/config
curl -fsS http://127.0.0.1:5080/v1/launcher/config | jq -e '.maintenance == ""' >/dev/null || { echo 'maintenance is still active'; exit 1; }
echo 'maintenance cleared'
REMOTE
git checkout -q develop
echo "done: $tag clients are published and both production services deployed (back on develop)."
echo 'Previous binaries: /opt/fh2mp/go/*.prev; config backups: /etc/fh2mp/prod-launcher.json.bak-*.'
echo 'Rollback: put the .prev binaries back, restart fh2mp-lsp-go and fh2mp-go, and restore the minimum-version config/ops overlay.'
echo 'Database migrations need a separate verified database backup; code rollback does not undo them.'
