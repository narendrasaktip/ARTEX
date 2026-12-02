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
# The script is run by dash inside the container; dash ends a for-list on a bare
# newline, so a wrapped list without continuations is a syntax error.
python3 - "$root/deploy.sh" > /tmp/worker-check.sh <<'PY2'
import sys, re
s = open(sys.argv[1]).read()
m = re.search(r"docker run --rm --entrypoint sh artex-worker:local -c '(.*?)' >/dev/null", s, re.S)
sys.stdout.write(m.group(1))
PY2
if command -v dash >/dev/null 2>&1; then dash -n /tmp/worker-check.sh; fi

echo 'worker image checks passed'
