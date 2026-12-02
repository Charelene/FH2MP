#!/usr/bin/env bash
# Production release orchestration against a temporary local Git remote (was an older local Python script until 2026-11-14; the same cases).
# GitHub, SSH, publication and deployment are stand-ins. No network or real service is used; the checks cover refusal boundaries and
# tag/commit selection.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
failed=0
pass=0
fail() { echo "FAIL $case: $*"; failed=1; }
ok() { pass=$((pass + 1)); }

# fixture: a repository with develop and main, a bare origin, and stand-ins for gh, ssh, publish.sh and release-prod.sh
setup() {
  base=$(mktemp -d); repo=$base/repo; bin=$base/bin; trace=$base/trace
  mkdir -p "$repo" "$bin"
  export PATH="$bin:$ORIG_PATH" TRACE=$trace FH2MP_CONFIRM_TAG=v1.1.0 FH2MP_RELEASE_KEY_FILE=$base/key
  unset BUILD_FAIL NO_MANIFEST CI_FAIL CI_COMMIT
  printf 'test fixture, not a signing key' > "$base/key"
  write shim/VERSION '1.1.0'
  write release/launcher.json '{
 "version": "2.1.0",
 "minLauncher": "2.1.0",
 "repo": "Charelene/Encore",
 "tag": "v2.1.0",
 "assets": {}
}'
  # the real publish.sh asks the release tool whether the pin is complete; a stand-in answers (native/ is not in the fixture)
  tool fh2mp-release 'echo "launcher pin ok (stand-in)"'
  export FH2MP_RELEASE_TOOL=$bin/fh2mp-release
  write release/notes/v1.1.0.md 'Release fixture'
  for n in ship.sh ship-hotfix.sh; do mkdir -p "$repo/release"; cp "$ROOT/release/$n" "$repo/release/$n"; chmod 755 "$repo/release/$n"; done
  mkdir -p "$repo/release"; cp "$ROOT/release/versions.sh" "$ROOT/release/reltool.sh" "$repo/release/"; chmod 755 "$repo/release/versions.sh"
  write release/publish.sh '#!/bin/sh
echo publish >> "$TRACE"'; chmod 755 "$repo/release/publish.sh"
  write release/release-prod.sh '#!/bin/sh
printf "deploy %s\n" "$*" >> "$TRACE"'; chmod 755 "$repo/release/release-prod.sh"
  tool gh 'case "$1 $2" in
  "pr list") echo 7;;
  "pr merge") git push -q origin HEAD:refs/heads/main;;
  "run list") echo 42;;
  "run watch") [ "${BUILD_FAIL:-0}" = 0 ];;
  "release view") [ "${NO_MANIFEST:-0}" = 1 ] || echo manifest.json;;
esac'
  tool ssh 'cat >/dev/null
echo ssh >> "$TRACE"'
  tool sleep 'exit 0'
  git_ init -q -b develop
  git_ config user.email fixture@example.invalid
  git_ config user.name 'Release fixture'
  git_ config core.autocrlf false
  git_ add .
  git_ commit -qm 'Reviewed fixture'
  git_ branch main
  git init -q --bare "$base/remote.git"
  git_ remote add origin "$base/remote.git"
  git_ push -q origin develop main
}
teardown() { rm -rf "$base"; }
write() { mkdir -p "$(dirname "$repo/$1")"; printf '%s\n' "$2" > "$repo/$1"; }
tool() { printf '#!/bin/sh\nset -e\n%s\n' "$2" > "$bin/$1"; chmod 755 "$bin/$1"; }
git_() { git -C "$repo" "$@"; }
traced() { [ -f "$trace" ] && cat "$trace"; }
# run_in <out var> <command...>: in the repository, output in $out, exit code in $rc (20 s at most)
run_in() { out=$(cd "$repo" && timeout 20 "$@" 2>"$base/stderr"); rc=$?; err=$(cat "$base/stderr"); }

ORIG_PATH=$PATH

