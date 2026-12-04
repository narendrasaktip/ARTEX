#!/bin/sh
# Pinned, checksum-verified recon binaries, sqlmap/exploitdb checkouts, the
# metasploit-framework bundle and the nuclei template set.
# Shared by the panel image (Dockerfile) and the sandbox worker (Dockerfile.worker),
# so both ship the same tools and the digests live in one place.
# Outputs: /out/<binaries>, /opt/sqlmap, /opt/exploitdb, /opt/metasploit-framework,
# /opt/nuclei-templates.
# Needs: curl git unzip ca-certificates dpkg. Requires TARGETARCH.
set -eu
NUCLEI_VERSION="${NUCLEI_VERSION:-v3.11.1}"
NUCLEI_SHA256_AMD64="${NUCLEI_SHA256_AMD64:-ea63d4ae232808cd7c6bc00d0142428e231fab59dae01042246097d195835ab6}"
NUCLEI_SHA256_ARM64="${NUCLEI_SHA256_ARM64:-8044e3d9768ba0a744b2872c1a87e813006f013da97ca9f50f7661a4203bec07}"
HTTPX_VERSION="${HTTPX_VERSION:-v1.12.0}"
HTTPX_SHA256_AMD64="${HTTPX_SHA256_AMD64:-9d8439e8b6c9aa7d1e2314817a392e00d5178da3af5652f7475f88868f418f76}"
HTTPX_SHA256_ARM64="${HTTPX_SHA256_ARM64:-fd7b123c1dfbc3d69f19f524e4eebcd6ec06b9a6cbd56813c76f11645197331e}"
SUBFINDER_VERSION="${SUBFINDER_VERSION:-v2.17.0}"
SUBFINDER_SHA256_AMD64="${SUBFINDER_SHA256_AMD64:-a39c3e5c7a26ef3c430915c4d6cbf7716a00f26769a75e9405aba796142eba37}"
SUBFINDER_SHA256_ARM64="${SUBFINDER_SHA256_ARM64:-24913d49dddc1d3a5e99a4a7580da5be980959b9415b96f52c4f7f4124392190}"
KATANA_VERSION="${KATANA_VERSION:-v1.8.0}"
KATANA_SHA256_AMD64="${KATANA_SHA256_AMD64:-cb027ae99d0757061b70c07a15c7a80f62c5a535ab52c4a329f80c4b0a7309d2}"
KATANA_SHA256_ARM64="${KATANA_SHA256_ARM64:-80e269210727a855511ffac8dfb01297b2344742acec71a35e8ba4a67a90f0f2}"
FFUF_VERSION="${FFUF_VERSION:-v2.3.0}"
FFUF_SHA256_AMD64="${FFUF_SHA256_AMD64:-b2a3c725fcb9da175159682f54d6e9149f2905b00d84d155e7efc5d599975ceb}"
FFUF_SHA256_ARM64="${FFUF_SHA256_ARM64:-e2d712615d53da797ee929006e41f2df5a7960a5353133db9c150ddaa22ae4e8}"
DNSX_VERSION="${DNSX_VERSION:-v1.3.1}"
DNSX_SHA256_AMD64="${DNSX_SHA256_AMD64:-438b964653056dd51dcfe614b1a16f8bced3cc48a1d27bc07cc6fdf2ef2a9533}"
DNSX_SHA256_ARM64="${DNSX_SHA256_ARM64:-dd657dd1ccee5e137eca2dbad0e97dbd067555f744adb97efcda774f1b2fbde1}"
NAABU_VERSION="${NAABU_VERSION:-v2.8.0}"
NAABU_SHA256_AMD64="${NAABU_SHA256_AMD64:-6b93fd5d512fc571398cc1c3aae47afcd8573741a4cb9245ff6b30e88700b2e7}"
NAABU_SHA256_ARM64="${NAABU_SHA256_ARM64:-855d3d383183ff9d8549f889cfb4c0530882942973d1dfa7a19d34c0345901dc}"
TLSX_VERSION="${TLSX_VERSION:-v1.5.0}"
TLSX_SHA256_AMD64="${TLSX_SHA256_AMD64:-9458e2066d311f9d96973a6a103922fe2529ee98f1061eff464917f6f22809d4}"
TLSX_SHA256_ARM64="${TLSX_SHA256_ARM64:-04238d8df8f4e3ec4bd11608d2bcb9528287c0e8723bd57f5687818b9d71b9af}"
CDNCHECK_VERSION="${CDNCHECK_VERSION:-v1.4.0}"
CDNCHECK_SHA256_AMD64="${CDNCHECK_SHA256_AMD64:-88ea978937c2e8e8c658053c46800010a29a7747f4b6b9335355de62f41f4977}"
CDNCHECK_SHA256_ARM64="${CDNCHECK_SHA256_ARM64:-0160e28ddd88ae631485fbb4790fbbc081dda4db9df416528d93d5378814960d}"
DALFOX_VERSION="${DALFOX_VERSION:-v3.2.4}"
DALFOX_SHA256_AMD64="${DALFOX_SHA256_AMD64:-c11cfd2f8261973f0a2a2a1eba5a147ce77712a29acfa6343f9847fb8bb7eca2}"
DALFOX_SHA256_ARM64="${DALFOX_SHA256_ARM64:-fd56b0b7da2d06868cd73b504f41d21314629feffcd5bdc97718db1c9dd2fa70}"
AMASS_VERSION="${AMASS_VERSION:-v5.1.3}"
AMASS_SHA256_AMD64="${AMASS_SHA256_AMD64:-4c12b725e4ce4981ece93a5e1566bd7391be1f349468856a79d31a43012ae201}"
AMASS_SHA256_ARM64="${AMASS_SHA256_ARM64:-02316f4e5703420cd86890c3c61f6d56ed10277d2bfea076d4e5cfd1a6b6099a}"
SQLMAP_VERSION="${SQLMAP_VERSION:-1.9.9}"
SQLMAP_COMMIT="${SQLMAP_COMMIT:-cceda39208b5aad478de2c3f731df4239d9881f6}"
EXPLOITDB_COMMIT="${EXPLOITDB_COMMIT:-09ecda1d544a0d5c31fdfba0a4ad0af04ab70c49}"
# apt.metasploit.com publishes amd64 only; the arm64 path skips the bundle.
MSF_VERSION="${MSF_VERSION:-6.5.14~20261203055653.git.7.acedcfe~1rapid7-1}"
MSF_SHA256_AMD64="${MSF_SHA256_AMD64:-e4ce9d20367b38ce600f670226b9653a760284b5824a5e7fc3d1e0444ad60199}"
apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl git unzip dpkg zstd \
    && rm -rf /var/lib/apt/lists/*
set -eux; \
    case "${TARGETARCH:-amd64}" in \
      amd64) PD_ARCH=amd64; FFUF_ARCH=amd64; DALFOX_ARCH=x86_64; \
             NUCLEI_SUM="$NUCLEI_SHA256_AMD64"; HTTPX_SUM="$HTTPX_SHA256_AMD64"; \
             SUBFINDER_SUM="$SUBFINDER_SHA256_AMD64"; KATANA_SUM="$KATANA_SHA256_AMD64"; \
             FFUF_SUM="$FFUF_SHA256_AMD64"; DALFOX_SUM="$DALFOX_SHA256_AMD64"; \
             DNSX_SUM="$DNSX_SHA256_AMD64"; NAABU_SUM="$NAABU_SHA256_AMD64"; \
             TLSX_SUM="$TLSX_SHA256_AMD64"; CDNCHECK_SUM="$CDNCHECK_SHA256_AMD64"; \
             AMASS_SUM="$AMASS_SHA256_AMD64" ;; \
      arm64) PD_ARCH=arm64; FFUF_ARCH=arm64; DALFOX_ARCH=aarch64; \
             NUCLEI_SUM="$NUCLEI_SHA256_ARM64"; HTTPX_SUM="$HTTPX_SHA256_ARM64"; \
             SUBFINDER_SUM="$SUBFINDER_SHA256_ARM64"; KATANA_SUM="$KATANA_SHA256_ARM64"; \
             FFUF_SUM="$FFUF_SHA256_ARM64"; DALFOX_SUM="$DALFOX_SHA256_ARM64"; \
             DNSX_SUM="$DNSX_SHA256_ARM64"; NAABU_SUM="$NAABU_SHA256_ARM64"; \
             TLSX_SUM="$TLSX_SHA256_ARM64"; CDNCHECK_SUM="$CDNCHECK_SHA256_ARM64"; \
             AMASS_SUM="$AMASS_SHA256_ARM64" ;; \
      *) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    mkdir -p /out; \
    fetch() { base="$1"; asset="$2"; want="$3"; name="$4"; \
      rm -rf /tmp/t; mkdir -p /tmp/t/x; \
      curl -fsSL "$base/$asset" -o "/tmp/t/$asset"; \
      if [ -z "$want" ]; then echo "no pinned digest for $asset" >&2; exit 1; fi; \
      got="$(sha256sum "/tmp/t/$asset" | cut -d' ' -f1)"; \
      if [ "$want" != "$got" ]; then echo "checksum mismatch for $asset: want $want got $got" >&2; exit 1; fi; \
      case "$asset" in *.zip) unzip -q "/tmp/t/$asset" -d /tmp/t/x ;; *) tar -xzf "/tmp/t/$asset" -C /tmp/t/x ;; esac; \
      find /tmp/t/x -type f -name "$name" -exec install -m 0755 {} /out/ \; ; \
      [ -x "/out/$name" ] || { echo "$name not found in $asset" >&2; exit 1; }; \
      rm -rf /tmp/t; }; \
    gh="https://github.com"; \
    fetch "$gh/projectdiscovery/nuclei/releases/download/$NUCLEI_VERSION" \
      "nuclei_${NUCLEI_VERSION#v}_linux_${PD_ARCH}.zip" "$NUCLEI_SUM" nuclei; \
    fetch "$gh/projectdiscovery/httpx/releases/download/$HTTPX_VERSION" \
      "httpx_${HTTPX_VERSION#v}_linux_${PD_ARCH}.zip" "$HTTPX_SUM" httpx; \
    fetch "$gh/projectdiscovery/subfinder/releases/download/$SUBFINDER_VERSION" \
      "subfinder_${SUBFINDER_VERSION#v}_linux_${PD_ARCH}.zip" "$SUBFINDER_SUM" subfinder; \
    fetch "$gh/projectdiscovery/katana/releases/download/$KATANA_VERSION" \
      "katana_${KATANA_VERSION#v}_linux_${PD_ARCH}.zip" "$KATANA_SUM" katana; \
    fetch "$gh/owasp-amass/amass/releases/download/$AMASS_VERSION" \
      "amass_linux_${PD_ARCH}.tar.gz" "$AMASS_SUM" amass; \
    fetch "$gh/projectdiscovery/dnsx/releases/download/$DNSX_VERSION" \
      "dnsx_${DNSX_VERSION#v}_linux_${PD_ARCH}.zip" "$DNSX_SUM" dnsx; \
    fetch "$gh/projectdiscovery/naabu/releases/download/$NAABU_VERSION" \
      "naabu_${NAABU_VERSION#v}_linux_${PD_ARCH}.zip" "$NAABU_SUM" naabu; \
    fetch "$gh/projectdiscovery/tlsx/releases/download/$TLSX_VERSION" \
      "tlsx_${TLSX_VERSION#v}_linux_${PD_ARCH}.zip" "$TLSX_SUM" tlsx; \
    fetch "$gh/projectdiscovery/cdncheck/releases/download/$CDNCHECK_VERSION" \
      "cdncheck_${CDNCHECK_VERSION#v}_linux_${PD_ARCH}.zip" "$CDNCHECK_SUM" cdncheck; \
    fetch "$gh/ffuf/ffuf/releases/download/$FFUF_VERSION" \
      "ffuf_${FFUF_VERSION#v}_linux_${FFUF_ARCH}.tar.gz" "$FFUF_SUM" ffuf; \
    fetch "$gh/hahwul/dalfox/releases/download/$DALFOX_VERSION" \
      "dalfox-${DALFOX_VERSION}-linux-${DALFOX_ARCH}-musl.tar.gz" "$DALFOX_SUM" dalfox; \
    git clone --quiet --depth 1 --branch "$SQLMAP_VERSION" https://github.com/sqlmapproject/sqlmap /opt/sqlmap; \
    commit="$(git -C /opt/sqlmap rev-parse HEAD)"; \
    if [ "$commit" != "$SQLMAP_COMMIT" ]; then echo "sqlmap commit mismatch: want $SQLMAP_COMMIT got $commit" >&2; exit 1; fi; \
    rm -rf /opt/sqlmap/.git; \
    git clone --quiet --depth 1 https://gitlab.com/exploit-database/exploitdb /opt/exploitdb; \
    commit="$(git -C /opt/exploitdb rev-parse HEAD)"; \
    if [ "$commit" != "$EXPLOITDB_COMMIT" ]; then echo "exploitdb commit mismatch: want $EXPLOITDB_COMMIT got $commit" >&2; exit 1; fi; \
    rm -rf /opt/exploitdb/.git; \
    ln -s /opt/exploitdb/searchsploit /out/searchsploit; \
    [ -x /opt/exploitdb/searchsploit ] || { echo "searchsploit missing" >&2; exit 1; }

# ------------------------------------------------------- metasploit bundle ---
# The omnibus .deb carries its own ruby and gems under /opt/metasploit-framework,
# so it needs no Depends and no system ruby. Extracted, not installed: dpkg -i
# would run maintainer scripts against a rootfs the worker never writes to.
# amd64 only — the Rapid7 repo has no arm64 dist.
if [ "${TARGETARCH:-amd64}" = amd64 ]; then
  set -eux; \
    asset="metasploit-framework_${MSF_VERSION}_amd64.deb"; \
    curl -fsSL "https://apt.metasploit.com/pool/main/m/metasploit-framework/$asset" -o "/tmp/$asset"; \
    got="$(sha256sum "/tmp/$asset" | cut -d' ' -f1)"; \
    if [ "$MSF_SHA256_AMD64" != "$got" ]; then echo "checksum mismatch for $asset: want $MSF_SHA256_AMD64 got $got" >&2; exit 1; fi; \
    dpkg-deb -x "/tmp/$asset" /tmp/msf; \
    mv /tmp/msf/opt/metasploit-framework /opt/metasploit-framework; \
    rm -rf "/tmp/$asset" /tmp/msf; \
    for b in msfconsole msfvenom; do \
      ln -s "/opt/metasploit-framework/bin/$b" "/out/$b"; \
      [ -x "/opt/metasploit-framework/bin/$b" ] || { echo "$b missing" >&2; exit 1; }; done
fi

# -------------------------------------------------------- nuclei templates ---
# nuclei ships no templates in the binary: on first run it clones
# projectdiscovery/nuclei-templates into $HOME/nuclei-templates. Where the process
# cannot reach github.com that install fails softly — it logs "nuclei-templates are
# not installed, installing...", then "no templates found in path", and exits 0, so a
# scan starts with an empty template set and looks like a broken tool. That is the
# normal case behind an egress allowlist, and the case for every agent-run scan: the
# executor's HOME is /app/data/exec-home, not the root-owned home the image is
# built with. Bake the set at a fixed path instead, and point nuclei at it with
# NUCLEI_TEMPLATES_DIR in the runtime stage, so the lookup does not depend on HOME or
# on which user the process runs as. Tag and commit are both pinned and asserted: a
# moved tag fails the build rather than silently changing the template set.
NUCLEI_TEMPLATES_VERSION="${NUCLEI_TEMPLATES_VERSION:-v10.5.1}"
NUCLEI_TEMPLATES_COMMIT="${NUCLEI_TEMPLATES_COMMIT:-79fb682760ab3d5b0e22afbb44709353cbebf023}"
set -eux; \
    git clone --quiet --depth 1 --branch "$NUCLEI_TEMPLATES_VERSION" \
      https://github.com/projectdiscovery/nuclei-templates /opt/nuclei-templates; \
    commit="$(git -C /opt/nuclei-templates rev-parse HEAD)"; \
    if [ "$commit" != "$NUCLEI_TEMPLATES_COMMIT" ]; then echo "nuclei-templates commit mismatch: want $NUCLEI_TEMPLATES_COMMIT got $commit" >&2; exit 1; fi; \
    rm -rf /opt/nuclei-templates/.git; \
    count="$(find /opt/nuclei-templates -name '*.yaml' | wc -l)"; \
    echo "baked nuclei templates: $count"; \
    test "$count" -gt 10000

