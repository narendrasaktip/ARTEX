#!/bin/sh
# Post-build healthcheck for the worker image. Runs inside artex-worker:local.
#
# The agent's prompts name these tools and the skill scripts import these Python
# modules; a silent build regression must stop the deploy, not surface mid-task.
# One copy of the list, called by install.sh / deploy.sh / update.sh, so the
# three cannot drift from each other or from Dockerfile.worker's own RUN gate.
set -eu

for b in curl nmap nuclei httpx subfinder katana amass ffuf dalfox sqlmap \
         whatweb wapiti fierce wafw00f hydra john socat masscan dirb \
         proxychains4 sshpass gobuster wfuzz sslscan testssl dnsrecon dnsx \
         naabu tlsx cdncheck dirsearch arjun python3 jq node npm playwright \
         searchsploit hashcat xxd binwalk checksec apktool mitmproxy java ruby \
         gcc make pipx unzip interactsh-client gowitness kubectl jadx ysoserial \
         gopherus ssrfmap enum4linux-ng jwt_tool nxc frida objection sstimap \
         commix smuggler cloud_enum subjack linpeas sliver-server sliver-client \
         certipy bloodhound-python bbot chisel ligolo-agent ligolo-proxy \
         secretsdump dpapi dpapidump getST getTGT GetNPUsers GetUserSPNs \
         ticketer ticketConverter goldenPac raiseChild regsecrets reg dacledit \
         owneredit rbcd addcomputer changepasswd lookupsid samrdump wmiexec \
         psexec smbclient ntlmrelayx mssqlclient pypykatz lsassy donpapi pwsh \
         monkey365 nomore403 crlfuzz cloudflared byp4xx whatwaf tor; do
  command -v "$b" >/dev/null || { echo "worker image is missing $b" >&2; exit 1; }
done

# x8 is amd64-only upstream; absent on arm64 is expected, not a failure.
command -v x8 >/dev/null || echo "note: x8 is amd64-only, absent on arm64"

# Windows-side binaries the AD and privesc skills upload to the target.
for f in /usr/local/bin/winPEASx64.exe /usr/local/bin/mimikatz.exe /usr/local/bin/mimikatz32.exe; do
  test -f "$f" || { echo "worker image is missing $f" >&2; exit 1; }
done

# metasploit and kerbrute ship amd64 only; on arm64 their absence is expected.
if [ "$(dpkg --print-architecture)" = amd64 ]; then
  for b in msfconsole msfvenom kerbrute; do
    command -v "$b" >/dev/null || { echo "worker image is missing $b" >&2; exit 1; }
  done
  # HOME=/tmp is root-owned and the container runs as 10001, so msfconsole cannot
  # write /tmp/.msf4. /home/exec is the runtime HOME set by sandbox/docker.go.
  HOME=/home/exec msfconsole --version >/dev/null
fi

node -e "require(\"puppeteer-core\")"

# aiohttp: the recon scripts' async HTTP client.
python3 -c "import aiohttp"
# h2: httpx drops HTTP/2 without it, and every smuggling/desync probe needs a
# real h2 client. Crypto + cryptography: webhook and JWT signature forgery
# (payment-gateway, jwt-oauth) — pgsig.py imports cryptography behind a
# try/except, so it silently loses its S256 path when the module is absent.
# qrcode: decoding a QRIS payload back to its merchant fields.
# curl_cffi: browser TLS/HTTP-2 impersonation for the Cloudflare bot layer
# (waf-bypass/scripts/cfprobe.py).
python3 -c "import h2, Crypto, cryptography, qrcode, curl_cffi" \
  || { echo "worker image is missing a skill Python dependency (h2, Crypto, cryptography, qrcode, curl_cffi)" >&2; exit 1; }

test -s /usr/share/wordlists/rockyou.txt || { echo "worker image is missing rockyou.txt" >&2; exit 1; }
jadx --version >/dev/null
java -jar /opt/ysoserial/ysoserial-all.jar 2>&1 | grep -q ysoserial
test -f /app/skills/api-recon/wordlists/api.txt || { echo "worker image is missing the api-recon wordlist" >&2; exit 1; }

# The writable prefixes (/workspace/.tools/bin, /workspace/.pylibs) are not
# checked: /workspace is the per-task rw bind mount, absent in a bare
# `docker run`. They are created on first use by the prompts' install ladder.
echo "worker image healthcheck: OK"
