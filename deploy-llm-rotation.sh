#!/usr/bin/env bash
# Deploy the LLM round-robin + per-slot profile pinning patch onto an EXISTING
# ARTEX install. Run from the artex checkout root, next to the .patch file.
#
#   ./deploy-llm-rotation.sh              # auto-detect docker vs local build
#   ./deploy-llm-rotation.sh --docker     # force docker compose path
#   ./deploy-llm-rotation.sh --local      # force local go build path
#   ./deploy-llm-rotation.sh --rollback   # revert the patch and rebuild
#
# No DB migration: the new setting is a settings row created on first write, and
# schema.sql is idempotent on restart.
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"

PATCH="${PATCH:-./artex-llm-rotation.patch}"
MODE=auto
ROLLBACK=0
for a in "$@"; do
  case "$a" in
    --docker) MODE=docker ;;
    --local)  MODE=local ;;
    --rollback) ROLLBACK=1 ;;
    *) echo "unknown arg: $a" >&2; exit 2 ;;
  esac
done

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*" >&2; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

[ -f go.mod ] && grep -q 'module github.com/Autumn-27/artex' go.mod \
  || die "not the artex checkout root (go.mod missing or wrong module)"
[ -f "$PATCH" ] || die "patch not found: $PATCH (scp it next to this script)"

# ── apply / revert ────────────────────────────────────────────────────────────
# git apply is preferred (atomic, --3way on drift); a tarball checkout without
# .git falls back to patch(1), which is what most servers have.
in_git(){ [ -d .git ] && command -v git >/dev/null 2>&1; }

apply_patch(){
  if in_git; then
    if git apply --check "$PATCH" 2>/dev/null; then
      git apply "$PATCH"; ok "patch applied cleanly"; return
    fi
    if git apply --check --reverse "$PATCH" 2>/dev/null; then
      ok "patch already applied — rebuilding only"; return
    fi
    warn "clean apply failed (checkout differs from the patch base). Trying 3-way merge…"
    git apply --3way "$PATCH" || die "3-way merge failed. Resolve manually, or rebase the patch onto this checkout."
    ok "patch applied via 3-way merge"
  else
    command -v patch >/dev/null 2>&1 || die "neither git nor patch available"
    if patch -p1 --dry-run -R -s -f <"$PATCH" >/dev/null 2>&1; then
      ok "patch already applied — rebuilding only"; return
    fi
    patch -p1 --dry-run -s -f <"$PATCH" >/dev/null 2>&1 \
      || die "patch does not apply to this tree (no .git for a 3-way merge). Rebase the patch onto this checkout."
    patch -p1 -s <"$PATCH"; ok "patch applied (patch -p1)"
  fi
}

revert_patch(){
  if in_git; then
    git apply -R --3way "$PATCH" || die "revert failed — the tree changed since the patch was applied"
  else
    patch -p1 -R -s <"$PATCH" || die "revert failed — the tree changed since the patch was applied"
  fi
  ok "patch reverted"
}

if [ "$ROLLBACK" = 1 ]; then revert_patch; else apply_patch; fi

# ── build + restart ───────────────────────────────────────────────────────────
if [ "$MODE" = auto ]; then
  if [ -f .env ] && command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    MODE=docker
  else
    MODE=local
  fi
fi
info "build mode: $MODE"

if [ "$MODE" = docker ]; then
  docker buildx version >/dev/null 2>&1 || die "docker buildx missing"
  # Only the panel image carries this patch (server/ + llmpool/). The runner,
  # worker and egress-proxy images are untouched — rebuilding them wastes minutes.
  info "building panel image (frontend is rebuilt inside the image)…"
  docker compose build artex
  info "recreating artex (schema migrates on restart)…"
  docker compose up -d artex
  ok "deployed → http://localhost:8787"
  info "logs: docker compose logs -f artex"
else
  command -v go >/dev/null 2>&1 || die "go not found"
  # server/killswitch_unix.go uses syscall.SYS_PRCTL (Linux-only), so the local
  # build only compiles on Linux. Cross-compiling from macOS/Windows is not
  # supported by this script — use --docker there.
  [ "$(uname -s)" = Linux ] || die "local build needs Linux (got $(uname -s)); use --docker instead"
  # This patch touches web/ (round-robin toggle + slot map), so the embedded
  # frontend must be rebuilt — a stale dist would ship the old UI. build.sh
  # already handles the Node version check, npm ci and the dist sync.
  info "building frontend + binary via build.sh…"
  ARTEX_OUTPUT=./artex ./build.sh
  ok "built → ./artex"
  warn "restart the running artex process to take effect"
fi

cat <<'NEXT'

Next: turn the feature on (needs a logged-in session cookie or JWT):
  curl -s -X PUT http://localhost:8787/api/settings \
       -H 'Content-Type: application/json' \
       -H "Authorization: Bearer $ARTEX_TOKEN" \
       -d '{"llm_pool_enabled":true,"llm_round_robin":true}'

  llm_pool_enabled  = failover chain (required — round-robin needs >=2 profiles)
  llm_round_robin   = spread requests across the whole chain

Verify: GET /api/llm/pool → "round_robin": true
NEXT
