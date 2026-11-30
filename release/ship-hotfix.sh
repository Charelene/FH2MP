#!/usr/bin/env bash
# A hotfix from its hotfix/X.Y branch to players, without the unreleased work on develop.
#   1. Push the branch; release/publish.sh waits until its ci.yml run passes.
#   2. Merge it into main through a pull request, tag main, and wait for the release build. The shim is rebuilt when shim/VERSION equals the
#      tag, else carried from its release (release/versions.sh); the launcher is always the one release/launcher.json pins (Encore, from 1.5.0).
#   3. Roll it out with release/release-prod.sh --clients-only: no restart, nobody is disconnected. With --with-server it does the full LSP and
#      game server deploy instead.
#   4. Open a pull request main -> develop to bring the fix back. It is not merged here.
#
#   release/ship-hotfix.sh v1.1.6 <user@host> <ssh-key> [--with-server] [--require-launcher] [--require-shim]              # plan only
#   release/ship-hotfix.sh v1.1.6 <user@host> <ssh-key> [...] --execute                                                    # asks for the tag once
#
# Starting a hotfix: git switch -c hotfix/1.5 v1.5.0 (or the branch already there), cherry-pick the fix, then set shim/VERSION to the new tag
# for a shim fix, or move the Encore pin in release/launcher.json (version, tag, files with their SHA-256 and sizes) for a launcher update
# (shim/VERSION stays, the shim is carried). Setting shim/VERSION back to an earlier release's version withdraws a shim hotfix. Write
# release/notes/<tag>.md and commit.
#
# Minimum versions stay as they are, so a hotfix turns nobody away, unless --require-launcher / --require-shim. --require-shim also
# requires the launcher of this release (Encore installs whatever shim the newest signed manifest names; a 1.4.x launcher never installs a
# shim of another line).
# Commit reviewed files before execution. This script never stages or commits.
set -euo pipefail
cd "$(dirname "$0")/.."
# The release signing key path from the operator file, as ship-release.sh reads it (release/publish.sh otherwise looks in ~/.config only;
# v1.3.1's first run stopped there on Windows).
envfile=release/operator.local.env
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) [ -f release/operator.windows.env ] && envfile=release/operator.windows.env;; esac
if [ -z "${FH2MP_RELEASE_KEY_FILE:-}" ] && [ -f "$envfile" ]; then
  keyfile=$(sed -n 's/^FH2MP_RELEASE_KEY_FILE=//p' "$envfile" | tr -d '\r' | head -n 1)
  [ -z "$keyfile" ] || export FH2MP_RELEASE_KEY_FILE="$keyfile"
fi
tag=${1:?usage: release/ship-hotfix.sh v1.1.6 user@host ssh-key [--with-server] [--require-launcher] [--require-shim] [--execute]}
host=${2:?user@host}; key=${3:?ssh key}; shift 3
execute=0; with_server=0; req_launcher=0; req_shim=0
while [ $# -gt 0 ]; do
  case $1 in
    --execute) execute=1;; --with-server) with_server=1;; --require-launcher) req_launcher=1;; --require-shim) req_shim=1; req_launcher=1;;
    *) echo "unknown option: $1"; exit 2;;
  esac
  shift
