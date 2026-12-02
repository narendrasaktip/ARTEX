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
echo 'worker image checks passed'
