# syntax=docker/dockerfile:1
#
# Multi-stage build: `docker compose up -d --build` (or `docker build .`) produces
# the complete image from source. No prebuilt binary in the build context is needed,
# so a fresh `git clone` builds — dist/ is git-ignored and is no longer required.
#
#   frontend (web) -> Go binary with embedded UI (build) -> runtime image
#
# The Go binary is produced by build.sh with the same flags the release workflow's
# binaries job uses, so the image binary and the published release binary come from
# one source.

# ---------------------------------------------------------------- frontend ---
# Pinned to the Node 22 line the CI/release workflows use. On the build platform
# only; the frontend static export is architecture-independent.
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim@sha256:be979e5523c76fa4d5ca4ebd3099078f220aa47ec39c48ad5b5df9314debd6eb AS web
ENV NEXT_TELEMETRY_DISABLED=1
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/ ./
RUN npm run build:static

# ------------------------------------------------------------- Go binary ---
# Pinned to the exact Go release go.mod requires. The official image sets
# GOTOOLCHAIN=local, so a floating 1.26 tag that lags go.mod fails the build;
# bump this together with the go line in go.mod. The binary is CGO-free, so this
# stage runs on the build platform and cross-compiles to $TARGETARCH without QEMU.
FROM --platform=$BUILDPLATFORM golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Reuse the frontend built above; build.sh skips its own frontend step.
COPY --from=web /src/web/out ./server/webui/dist
ARG ARTEX_VERSION=dev
ARG ARTEX_REVISION=
ARG TARGETOS
ARG TARGETARCH
# Same flags as the release binaries job (ARTEX_COMPRESS=0, -trimpath,
# -X main.version), driven through build.sh so there is one build path.
RUN ARTEX_SKIP_FRONTEND=1 \
    ARTEX_SKIP_NPM_CI=1 \
    ARTEX_COMPRESS=0 \
    ARTEX_OUTPUT=/out/artex \
    ARTEX_BUILD_VERSION="${ARTEX_VERSION}" \
    ARTEX_REVISION="${ARTEX_REVISION}" \
    bash ./build.sh --target "${TARGETOS:-linux}/${TARGETARCH:-amd64}"

# ------------------------------------------------------- third-party tools ---
# Web-recon toolbox (drost-community take 1, #100): pinned release binaries, staged
# on the build platform and copied into /usr/local/bin of the runtime image so hunt
# workers can run them directly through their Bash tool. Versions pinned per tool;
# upgrade deliberately.
#
# Every archive is verified against a SHA-256 written down here, per asset and per
# architecture, not against the *_checksums.txt of its own GitHub release. Checking
# against that file catches a corrupted or swapped download and a moved tag, but the
# digest and the artifact it describes come from the same publisher and the same
# release: a replacement asset and a replacement checksums file agree with each
# other and the build passes. Pinning the digest here moves that decision out of the
# build, so a swapped asset fails unless the diff that swaps it also changes the
# digest a reviewer reads.
#
# Cost: a version bump is now three edits inside scripts/install-recon-tools.sh
# (the version and the two digests), and a publisher re-uploading an asset under the
# same tag breaks the build until the digest is bumped on purpose. That is the trade: the build stops trusting the
# channel it downloads from.
#
# sqlmap has no release binaries: it is a shallow clone of a pinned tag, checked
# against the expected commit, which is the same idea.
FROM --platform=$BUILDPLATFORM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS tools
ARG TARGETARCH
# Versions, digests, the fetch/build steps and the template bake live in one
# script shared with the sandbox worker image, so both ship the same tools.
COPY scripts/install-recon-tools.sh /tmp/install-recon-tools.sh
RUN sh /tmp/install-recon-tools.sh

# ---------------------------------------------------------------- runtime ---
FROM python:3.12-slim-bookworm@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64
ARG TARGETARCH
ARG ARTEX_VERSION=dev
ARG ARTEX_REVISION=
LABEL org.opencontainers.image.title="ARTEX" \
      org.opencontainers.image.version="${ARTEX_VERSION}" \
      org.opencontainers.image.revision="${ARTEX_REVISION}"
