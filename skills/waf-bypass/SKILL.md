---
name: waf-bypass
description: "Invoke skill when a WAF, CDN, or reverse proxy blocks or filters the payloads the engagement needs: fingerprint the device, decide whether the block is TLS/HTTP2 fingerprint-shaped (Cloudflare) before mutating anything, find the real origin behind the CDN, replay a harvested cf_clearance from the same egress, then defeat the filter with encoding, case, comment, whitespace, parameter pollution, content-type and method mutation, chunked/oversized bodies, and header spoofing — and prove the bypass by getting the payload to the backend."
---

# WAF bypass

A WAF finding is only real when the same payload that got a 403 now reaches the application and behaves. "WAF detected" alone is a note, not a finding.

## Boundaries

- Fingerprint first, mutate second. Blind payload spraying against an unknown device wastes the request budget and trips the block counter.
- Stay inside the engagement's rate budget. WAFs ban by IP; a ban mid-engagement costs more than a slow run.
- Origin discovery is read-only. Do not touch the origin's admin surface unless the scope names it.
- Record the exact request that bypassed — full headers, encoding, and the response — or the finding is unreproducible.

## Phase 1: fingerprint the device

```bash
wafw00f -a https://target.tld          # device + vendor, all signatures
curl -sI https://target.tld | head -30 # server, cf-ray, x-sucuri, x-akamai
```

Read the block page itself: vendor string, ray ID, error code, cookie name. A 403 with `cf-ray` is Cloudflare; `x-sucuri-id` is Sucuri; `Reference #18.` is Akamai. Note the exact rule that fired — SQL keyword, XSS tag, path traversal, or a generic anomaly score.

## Phase 2a: find the origin behind the CDN

The WAF is only in front. Reach the backend directly and the filter is gone.

```bash
# historical DNS, cert SANs, subdomains that skip the CDN
curl -s "https://crt.sh/?q=%25.target.tld&output=json" | jq -r '.[].name_value' | sort -u
# direct-connect candidates: mail, vpn, dev, staging, cpanel, ftp, direct, origin
for h in direct origin dev staging mail ftp cpanel; do getent hosts $h.target.tld; done
# confirm the origin: same app, no WAF headers
curl -sI --resolve target.tld:443:ORIGIN_IP https://target.tld
```

Also try the bare IP with `Host:` set, alternate ports (8080, 8443, 2082, 2083, 2095), and IPv6. A `--resolve` hit that returns the app without `cf-ray` is the origin.

## Phase 2b: the Cloudflare bot layer — fingerprint first, then clearance

Origin discovery only helps when there *is* an origin. Most small Indonesian targets
sit entirely behind Cloudflare's free plan with nothing to find behind it. Then the
filter is not reading your payload at all — it scored the **TLS ClientHello** and the
**HTTP/2 settings** before a single header was parsed. Every Phase 3 mutation is then
wasted: the block has nothing to do with `SEL/**/ECT`.

The test is one request. If it fails, the whole payload-mutation ladder is moot:

```bash
python3 skills/waf-bypass/scripts/cfprobe.py sweep --url https://target.tld
# verdict pass → the fingerprint is fine; the block is payload-shaped, go to Phase 3
# verdict challenge → JS/scores; harvest cf_clearance from the browser (below)
# verdict block     → a WAF rule fired; Phase 3 mutation applies after all
```

`curl_cffi` (in the image) wraps curl-impersonate and emits a real browser's ClientHello.
`sweep` tries each impersonation until one produces a `pass`, then prints the one to use
for the rest of the run. Do not continue with plain `curl` or python `requests` — their
JA3 matches no browser that ever existed.

`--impersonate chrome` is the alias for the newest profile the installed version knows;
`cfprobe.py list` prints the exact set. Never hardcode a version from memory: `curl_cffi`
0.7.4 (the pinned build) tops out at `chrome124`, and asking for a newer string raises
"Impersonating unknown browser" rather than falling back.

Once a fingerprint passes, pass it to every later tool that can take it; for the rest,
route through a browser session instead of argv:

- `curl_cffi` / `cfprobe.py --impersonate chrome` — the default for API probes.
- `curl --http2` still fails: curl's own JA3 is not browser-shaped. Use the python path.
- Anything that cannot impersonate goes through `playwright-cli` (browser has the real
  fingerprint by construction) or is abandoned for that host.

### Getting `cf_clearance` and replaying it

The JS challenge (`Just a moment...`, `#challenge-form`, `cf_chl_opt`) is passed by a
real browser executing the script; the resulting `cf_clearance` cookie is bound to the
**IP that earned it**. Two rules follow: harvest and replay from the same egress, and
re-harvest when the egress rotates.

