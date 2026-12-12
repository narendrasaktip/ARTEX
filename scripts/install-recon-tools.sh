#!/bin/sh
# Pinned, checksum-verified recon binaries, sqlmap/exploitdb checkouts, the
# metasploit-framework bundle and the nuclei template set.
# Shared by the panel image (Dockerfile) and the sandbox worker (Dockerfile.worker),
# so both ship the same tools and the digests live in one place.
# Outputs: /out/<binaries>, /opt/sqlmap, /opt/exploitdb, /opt/metasploit-framework,
# /opt/nuclei-templates, /opt/jadx, /opt/ysoserial, /opt/wordlists, /opt/pytools,
# /opt/donpapi, /opt/pipx, /opt/{gopherus,ssrfmap,enum4linux-ng,jwt_tool,netexec},
# /opt/{pwsh,monkey365}.
# Needs: curl git unzip ca-certificates dpkg python3-venv pipx java. Requires TARGETARCH.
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
# feroxbuster asset names are arch-first and the archive type differs per arch.
FEROXBUSTER_VERSION="${FEROXBUSTER_VERSION:-v2.14.0}"
FEROXBUSTER_SHA256_AMD64="${FEROXBUSTER_SHA256_AMD64:-3ab2cefdb03af090bcf11c4b82bd85a7e8a2b4439237ac06993568eade28ee96}"
FEROXBUSTER_SHA256_ARM64="${FEROXBUSTER_SHA256_ARM64:-8b3c30a2baf249963331ac1f9417e44eeadc00774b127e2452786a4f32a9a7ea}"
# assetfinder publishes amd64-only tarballs, so it is built from source with the
# golang-go already in this stage: arch-agnostic and still version-pinned.
ASSETFINDER_VERSION="${ASSETFINDER_VERSION:-v0.1.1}"
AMASS_VERSION="${AMASS_VERSION:-v5.1.3}"
AMASS_SHA256_AMD64="${AMASS_SHA256_AMD64:-4c12b725e4ce4981ece93a5e1566bd7391be1f349468856a79d31a43012ae201}"
AMASS_SHA256_ARM64="${AMASS_SHA256_ARM64:-02316f4e5703420cd86890c3c61f6d56ed10277d2bfea076d4e5cfd1a6b6099a}"
SQLMAP_VERSION="${SQLMAP_VERSION:-1.9.9}"
SQLMAP_COMMIT="${SQLMAP_COMMIT:-cceda39208b5aad478de2c3f731df4239d9881f6}"
EXPLOITDB_COMMIT="${EXPLOITDB_COMMIT:-d9e2ce10c8060bea532282c8be968bb89f507b0f}"
# apt.metasploit.com is a nightly timestamped pool: every asset name carries the
# build stamp, and Rapid7 deletes the previous build, so a pinned .deb filename
# starts returning 403 the day after it was read (that is what broke this build).
# Pin the signing key and the signed Release instead. gpgv validates InRelease
# against the pinned key, the Release's own SHA256 validates Packages, and
# Packages names the live .deb and its digest. The chain stays anchored to
# Rapid7's key rather than to a filename that expires overnight, and a rotated
# key or a tampered mirror still fails the build.
MSF_KEY_SHA256="${MSF_KEY_SHA256:-ce09102f5c92b46a2115feb69a6687d78b2daa618c8e33289de2b5a31d1f8695}"
MSF_KEY_FINGERPRINT="${MSF_KEY_FINGERPRINT:-97B32012EA1176F053727A95C048F0B49DEEC457}"
# The repo publishes arm64 .debs too; the worker only asserts msf on amd64
# because that is the only architecture this project builds for deployment.
# Exploitation-phase tooling: one tool per injection class the skills name.
SSTIMAP_COMMIT="${SSTIMAP_COMMIT:-1c27fdb4a4cc7d55b66fc0e16937ee7de7047490}"
COMMIX_COMMIT="${COMMIX_COMMIT:-cb1d4fa17dfd215d234f2256b1266c5f926849dc}"
SMUGGLER_COMMIT="${SMUGGLER_COMMIT:-2be871e6151ce85167a277fab21c74c851d8b20b}"
CLOUD_ENUM_COMMIT="${CLOUD_ENUM_COMMIT:-21af4f9b0899bebb8f0b6dd4c0839eec33d2bb19}"
# certipy 5.x requires Python >=3.12; the tools stage is bookworm, whose python3
# is 3.11.2, and both the venv and pipx build against it. 4.8.2 is the last
# 3.11-compatible release and carries the full ESC1-ESC8 set. Bump only together
# with a python3.12 in the tools stage.
CERTIPY_VERSION="${CERTIPY_VERSION:-4.8.2}"
BLOODHOUND_VERSION="${BLOODHOUND_VERSION:-1.9.0}"
# C2 + takeover + local privesc enumerators. Sliver is the C2: it generates its
# own implants, so no msfvenom round-trip is needed for a staged payload.
SLIVER_VERSION="${SLIVER_VERSION:-v1.7.9}"
SLIVER_SERVER_SHA256_AMD64="${SLIVER_SERVER_SHA256_AMD64:-6c54ea94961f15de22bb765911b850d054e66f69069e4b799ab7cc3134e8ef36}"
SLIVER_SERVER_SHA256_ARM64="${SLIVER_SERVER_SHA256_ARM64:-b2e67738c7bf0dd4d03614755b05264fb07a000c0c49d1fd16bf4384942e5c24}"
SLIVER_CLIENT_SHA256_AMD64="${SLIVER_CLIENT_SHA256_AMD64:-9f66bd5d55ec190905688184b029032a0e8c454ff83b76c91884f65384207672}"
SLIVER_CLIENT_SHA256_ARM64="${SLIVER_CLIENT_SHA256_ARM64:-ef4b09e52cfb7bdfd1a93e18f6d73040bd6bd85b3aeada828d442b5cfe91d3ae}"
SUBJACK_VERSION="${SUBJACK_VERSION:-v3.1.0}"
SUBJACK_SHA256_AMD64="${SUBJACK_SHA256_AMD64:-632bd003cd97deb77f5ce5bd4a8d9fe5e08668eb5a2016ea6c01c45e7f472a2a}"
SUBJACK_SHA256_ARM64="${SUBJACK_SHA256_ARM64:-686ae108c5605adac99e71ab3260740eef736a5f48b1a74e3c18907c3b2029e5}"
# PEASS-ng tags by date, not semver; the tag is the pin.
PEASS_VERSION="${PEASS_VERSION:-20261202-1c3baba4}"
LINPEAS_SHA256_AMD64="${LINPEAS_SHA256_AMD64:-535708c51f49cecb488321b905313123ba3b841b4ed410122af2ae22385b9429}"
LINPEAS_SHA256_ARM64="${LINPEAS_SHA256_ARM64:-ac9caba96e75289459e0a3aa4a63034b50fe1887ef30f8dc816a8d31420d446d}"
WINPEAS_SHA256="${WINPEAS_SHA256:-8cbae3b0ac3e7a40ea9aa2cc5c8296af025c918788031104aa17f988a7f73e0b}"
# mimikatz: Windows PE, so staged as a file for upload, never executed here.
# Upstream has no semver and no release since 2022; tag pin is the whole story.
MIMIKATZ_VERSION="${MIMIKATZ_VERSION:-2.2.0-20220919}"
MIMIKATZ_SHA256="${MIMIKATZ_SHA256:-7accd179e8a6b2fc907e7e8d087c52a7f48084852724b03d25bebcada1acbca5}"
# Credential-dumping parsers, all pure python, all pinned.
PYPYKATZ_VERSION="${PYPYKATZ_VERSION:-0.6.13}"
LSASSY_VERSION="${LSASSY_VERSION:-3.1.16}"
DONPAPI_VERSION="${DONPAPI_VERSION:-2.0.1}"
# impacket pinned: donpapi 2.0.1 caps impacket<0.12.0, and 0.11.0 ships a
# smaller console-script set (no dpapidump/dacledit/owneredit/regsecrets/
# GetLAPSPassword), so an unpinned resolve silently drops tools the
# credential-dumping skill names. donpapi gets its own venv below.
IMPACKET_VERSION="${IMPACKET_VERSION:-0.13.1}"
# pwsh + Monkey365: Monkey365 is a PowerShell module that reads M365/Entra/Azure
# configuration over the Graph and ARM APIs. packages.microsoft.com publishes no
# arm64 powershell package, so the GitHub tarball is the only both-arch path.
PWSH_VERSION="${PWSH_VERSION:-7.4.22}"
PWSH_SHA256_X64="${PWSH_SHA256_X64:-9de443bef974f219c98a33b0f4096aace7f30b42188f37a1b14c5da7e82c8a6a}"
PWSH_SHA256_ARM64="${PWSH_SHA256_ARM64:-ef95973facf60cf735f6d8caef3383394b9e8200cbd078d6068f7e14ca6b9078}"
MONKEY365_COMMIT="${MONKEY365_COMMIT:-1175c657b909b09541abbdc26efe14473fd9582f}"
# build-essential + python3-dev: netexec depends on netifaces, which ships no
# wheel for this interpreter, so pip compiles it. Builder stage only, so the
# toolchain never reaches the runtime image.
# gnupg: gpgv verifies the metasploit InRelease, so the msf fetch is anchored to a
# signed Release instead of a filename that expires nightly.
apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl git unzip dpkg zstd gnupg \
      python3-venv pipx default-jre-headless \
      build-essential python3-dev \
      libicu72 libssl3 \
      golang-go \
    && rm -rf /var/lib/apt/lists/*
set -eux; \
    case "${TARGETARCH:-amd64}" in \
      amd64) PD_ARCH=amd64; FFUF_ARCH=amd64; DALFOX_ARCH=x86_64; \
      FEROXBUSTER_ARCH=x86_64; FEROXBUSTER_EXT=tar.gz; FEROXBUSTER_SUM="$FEROXBUSTER_SHA256_AMD64"; \
      NUCLEI_SUM="$NUCLEI_SHA256_AMD64"; HTTPX_SUM="$HTTPX_SHA256_AMD64"; \
             SUBFINDER_SUM="$SUBFINDER_SHA256_AMD64"; KATANA_SUM="$KATANA_SHA256_AMD64"; \
             FFUF_SUM="$FFUF_SHA256_AMD64"; DALFOX_SUM="$DALFOX_SHA256_AMD64"; \
             DNSX_SUM="$DNSX_SHA256_AMD64"; NAABU_SUM="$NAABU_SHA256_AMD64"; \
             TLSX_SUM="$TLSX_SHA256_AMD64"; CDNCHECK_SUM="$CDNCHECK_SHA256_AMD64"; \
             AMASS_SUM="$AMASS_SHA256_AMD64"; \
             SLIVER_SERVER_SUM="$SLIVER_SERVER_SHA256_AMD64"; SLIVER_CLIENT_SUM="$SLIVER_CLIENT_SHA256_AMD64"; \
             SUBJACK_SUM="$SUBJACK_SHA256_AMD64"; LINPEAS_SUM="$LINPEAS_SHA256_AMD64"; \
             PWSH_ARCH=x64; PWSH_SUM="$PWSH_SHA256_X64" ;; \
      arm64) PD_ARCH=arm64; FFUF_ARCH=arm64; DALFOX_ARCH=aarch64; \
      FEROXBUSTER_ARCH=aarch64; FEROXBUSTER_EXT=zip; FEROXBUSTER_SUM="$FEROXBUSTER_SHA256_ARM64"; \
      NUCLEI_SUM="$NUCLEI_SHA256_ARM64"; HTTPX_SUM="$HTTPX_SHA256_ARM64"; \
             SUBFINDER_SUM="$SUBFINDER_SHA256_ARM64"; KATANA_SUM="$KATANA_SHA256_ARM64"; \
             FFUF_SUM="$FFUF_SHA256_ARM64"; DALFOX_SUM="$DALFOX_SHA256_ARM64"; \
             DNSX_SUM="$DNSX_SHA256_ARM64"; NAABU_SUM="$NAABU_SHA256_ARM64"; \
             TLSX_SUM="$TLSX_SHA256_ARM64"; CDNCHECK_SUM="$CDNCHECK_SHA256_ARM64"; \
             AMASS_SUM="$AMASS_SHA256_ARM64"; \
             SLIVER_SERVER_SUM="$SLIVER_SERVER_SHA256_ARM64"; SLIVER_CLIENT_SUM="$SLIVER_CLIENT_SHA256_ARM64"; \
             SUBJACK_SUM="$SUBJACK_SHA256_ARM64"; LINPEAS_SUM="$LINPEAS_SHA256_ARM64"; \
             PWSH_ARCH=arm64; PWSH_SUM="$PWSH_SHA256_ARM64" ;; \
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
    fetch "$gh/epi052/feroxbuster/releases/download/$FEROXBUSTER_VERSION" \
      "${FEROXBUSTER_ARCH}-linux-feroxbuster.${FEROXBUSTER_EXT}" "$FEROXBUSTER_SUM" feroxbuster; \
    GOBIN=/out go install "github.com/tomnomnom/assetfinder@$ASSETFINDER_VERSION"; \
    [ -x /out/assetfinder ] || { echo "assetfinder build failed" >&2; exit 1; }; \
    git clone --quiet --depth 1 --branch "$SQLMAP_VERSION" https://github.com/sqlmapproject/sqlmap /opt/sqlmap; \
    commit="$(git -C /opt/sqlmap rev-parse HEAD)"; \
    if [ "$commit" != "$SQLMAP_COMMIT" ]; then echo "sqlmap commit mismatch: want $SQLMAP_COMMIT got $commit" >&2; exit 1; fi; \
    rm -rf /opt/sqlmap/.git; \
    git init -q /opt/exploitdb; \
    git -C /opt/exploitdb remote add origin https://gitlab.com/exploit-database/exploitdb; \
    git -C /opt/exploitdb fetch -q --depth 1 origin "$EXPLOITDB_COMMIT"; \
    git -C /opt/exploitdb checkout -q FETCH_HEAD; \
    rm -rf /opt/exploitdb/.git; \
    [ -x /opt/exploitdb/searchsploit ] || { echo "searchsploit missing" >&2; exit 1; }

# ------------------------------------------------------- metasploit bundle ---
# The omnibus .deb carries its own ruby and gems under /opt/metasploit-framework,
# so it needs no Depends and no system ruby. Extracted, not installed: dpkg -i
# would run maintainer scripts against a rootfs the worker never writes to.
#
# The .deb name embeds a nightly build stamp and the previous build is deleted, so
# it is resolved at build time from the signed index rather than pinned here:
#   1. fetch InRelease + the signing key, verify the signature with gpgv against a
#      key that IS pinned (its digest and fingerprint are in the header above)
#   2. read the .deb's SHA256 out of Release, which the verified InRelease covers
#   3. read the live Filename + SHA256 out of Packages, which Release covers
#   4. download, re-check that digest, extract
# Every step is anchored to Rapid7's signing key. A rotated key fails at (1) with a
# message naming the key, not at (3) with an opaque 403.
#
# amd64 only in this image: the repo now publishes arm64 .debs, but pulling a
# second 400 MB bundle into the arm64 image is not a build the project deploys.
if [ "${TARGETARCH:-amd64}" = amd64 ]; then
  set -eux; \
    curl -fsSL https://apt.metasploit.com/metasploit-framework.gpg.key -o /tmp/msf-signing.asc; \
    printf '%s\n' "$MSF_KEY_SHA256  /tmp/msf-signing.asc" | sha256sum -c -; \
    gpg --batch --yes --dearmor -o /tmp/msf.keyring /tmp/msf-signing.asc; \
    curl -fsSL https://apt.metasploit.com/dists/buster/InRelease -o /tmp/msf-InRelease; \
    gpgv --keyring /tmp/msf.keyring /tmp/msf-InRelease || { \
      echo "metasploit InRelease failed signature verification against the pinned key (fingerprint expected $MSF_KEY_FINGERPRINT); the repo key was rotated — update MSF_KEY_SHA256 and MSF_KEY_FINGERPRINT" >&2; exit 1; }; \
    sed -e '1,/^$/d' -e '/^-----BEGIN PGP SIGNATURE/,$d' /tmp/msf-InRelease > /tmp/msf-Release; \
    want_packages="$(awk '/^SHA256:/{s=1;next} /^[A-Za-z]/{s=0} s && $3 == "main/binary-amd64/Packages" {print $1; exit}' /tmp/msf-Release)"; \
    [ -n "$want_packages" ] || { echo "metasploit Release does not list main/binary-amd64/Packages" >&2; exit 1; }; \
    curl -fsSL https://apt.metasploit.com/dists/buster/main/binary-amd64/Packages -o /tmp/msf-Packages; \
    got_packages="$(sha256sum /tmp/msf-Packages | cut -d' ' -f1)"; \
    if [ "$want_packages" != "$got_packages" ]; then echo "metasploit Packages digest mismatch: Release says $want_packages, got $got_packages" >&2; exit 1; fi; \
    asset="$(awk -F': ' '/^Filename:/{print $2; exit}' /tmp/msf-Packages)"; \
    want_deb="$(awk -F': ' '/^SHA256:/{print $2; exit}' /tmp/msf-Packages)"; \
    [ -n "$asset" ] && [ -n "$want_deb" ] || { echo "metasploit Packages is missing Filename or SHA256" >&2; exit 1; }; \
    case "$asset" in *..*) echo "refusing traversal in Package Filename: $asset" >&2; exit 1 ;; esac; \
    curl -fsSL "https://apt.metasploit.com/$asset" -o /tmp/msf.deb; \
    got_deb="$(sha256sum /tmp/msf.deb | cut -d' ' -f1)"; \
    if [ "$want_deb" != "$got_deb" ]; then echo "checksum mismatch for $asset: Packages says $want_deb got $got_deb" >&2; exit 1; fi; \
    dpkg-deb -x /tmp/msf.deb /tmp/msf; \
    mv /tmp/msf/opt/metasploit-framework /opt/metasploit-framework; \
    rm -rf /tmp/msf.deb /tmp/msf /tmp/msf-*; \
    for b in msfconsole msfvenom; do \
    [ -x "/opt/metasploit-framework/bin/$b" ] || { echo "$b missing" >&2; exit 1; }; done
else
  # Empty dir so the downstream COPY --from=tools never fails on arm64.
  mkdir -p /opt/metasploit-framework
fi

# ------------------------------------------ skill-named tooling (see skills/) ---
# Every binary below is named by a shipped SKILL.md. Same rules as above: pinned
# version, pinned per-arch digest, install under /opt (rootfs is read-only at
# runtime and HOME is not writable), wrapper in /out.
INTERACTSH_VERSION="${INTERACTSH_VERSION:-v1.4.1}"
INTERACTSH_SHA256_AMD64="${INTERACTSH_SHA256_AMD64:-1b7e2f1c2f61b36b8d3ce9857f0f338ad7dba47c32274465c77e868bcbc5eeeb}"
INTERACTSH_SHA256_ARM64="${INTERACTSH_SHA256_ARM64:-53cb19b97fa39ffe152903f61ca0359a2a98b413e9d1d78250d604f0f4308579}"
GOWITNESS_VERSION="${GOWITNESS_VERSION:-3.2.2}"
GOWITNESS_SHA256_AMD64="${GOWITNESS_SHA256_AMD64:-063ac21063ec96992a9bd7216bf05b3e96afa01a05e1a908490a2b42f573a12a}"
GOWITNESS_SHA256_ARM64="${GOWITNESS_SHA256_ARM64:-207f4abd2e6129f601346e44a3768e0549dd39a4498ee8602b1774b1a100c477}"
KERBRUTE_VERSION="${KERBRUTE_VERSION:-v1.0.3}"
KERBRUTE_SHA256_AMD64="${KERBRUTE_SHA256_AMD64:-710a9d2653c8bd3689e451778dab9daec0de4c4c75f900788ccf23ef254b122a}"
# WAF / rate-limit evasion set. x8 publishes amd64 only (gz, no arm64
# asset) so it is arch-gated like kerbrute. byp4xx has no releases and no
# tags: pin the main head commit and build the single stdlib-only .go file.
# WhatWaf resolves content/{plugins,tampers,files} relative to CWD, so its
# wrapper cd's into /opt/whatwaf first (rootfs is read-only at runtime).
X8_VERSION="${X8_VERSION:-v4.3.0}"
X8_SHA256_AMD64="${X8_SHA256_AMD64:-b3e54da4c0cc62163a3485addea6671368ee69342ea5740e56d6d6112196bd0e}"
NOMORE403_VERSION="${NOMORE403_VERSION:-v2.0.1}"
NOMORE403_SHA256_AMD64="${NOMORE403_SHA256_AMD64:-8e9758de82fd43196f96aeb1cd3d6048ade9253722a090a742f61067b278eadd}"
NOMORE403_SHA256_ARM64="${NOMORE403_SHA256_ARM64:-aab5362c871bac0072c085d01b2bfd450513efcdefd865834d56924e17d408d0}"
CRLFUZZ_VERSION="${CRLFUZZ_VERSION:-v1.4.1}"
CRLFUZZ_SHA256_AMD64="${CRLFUZZ_SHA256_AMD64:-033e97108f1ead4dbd810843316ca3eb9e7be48bb27e058010bd3d919a0a6235}"
CRLFUZZ_SHA256_ARM64="${CRLFUZZ_SHA256_ARM64:-6f0de652a71827329dbcab504702e4a4464611c99fca2fd1ebd4ed062c58f060}"
CLOUDFLARED_VERSION="${CLOUDFLARED_VERSION:-2026.12.0}"
CLOUDFLARED_SHA256_AMD64="${CLOUDFLARED_SHA256_AMD64:-55a73f40dfac9bee4a3bde83d8e8ff9364ba35816c4921adca949dc4fb9ba3ef}"
CLOUDFLARED_SHA256_ARM64="${CLOUDFLARED_SHA256_ARM64:-113022beb797eb4bb1fa4a32f451aac7ea013dbfad1a55ee22b59c424bf2d373}"
# b337580, not the newer d0c8199: that commit adds a duplicate wg/verbose
# declaration and an unused net/http import, so it does not compile.
BYP4XX_COMMIT="${BYP4XX_COMMIT:-b337580a3a62f9af604ad29e12161573bf3c36ed}"
WHATWAF_COMMIT="${WHATWAF_COMMIT:-20d42bfc4a69e0087844924817e194c5b9233d9e}"
JADX_VERSION="${JADX_VERSION:-v1.5.7}"
JADX_SHA256="${JADX_SHA256:-1755e4242ade71a077438723689f404079592ec7764a3a0572f98fef94ebcbf3}"
KUBECTL_VERSION="${KUBECTL_VERSION:-v1.37.3}"
KUBECTL_SHA256_AMD64="${KUBECTL_SHA256_AMD64:-9a1b55af2795b25dd288dbef62387db9b5530087ab918d28c6ad067f2e3cb07c}"
KUBECTL_SHA256_ARM64="${KUBECTL_SHA256_ARM64:-da160b41491cc5c5e575d78bb665810fb900f70fad666d834094b24ec56d304f}"
CHISEL_VERSION="${CHISEL_VERSION:-v1.12.0}"
CHISEL_SHA256_AMD64="${CHISEL_SHA256_AMD64:-f3f180f1d93aa72cce4e6386f98cc06569a0146fbd65eb4423cf83e6434bcfe6}"
CHISEL_SHA256_ARM64="${CHISEL_SHA256_ARM64:-2ec6152cd2c74fe0146d4d79e4e7aa174521368c56e433d55e023a92ea404ec3}"
LIGOLO_VERSION="${LIGOLO_VERSION:-v0.9.2}"
LIGOLO_AGENT_SHA256_AMD64="${LIGOLO_AGENT_SHA256_AMD64:-714534917a4a58812669619667cc57dfad03d34d0de5b0d7c468d76819f84111}"
LIGOLO_AGENT_SHA256_ARM64="${LIGOLO_AGENT_SHA256_ARM64:-94c5d3b1eca9f352a770599c0e4487299d832e6de2dad891dbd2041d56a0fd7d}"
LIGOLO_PROXY_SHA256_AMD64="${LIGOLO_PROXY_SHA256_AMD64:-6c683c403502d366276595197749e620c975908dae7314c21079ec8ebee4e5d0}"
LIGOLO_PROXY_SHA256_ARM64="${LIGOLO_PROXY_SHA256_ARM64:-6430178776bb9efc451a62f6c468fa482c2aded84d10f64f637bfabd0fd8e7ac}"
YSOSERIAL_VERSION="${YSOSERIAL_VERSION:-v0.0.6}"
YSOSERIAL_SHA256="${YSOSERIAL_SHA256:-2c9bddd6a1a4ec66c1078ea97dacb61eb66d1c41aec7b6d21e3c72214ce170f1}"
ROCKYOU_SHA256="${ROCKYOU_SHA256:-6dfa76aa0e02303994fd1062d0ac983f0b69ece5474d85a5bba36362e19c1076}"
NEXEC_COMMIT="${NEXEC_COMMIT:-f271609f5d3d59f3c7cb43246030cb09e19cd0d5}"
JWT_TOOL_COMMIT="${JWT_TOOL_COMMIT:-3bc7407cf2222d6a821dcc19c776e5a1b1cb9a9b}"
ENUM4LINUX_NG_COMMIT="${ENUM4LINUX_NG_COMMIT:-288826fd9ee89b61d846e59f17b77bae4fb671ee}"
GOPHERUS_COMMIT="${GOPHERUS_COMMIT:-90a2fd5799342bbd493966ed95ed2489068ea568}"
SSRFMAP_COMMIT="${SSRFMAP_COMMIT:-290e07d75c52d68e021b6d0b4200c2a41ea20365}"
# Bare-binary assets (no archive) need their own helper: fetch() assumes tar.
fetchbin() { url="$1"; want="$2"; name="$3"; \
  curl -fsSL "$url" -o "/tmp/$name"; \
  if [ -z "$want" ]; then echo "no pinned digest $name" >&2; exit 1; fi; \
  got="$(sha256sum "/tmp/$name" | cut -d' ' -f1)"; \
  if [ "$want" != "$got" ]; then echo "checksum mismatch $name: want $want got $got" >&2; exit 1; fi; \
  install -m 0755 "/tmp/$name" "/out/$name"; rm -f "/tmp/$name"; }

# gitpin() checks out one exact commit, so a moved branch head cannot drift the
# build the way a --depth 1 clone of a branch can.
gitpin() { repo="$1"; commit="$2"; dest="$3"; \
  git init -q "$dest"; \
  git -C "$dest" remote add origin "$repo"; \
  git -C "$dest" fetch -q --depth 1 origin "$commit"; \
  git -C "$dest" checkout -q FETCH_HEAD; \
  rm -rf "$dest/.git"; }

case "${TARGETARCH:-amd64}" in
amd64) INTERACTSH_SUM="$INTERACTSH_SHA256_AMD64"; GOWITNESS_SUM="$GOWITNESS_SHA256_AMD64"; \
       KUBECTL_SUM="$KUBECTL_SHA256_AMD64"; CHISEL_SUM="$CHISEL_SHA256_AMD64"; \
       LIGOLO_AGENT_SUM="$LIGOLO_AGENT_SHA256_AMD64"; LIGOLO_PROXY_SUM="$LIGOLO_PROXY_SHA256_AMD64"; \
       NOMORE403_SUM="$NOMORE403_SHA256_AMD64"; CRLFUZZ_SUM="$CRLFUZZ_SHA256_AMD64"; \
       CLOUDFLARED_SUM="$CLOUDFLARED_SHA256_AMD64" ;;
arm64) INTERACTSH_SUM="$INTERACTSH_SHA256_ARM64"; GOWITNESS_SUM="$GOWITNESS_SHA256_ARM64"; \
       KUBECTL_SUM="$KUBECTL_SHA256_ARM64"; CHISEL_SUM="$CHISEL_SHA256_ARM64"; \
       LIGOLO_AGENT_SUM="$LIGOLO_AGENT_SHA256_ARM64"; LIGOLO_PROXY_SUM="$LIGOLO_PROXY_SHA256_ARM64"; \
       NOMORE403_SUM="$NOMORE403_SHA256_ARM64"; CRLFUZZ_SUM="$CRLFUZZ_SHA256_ARM64"; \
       CLOUDFLARED_SUM="$CLOUDFLARED_SHA256_ARM64" ;;
*) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;;
esac

set -eux; \
    fetch "$gh/projectdiscovery/interactsh/releases/download/$INTERACTSH_VERSION" \
      "interactsh-client_${INTERACTSH_VERSION#v}_linux_${PD_ARCH}.zip" "$INTERACTSH_SUM" interactsh-client; \
    fetchbin "$gh/sensepost/gowitness/releases/download/$GOWITNESS_VERSION/gowitness-${GOWITNESS_VERSION}-linux-${PD_ARCH}" \
      "$GOWITNESS_SUM" gowitness; \
    fetchbin "https://dl.k8s.io/release/$KUBECTL_VERSION/bin/linux/${PD_ARCH}/kubectl" "$KUBECTL_SUM" kubectl; \
    curl -fsSL "$gh/skylot/jadx/releases/download/$JADX_VERSION/jadx-${JADX_VERSION#v}.zip" -o /tmp/jadx.zip; \
    got="$(sha256sum /tmp/jadx.zip | cut -d' ' -f1)"; \
    if [ "$JADX_SHA256" != "$got" ]; then echo "checksum mismatch jadx: want $JADX_SHA256 got $got" >&2; exit 1; fi; \
    rm -rf /opt/jadx; mkdir -p /opt/jadx; \
    unzip -q /tmp/jadx.zip -d /opt/jadx; rm -f /tmp/jadx.zip; \
    [ -f /opt/jadx/bin/jadx ] || { echo "jadx layout changed" >&2; exit 1; }; \
    printf '#!/bin/sh\nexec /opt/jadx/bin/jadx "$@"\n' > /out/jadx; chmod 0755 /out/jadx; \
    mkdir -p /opt/ysoserial; \
    curl -fsSL "$gh/frohoff/ysoserial/releases/download/$YSOSERIAL_VERSION/ysoserial-all.jar" -o /opt/ysoserial/ysoserial-all.jar; \
    got="$(sha256sum /opt/ysoserial/ysoserial-all.jar | cut -d' ' -f1)"; \
    if [ "$YSOSERIAL_SHA256" != "$got" ]; then echo "checksum mismatch ysoserial: want $YSOSERIAL_SHA256 got $got" >&2; exit 1; fi; \
    printf '#!/bin/sh\nexec java -jar /opt/ysoserial/ysoserial-all.jar "$@"\n' > /out/ysoserial; chmod 0755 /out/ysoserial; \
    mkdir -p /opt/wordlists; \
    curl -fsSL "https://github.com/brannondorsey/naive-hashcat/releases/download/data/rockyou.txt" -o /opt/wordlists/rockyou.txt; \
    got="$(sha256sum /opt/wordlists/rockyou.txt | cut -d' ' -f1)"; \
    if [ "$ROCKYOU_SHA256" != "$got" ]; then echo "checksum mismatch rockyou: want $ROCKYOU_SHA256 got $got" >&2; exit 1; fi; \
    chmod -R a+rX /opt/jadx /opt/ysoserial /opt/wordlists

# --------------------------------------------------------- pivoting / tunneling ---
    # chisel and ligolo-ng: the only real tunnel transports. socat+proxychains4
    # cover a single hop; neither survives a second pivot or gives a SOCKS entry
    # point into a network the worker cannot route to. Both are single static Go
    # binaries, so they ship as plain /out wrappers like the rest.
    set -eux; \
    curl -fsSL "$gh/jpillora/chisel/releases/download/$CHISEL_VERSION/chisel_${CHISEL_VERSION#v}_linux_${PD_ARCH}.gz" -o /tmp/chisel.gz; \
    got="$(sha256sum /tmp/chisel.gz | cut -d' ' -f1)"; \
    if [ "$CHISEL_SUM" != "$got" ]; then echo "checksum mismatch chisel: want $CHISEL_SUM got $got" >&2; exit 1; fi; \
    gunzip -c /tmp/chisel.gz > /out/chisel; chmod 0755 /out/chisel; rm -f /tmp/chisel.gz; \
    [ -x /out/chisel ] || { echo "chisel not executable" >&2; exit 1; }; \
    for part in agent proxy; do \
      asset="ligolo-ng_${part}_${LIGOLO_VERSION#v}_linux_${PD_ARCH}.tar.gz"; \
      curl -fsSL "$gh/nicocha30/ligolo-ng/releases/download/$LIGOLO_VERSION/$asset" -o "/tmp/$asset"; \
      if [ "$part" = agent ]; then want="$LIGOLO_AGENT_SUM"; else want="$LIGOLO_PROXY_SUM"; fi; \
      got="$(sha256sum "/tmp/$asset" | cut -d' ' -f1)"; \
      if [ "$want" != "$got" ]; then echo "checksum mismatch $asset: want $want got $got" >&2; exit 1; fi; \
      rm -rf /tmp/lig; mkdir -p /tmp/lig; \
      tar -xzf "/tmp/$asset" -C /tmp/lig; \
      install -m 0755 "/tmp/lig/$part" "/out/ligolo-$part"; \
      rm -rf "/tmp/$asset" /tmp/lig; \
      [ -x "/out/ligolo-$part" ] || { echo "ligolo-$part missing" >&2; exit 1; }; \
    done

# ------------------------------------------- C2 / takeover / local privesc ---
# sliver: the C2. It mints its own implants (mtls/https/dns/wg) so a staged
# payload needs no msfvenom round-trip, and the client drives the server over
# gRPC. Both halves ship; the server is started by the worker on demand.
set -eux; \
    for part in server client; do \
      if [ "$part" = server ]; then want="$SLIVER_SERVER_SUM"; else want="$SLIVER_CLIENT_SUM"; fi; \
      curl -fsSL "$gh/BishopFox/sliver/releases/download/$SLIVER_VERSION/sliver-${part}_linux-${PD_ARCH}" -o "/tmp/sliver-$part"; \
      got="$(sha256sum "/tmp/sliver-$part" | cut -d' ' -f1)"; \
      if [ "$want" != "$got" ]; then echo "checksum mismatch sliver-$part: want $want got $got" >&2; exit 1; fi; \
      install -m 0755 "/tmp/sliver-$part" "/out/sliver-$part"; rm -f "/tmp/sliver-$part"; \
      [ -x "/out/sliver-$part" ] || { echo "sliver-$part missing" >&2; exit 1; }; \
    done; \
    fetchbin "$gh/haccer/subjack/releases/download/$SUBJACK_VERSION/subjack-linux-${PD_ARCH}" \
      "$SUBJACK_SUM" subjack; \
    fetchbin "$gh/peass-ng/PEASS-ng/releases/download/$PEASS_VERSION/linpeas_linux_${PD_ARCH}" \
      "$LINPEAS_SUM" linpeas; \
    fetchbin "$gh/peass-ng/PEASS-ng/releases/download/$PEASS_VERSION/winPEASx64.exe" \
      "$WINPEAS_SHA256" winPEASx64.exe

# mimikatz: Windows PE, uploaded to the target and run there. The trunk zip holds
# both arches under x64/ and Win32/ with the same filename, so fetch() cannot be
# used (it installs by name and the two would collide). Rename on install.
rm -rf /tmp/mk; mkdir -p /tmp/mk
curl -fsSL "$gh/gentilkiwi/mimikatz/releases/download/$MIMIKATZ_VERSION/mimikatz_trunk.zip" -o /tmp/mk/mk.zip
got="$(sha256sum /tmp/mk/mk.zip | cut -d' ' -f1)"
if [ "$MIMIKATZ_SHA256" != "$got" ]; then echo "checksum mismatch mimikatz: want $MIMIKATZ_SHA256 got $got" >&2; exit 1; fi
unzip -q /tmp/mk/mk.zip -d /tmp/mk/x
install -m 0755 /tmp/mk/x/x64/mimikatz.exe /out/mimikatz.exe
install -m 0755 /tmp/mk/x/Win32/mimikatz.exe /out/mimikatz32.exe
rm -rf /tmp/mk
[ -f /out/mimikatz.exe ] || { echo "mimikatz.exe not staged" >&2; exit 1; }
[ -f /out/mimikatz32.exe ] || { echo "mimikatz32.exe not staged" >&2; exit 1; }

# pwsh + Monkey365: cloud config assessment for M365/Entra/Azure. The tarball
# extracts flat, so the binary lands at /opt/pwsh/pwsh and /out/pwsh is a
# symlink. Monkey365 is imported by absolute path; the wrapper splats argv into
# Invoke-Monkey365 so the agent passes -Instance/-Environment/-ExportPath as-is.
set -eux; \
    rm -rf /tmp/pw; mkdir -p /tmp/pw /opt/pwsh; \
    curl -fsSL "$gh/PowerShell/PowerShell/releases/download/v$PWSH_VERSION/powershell-$PWSH_VERSION-linux-$PWSH_ARCH.tar.gz" -o /tmp/pw/p.tgz; \
    got="$(sha256sum /tmp/pw/p.tgz | cut -d' ' -f1)"; \
    if [ "$PWSH_SUM" != "$got" ]; then echo "checksum mismatch pwsh: want $PWSH_SUM got $got" >&2; exit 1; fi; \
    tar -xzf /tmp/pw/p.tgz -C /opt/pwsh; \
    chmod 0755 /opt/pwsh/pwsh; \
    ln -sf /opt/pwsh/pwsh /out/pwsh; \
    rm -rf /tmp/pw; \
    [ -x /out/pwsh ] || { echo "pwsh not staged" >&2; exit 1; }; \
    gitpin https://github.com/silverhack/monkey365 "$MONKEY365_COMMIT" /opt/monkey365; \
    printf 'Import-Module /opt/monkey365/src/monkey365\nInvoke-Monkey365 @args\n' > /opt/monkey365/run.ps1; \
    printf '#!/bin/sh\nexec /opt/pwsh/pwsh -NoProfile -NonInteractive -File /opt/monkey365/run.ps1 "$@"\n' > /out/monkey365; \
    chmod 0755 /out/monkey365; \
    chmod -R a+rX /opt/pwsh /opt/monkey365

# kerbrute publishes amd64 only. Bare binary in /out, so no /opt tree.
if [ "${TARGETARCH:-amd64}" = amd64 ]; then
  fetchbin "$gh/ropnop/kerbrute/releases/download/$KERBRUTE_VERSION/kerbrute_linux_amd64" \
    "$KERBRUTE_SHA256_AMD64" kerbrute
  [ -x /out/kerbrute ] || { echo "kerbrute not staged" >&2; exit 1; }
fi

# ------------------------------------------- WAF / rate-limit evasion set ---
set -eux; \
    fetchbin "$gh/devploit/nomore403/releases/download/$NOMORE403_VERSION/nomore403_linux_${PD_ARCH}" \
      "$NOMORE403_SUM" nomore403; \
    fetch "$gh/dwisiswant0/crlfuzz/releases/download/$CRLFUZZ_VERSION" \
      "crlfuzz_${CRLFUZZ_VERSION#v}_linux_${PD_ARCH}.tar.gz" "$CRLFUZZ_SUM" crlfuzz; \
    fetchbin "$gh/cloudflare/cloudflared/releases/download/$CLOUDFLARED_VERSION/cloudflared-linux-${PD_ARCH}" \
      "$CLOUDFLARED_SUM" cloudflared

# x8 publishes amd64 only, gz-wrapped. Same gate as kerbrute.
if [ "${TARGETARCH:-amd64}" = amd64 ]; then
  set -eux; \
    curl -fsSL "$gh/Sh1Yo/x8/releases/download/$X8_VERSION/x86_64-linux-x8.gz" -o /tmp/x8.gz; \
    got="$(sha256sum /tmp/x8.gz | cut -d' ' -f1)"; \
    if [ "$X8_SHA256_AMD64" != "$got" ]; then echo "checksum mismatch x8: want $X8_SHA256_AMD64 got $got" >&2; exit 1; fi; \
    gunzip -c /tmp/x8.gz > /out/x8; chmod 0755 /out/x8; rm -f /tmp/x8.gz; \
    [ -x /out/x8 ] || { echo "x8 not staged" >&2; exit 1; }
fi

# byp4xx: no releases, no tags, single stdlib-only .go file. Build it, keep
# the templates/ tree next to the binary, wrapper cd's so os.Open("templates/…")
# resolves on the read-only rootfs.
set -eux; \
    gitpin https://github.com/lobuhi/byp4xx "$BYP4XX_COMMIT" /opt/byp4xx; \
    cd /opt/byp4xx; \
    go build -trimpath -ldflags='-s -w' -o /opt/byp4xx/byp4xx byp4xx.go; \
    cd /; \
    printf '#!/bin/sh\ncd /opt/byp4xx && exec /opt/byp4xx/byp4xx "$@"\n' > /out/byp4xx; \
    chmod 0755 /out/byp4xx; \
    [ -x /opt/byp4xx/byp4xx ] || { echo "byp4xx build failed" >&2; exit 1; }; \
    [ -f /opt/byp4xx/templates/verbs.txt ] || { echo "byp4xx templates missing" >&2; exit 1; }

# WhatWaf: py3-clean at this commit (raw_input shimmed). content/ is resolved
# from CWD, so the wrapper cd's; $HOME/.whatwaf/whatwaf.sqlite is created by
# lib/database.py on first run and HOME is a writable tmpfs at runtime.
set -eux; \
    gitpin https://github.com/Ekultek/WhatWaf "$WHATWAF_COMMIT" /opt/whatwaf; \
    printf '#!/bin/sh\ncd /opt/whatwaf && exec /opt/pytools/bin/python /opt/whatwaf/whatwaf "$@"\n' > /out/whatwaf; \
    chmod 0755 /out/whatwaf; \
    [ -f /opt/whatwaf/content/files/auth.key ] || { echo "whatwaf content missing" >&2; exit 1; }

# Python tooling: one shared venv under /opt, wrappers in /out. pipx for the
# three that ship console entry points (NetExec, frida-tools, objection).
set -eux; \
    python3 -m venv /opt/pytools; \
    /opt/pytools/bin/pip install --no-cache-dir -q \
      requests beautifulsoup4 pycryptodomex ldap3 pyyaml dnspython pysocks "impacket==$IMPACKET_VERSION" \
    "pypykatz==$PYPYKATZ_VERSION" "lsassy==$LSASSY_VERSION" \
      termcolor cprint ratelimit; \
    # impacket ships its console scripts as .data/scripts/*.py, which pip drops in
    # the venv bin. Wrap every one out to /out by bare name. Generic loop, not a
    # hardcoded list: impacket adds scripts between releases and a fixed list
    # silently rots. Only impacket puts .py in this venv, so the glob is exact.
    # ping.py and smbclient.py collide with real binaries: /out is copied to
    # /usr/local/bin, which precedes /usr/bin in PATH, so a bare wrapper shadows
    # iputils-ping and samba's smbclient. impacket's ping takes <src> <dst> (so
    # `ping -c 4 host` parses -c as the source IP and dies in inet_aton) and its
    # smbclient has no -L/-U. Keep both reachable under the impacket- prefix only.
    for f in /opt/pytools/bin/*.py; do \
      s="$(basename "$f" .py)"; \
      if [ "$s" = ping ] || [ "$s" = smbclient ]; then \
        printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/pytools/bin/%s.py "$@"\n' "$s" > "/out/impacket-$s"; \
        continue; \
      fi; \
      printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/pytools/bin/%s.py "$@"\n' "$s" > "/out/$s"; \
      ln -sf "$s" "/out/impacket-$s"; \
    done; \
    # Same for the two creds parsers: their console scripts land in the venv bin.
    for s in pypykatz lsassy; do \
      [ -x "/opt/pytools/bin/$s" ] || { echo "$s console script missing" >&2; exit 1; }; \
      printf '#!/bin/sh\nexec /opt/pytools/bin/%s "$@"\n' "$s" > "/out/$s"; \
    done; \
    for f in /opt/pytools/bin/*.py; do s="$(basename "$f" .py)"; [ -e "/out/$s" ] && chmod 0755 "/out/$s"; done; \
    chmod 0755 /out/impacket-ping /out/impacket-smbclient /out/pypykatz /out/lsassy; \
    # donpapi gets its own venv: it caps impacket<0.12.0, which would drag the
    # shared venv back to 0.11.0 and drop the newer impacket scripts.
    python3 -m venv /opt/donpapi; \
    /opt/donpapi/bin/pip install --no-cache-dir -q "donpapi==$DONPAPI_VERSION"; \
    [ -x /opt/donpapi/bin/donpapi ] || { echo "donpapi console script missing" >&2; exit 1; }; \
    printf '#!/bin/sh\nexec /opt/donpapi/bin/donpapi "$@"\n' > /out/donpapi; \
    chmod 0755 /out/donpapi; \
    gitpin https://github.com/tarunkant/Gopherus "$GOPHERUS_COMMIT" /opt/gopherus; \
    gitpin https://github.com/swisskyrepo/SSRFmap "$SSRFMAP_COMMIT" /opt/ssrfmap; \
    gitpin https://github.com/cddmp/enum4linux-ng "$ENUM4LINUX_NG_COMMIT" /opt/enum4linux-ng; \
    gitpin https://github.com/ticarpi/jwt_tool "$JWT_TOOL_COMMIT" /opt/jwt_tool; \
    gitpin https://github.com/Pennyw0rth/NetExec "$NEXEC_COMMIT" /opt/netexec; \
    gitpin https://github.com/vladko312/SSTImap "$SSTIMAP_COMMIT" /opt/sstimap; \
    gitpin https://github.com/commixproject/commix "$COMMIX_COMMIT" /opt/commix; \
    gitpin https://github.com/defparam/smuggler "$SMUGGLER_COMMIT" /opt/smuggler; \
    gitpin https://github.com/initstring/cloud_enum "$CLOUD_ENUM_COMMIT" /opt/cloud_enum; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/gopherus/gopherus.py "$@"\n' > /out/gopherus; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/ssrfmap/ssrfmap.py "$@"\n' > /out/ssrfmap; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/enum4linux-ng/enum4linux-ng.py "$@"\n' > /out/enum4linux-ng; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/jwt_tool/jwt_tool.py "$@"\n' > /out/jwt_tool; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/sstimap/sstimap.py "$@"\n' > /out/sstimap; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/commix/commix.py "$@"\n' > /out/commix; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/smuggler/smuggler.py "$@"\n' > /out/smuggler; \
    printf '#!/bin/sh\nexec /opt/pytools/bin/python /opt/cloud_enum/cloud_enum.py "$@"\n' > /out/cloud_enum; \
    chmod 0755 /out/gopherus /out/ssrfmap /out/enum4linux-ng /out/jwt_tool /out/sstimap /out/commix /out/smuggler /out/cloud_enum; \
    # jwt_tool imports ratelimit/termcolor/cprint at module load; a missing one is a
    # traceback on every invocation, not a warning. Assert the imports, not the file.
    /opt/pytools/bin/python -c 'import ratelimit, termcolor, cprint' || { echo "jwt_tool deps missing" >&2; exit 1; }; \
    # gitpin strips .git, so poetry-dynamic-versioning cannot read a tag; the
    # bypass var is the documented way to supply the version at build time.
    PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/out POETRY_DYNAMIC_VERSIONING_BYPASS=0.0.0 \
    pipx install --pip-args='--no-cache-dir' /opt/netexec; \
    # pipx 1.1.0 (bookworm) takes exactly one package per install; a second
    # argument is rejected as "unrecognized arguments". One call per package.
    PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/out pipx install --pip-args='--no-cache-dir' frida-tools; \
    PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/out pipx install --pip-args='--no-cache-dir' objection; \
    # AD tooling the active-directory skill names: certipy for ADCS, bloodhound-python
    # for the collector. Both are pipx console scripts, pinned by version.
    PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/out pipx install --pip-args='--no-cache-dir' "certipy-ad==$CERTIPY_VERSION"; \
    PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/out pipx install --pip-args='--no-cache-dir' "bloodhound==$BLOODHOUND_VERSION"; \
    chmod -R a+rX /opt/pytools /opt/donpapi /opt/pipx /opt/gopherus /opt/ssrfmap /opt/enum4linux-ng /opt/jwt_tool /opt/netexec /opt/sstimap /opt/commix /opt/smuggler /opt/cloud_enum /opt/byp4xx /opt/whatwaf; \
    for b in nuclei httpx subfinder katana amass dnsx naabu tlsx cdncheck ffuf dalfox \
    interactsh-client gowitness kubectl jadx ysoserial gopherus ssrfmap enum4linux-ng jwt_tool nxc frida objection \
    sstimap commix smuggler cloud_enum certipy bloodhound-python subjack linpeas \
    sliver-server sliver-client chisel ligolo-agent ligolo-proxy \
    secretsdump dpapi dpapidump getST getTGT GetNPUsers GetUserSPNs ticketer ticketConverter \
    goldenPac raiseChild regsecrets reg dacledit owneredit rbcd addcomputer changepasswd \
    lookupsid samrdump wmiexec psexec impacket-smbclient ntlmrelayx mssqlclient pypykatz lsassy donpapi \
    pwsh monkey365 nomore403 crlfuzz cloudflared byp4xx whatwaf; do \
    [ -x "/out/$b" ] || { echo "$b not staged" >&2; exit 1; }; done; \
    [ -f /out/winPEASx64.exe ] || { echo "winPEASx64.exe not staged" >&2; exit 1; }; \
    if [ "${TARGETARCH:-amd64}" = amd64 ]; then [ -x /out/x8 ] || { echo "x8 not staged" >&2; exit 1; }; fi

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

