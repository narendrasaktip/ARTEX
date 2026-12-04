---
name: ssrf
description: "Invoke skill when the engagement authorizes testing server-side request forgery: parameter discovery, cloud metadata endpoints, internal port and host sweeps, protocol handlers, DNS rebinding, redirect chains, and blind SSRF via out-of-band callbacks."
---

# SSRF Testing

Companion to `api-security` phase 5. Standing finding quality gates apply — an SSRF finding is only real once you show the server actually fetched your target and you can name what it reached.

## Boundaries

- Internal sweeps are cheap; keep them to the ports that matter (22, 80, 443, 3306, 5432, 6379, 8080, 9200, 11211) rather than a full 65535 scan.
- Metadata endpoints are read-only. Do not attempt credential use against cloud APIs unless the engagement covers it.
- Every out-of-band test needs a listener you control; record the exact callback URL in the evidence.

## Phase 1: find the sink

SSRF lives in anything that takes a URL, host, or path and fetches it:

- `url=`, `uri=`, `link=`, `src=`, `dest=`, `target=`, `host=`, `domain=`, `callback=`, `webhook=`, `feed=`, `image=`, `avatar=`, `import=`, `proxy=`, `next=`, `return=`
- PDF/screenshot generators, image resizers, link previews, RSS/feed readers, webhook configs, import-from-URL, OAuth JWKS fetch, XML parsers with external entities.
- JSON bodies, form fields, and headers (`X-Forwarded-Host`, `Referer` in some frameworks).

## Phase 2: confirm the fetch

```bash
# your listener first
python3 -m http.server 8000   # or a webhook.site URL
```

Send the URL, watch the listener. A hit is confirmation. Record the request line and the User-Agent the server used — the UA identifies the client library and often the framework.

## Phase 3: escalate

- **Cloud metadata** (in this order, they differ by provider):
  - AWS: `http://169.254.169.254/latest/meta-data/` then `/iam/security-credentials/`
  - AWS IMDSv2 needs a token: `PUT /latest/api/token` with `X-aws-ec2-metadata-token-ttl-seconds: 21600` — only reachable if the sink allows method or header control.
  - GCP: `http://metadata.google.internal/computeMetadata/v1/` with `Metadata-Flavor: Google`
  - Azure: `http://169.254.169.254/metadata/instance?api-version=2021-02-01` with `Metadata: true`
  - DigitalOcean: `http://169.254.169.254/metadata/v1.json`
  - Alibaba: `http://100.100.100.100/latest/meta-data/`
- **Internal hosts**: `http://127.0.0.1:PORT/`, `http://localhost:PORT/`, `http://[::1]:PORT/`, then RFC1918 ranges and the target's own hostname.
- **Protocol handlers**: `file:///etc/passwd`, `file:///proc/self/environ`, `gopher://` (Redis, SMTP, FastCGI), `dict://`, `ftp://`, `ldap://`.
- **Redirect bypass**: host a 302 to `http://169.254.169.254/` — defeats allowlist checks that only validate the first hop.
- **DNS rebinding**: a hostname that resolves public on the check and private on the fetch. Use a rebinding service or your own short-TTL record.
- **Decimal/octal/hex IP**: `http://2130706433/`, `http://0177.0.0.1/`, `http://0x7f000001/` — defeats naive string allowlists.
- **Allowlist parsing tricks**: `http://allowed.com@evil.com/`, `http://evil.com#@allowed.com`, `http://allowed.com.evil.com/`.

## Phase 4: blind SSRF

No response body reflected? Still a finding if the callback lands. Escalate blind SSRF by timing (open vs closed port) and by the metadata path — a 200 vs 404 timing difference leaks existence.

## Phase 5: impact

Name the concrete outcome: metadata credentials, an internal admin panel, a Redis `CONFIG SET` via gopher, a full-read of a local file. "SSRF exists" alone is a low-severity note.

## Tools

| Tool | Use | Notes |
|---|---|---|
| curl | everything | always available |
| python3 -m http.server | listener | always available |
| interactsh / webhook.site | out-of-band callback | external, verify reachability |
| gopherus | gopher payloads for Redis/MySQL/FastCGI | pip; verify before use |

## Completion self-check

- [ ] the fetch confirmed by a callback you control, request line captured.
- [ ] escalation attempted in provider order, results recorded.
- [ ] bypass technique named in the evidence.
- [ ] impact stated concretely, not just "SSRF".

---
## Worker checklist (every run)

- Restate the intent in one line and do only that; no opportunistic detours.
- One request per hypothesis; write raw output into the task directory before summarising it.
- Record each candidate as a fact with its evidence: parameter, payload, callback hit, response body, captured file.
- Stop on the first environmental failure (missing tool, blocked egress, TLS/proxy) and hand off with one copy-pastable command.
- Respect pacing: 2 req/s per host, one request in flight, unless the scan format needs more.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a result you did not observe; quote the raw line.

## Penetration testing checklist

- Enumerate every URL/host/path sink, including headers and import features.
- Confirm the fetch with a listener you control before escalating.
- Metadata endpoints in provider order, with the required headers.
- Internal host and port sweep, loopback first.
- Protocol handlers: file, gopher, dict, ftp, ldap.
- Bypasses: redirect, DNS rebinding, decimal/octal/hex IP, allowlist parsing.
- Blind SSRF via timing when the body is not reflected.
- State impact concretely; "SSRF exists" is not a finding.
- Record negative results too: "not vulnerable" with the tested payload is coverage.
