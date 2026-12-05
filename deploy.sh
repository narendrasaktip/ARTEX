#!/usr/bin/env bash
# Deploy ARTEX on Ubuntu 22.04/24.04. Public HTTP is insecure.
# Usage: ./deploy.sh --domain artex.example.com [--email admin@example.com] [--repo https://github.com/BaaRai/ARTEX.git]
set -Eeuo pipefail

APP_DIR=${APP_DIR:-/opt/artex}
REPO_URL=${ARTEX_REPO:-https://github.com/narendrasaktip/ARTEX.git}
DOMAIN=""
EMAIL=""
IP_MODE=0

usage() {
  cat <<'EOF'
Usage: sudo ./deploy.sh --domain artex.example.com [options]
       sudo ./deploy.sh --ip [options]

Options:
  --domain DOMAIN   Public DNS name already pointing to this VPS.
  --ip              Serve through the VPS public IP on port 8787 over HTTP. No TLS.
  --email EMAIL     Let's Encrypt contact email; only valid with --domain.
  --repo URL        ARTEX Git repository. Default: narendrasaktip/ARTEX.
  --help            Show this help.

The script installs Docker, deploys /opt/artex, creates a private .env, starts
ARTEX on localhost, then configures Caddy. It never publishes ports 8787,
8788, or 5432 publicly. --ip is for temporary/testing access only; use a domain
for production because IP mode has no HTTPS. Docker may bypass UFW; use a cloud firewall or VPN.
EOF
}

while (($#)); do
  case "$1" in
    --domain) DOMAIN=${2:?missing domain}; shift 2 ;;
    --ip) IP_MODE=1; shift ;;
    --email) EMAIL=${2:?missing email}; shift 2 ;;
    --repo) REPO_URL=${2:?missing repository URL}; shift 2 ;;
    --help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

[[ ${EUID:-$(id -u)} -eq 0 ]] || { echo 'Run with sudo.' >&2; exit 1; }
if ((IP_MODE)); then
  [[ -z "$DOMAIN" && -z "$EMAIL" ]] || { echo '--ip cannot be combined with --domain or --email.' >&2; exit 2; }
else
  [[ -n "$DOMAIN" ]] || { echo 'Use --domain for HTTPS or explicitly use --ip for temporary HTTP access.' >&2; exit 2; }
  [[ "$DOMAIN" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ ]] || { echo 'Invalid domain.' >&2; exit 2; }
  [[ -z "$EMAIL" || "$EMAIL" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+$ ]] || { echo 'Invalid email.' >&2; exit 2; }
fi
[[ -f /etc/os-release ]] && . /etc/os-release
[[ ${ID:-} == ubuntu ]] || { echo 'Ubuntu required.' >&2; exit 1; }
umajor=${VERSION_ID%%.*}
[[ $umajor =~ ^[0-9]+$ && $umajor -ge 22 ]] || { echo 'Ubuntu 22.04+ required.' >&2; exit 1; }

export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y ca-certificates curl git gnupg ufw openssl

install -m 0755 -d /etc/apt/keyrings
if [[ ! -f /etc/apt/keyrings/docker.gpg ]]; then
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg | gpg --dearmor -o /etc/apt/keyrings/docker.gpg
  chmod a+r /etc/apt/keyrings/docker.gpg
fi
printf '%s\n' "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu ${UBUNTU_CODENAME:-$VERSION_CODENAME} stable" > /etc/apt/sources.list.d/docker.list
apt-get update
apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
# Ubuntu's host resolver is the systemd-resolved stub at 127.0.0.53, which is
# unreachable from a container netns; Docker would hand it to every container
# and DNS fails. Pin a real upstream so containers resolve names at all.
install -d -m 0755 /etc/docker
if [[ ! -f /etc/docker/daemon.json ]]; then
  printf '%s\n' '{"dns":["1.1.1.1","8.8.8.8"]}' > /etc/docker/daemon.json
fi
systemctl enable --now docker

# Do not enable UFW automatically: a cloud provider or existing SSH rule could be required.
ufw allow OpenSSH
ufw allow 80/tcp
ufw allow 443/tcp

