#!/usr/bin/env bash
# ARTEX update script: (1) Docker update (rebuild the image from this checkout)  (2) local build update (rebuild the binary)
# Counterpart of install.sh: install handles the first-time setup, update upgrades to a new version.
# No manual DB migration needed — artex idempotently re-runs schema.sql on every start (with ADD COLUMN/CREATE
# INDEX IF NOT EXISTS), so "restart equals migrate". Data (pgdata volume, ./data, ./skills) is not affected.
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*"; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
ask(){  local p="$1" d="${2:-}" a; read -rp "$p${d:+ [$d]}: " a; echo "${a:-$d}"; }
rand(){ head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24; }

# ── Build identity: keep .env and the binary in step with the checkout ─────────
BUILD_VERSION="dev"
BUILD_REVISION=""

# set_env replaces KEY=... in .env (or appends it) without touching other lines.
set_env(){
  local key="$1" value="$2" tmp
  tmp="$(mktemp)"
  awk -v k="$key" -v v="$value" '
    $0 ~ "^" k "=" { print k "=" v; found=1; next }
    { print }
    END { if (!found) print k "=" v }
  ' .env > "$tmp"
  chmod --reference=.env "$tmp" 2>/dev/null || true
  mv "$tmp" .env
}

# stamp_version records the commit the image is about to be built from. Without
# it docker-compose.yml passes ARTEX_VERSION=dev and every local install reports
# the same meaningless version in the UI and the startup banner.
stamp_version(){
  if ! command -v git >/dev/null 2>&1 || ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    warn "not a git working copy: leaving ARTEX_VERSION in .env unchanged"
    return 0
  fi
  BUILD_VERSION="$(git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD)"
  BUILD_REVISION="$(git rev-parse HEAD 2>/dev/null || true)"
  if [ -f .env ]; then
    set_env ARTEX_VERSION "$BUILD_VERSION"
    [ -n "$BUILD_REVISION" ] && set_env ARTEX_REVISION "$BUILD_REVISION"
  fi
  ok "Build identity: ${BUILD_VERSION}${BUILD_REVISION:+ (${BUILD_REVISION:0:12})}"
}

# normalize_env rewrites a CRLF .env as LF. A Windows checkout with
# core.autocrlf=true materializes CRLF, and every value then carries a trailing
# \r: compose reports an empty required variable and PostgreSQL receives a
# password with a stray CR.
normalize_env(){
  [ -f .env ] || return 0
  grep -q $'\r' .env 2>/dev/null || return 0
  sed -i.bak 's/\r$//' .env && rm -f .env.bak
  ok ".env converted from CRLF to LF"
}

# ensure_runner_token fills ARTEX_RUNNER_TOKEN in .env once. The panel and the
# runner authenticate the internal execution API with it; an empty value makes
# the panel fail closed, so an existing .env gets one before the upgrade.
ensure_runner_token(){
  [ -f .env ] || return 0
  grep -q '^ARTEX_RUNNER_TOKEN=[^[:space:]]' .env && return 0
  set_env ARTEX_RUNNER_TOKEN "$(rand)"
  ok "ARTEX_RUNNER_TOKEN generated"
}

# ── Optional: sync the repo to the latest code (compose/scripts/local build sources all update through it) ───────
sync_repo(){
  [ -d .git ] && command -v git >/dev/null 2>&1 || { warn "not a git working copy, skipping git pull"; return 0; }
  if [ "$(ask 'Pull the latest code (git pull --ff-only)? (y/n)' y)" = y ]; then
    if ! git pull --ff-only; then
      # Continuing would rebuild the OLD tree and still print "Build complete":
      # exactly the silent stale upgrade this script exists to prevent.
      cat >&2 <<'RECOVER'
[!] git pull could not fast-forward. This happens when the checkout has local
    changes, or when it was cloned before the history rewrite of 2026-10-23.
    Refusing to rebuild stale code. Recover, then rerun this script:
      keep your changes:  git stash && git fetch origin && git reset --hard origin/main && git stash pop
      discard them:       git fetch origin && git reset --hard origin/main
RECOVER
      die "aborting: nothing was rebuilt"
    fi
  fi
}