# ---- release/ship.sh
run_ship() { local ex=--execute; [ "${1:-}" = plan ] && ex=; run_in bash release/ship.sh v1.1.0 deploy@example.invalid "$base/key" $ex; }

case="plan makes no changes even with unreviewed files"; setup
write scratch.txt 'not for release'; before=$(git_ status --porcelain)
run_ship plan
[ $rc = 0 ] || fail "exit $rc: $out $err"
[ "$(git_ status --porcelain)" = "$before" ] || fail "the tree changed"
[ ! -e "$trace" ] || fail "something ran: $(traced)"
[ -z "$(git_ tag --list)" ] || fail "tagged"
ok; teardown

case="execution refuses a dirty tree without staging"; setup
write scratch.txt 'not for release'
run_ship
[ $rc != 0 ] || fail "it went on"
[ ! -e "$trace" ] || fail "something ran: $(traced)"
[ -z "$(git_ diff --cached --name-only)" ] || fail "staged files"
[ -z "$(git_ tag --list)" ] || fail "tagged"
ok; teardown

case="a failed build cannot deploy or clear maintenance"; setup
BUILD_FAIL=1 run_ship
[ $rc != 0 ] || fail "it went on"
[ "$(traced)" = publish ] || fail "trace: $(traced)"
ok; teardown

case="a missing manifest cannot deploy"; setup
NO_MANIFEST=1 run_ship
[ $rc != 0 ] || fail "it went on"
[ "$(traced)" = publish ] || fail "trace: $(traced)"
ok; teardown

case="success tags the reviewed commit, then deploys both services"; setup
head=$(git_ rev-parse HEAD)
run_ship
[ $rc = 0 ] || fail "exit $rc: $out $err"
[ "$(git_ rev-parse 'v1.1.0^{commit}')" = "$head" ] || fail "the tag is not on the reviewed commit"
[ "$(git_ branch --show-current)" = develop ] || fail "not back on develop"
mapfile -t lines < "$trace"
[ "${lines[0]}" = publish ] || fail "first: ${lines[0]}"
[[ ${lines[1]} == *"deploy v1.1.0 deploy@example.invalid"* ]] || fail "second: ${lines[1]}"
[[ ${lines[1]} != *--skip-game* ]] || fail "the game server was skipped"
[ "${lines[2]}" = ssh ] || fail "third: ${lines[2]}"
ok; teardown

case="resuming deploys the tagged commit even after main advances"; setup
head=$(git_ rev-parse HEAD)
git_ tag -a v1.1.0 -m release
git_ push -q origin v1.1.0
git_ checkout -q main
write later.txt 'main advanced after the release'
git_ add later.txt
git_ commit -qm 'Advance main'
git_ push -q origin main
git_ checkout -q develop
tool gh 'case "$1 $2" in
  "run list") case "$*" in *"--commit $TAG_HEAD"*) echo 42;; esac;;
  "run watch") exit 0;;
  "release view") echo manifest.json;;
esac'
export TAG_HEAD=$head
run_ship
[ $rc = 0 ] || fail "exit $rc: $out $err"
[[ $(head -n1 "$trace") == deploy\ * ]] || fail "did not resume at deploy: $(traced)"
[ "$(git_ branch --show-current)" = develop ] || fail "not back on develop"
ok; teardown

# ---- release/publish.sh (the real one)
use_publisher() { cp "$ROOT/release/publish.sh" "$repo/release/publish.sh"; git_ add release/publish.sh; git_ commit -qm 'Use actual publisher'; }

case="the publisher refuses a dirty tree and keeps the existing index"; setup
use_publisher
write reviewed.txt 'staged intentionally'; git_ add reviewed.txt
write scratch.txt 'never stage automatically'
before=$(git_ diff --cached)
run_in bash release/publish.sh v1.1.0
[ $rc != 0 ] || fail "it went on"
[ "$(git_ diff --cached)" = "$before" ] || fail "the index changed"
[[ $(git_ status --porcelain) == *"?? scratch.txt"* ]] || fail "scratch.txt was staged"
ok; teardown