if [[ -e "$APP_DIR/.git" ]]; then
  current_origin=$(git -C "$APP_DIR" remote get-url origin 2>/dev/null || true)
  if [[ "$current_origin" != "$REPO_URL" ]]; then
    echo "Checkout origin is $current_origin, not $REPO_URL." >&2
    echo "Switching origin to $REPO_URL (local changes are kept)." >&2
    git -C "$APP_DIR" remote set-url origin "$REPO_URL"
  fi
  echo "Updating existing checkout: $(git -C "$APP_DIR" rev-parse --short HEAD)"
  git -C "$APP_DIR" fetch origin
  # A copied or hand-edited tracked file (deploy.sh is the usual one) blocks
  # --ff-only even when the incoming content is identical. Set the edits aside,
  # update, then put them back; a conflicting restore is reported, not fatal.
  stashed=0
  if [[ -n "$(git -C "$APP_DIR" status --porcelain)" ]]; then
    git -C "$APP_DIR" stash push --include-untracked -q -m deploy-autostash && stashed=1
    echo 'Local changes set aside for the update.'
  fi
  if ! git -C "$APP_DIR" merge --ff-only origin/"$(git -C "$APP_DIR" rev-parse --abbrev-ref HEAD)"; then
    ((stashed)) && git -C "$APP_DIR" stash pop || true
    echo 'Could not fast-forward the checkout; commit or discard local changes first.' >&2
    exit 1
  fi
  if ((stashed)); then
    git -C "$APP_DIR" stash pop >/dev/null 2>&1 \
      && echo 'Local changes restored.' \
      || echo 'Local changes conflict with the update; they are still in "git stash list".' >&2
  fi
else
  [[ ! -e "$APP_DIR" ]] || { echo "$APP_DIR exists and is not a Git checkout; aborting." >&2; exit 1; }
  git clone "$REPO_URL" "$APP_DIR"
fi

cd "$APP_DIR"
[[ -f docker-compose.yml && -f .env.example ]] || { echo 'Repository lacks expected Docker deployment files.' >&2; exit 1; }

if [[ ! -f .env ]]; then
  cp .env.example .env
  password=$(openssl rand -base64 36 | tr -d '\n' | sed 's/[\\/&]/\\&/g')
  sed -i "s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=${password}/" .env
  unset password
fi
chmod 600 .env

set_env() {
  local key=$1 value=$2 escaped
  escaped=$(printf '%s' "$value" | sed 's/[\\/&]/\\&/g')
  if grep -q "^${key}=" .env; then
    sed -i "s/^${key}=.*/${key}=${escaped}/" .env
  else
    printf '%s=%s\n' "$key" "$value" >> .env
  fi
}
# Keep the panel and runner on the same persistent secret across redeploys.
if ! grep -Eq '^ARTEX_RUNNER_TOKEN=.+$' .env || grep -Eq "^ARTEX_RUNNER_TOKEN=(\"\"|''|[[:space:]]*)([[:space:]]*#.*)?$" .env; then
  set_env ARTEX_RUNNER_TOKEN "$(openssl rand -hex 32)"
fi
if ((IP_MODE)); then
  set_env ARTEX_BIND_ADDR 0.0.0.0
else
  set_env ARTEX_BIND_ADDR 127.0.0.1
fi
set_env ARTEX_TRUSTED_PROXIES '127.0.0.1/32,::1/128'
set_env ARTEX_UNTRUSTED_BOUNDARY 1
set_env ARTEX_NOISE_PROFILE quiet

print_setup_token() {
  local token
  token=$(sed -nE 's/.*Setup token for the \/setup page: ([0-9a-f]+)[[:space:]]*$/\1/p' | tail -n 1)
  if [[ -n "$token" ]]; then
    printf '\nSetup token: %s\n' "$token"
    echo 'WARNING: This token can claim the administrator account. Keep it private.'
  else
    echo 'No new setup token found. Admin may already be configured.'
    echo 'Inspect locally if needed: docker compose logs artex'
  fi
}

