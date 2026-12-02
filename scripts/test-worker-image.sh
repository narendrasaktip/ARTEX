#!/usr/bin/env bash
# Both images must ship the same recon tools from the one pinned script; the
# worker is where the agent actually runs them.
# Run: bash scripts/test-worker-image.sh
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
grep -q 'install-recon-tools.sh' "$root/Dockerfile"
grep -q 'install-recon-tools.sh' "$root/Dockerfile.worker"
grep -q 'COPY --from=tools /out/ /usr/local/bin/' "$root/Dockerfile.worker"
grep -q 'NUCLEI_TEMPLATES_DIR=/opt/nuclei-templates' "$root/Dockerfile.worker"
sh -n "$root/scripts/install-recon-tools.sh"
grep -q 'worker image is missing' "$root/deploy.sh"
grep -q 'worker image is missing' "$root/update.sh"
grep -q 'for b in curl nmap nuclei' "$root/Dockerfile.worker"
grep -q '/app/data/tasks' "$root/Dockerfile.worker"
grep -q '/app/data/tasks/' "$root/sandbox/docker.go"
grep -q 'NET_RAW' "$root/sandbox/docker.go"
echo 'worker image checks passed'