case="the publisher tags only a commit whose ci run passed"; setup
use_publisher
head=$(git_ rev-parse HEAD)
tool gh 'echo "gh $*" >> "$TRACE"
case "$1 $2" in
  "auth status") ;;
  "run list") case "$*" in *"--workflow ci.yml"*"--commit $CI_COMMIT"*) echo 42;; esac;;
  "run watch") [ "${CI_FAIL:-0}" = 0 ];;
  "secret set") cat >/dev/null;;
esac'
export CI_COMMIT=$head
CI_FAIL=1 run_in bash release/publish.sh v1.1.0
[ $rc != 0 ] || fail "a failed ci run went on"
[[ $out == *"checks failed"* ]] || fail "no 'checks failed': $out"
[[ $(traced) != *"secret set"* ]] || fail "the secret was set after failed checks"
[ -z "$(git_ tag --list)" ] || fail "tagged after failed checks"
: > "$trace"
run_in bash release/publish.sh v1.1.0
[ $rc = 0 ] || fail "exit $rc: $out $err"
[ "$(git_ rev-parse 'v1.1.0^{commit}')" = "$head" ] || fail "the tag is not on the checked commit"
t=$(traced); w=${t%%run watch*}; s=${t%%secret set*}
[ ${#w} -lt ${#s} ] || fail "the secret was set before the run was watched"
ok; teardown

# ---- release/ship-hotfix.sh from a hotfix/1.1 branch cut at the v1.1.0 release
setup_hotfix() {
  setup
  git_ checkout -q main
  git_ tag -a v1.1.0 -m release
  git_ checkout -q -b hotfix/1.1
  write shim/VERSION '1.1.1'
  write release/notes/v1.1.1.md 'Fixes the crash'
  git_ add .
  git_ commit -qm 'Shim fix'
  export FH2MP_CONFIRM_TAG=v1.1.1
}
run_hotfix() { local ex=--execute; if [ "${1:-}" = plan ]; then ex=; shift; fi; run_in bash release/ship-hotfix.sh v1.1.1 deploy@example.invalid "$base/key" "$@" $ex; }
deploy_line() { grep -m1 '^deploy ' "$trace"; }

case="the hotfix plan names what is rebuilt and changes nothing"; setup_hotfix
run_hotfix plan
[ $rc = 0 ] || fail "exit $rc: $out $err"
[[ $out == *"shim rebuilt as 1.1.1, launcher pinned at 2.1.0"* ]] || fail "plan: $out"
[ ! -e "$trace" ] || fail "something ran: $(traced)"
[[ $(git_ tag --list) != *v1.1.1* ]] || fail "tagged"
ok; teardown

case="a hotfix rolls out clients only and keeps the minimums"; setup_hotfix
head=$(git_ rev-parse HEAD)
run_hotfix
[ $rc = 0 ] || fail "exit $rc: $out $err"
[ "$(git_ rev-parse 'v1.1.1^{commit}')" = "$head" ] || fail "the tag is not on the reviewed commit"
[ "$(git_ branch --show-current)" = hotfix/1.1 ] || fail "not back on hotfix/1.1"
[ "$(head -n1 "$trace")" = publish ] || fail "first: $(head -n1 "$trace")"
l=$(deploy_line)
[[ $l == *"v1.1.1 deploy@example.invalid"* && $l == *--clients-only* && $l == *"--min-launcher keep --min-shim keep"* ]] || fail "deploy: $l"
ok; teardown

case="a hotfix can use the ignored helper when main predates the move"; setup_hotfix
printf '/ops/\n' >> "$repo/.git/info/exclude"
mkdir -p "$repo/ops"
cp "$repo/release/release-prod.sh" "$repo/ops/release-prod.sh"
git_ rm -q release/release-prod.sh
git_ commit -qm 'Simulate a pre-move release tree'
run_hotfix
[ $rc = 0 ] || fail "exit $rc: $out $err"
[[ $(deploy_line) == *"v1.1.1 deploy@example.invalid"* ]] || fail "deploy: $(traced)"
ok; teardown

case="--with-server deploys the services"; setup_hotfix
run_hotfix --with-server
[ $rc = 0 ] || fail "exit $rc: $out $err"
[[ $(deploy_line) != *--clients-only* ]] || fail "deploy: $(deploy_line)"
ok; teardown

case="requiring the shim raises both minimums to the release's own"; setup_hotfix
run_hotfix --require-shim
[ $rc = 0 ] || fail "exit $rc: $out $err"
[[ $(deploy_line) == *"--min-launcher component --min-shim component"* ]] || fail "deploy: $(deploy_line)"
ok; teardown

case="refused off the hotfix branch or without the release"; setup_hotfix
git_ checkout -q develop
run_hotfix
[ $rc != 0 ] || fail "ran off the branch"
[[ $out == *"run this from hotfix/1.1"* ]] || fail "no reason: $out"
git_ checkout -q hotfix/1.1
git_ tag -d v1.1.0 >/dev/null
run_hotfix
[ $rc != 0 ] || fail "ran without the release tag"
[[ $out == *"no release of the 1.1 line"* ]] || fail "no reason: $out"
[ ! -e "$trace" ] || fail "something ran: $(traced)"
ok; teardown

case="refused when the versions do not make a hotfix"; setup_hotfix
write shim/VERSION '1.2.1'; git_ commit -qam 'Wrong line'
run_hotfix
[ $rc != 0 ] || fail "it went on"
[[ $err == *"not of the 1.1.1 line"* ]] || fail "no reason: $err"
[ ! -e "$trace" ] || fail "something ran: $(traced)"
ok; teardown

case="release-prod rejects an unknown minimum mode before anything"; setup_hotfix
cp "$ROOT/release/release-prod.sh" "$repo/release/release-prod.sh"
run_in bash release/release-prod.sh v1.1.1 deploy@example.invalid "$base/key" --yes-prod --min-shim lower
[ $rc = 2 ] || fail "exit $rc"
[[ $out == *"takes component, keep or a version"* ]] || fail "no reason: $out"
[ ! -e "$trace" ] || fail "something ran: $(traced)"
ok; teardown

# ---- release/ship-release.sh: the saved target
case="the saved target supports a plan without arguments and an explicit execution"
w=$(mktemp -d); mkdir -p "$w/release"
cp "$ROOT/release/ship-release.sh" "$w/release/ship-release.sh"
printf 'FH2MP_DEPLOY_HOST=deploy@example.invalid\nFH2MP_DEPLOY_KEY=/test/key with spaces\n' > "$w/release/operator.local.env"
printf '#!/bin/sh\nprintf "<%%s>\\n" "$@"\n' > "$w/release/ship.sh"; chmod 755 "$w/release/ship.sh"
for args in "" --execute; do
  got=$(env -u FH2MP_DEPLOY_HOST -u FH2MP_DEPLOY_KEY PATH="$ORIG_PATH" bash "$w/release/ship-release.sh" v1.1.1 $args 2>"$w/err"); r=$?
  want=$'<v1.1.1>\n<deploy@example.invalid>\n</test/key with spaces>'; [ -n "$args" ] && want+=$'\n<--execute>'
  [ $r = 0 ] || fail "exit $r: $(cat "$w/err")"
  [ "$got" = "$want" ] || fail "arguments: $got"
done
rm "$w/release/operator.local.env"
env -u FH2MP_DEPLOY_HOST -u FH2MP_DEPLOY_KEY PATH="$ORIG_PATH" bash "$w/release/ship-release.sh" v1.1.1 >/dev/null 2>"$w/err"; r=$?
[ $r = 2 ] || fail "missing target: exit $r"
grep -q 'Usage:' "$w/err" || fail "no usage: $(cat "$w/err")"
! grep -q 'parameter null or not set' "$w/err" || fail "a bare shell error: $(cat "$w/err")"
ok; rm -rf "$w"

[ $failed = 0 ] && echo "release flow: all $pass cases pass"
exit $failed