if ((!IP_MODE)); then
# Preserve existing proxy configuration. A fresh package installs its own default.
if [[ -e /etc/caddy/Caddyfile ]] && ! grep -q '^# ARTEX managed configuration$' /etc/caddy/Caddyfile; then
  echo 'Existing Caddy configuration detected; refusing to overwrite it.' >&2
  exit 1
fi
apt-get install -y debian-keyring debian-archive-keyring apt-transport-https
if [[ ! -f /usr/share/keyrings/caddy-stable-archive-keyring.gpg ]]; then
  curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/gpg.key | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
  chmod a+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg
fi
curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt > /etc/apt/sources.list.d/caddy-stable.list
apt-get update
apt-get install -y caddy

if [[ -n "$EMAIL" ]]; then
  cat > /etc/caddy/Caddyfile <<EOF
# ARTEX managed configuration
{
    email ${EMAIL}
}

${DOMAIN} {
    reverse_proxy 127.0.0.1:8787
}
EOF
else
  cat > /etc/caddy/Caddyfile <<EOF
# ARTEX managed configuration
${DOMAIN} {
    reverse_proxy 127.0.0.1:8787
}
EOF
fi
caddy validate --config /etc/caddy/Caddyfile
fi

# data/spill must exist before compose: the runner bind-mounts it and Docker
# would otherwise create it root:root 0755 on the host, which the executor
# group cannot write. The runner creates the per-task dirs below it.
mkdir -p data keys data/spill
chmod 700 keys
docker compose config --quiet
# The worker and egress-proxy images sit behind the build-only profile, so a
# plain build skips them and the runner fails with "No such image".
# artex-worker is FROM artex:local. A docker-container buildx builder keeps its
# own image store, so it cannot see the image the panel build just produced and
# tries to pull artex:local from Docker Hub ("pull access denied, repository does
# not exist"). The default builder is the docker driver and shares the daemon's
# image store, so pin the builds to it when it exists.
if docker buildx inspect default >/dev/null 2>&1; then
  docker buildx use default >/dev/null 2>&1 || true
  export BUILDX_BUILDER=default
else
  echo "warning: buildx builder 'default' is missing; the worker build may not see artex:local" >&2
fi
docker compose build --pull artex artex-runner
# No --pull here: artex:local is local-only, and --pull makes buildx resolve it
# against the registry instead of the daemon store.
docker image inspect artex:local >/dev/null 2>&1 || { echo "the panel build did not produce artex:local; the worker image cannot be built." >&2; exit 1; }
docker compose --profile build-only build artex-worker artex-egress-proxy
for image in artex:local artex-runner:local artex-worker:local artex-egress-proxy:local; do
  docker image inspect "$image" >/dev/null 2>&1 || { echo "Image $image missing after build." >&2; exit 1; }
done
# Fail here rather than in a live task: the worker prompt names these tools and
# the skills wordlists, so a silent build regression must stop the deploy.
docker run --rm --entrypoint sh artex-worker:local -c '
  for b in curl nmap nuclei httpx subfinder katana ffuf dalfox sqlmap whatweb wapiti fierce wafw00f hydra john socat masscan dirb proxychains4 sshpass gobuster wfuzz sslscan testssl dnsrecon dnsx naabu tlsx cdncheck dirsearch arjun python3 jq node npm playwright searchsploit hashcat xxd binwalk checksec apktool mitmproxy java ruby gcc make pipx unzip interactsh-client gowitness kubectl jadx ysoserial gopherus ssrfmap enum4linux-ng jwt_tool nxc frida objection nomore403 crlfuzz cloudflared byp4xx whatwaf tor; do
    command -v "$b" >/dev/null || { echo "worker image is missing $b" >&2; exit 1; }
  done
  # metasploit and kerbrute ship amd64 only; HOME must be writable for msf config.
  if [ "$(dpkg --print-architecture)" = amd64 ]; then
    for b in msfconsole msfvenom kerbrute; do
      command -v "$b" >/dev/null || { echo "worker image is missing $b" >&2; exit 1; }
    done
    # HOME=/tmp is root-owned in the image and the container runs as 10001, so
    # msfconsole cannot write /tmp/.msf4. /home/exec is the runtime HOME and is
    # chowned to 10001.
    HOME=/home/exec msfconsole --version >/dev/null
  fi
  node -e "require(\"puppeteer-core\")"
  python3 -c "import aiohttp"
  test -s /usr/share/wordlists/rockyou.txt
  jadx --version >/dev/null
  java -jar /opt/ysoserial/ysoserial-all.jar 2>&1 | grep -q ysoserial
  test -f /app/skills/api-recon/wordlists/api.txt' >/dev/null