# ensure_docker_engine refuses a container engine the sandbox cannot use, before
# the images are rebuilt. Rootless Podman answers the Docker CLI through its
# compat socket, but artex-runner still mounts /var/run/docker.sock inside its
# container, so the update would end with an unhealthy runner after a full build.
ensure_docker_engine(){
  local info
  if ! info="$(docker info 2>&1)"; then
    warn "the Docker engine is not reachable:"
    printf '%s\n' "$info" | sed 's/^/      /' >&2
    die "start Docker (or add your user to the docker group and log in again), then rerun this script"
  fi
  case "${DOCKER_HOST:-}" in
    *podman*)
      die "rootless Podman is not supported by the 0.7.1 sandbox: artex-runner mounts /var/run/docker.sock, while Podman exposes its socket under XDG_RUNTIME_DIR. Use Docker Engine (docker-ce or Docker Desktop); Podman compatibility is tracked in issue #742" ;;
  esac
  if docker version 2>/dev/null | grep -qi podman; then
    die "rootless Podman is not supported by the 0.7.1 sandbox: artex-runner mounts /var/run/docker.sock, while Podman exposes its socket under XDG_RUNTIME_DIR. Use Docker Engine (docker-ce or Docker Desktop); Podman compatibility is tracked in issue #742"
  fi
  if [ -n "${DOCKER_HOST:-}" ] && [ ! -S /var/run/docker.sock ]; then
    die "the sandbox runner needs /var/run/docker.sock but it is missing, and DOCKER_HOST is set to ${DOCKER_HOST}. Run Docker with its default socket, or make it available at /var/run/docker.sock; a configurable socket is tracked in issue #742"
  fi
}

# ensure_build_space fails before a multi-GB build rather than halfway through
# it. Each image carries the full tool tree (~5 GB: metasploit, nuclei-templates,
# rockyou, pwsh, the venvs) and the build writes every layer twice, once to the
# cache and once to the image, so a nearly-full disk dies at an arbitrary COPY or
# while unpacking, with "no space left on device".
#
# The old artex*:local images are the bulk of it and the build replaces them, so
# they are dropped too. That is the one destructive step here: if the build then
# fails there is no previous image to fall back to. It only runs when free space
# is already under the threshold, where the alternative is a build that dies
# halfway anyway. postgres:16-alpine is kept, its container is running.
#
# `docker image prune -af` skips images a *running* container still references,
# and every live task/conversation keeps a worker and a proxy up, so on a busy
# box the image prune frees nothing and the build dies on the threshold. The
# sandbox containers are disposable (the runner recreates one per task on its
# next tool call), so they are removed first to release the image refs.
ensure_build_space(){
  local root avail_kb need_kb=26214400
  root="$(docker info --format '{{.DockerRootDir}}' 2>/dev/null)" || root=/var/lib/docker
  avail_kb="$(df -Pk "$root" 2>/dev/null | awk 'NR==2{print $4}')" || return 0
  [ -n "$avail_kb" ] || return 0
  if [ "$avail_kb" -lt "$need_kb" ]; then
    info "only $((avail_kb/1024)) MiB free on $root; reclaiming build cache, old images and stopped containers..."
    # -a, not -f: a failed build leaves its layers as *in-use* cache entries,
    # which a plain prune keeps.
    docker builder prune -af >/dev/null 2>&1 || true
    # stopped task containers hold their writable layer until removed.
    docker container prune -f >/dev/null 2>&1 || true
    # running sandbox containers pin the images the prune below must drop.
    for id in $(docker ps -aq --filter name=artex-worker- --filter name=artex-egress-); do
      docker rm -f "$id" >/dev/null 2>&1 || true
    done
    # -a drops the previous artex*:local images; the build recreates them.
    docker image prune -af >/dev/null 2>&1 || true
    avail_kb="$(df -Pk "$root" 2>/dev/null | awk 'NR==2{print $4}')" || return 0
  fi
  if [ -n "$avail_kb" ] && [ "$avail_kb" -lt "$need_kb" ]; then
    die "not enough disk for the build: $((avail_kb/1024)) MiB free on $root, need $((need_kb/1024)) MiB. Grow the disk, or move the docker root to a bigger one, then rerun"
  fi
}

