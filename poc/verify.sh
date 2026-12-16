#!/usr/bin/env bash
# Runs on a session sidecar started from a build-env snapshot, then times the
# repo's gate commands where factory would work.
#   MODE=clone    (default) work in the clone setup ran in: fetch, then a
#                 branch at origin/HEAD, as factory would with no worktrees.
#   MODE=worktree today's flow: fetch, then a worktree at origin/HEAD.
# usage: [MODE=clone|worktree] verify.sh OWNER/NAME 'cmd1' 'cmd2' ...
set -uo pipefail
repo=$1; shift
mode=${MODE:-clone}
clone=$HOME/.factory/headless/repos/$repo

t() { local s=$SECONDS; echo "--- $*"; bash -lc "$*"; local rc=$?; echo "--- rc=$rc in $((SECONDS-s))s: $*"; return $rc; }

echo "=== tools"; for b in go node pnpm uv sem claude; do printf '%s: ' $b; command -v $b || echo missing; done
claude --version
echo "=== secrets check"
ls -la ~/.git-credentials ~/.config/gh/hosts.yml ~/.npmrc 2>&1 | grep -v 'No such' || true
git -C "$clone" config --list | grep -iE 'token|extraheader|password' || echo "no credentials in clone config"
env | grep -iE '^(GITHUB_TOKEN|GH_TOKEN|NPM_TOKEN|ANTHROPIC_API_KEY)=' | sed 's/=.*/=<set>/' || echo "no secret env vars"
echo "=== clone state left by setup"
[ -d "$clone/.git" ] || { echo "NO CLONE at $clone"; exit 1; }
git -C "$clone" log -1 --format='%h %cr %s'
dirty=$(git -C "$clone" status --porcelain)
if [ -n "$dirty" ]; then echo "DIRTY clone after setup:"; echo "$dirty" | head -20; else echo "clean"; fi

echo "=== $mode flow"
if [ "$mode" = worktree ]; then
  dir=$HOME/.factory/headless/worktrees/poc-$(date +%s)
  t "git -C $clone fetch --quiet && git -C $clone worktree add --detach $dir origin/HEAD" || exit 1
else
  dir=$clone
  t "git -C $clone fetch --quiet && git -C $clone checkout --quiet -B poc-session origin/HEAD && git -C $clone log -1 --format='now at %h %s'" || exit 1
fi
fail=0
for c in "$@"; do t "cd $dir && $c" || fail=1; done
exit $fail