```bash
# 1. Harvest in the image's Chromium, from the egress you will replay from.
CHROMIUM=/usr/local/bin/chromium HTTPS_PROXY="$ARTEX_EGRESS_PROXY" \
  node skills/waf-bypass/scripts/harvest_clearance.js https://target.tld cookies.json
# exit 0 = cleared with cf_clearance in the jar
# exit 3 = challenge never cleared (raise CF_TIMEOUT_MS, or solve headful with CF_HEADFUL=1)
# exit 4 = cleared with NO cf_clearance → the host is not challenging; skip replay, use sweep

# 2. Replay the jar through the same egress.
python3 skills/waf-bypass/scripts/cfprobe.py replay \
  --url https://target.tld/api/endpoint \
  --cookies cookies.json --impersonate chrome \
  --proxy "$ARTEX_EGRESS_PROXY"
```

`replay` prints the jar names, then the verdict. A `challenge` verdict on replay means
the cookie is stale or the IP changed — re-harvest, do not re-run the request.

The jar passed to `replay` is filtered to `cf_*` / `__cf*` before the request. A
Playwright dump carries the target's own session and CSRF cookies too, and replaying
those into an unrelated request is how a working probe turns into an unexplained 403.
Add them back deliberately (one cookie at a time, via your own request script) when the
intent needs an authenticated session.

`__cf_bm` is a separate, short-lived (~30 min) bot-score cookie; it rides along in the
same jar and needs no special handling once harvested with `cf_clearance`.

### Turnstile and what is not automated

Turnstile (`challenges.cloudflare.com`, `.cf-turnstile`) on a normal page is usually
**not enforced server-side** — `auth-account-lifecycle` Phase 1 covers the token-omission
and static-string tests, and those are cheaper than any bypass. Only when the backend
actually calls `siteverify` does the widget matter, and then it is handed to the operator
(`server/sharedbrowser.go` already detects the widget and surfaces it).

Never claim a Cloudflare bypass from a `200` alone. `cfprobe.py` scores a challenge page
that returns `200` as `challenge`, not `pass`, exactly because that mistake is the one
that sends a worker home with nothing.

## Phase 3: encoding and syntax mutation

Only after the fingerprint names the rule class. Each line is one hypothesis; keep the ones that return 200 with the payload reflected or executed.

- **Case**: `SeLeCt`, `<ScRiPt>`, `../` → `..\`
- **Comments**: `/*!50000SELECT*/`, `SE/**/LECT`, `<!--#-->`, `#` in MySQL, `--` variants
- **Whitespace**: `%09`, `%0a`, `%0b`, `%0c`, `%0d`, `%a0`, `+`, `/**/`
- **URL encoding**: single `%27`, double `%2527`, mixed `%U0027`, overlong UTF-8 `%c0%a7`
- **Unicode / HTML entities**: `&#x27;`, `'`, `\u0027`
- **Keyword split**: `SEL/**/ECT`, `UN/**/ION`, `CONCAT(0x41,0x42)`
- **Alternate syntax**: `||` for `OR`, `&&` for `AND`, `<>` for `!=`, `LIKE` for `=`, `BETWEEN`, `IN`
- **Function swap**: `SUBSTR`→`MID`/`RIGHT`, `ASCII`→`ORD`, `SLEEP`→`BENCHMARK`/`pg_sleep`
- **Path**: `..%2f`, `....//`, `%2e%2e/`, `..;/`, `.%2e/`, absolute `/etc/passwd`, `....\/`
- **XSS**: `<svg/onload=`, `<img src=x onerror=`, `<details open ontoggle=`, `javascript:` with tab/newline, `srcdoc`

## Phase 4: transport-level evasion

The filter parses the request; change what it parses.

- **Content-Type swap**: send a JSON body as `application/x-www-form-urlencoded`, `text/plain`, `multipart/form-data`, or `application/xml` — many rules only inspect one parser.
- **Method swap**: `POST` where `GET` is filtered, `PUT`, `PATCH`, `OPTIONS`, and `HEAD` for reflection checks.
- **Parameter pollution**: duplicate the parameter (`id=1&id=PAYLOAD`), array form (`id[]=`), and reorder so the backend takes the second value.
- **Chunked body**: `Transfer-Encoding: chunked` splits the payload across chunks the WAF reassembles differently.
- **Oversized body**: pad past the inspection limit (commonly 128 KB) so the tail is uninspected.
- **Header spoofing**: `X-Forwarded-For`, `X-Real-IP`, `X-Originating-IP`, `X-Client-IP`, `X-Forwarded-Host`, `X-Original-URL`, `X-Rewrite-URL` — the last two reach the backend path directly on some stacks.
- **HTTP/1.0 and no `Host`**: some rules only run on HTTP/1.1.
- **Path confusion**: `/api/../admin`, `/api/%2e%2e/admin`, `/.;/admin`, trailing `%00`, double slash.