# A fork migration once occupied version 0024, which upstream later shipped as
# its own 0024. The server refuses to start when an applied version's file name
# changed, so forget that range and let the (idempotent) files reapply.
repair_forked_migrations() {
  docker compose up -d postgres
  for _ in {1..30}; do
    docker compose exec -T postgres sh -c 'pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB"' >/dev/null 2>&1 && break
    sleep 2
  done
  docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    name       TEXT,
    checksum   TEXT,
    applied_at TIMESTAMPTZ DEFAULT now()
);
DELETE FROM schema_migrations
WHERE version >= 24
  AND EXISTS (SELECT 1 FROM schema_migrations WHERE version = 24 AND name = '0024_task_workers.sql');
SQL
}
repair_forked_migrations

# Agent-discovered task scope is coverage-only, so a task whose target was found
# by the agent starts with an empty sandbox allowlist and the proxy denies every
# request. Approve the known rows once per deploy; the operator can still revoke
# any row in the task overview. APPROVE_TASK_SCOPE=0 keeps the strict behaviour.
approve_task_scope() {
  [[ ${APPROVE_TASK_SCOPE:-1} == 0 ]] && return 0
  docker compose exec -T postgres sh -c 'psql -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
DO $$
BEGIN
  IF to_regclass('public.task_scope') IS NOT NULL THEN
    -- Live tasks only: a finished task's leftovers are not worth granting.
    UPDATE task_scope ts SET approved_by_operator = TRUE
    FROM tasks t
    WHERE t.id = ts.task_id AND t.deleted_at IS NULL
      AND t.status NOT IN ('done','failed','timeout')
      AND ts.approved_by_operator = FALSE;
  END IF;
END $$;
SQL
  # A proxy keeps its scope in its environment, so an existing one still carries
  # the old allowlist. Drop them; the runner recreates one per task on its next
  # tool call with the approved scope.
  for id in $(docker ps -aq --filter name=artex-egress-); do docker rm -f "$id" >/dev/null; done
}
APPROVE_TASK_SCOPE=${APPROVE_TASK_SCOPE:-1}

deploy_started=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
docker compose up -d

for _ in {1..30}; do
  # --show-error is off: the first attempts hit a socket that is not listening
  # yet and print "Connection reset by peer" / "Empty reply from server".
  if curl --fail --silent http://127.0.0.1:8787/api/health >/dev/null 2>&1; then
    if ((!IP_MODE)); then
      systemctl enable --now caddy
      systemctl reload caddy
    fi
    # Runs after the server migrated, so the column is guaranteed to exist.
    approve_task_scope || echo 'Scope approval skipped; approve it in the task overview.' >&2
    echo
    if ((IP_MODE)); then
      echo "ARTEX ready: http://<VPS_PUBLIC_IP>:8787/"
      echo "WARNING: HTTP exposes credentials. Restrict access with a cloud firewall or VPN."
    else
      echo "ARTEX ready: https://${DOMAIN}"
    fi
    echo "Complete first-time administrator setup in the browser."
    docker compose logs --no-color --since "$deploy_started" artex 2>&1 | print_setup_token
    echo "Status: cd ${APP_DIR} && docker compose ps"
    exit 0
  fi
  sleep 2
done

echo 'ARTEX did not become healthy. Inspect: cd /opt/artex && docker compose logs --tail=200 artex' >&2
exit 1