# ── Compose v2 detection (plugin or standalone v2 binary) ─────
COMPOSE_CMD=()
detect_compose(){
  local ver
  if docker compose version >/dev/null 2>&1; then
    COMPOSE_CMD=(docker compose)
    return 0
  elif command -v docker-compose >/dev/null 2>&1; then
    ver="$(docker-compose --version 2>/dev/null || true)"
    if [[ "$ver" =~ version[[:space:]]+v?([2-9]|[1-9][0-9]+)\. ]]; then
      COMPOSE_CMD=(docker-compose)
      return 0
    fi
  fi
  return 1
}

# A fork migration once occupied version 0024, which upstream later shipped as
# its own 0024. The server refuses to start when an applied version's file name
# changed, so forget that range and let the (idempotent) files reapply.
repair_forked_migrations(){
  "${COMPOSE_CMD[@]}" up -d postgres
  for _ in {1..30}; do
    "${COMPOSE_CMD[@]}" exec -T postgres sh -c 'pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB"' >/dev/null 2>&1 && break
    sleep 2
  done
  "${COMPOSE_CMD[@]}" exec -T postgres sh -c 'psql -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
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
# Agent-discovered scope is coverage-only, so those tasks start with an empty
# sandbox allowlist. Approve the known rows once per update; APPROVE_TASK_SCOPE=0
# keeps the strict operator-only behaviour.
approve_task_scope(){
  [[ ${APPROVE_TASK_SCOPE:-1} == 0 ]] && return 0
  "${COMPOSE_CMD[@]}" exec -T postgres sh -c 'psql -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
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
  # Plain docker: compose v2's ps rejects the `name` filter ("unknown filter name").
  for id in $(docker ps -aq --filter name=artex-egress-); do docker rm -f "$id" >/dev/null; done
}
# ── (1) Docker update ───────────────────────────────
update_docker(){
  command -v docker >/dev/null 2>&1 \
    || die "docker not detected; install and deploy with ./install.sh first"
  detect_compose \
    || die "Compose v2 ('docker compose' plugin or standalone 'docker-compose' v2) not detected; install Docker Compose v2 and retry"
  docker buildx version >/dev/null 2>&1 \
    || die "docker buildx not detected; the image build needs it (see the Docker section of the README)"
  [ -f .env ] || die ".env not found; run ./install.sh first to complete the initial deployment"

  ensure_docker_engine
  ensure_build_space
  normalize_env
  ensure_runner_token
  # Touch only artex and artex-runner: postgres is pinned to 16-alpine and does not
  # need upgrading along (pulling it wastes bandwidth, and a major version bump
  # risks compatibility). The worker and proxy images are built locally because the
  # runner creates one container of each per task.
  # artex-worker is FROM artex:local. A docker-container buildx builder keeps its
  # own image store, so it cannot see the image the panel build just produced and
  # tries to pull artex:local from Docker Hub ("pull access denied, repository does
  # not exist"). The default builder is the docker driver and shares the daemon's
  # image store, so pin the builds to it when it exists.
  if docker buildx inspect default >/dev/null 2>&1; then
    docker buildx use default >/dev/null 2>&1 || true
    export BUILDX_BUILDER=default
  else
    warn "buildx builder 'default' is missing; the worker build may not see artex:local"
  fi
  info "Building the panel and the sandbox images from this checkout..."
  "${COMPOSE_CMD[@]}" build artex artex-runner
  # The worker is FROM artex:local; fail here with a readable message rather
  # than inside buildx if the panel build did not produce it.
  docker image inspect artex:local >/dev/null 2>&1 \
    || die "the panel build did not produce artex:local; the worker image cannot be built"
  "${COMPOSE_CMD[@]}" --profile build-only build artex-worker artex-egress-proxy
  # The agent's prompt names these tools and the skills wordlists; a silent build
  # regression must stop here, not in a live task.
  docker run --rm --entrypoint sh artex-worker:local -c '
    for b in curl nmap nuclei httpx subfinder katana amass ffuf dalfox sqlmap whatweb wapiti fierce wafw00f hydra john socat masscan dirb proxychains4 sshpass gobuster wfuzz sslscan testssl dnsrecon dnsx naabu tlsx cdncheck dirsearch arjun python3 jq node npm playwright searchsploit; do
      command -v "$b" >/dev/null || { echo "worker image is missing $b" >&2; exit 1; }
    done
    for b in hashcat xxd binwalk checksec apktool mitmproxy java ruby gcc make pipx unzip \
      interactsh-client gowitness kubectl jadx ysoserial gopherus ssrfmap enum4linux-ng jwt_tool nxc frida objection \
      sstimap commix smuggler cloud_enum subjack linpeas sliver-server sliver-client certipy bloodhound-python \
      bbot chisel ligolo-agent ligolo-proxy \
      secretsdump dpapi dpapidump getST getTGT GetNPUsers GetUserSPNs ticketer ticketConverter \
      goldenPac raiseChild regsecrets reg dacledit owneredit rbcd addcomputer changepasswd \
      lookupsid samrdump wmiexec psexec smbclient ntlmrelayx mssqlclient pypykatz lsassy donpapi \
      pwsh monkey365 nomore403 crlfuzz cloudflared byp4xx whatwaf; do
      command -v "$b" >/dev/null || { echo "worker image is missing $b" >&2; exit 1; }
    done
    command -v x8 >/dev/null || echo "note: x8 is amd64-only, absent on arm64"
    command -v tor >/dev/null || { echo "worker image is missing tor" >&2; exit 1; }
    test -f /usr/local/bin/winPEASx64.exe
    test -f /usr/local/bin/mimikatz.exe; test -f /usr/local/bin/mimikatz32.exe
    node -e "require(\"puppeteer-core\")"
    python3 -c "import aiohttp"
    test -f /app/skills/api-recon/wordlists/api.txt' >/dev/null
  repair_forked_migrations
  info "Recreating artex and artex-runner (schema migrates automatically on restart)…"
  "${COMPOSE_CMD[@]}" up -d artex
  for _ in {1..30}; do
    curl --fail --silent http://127.0.0.1:8787/api/health >/dev/null 2>&1 && break
    sleep 2
  done
  # Runs after the server migrated, so approved_by_operator exists.
  approve_task_scope || warn "scope approval skipped; approve it in the task overview"
  ok "Update complete → http://localhost:8787"
  info "View logs: ${COMPOSE_CMD[*]} logs -f artex"
  info "Clean up old images (optional): docker image prune -a"
}

# ── (2) Local build update ──────────────────────────────
update_local(){
  command -v go >/dev/null 2>&1 || die "Go (>=1.26) not detected: https://go.dev/dl/"
  [ -f config.json ] || warn "config.json not found — use ./install.sh instead for a first-time deployment"
  ok "Go: $(go version)"
  LDFLAGS="-X main.version=${BUILD_VERSION}"
  [ -n "${BUILD_REVISION}" ] && LDFLAGS="${LDFLAGS} -X main.revision=${BUILD_REVISION}"

  if command -v npm >/dev/null 2>&1; then
    info "Rebuilding frontend static assets…"
    ( cd web && npm ci --ignore-scripts && npm run build:static )
    rm -rf server/webui/dist && mkdir -p server/webui && cp -r web/out server/webui/dist
    info "Recompiling the embedded single binary (version ${BUILD_VERSION})…"
    CGO_ENABLED=0 go build -tags embedui -trimpath -ldflags "${LDFLAGS}" -o artex ./cmd/artex
  else
    warn "npm not detected: building a backend **without the embedded frontend** (run the frontend separately with npm run dev)"
    CGO_ENABLED=0 go build -ldflags "${LDFLAGS}" -o artex ./cmd/artex
  fi
  ok "Build complete → ./artex"
  warn "Restart the running artex process to take effect (schema migrates automatically on restart)"
}

echo "=============================="
echo "  ARTEX Update"
echo "  1) Docker update (pull new image and rebuild)"
echo "  2) Local update (rebuild with go)"
echo "=============================="
case "$(ask 'Choose' 1)" in
  1) sync_repo; stamp_version; update_docker ;;
  2) sync_repo; stamp_version; update_local ;;
  *) die "invalid choice" ;;
esac