## Phase 5: prove it and hand off

Replay the winning request three times. Then run the real attack through the bypass: `sqlmap --tamper=...` with the working encoding, `ffuf` with the working header set, `x8` for hidden parameters, `nomore403` for the 403/401 path set. Capture the request, the response, and the backend behaviour (row returned, alert fired, file read).

## Tools

| Tool | Use | Notes |
|---|---|---|
| wafw00f | fingerprint the device | already in the worker image |
| cfprobe.py | TLS/HTTP2 fingerprint sweep, cf_clearance replay | `sweep` / `check` / `replay` / `list` / `selfcheck`; needs `curl_cffi` |
| harvest_clearance.js | solve the JS challenge in Chromium, write the jar for `replay` | `node harvest_clearance.js URL out.json`; needs `puppeteer-core` + `/usr/local/bin/chromium` |
| nomore403 | 403/401 bypass path and header set | `-u URL`, `--jsonl -o out.jsonl` |
| byp4xx | verb, header, UA, extension, path mutation | `--rate N` to stay under the ban threshold |
| x8 | hidden parameter discovery behind the filter | amd64 only; `-w wordlist` |
| crlfuzz | CRLF injection through the proxy | `-u URL`, `-c` concurrency |
| cloudflared | tunnel out when egress is filtered | `cloudflared tunnel --url http://localhost:PORT` |
| ffuf | replay the winning mutation at scale | `-H` the bypass header, `-rate` |
| sqlmap | `--tamper` chain once the encoding is known | `--tamper=space2comment,between,randomcase` |
| curl | every single hypothesis | always available |

## Completion self-check

- [ ] device fingerprinted, vendor and rule class named.
- [ ] `cfprobe.py sweep` run — the TLS layer ruled in or out before any payload work.
- [ ] origin-behind-CDN attempted before payload mutation.
- [ ] the bypass request captured in full and replayed three times.
- [ ] the real attack run through the bypass, backend behaviour shown.
- [ ] the blocked payload and the bypassing payload both in the evidence.

---
## Worker checklist (every run)

- Restate the intent in one line and do only that; no opportunistic detours.
- Fingerprint before mutating; write the `wafw00f` output into the task directory first.
- On a Cloudflare host, run `cfprobe.py sweep` before touching a payload. A `block` verdict without that step is an untested claim.
- Replay `cf_clearance` from the same egress that earned it; record a stale-jar result as environmental, not as a bypass failure.
- One mutation per request; log the exact request line, headers, and status for each.
- Record each candidate as a fact with its evidence: payload, encoding, status, response body.
- Stop on the first environmental failure (missing tool, blocked egress, TLS/proxy) and hand off with one copy-pastable command.
- Respect pacing: 2 req/s per host unless the WAF's ban threshold is known to be higher.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a bypass you did not observe; quote the raw status line and body.

## Penetration testing checklist

- [ ] `wafw00f -a` run, vendor and rule class recorded.
- [ ] `cfprobe.py sweep` run on a Cloudflare host: verdict pass / challenge / block recorded, and the passing `--impersonate` carried into every later probe.
- [ ] on `challenge`, `cf_clearance` harvested with `harvest_clearance.js` from the **same egress** and replayed (`cfprobe.py replay`); a stale jar recorded as stale, not as a failed bypass.
- [ ] `harvest_clearance.js` exit 4 ("cleared, no cf_clearance") recorded as *the host is not challenging* — that is a negative result, not a failed bypass.
- [ ] Turnstile tested by token omission and static string first, before any bypass attempt.
- [ ] origin discovery: crt.sh SANs, direct/dev/staging/mail hosts, bare IP with `Host:`, alternate ports.
- [ ] case, comment, whitespace, and encoding mutations against the named rule class.
- [ ] content-type, method, and parameter-pollution swaps.
- [ ] chunked and oversized-body tests.
- [ ] `X-Forwarded-For` / `X-Original-URL` / `X-Rewrite-URL` header spoofing.
- [ ] path confusion variants.
- [ ] winning request replayed three times, backend behaviour shown.
- [ ] real attack (sqlmap tamper, ffuf, x8) run through the bypass.
- [ ] negative results recorded: "blocked by rule X" with the tested payload is coverage.
