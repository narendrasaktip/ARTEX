#!/usr/bin/env bash
# Checks the checkout step of deploy.sh: origin switch, fast-forward, refusal.
# Run: bash scripts/test-deploy-checkout.sh
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
sed -n '/^if \[\[ -e "\$APP_DIR\/.git" \]\]; then$/,/^fi$/p' "$root/deploy.sh" > "$tmp/step.sh"
grep -q 'merge --ff-only' "$tmp/step.sh"

git init -q --bare "$tmp/upstream.git"
git -C "$tmp/upstream.git" symbolic-ref HEAD refs/heads/main
git clone -q "$tmp/upstream.git" "$tmp/src"
git -C "$tmp/src" -c user.email=t@t -c user.name=t commit -q --allow-empty -m one
git -C "$tmp/src" push -q origin HEAD:main
git -C "$tmp/src" -c user.email=t@t -c user.name=t commit -q --allow-empty -m two
git -C "$tmp/src" push -q origin HEAD:main
tip=$(git -C "$tmp/src" rev-parse HEAD)

clone="$tmp/clone"
git clone -q "$tmp/upstream.git" "$clone"
git -C "$clone" remote set-url origin "$tmp/other.git"
git init -q --bare "$tmp/other.git"

APP_DIR=$clone REPO_URL=$tmp/upstream.git bash -c "set -euo pipefail; $(cat "$tmp/step.sh")"

[[ $(git -C "$clone" remote get-url origin) == "$tmp/upstream.git" ]]
[[ $(git -C "$clone" rev-parse HEAD) == "$tip" ]]
echo 'checkout update checks passed'

# A divergent local commit must stop the deploy instead of overwriting it.
git -C "$clone" -c user.email=t@t -c user.name=t commit -q --allow-empty -m local
local=$(git -C "$clone" rev-parse HEAD)
git -C "$tmp/src" -c user.email=t@t -c user.name=t commit -q --allow-empty -m three
git -C "$tmp/src" push -q origin HEAD:main
if APP_DIR=$clone REPO_URL=$tmp/upstream.git bash -c "set -euo pipefail; $(cat "$tmp/step.sh")" 2>/dev/null; then
  echo 'diverged checkout should have failed' >&2
  exit 1
fi
[[ $(git -C "$clone" rev-parse HEAD) == "$local" ]] || { echo 'local commit lost' >&2; exit 1; }
echo 'diverged checkout checks passed'

# A dirty tracked file must be set aside and restored, not block the update.
git -C "$clone" reset -q --hard origin/main
git -C "$tmp/src" -c user.email=t@t -c user.name=t commit -q --allow-empty -m four
git -C "$tmp/src" push -q origin HEAD:main
tip=$(git -C "$tmp/src" rev-parse HEAD)
echo local-edit >> "$clone/deploy.sh"
APP_DIR=$clone REPO_URL=$tmp/upstream.git bash -c "set -euo pipefail; $(cat "$tmp/step.sh")" >/dev/null
[[ $(git -C "$clone" rev-parse HEAD) == "$tip" ]]
grep -qx 'local-edit' "$clone/deploy.sh"
echo 'dirty checkout checks passed'

# The scope approval SQL must promote unapproved rows and allow an opt-out.
sed -n '/^approve_task_scope() {$/,/^}$/p' "$root/deploy.sh" > "$tmp/scope.sh"
grep -q 'approved_by_operator = TRUE' "$tmp/scope.sh"
grep -q 'APPROVE_TASK_SCOPE' "$tmp/scope.sh"
grep -q 'artex-egress-' "$tmp/scope.sh"
echo 'scope approval checks passed'