# Common tools: ripgrep / curl / vim, plus a set of recon staples (add/remove as needed).
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates ripgrep curl wget vim git jq unzip xz-utils which \
    dnsutils iputils-ping smbclient netcat-openbsd inetutils-telnet whois nmap \
    arp-scan arping fping iproute2 netdiscover net-tools nfs-common \
    python3-impacket python3-paramiko python3-scapy rpcbind sqlite3 xxd \
    hashcat hydra john ncrack openssh-client ssh-audit sshpass \
    binutils file openssl binwalk checksec apktool mitmproxy \
    default-jre-headless ruby ruby-dev gcc make python3-venv pipx \
    python3.11 libicu72 libssl3 libssl-dev p7zip-full \
    && rm -rf /var/lib/apt/lists/*
# Python packages needed by agent-generated scripts
RUN pip install --no-cache-dir --break-system-packages \
      requests==2.33.1 \
      beautifulsoup4==4.14.3 \
      lxml==5.3.0 \
      urllib3==2.2.3 \
      pyyaml==6.0.2 \
      jinja2==3.1.6 \
      colorama==0.4.6 \
      tqdm==4.67.1 \
      httpx==0.28.1 \
      h2==4.1.0 \
      pycryptodome==3.21.0 \
      cryptography==46.0.3 \
      qrcode==8.0
# httpx/h2: HTTP/2 client for smuggling and desync probes. pycryptodome +
# cryptography: webhook signature forgery and JWT work. qrcode: QRIS payload
# decoding. The worker image inherits this block and adds only its own extras.
#
# requests, jinja2 and cryptography are held at exactly the versions dirsearch
# 0.5.0 hard-pins in Dockerfile.worker. That block runs a second pip pass over
# this image, so anything dirsearch pins would otherwise be silently upgraded
# after this one — a different requests in the worker than in the panel, which is
# how a bug reproduces in one and not the other. cryptography cannot stay at 44:
# pyopenssl 26.1.0 (dirsearch's pin) requires <48,>=46.
# Node 22 from the official nodejs.org tarball: bookworm's apt nodejs is 18,
# Playwright requires >=20, and 20 is end-of-life. 22 matches the CI and release
# workflows. Verified against a digest pinned here rather than against the fetched
# SHASUMS256.txt, for the reason given at the tools stage.
ARG NODE_VERSION=22.23.4
ARG NODE_SHA256_AMD64=1805bcd35e6815559bd2eb97db438d3fdb0eb3a5e6a977b7c1badca76337e9ce
ARG NODE_SHA256_ARM64=6287aa46b6c375d816e63ae66d024fbbfd70404825aabdfdf898a970871d2f4b
RUN set -eux; \
    case "${TARGETARCH:-amd64}" in \
      amd64) NODE_ARCH=x64; want="$NODE_SHA256_AMD64" ;; \
      arm64) NODE_ARCH=arm64; want="$NODE_SHA256_ARM64" ;; \
      *) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    base="https://nodejs.org/dist/v${NODE_VERSION}"; \
    asset="node-v${NODE_VERSION}-linux-${NODE_ARCH}.tar.xz"; \
    curl -fsSL "$base/$asset" -o "/tmp/$asset"; \
    [ -n "$want" ] || { echo "no pinned digest for $asset" >&2; exit 1; }; \
    got="$(sha256sum "/tmp/$asset" | cut -d' ' -f1)"; \
    if [ "$want" != "$got" ]; then echo "checksum mismatch for $asset: want $want got $got" >&2; exit 1; fi; \
    tar -xJf "/tmp/$asset" -C /usr/local --strip-components=1 --no-same-owner; \
    rm -f "/tmp/$asset"; \
    node --version; npm --version
# Pinned, checksum-verified recon binaries and the sqlmap checkout from the tools stage,
# plus the baked nuclei template set (see the tools stage for why it is baked).
COPY --from=tools /out/ /usr/local/bin/
COPY --from=tools /opt/sqlmap /opt/sqlmap
COPY --from=tools /opt/exploitdb /opt/exploitdb
COPY --from=tools /opt/nuclei-templates /opt/nuclei-templates
# metasploit bundle is amd64-only; the tools stage skips it on arm64.
COPY --from=tools /opt/metasploit-framework /opt/metasploit-framework
# Skill-named tooling. Each dir is created by the tools stage on every arch
# (empty where the publisher has no arm64 build), so these COPYs never fail.
# The /out wrappers exec /opt/pytools/bin/python /opt/<tool>/<tool>.py, so the
# trees must exist here too, not only in the worker image.
COPY --from=tools /opt/jadx /opt/jadx
COPY --from=tools /opt/ysoserial /opt/ysoserial
COPY --from=tools /opt/wordlists /opt/wordlists
COPY --from=tools /opt/pytools /opt/pytools
COPY --from=tools /opt/donpapi /opt/donpapi
COPY --from=tools /opt/pipx /opt/pipx
COPY --from=tools /opt/gopherus /opt/gopherus
COPY --from=tools /opt/ssrfmap /opt/ssrfmap
COPY --from=tools /opt/enum4linux-ng /opt/enum4linux-ng
COPY --from=tools /opt/jwt_tool /opt/jwt_tool
COPY --from=tools /opt/netexec /opt/netexec
COPY --from=tools /opt/sstimap /opt/sstimap
COPY --from=tools /opt/commix /opt/commix
COPY --from=tools /opt/smuggler /opt/smuggler
COPY --from=tools /opt/cloud_enum /opt/cloud_enum
# byp4xx and WhatWaf both read data files relative to CWD, so the /out wrappers
# cd into these trees. The trees must exist in the runtime image.
COPY --from=tools /opt/byp4xx /opt/byp4xx
COPY --from=tools /opt/whatwaf /opt/whatwaf
# pwsh + Monkey365: /usr/local/bin/pwsh is a symlink into /opt/pwsh, so the tree
# must exist here too. Monkey365 is imported by absolute path from /opt.
COPY --from=tools /opt/pwsh /opt/pwsh
COPY --from=tools /opt/monkey365 /opt/monkey365
# Read by nuclei in preference to $HOME/nuclei-templates, so root and the executor
# resolve the same set. The directory stays root-owned and world-readable; scans
# never need to write to it. The second variable keeps the set frozen: without it a
# start with network access runs the routine template update against the public
# repository, which rewrites the baked tree (and, on a slow link, adds tens of MB to
# the writable layer for a result the bake already provides).
ENV NUCLEI_TEMPLATES_DIR=/opt/nuclei-templates \
    DISABLE_NUCLEI_TEMPLATES_PUBLIC_DOWNLOAD=true \
    BBOT_CONFIG_DIR=/root/.config/bbot
# -duc is what keeps this a check rather than an update: `nuclei -tl` runs the
# automatic nuclei/templates update check first, so it could replace the pinned set
# with the latest release inside the layer we are about to inspect.
RUN set -eux; \
    ln -s /opt/sqlmap/sqlmap.py /usr/local/bin/sqlmap; \
    ln -s /opt/exploitdb/searchsploit /usr/local/bin/searchsploit; \
    ln -s /opt/metasploit-framework/bin/msfconsole /usr/local/bin/msfconsole; \
    ln -s /opt/metasploit-framework/bin/msfvenom /usr/local/bin/msfvenom; \
    mkdir -p /usr/share/wordlists; \
    ln -s /opt/wordlists/rockyou.txt /usr/share/wordlists/rockyou.txt; \
    nuclei -version >/dev/null; httpx -version; subfinder -version; katana -version; \
    ffuf -V >/dev/null; dalfox --version >/dev/null; sqlmap --version >/dev/null; \
    for b in amass dnsx naabu tlsx cdncheck searchsploit \
    interactsh-client gowitness kubectl jadx ysoserial gopherus ssrfmap \
    enum4linux-ng jwt_tool nxc frida objection hashcat xxd binwalk checksec apktool mitmproxy \
    sstimap commix smuggler cloud_enum certipy bloodhound-python subjack linpeas \
    sliver-server sliver-client chisel ligolo-agent ligolo-proxy \
    secretsdump dpapi dpapidump getST getTGT GetNPUsers GetUserSPNs ticketer ticketConverter \
    goldenPac raiseChild regsecrets reg dacledit owneredit rbcd addcomputer changepasswd \
    lookupsid samrdump wmiexec psexec smbclient ntlmrelayx mssqlclient pypykatz lsassy donpapi \
    pwsh monkey365; do \
    command -v "$b" >/dev/null || { echo "panel image is missing $b" >&2; exit 1; }; done; \
    test -f /usr/local/bin/winPEASx64.exe; \
    test -f /usr/local/bin/mimikatz.exe; test -f /usr/local/bin/mimikatz32.exe; \
    jadx --version >/dev/null; \
    java -jar /opt/ysoserial/ysoserial-all.jar 2>&1 | grep -q ysoserial; \
    /opt/pytools/bin/python -c 'import impacket, ldap3'; \
    python3 -c "import requests, bs4, lxml, httpx, h2, Crypto, cryptography, qrcode"; \
    test -x /opt/donpapi/bin/donpapi; \
    templates="$(nuclei -tl -silent -duc | wc -l)"; \
    echo "nuclei templates visible at build time: $templates"; \
    test "$templates" -gt 10000

# Preinstall Playwright MCP and CLI (globally) so no network download is needed at runtime.
# @playwright/mcp: the seeded browser MCP runs the playwright-mcp binary directly.
# `npx @playwright/mcp` is not used: it queries the npm registry on every start even
# with the package installed globally.
# @playwright/cli: provides playwright-cli, verified with --help right after install.
# Then install playwright (browser management) and preinstall chromium plus its system
# dependencies via --with-deps. @playwright/mcp and @playwright/cli bundle their own
# playwright-core, which expects a different Chromium build than
# playwright@PLAYWRIGHT_VERSION installs, so that build is installed as well (second
# install line); without it neither can launch a browser. All three packages are
# pinned; upgrade deliberately.
ARG PLAYWRIGHT_MCP_VERSION=0.0.83
ARG PLAYWRIGHT_CLI_VERSION=0.1.22
ARG PLAYWRIGHT_VERSION=1.64.1
# playwright-core's exports map hides cli.js from require.resolve, so run the
# binary npm links for @playwright/mcp instead: it is the copy MCP actually
# loads, and it installs the Chromium revision that copy expects.
RUN npm install -g "@playwright/mcp@${PLAYWRIGHT_MCP_VERSION}" "@playwright/cli@${PLAYWRIGHT_CLI_VERSION}" "playwright@${PLAYWRIGHT_VERSION}" \
    && playwright-cli --help \
    && playwright install --with-deps chromium \
    && "$(npm root -g)/@playwright/mcp/node_modules/.bin/playwright-core" install chromium \
    && chmod -R a+rX /root/.cache/ms-playwright \
    && rm -rf /var/lib/apt/lists/*
# Agent processes run as the executor with HOME and XDG_CACHE_HOME in the data
# directory (server/execpriv_unix.go); the browsers installed above stay in root's
# cache, which /root's 0711 lets the executor reach.
ENV PLAYWRIGHT_BROWSERS_PATH=/root/.cache/ms-playwright

# bbot recursive recon orchestrator (#117): blacklanternsecurity/bbot, AGPL-3.0
# (same license as ARTEX; standalone CLI dependency, not linked code). Own venv to
# isolate it from the image python, installed from a fully hashed lock
# (requirements-bbot.lock, generated for CPython 3.11 so the same lock serves this
# image and the worker's bookworm python3.11).
#
# deps.behavior is `disable` (an enum: abort_on_failure, retry_failed,
# ignore_failed, disable, force_install — not a map). bbot's dependency install
# re-downloads nuclei, subfinder, httpx, naabu, gowitness and a node bundle into
# ~/.bbot/tools: several GB of tools this image already has on PATH, and the
# layer that ran a 50 GB disk out of space. Disabled, bbot resolves them from
# PATH. gowitness needs a chrome on PATH, so the playwright chromium installed
# above is linked in.
#
# `disable` only short-circuits the per-module loop; install_core_deps() still
# runs and always logs "Installing Ansible Community General Collection" on a
# cache miss (the build-time cache is always empty). So the guard greps only
# ERRR|CRITICAL. libssl-dev and p7zip-full above satisfy the openssl_dev_headers
# and 7z core deps so ansible skips its apt playbook entirely, and every module
# dep_pip is in the lock.
ARG BBOT_VERSION=3.0.2
COPY requirements-bbot.lock /tmp/requirements-bbot.lock
RUN set -eux; \
    python -m venv /opt/bbot; \
    /opt/bbot/bin/pip install --no-cache-dir --require-hashes -r /tmp/requirements-bbot.lock; \
    /opt/bbot/bin/python -c 'import bbot, sys; assert bbot.__version__ == sys.argv[1], bbot.__version__' "$BBOT_VERSION"; \
    rm -f /tmp/requirements-bbot.lock; \
    ln -s /opt/bbot/bin/bbot /usr/local/bin/bbot; \
    mkdir -p /root/.config/bbot; \
    printf 'deps:\n  behavior: disable\n' > /root/.config/bbot/bbot.yml; \
    chmod -R a+rwX /root/.config/bbot; \
    chrome="$(find /root/.cache/ms-playwright -type f -name chrome -path '*chrome-linux*' | head -1)"; \
    [ -n "$chrome" ] || { echo "no playwright chromium to link for bbot gowitness" >&2; exit 1; }; \
    ln -sf "$chrome" /usr/local/bin/chromium; \
    bbot --version >/dev/null; \
    bbot --dry-run -t example.com -m wafw00f,paramminer_getparams,lightfuzz,sslcert,gowitness,retirejs --no-color >/tmp/bbot-dry.log 2>&1 || true; \
    ! grep -qE "ERRR|CRITICAL" /tmp/bbot-dry.log || { cat /tmp/bbot-dry.log; exit 1; }
WORKDIR /app
# A passwd and group entry for the agent executor (the default -exec-uid and
# -exec-gid, 10001). Agent processes and stdio MCP servers run as that uid, and
# programs that look their own user up refuse to start without an entry: ssh
# exits with "No user exists for uid 10001". The home is the executor home the
# server prepares under the data directory. A custom -exec-uid needs its own entry.
RUN groupadd --gid 10001 artex-exec \
    && useradd --uid 10001 --gid 10001 --no-create-home --home-dir /app/data/exec-home \
       --shell /usr/sbin/nologin artex-exec
# Binary compiled from source in the build stage above.
COPY --from=build /out/artex /app/artex
# Daemon startup script: relaunches the process after a crash and forwards SIGTERM
# to artex — docker stop only signals PID 1; without forwarding, artex never receives it,
# cannot shut down gracefully, and is hard-killed by SIGKILL after 10 seconds.
COPY start.sh /app/start.sh
RUN chmod +x /app/artex /app/start.sh && mkdir -p -m 0700 /app/keys \
    && chmod 0711 /root
# No setuid or setgid programs (su, passwd, mount, bbot's chrome_sandbox, ...): an
# agent process runs as the executor and must not regain root through one, even
# when the container runs without docker-compose.yml's no-new-privileges.
RUN find / -xdev -perm /6000 -type f -exec chmod a-s {} +
COPY skills/ /app/skills/
# persistence points: data/ (traffic index, task files, transcripts) and keys/ (jwt.key, secret.key, via ARTEX_JWT_KEY_DIR)
VOLUME ["/app/data", "/app/keys"]
EXPOSE 8787 8788
ENTRYPOINT ["/app/start.sh"]
CMD ["-addr", ":8787", "-proxy", ":8788"]
