#!/usr/bin/env bash
# Run: bash scripts/test-deploy-token.sh
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# Exercise only environment setup, never installation or deployment.
sed -n '/^set_env() {/,/^if ((IP_MODE)); then/{ /^if ((IP_MODE)); then/d; p; }' "$root/deploy.sh" > "$tmp/setup.sh"
if [[ $(uname -s) == Darwin ]]; then
  sed() {
    if [[ $1 == -i ]]; then shift; command sed -i '' "$@"; else command sed "$@"; fi
  }
fi
cd "$tmp"
for value in missing '' '""' "''" '   ' ' # unset'; do
  if [[ $value == missing ]]; then : > .env; else printf 'ARTEX_RUNNER_TOKEN=%s\n' "$value" > .env; fi
  printf 'POSTGRES_PASSWORD=keep-me\n' >> .env
  source ./setup.sh
  grep -Eq '^ARTEX_RUNNER_TOKEN=[0-9a-f]{64}$' .env
  grep -qx 'POSTGRES_PASSWORD=keep-me' .env
  before=$(cat .env)
  source ./setup.sh
  [[ $(cat .env) == "$before" ]]
done
printf 'ARTEX_RUNNER_TOKEN=existing-secret\n' > .env
source ./setup.sh
grep -qx 'ARTEX_RUNNER_TOKEN=existing-secret' .env
echo 'deploy token checks passed'
sed -n '/^print_setup_token() {/,/^}/p' "$root/deploy.sh" > setup-output.sh
source ./setup-output.sh
token=$(printf '%064d' 1)
output=$(printf 'artex | [auth] Setup token for the /setup page: %s\n' "$token" | print_setup_token)
[[ $output == *"Setup token: $token"* && $output == *'Keep it private.'* ]]
output=$(printf 'no token\n' | print_setup_token)
[[ $output == *'No new setup token found.'* ]]
echo 'setup token output checks passed'
grep -q 'compose --profile build-only build artex-worker artex-egress-proxy' "$root/deploy.sh"
echo 'profile image build check passed'
# artex-worker is FROM artex:local; --pull would make buildx resolve it against
# the registry instead of the daemon store.
grep -q 'BUILDX_BUILDER=default' "$root/deploy.sh"
grep -q 'docker image inspect artex:local' "$root/deploy.sh"
echo 'local base image build check passed'