done
[[ "$tag" =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || { echo 'Use a stable patch tag such as v1.1.6.'; exit 2; }
[ "${BASH_REMATCH[3]}" != 0 ] || { echo "$tag is the first of its line: that is a full release (release/ship.sh)."; exit 2; }
line="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}"
branch="hotfix/$line"
[[ "$host" =~ ^[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+$ ]] || { echo 'Expected user@host.'; exit 2; }
plan=$(release/versions.sh --tag "$tag") || exit 1
shim=$(sed -n 's/^shim=//p' <<<"$plan"); app=$(sed -n 's/^launcher=//p' <<<"$plan"); kind=$(sed -n 's/^kind=//p' <<<"$plan")
build_shim=$(sed -n 's/^build_shim=//p' <<<"$plan"); build_launcher=$(sed -n 's/^build_launcher=//p' <<<"$plan")
[ "$(git rev-parse --abbrev-ref HEAD)" = "$branch" ] || { echo "run this from $branch (git switch -c $branch v$line.0, or the release tag it fixes)"; exit 1; }
[ -s "release/notes/$tag.md" ] || { echo "Missing release/notes/$tag.md (a few lines on what it fixes)"; exit 1; }
git rev-parse -q --verify "refs/tags/$tag" >/dev/null && { echo "tag $tag already exists"; exit 1; }
base=$(git tag -l "v$line.*" | { grep -E "^v$line\.[0-9]+$" || true; } | sort -t. -k3,3n | tail -n 1)
[ -n "$base" ] || { echo "no release of the $line line is tagged here: a hotfix starts from one"; exit 1; }
git merge-base --is-ancestor "$base" HEAD || { echo "$branch does not contain $base: start it from the newest release of the line"; exit 1; }
[ "$(printf '%s\n%s\n' "${base#v}" "${tag#v}" | sort -t. -k3,3n | tail -n 1)" = "${tag#v}" ] && [ "$base" != "$tag" ] \
  || { echo "$tag is not newer than $base"; exit 1; }

what() { [ "$1" = true ] && echo "rebuilt as $2" || echo "carried at $2"; }
echo "Hotfix $tag ($kind) from $branch (base $base) -> $host"
echo "  shim $(what "$build_shim" "$shim"), launcher pinned at $app (release/launcher.json)"
echo "1. Push $branch; wait for its ci.yml run."
echo "2. Merge $branch into main through a matching-head PR; tag main; wait for the release build and the manifest."
if [ $with_server = 1 ]; then
  echo '3. Deploy the Go LSP + game server (release/release-prod.sh --go): the game-server restart disconnects active players.'
else
  echo '3. Clients only (release/release-prod.sh --clients-only): manifest checks and minimum versions, no restart.'
fi
echo "   minLauncher: $([ $req_launcher = 1 ] && echo "raised to $app" || echo kept); minShim: $([ $req_shim = 1 ] && echo "raised to $shim" || echo kept)"
echo "4. Open a PR main -> develop with the fix (not merged here; version files may conflict: develop keeps its own)."
if [ "$execute" = 0 ]; then
  echo 'Plan only: no Git, GitHub or server changes were made. Rerun with --execute.'
  exit 0
fi
[ -z "$(git status --porcelain)" ] || { echo 'Commit reviewed files first; nothing was staged.'; exit 1; }
[ -f "$key" ] || { echo 'SSH key file not found.'; exit 1; }
head=$(git rev-parse HEAD)
answer=${FH2MP_CONFIRM_TAG:-}
[ -n "$answer" ] || read -r -p "Type $tag to publish the hotfix: " answer
[ "$answer" = "$tag" ] || { echo cancelled; exit 1; }
export FH2MP_CONFIRM_TAG="$tag"

FH2MP_PUBLISH_NO_TAG=1 FH2MP_PUBLISH_HOTFIX=1 release/publish.sh "$tag"

echo "== merging $branch into main"
pr=$(gh pr list --head "$branch" --base main --state open --json number -q '.[0].number')
if [ -z "$pr" ]; then
  gh pr create --base main --head "$branch" --title "Hotfix $tag" --body-file "release/notes/$tag.md" >/dev/null
  pr=$(gh pr list --head "$branch" --base main --state open --json number -q '.[0].number')
fi
gh pr merge "$pr" --merge --match-head-commit "$head"
git fetch -q origin
git merge-base --is-ancestor "$head" origin/main || { echo "The reviewed $branch commit is absent from origin/main; not tagging."; exit 1; }
git checkout -q main
git merge -q --ff-only origin/main
git tag -a "$tag" -m "FH2MP $tag ($kind)"
git push origin "$tag"

echo "== waiting for the release build of $tag"
id=""
for _ in $(seq 60); do
  id=$(gh run list --workflow release.yml --branch "$tag" --event push --commit "$(git rev-parse HEAD)" --limit 1 --json databaseId -q '.[0].databaseId' 2>/dev/null || true)
  [ -n "$id" ] && break
  sleep 5
done
[ -n "$id" ] || { echo "no release build found for $tag: nothing was deployed"; git checkout -q "$branch"; exit 1; }
gh run watch "$id" --exit-status >/dev/null || { echo "the release build failed (gh run view $id): nothing was deployed"; git checkout -q "$branch"; exit 1; }
ready=0
for _ in $(seq 30); do
  if gh release view "$tag" --json assets -q '.assets[].name' 2>/dev/null | grep -qx manifest.json; then ready=1; break; fi
  sleep 10
done
[ "$ready" = 1 ] || { echo "No published manifest; nothing was deployed. Resume with release/release-prod.sh $tag ... after checking the release."; git checkout -q "$branch"; exit 1; }

prod=(--min-launcher "$([ $req_launcher = 1 ] && echo component || echo keep)" --min-shim "$([ $req_shim = 1 ] && echo component || echo keep)")
[ $with_server = 1 ] || prod+=(--clients-only)
# Older release commits may still use the ignored local helper during cutover.
deploy_script=release/release-prod.sh
[ -x "$deploy_script" ] || deploy_script=ops/release-prod.sh
FH2MP_CONFIRM_TAG="$tag" "$deploy_script" "$tag" "$host" "$key" --yes-prod --go "${prod[@]}"   # --go: the Go units; the Python path would stop them (Conflicts=)

echo "== bringing the fix back to develop"
back=$(gh pr list --head main --base develop --state open --json number -q '.[0].number')
if [ -z "$back" ]; then
  gh pr create --base develop --head main --title "Hotfix $tag back into develop" --body-file "release/notes/$tag.md" >/dev/null
  back=$(gh pr list --head main --base develop --state open --json number -q '.[0].number')
fi
git checkout -q "$branch"
git merge -q --ff-only origin/main 2>/dev/null || true
echo "done: $tag is published and rolled out ($([ $with_server = 1 ] && echo 'servers deployed' || echo 'clients only')); back on $branch."
echo "Merge PR #$back (main -> develop) after resolving the version files: develop keeps its own versions."
