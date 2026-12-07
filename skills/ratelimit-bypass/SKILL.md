---
name: ratelimit-bypass
description: "Invoke skill when a rate limit, lockout, or request quota blocks the engagement: measure the limit and its window, then defeat it with header and IP spoofing, path and case variation, parameter padding, session and cookie rotation, proxy and Tor rotation, and Cloudflare tunnel egress — and prove the limit is actually gone."
---

# Rate-limit bypass

A rate limit is a finding when it lets an attacker do something the limit was meant to prevent: brute force a login, enumerate a user list, or burn a quota. Prove the limit is gone by exceeding it.

## Boundaries

- Measure the limit before defeating it. An unmeasured bypass is a guess.
- Rotating IPs is cheap but noisy; keep the request rate per identity sane so the target stays up.
- Lockout bypass on a real account can lock the real user out. Note the account and the lockout window.
- Record the identity used for every request (IP, header, cookie, session) or the result is unreproducible.

## Phase 1: measure the limit

```bash
# find the threshold and the window with a cheap endpoint
for i in $(seq 1 40); do
  curl -s -o /dev/null -w "%{http_code} %{time_total}\n" https://target.tld/api/ping
done
```

Read the response headers: `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`, `Retry-After`, `RateLimit-*` (draft), `X-Rate-Limit-*`. Note the status that signals the block (429, 403, 503, or a 200 with an error body) and the exact window (per second, minute, hour, day).

Classify the key: is the limit per IP, per session, per account, per API key, or per route? The key decides the bypass.

## Phase 2: identity spoofing

If the key is the client IP and the app trusts a header, the limit is free to reset.

- `X-Forwarded-For: 1.2.3.4` — increment per request
- `X-Real-IP`, `X-Client-IP`, `X-Originating-IP`, `X-Remote-IP`, `X-Remote-Addr`, `CF-Connecting-IP`, `True-Client-IP`, `Forwarded: for=1.2.3.4`
- Chain them: `X-Forwarded-For: 1.1.1.1, 2.2.2.2` — some stacks take the first, some the last, some the whole string as the key
- IPv6 forms of the same address (`::1`, `0:0:0:0:0:0:0:1`, `::ffff:127.0.0.1`) where the key is a parsed address

Confirm the header is honoured: send 40 requests with a fresh `X-Forwarded-For` each and watch the counter stop moving.

## Phase 3: key variation without a new IP

When the key is the route, the session, or the account, change the key.

- **Path variation**: `/api/login`, `/api/login/`, `/api//login`, `/api/./login`, `/api/x/../login`, `/API/login`, `/api/login%00`, `/api/login?` — each may hash to a different bucket.
- **Query padding**: append a unique throwaway parameter (`?x=1`, `?x=2`) so the cache and limiter key differ.
- **Case and encoding**: `/Api/Login`, `/api/%6cogin`.
- **Session rotation**: drop the cookie each request, or rotate a fresh session per attempt.
- **Account rotation**: spread the attack across a user list instead of hammering one account.
- **API key rotation**: if several keys are in scope, round-robin them.

## Phase 4: egress rotation

When the key is genuinely the source IP and no header is trusted.

```bash
# proxychains4 is in the worker image and already points at the task's
# egress gateway (PROXYCHAINS_CONF_FILE is set, config written at start).
# Every request through it leaves from the rotating upstream pool.
proxychains4 curl -s https://target.tld/api/ping

# Tor: new circuit per request
tor & sleep 5
for i in $(seq 1 20); do
  kill -HUP $(pgrep -x tor); sleep 2
  curl -s --socks5-hostname 127.0.0.1:9050 -o /dev/null -w "%{http_code}\n" https://target.tld/api/ping
done

# Cloudflare tunnel: egress from Cloudflare's edge, not the worker IP
cloudflared tunnel --url http://localhost:8080
```

Tor exit nodes are widely blocked; use them for the login brute force, not for the whole engagement. A tunnel is the fallback when the worker's own IP is banned outright.

## Phase 5: prove it and hand off

Run the real attack through the working bypass: `hydra`/`ffuf` for the login, `ffuf`/`gobuster` for enumeration, `nomore403` for the 403 path set. Show the request count that exceeds the measured limit with no block, and the concrete outcome (valid credential found, user list enumerated, quota exhausted).

## Tools

| Tool | Use | Notes |
|---|---|---|
| curl | measure the limit, one hypothesis per request | always available |
| ffuf | replay the attack with `-rate` and rotating headers | `-H "X-Forwarded-For: FUZZ"` |
| hydra | login brute force through the bypass | `-t` threads, `-w` wait |
| proxychains4 | proxy rotation | in the worker image, pre-pointed at the egress gateway |
| tor | circuit rotation | apt package, SOCKS on 9050 |
| cloudflared | egress from Cloudflare's edge | `tunnel --url` |
| nomore403 | 403/401 path and header set | `-u URL` |
| byp4xx | path and header mutation | `--rate N` |
| wafw00f | identify the device that owns the limiter | run first |

## Completion self-check

- [ ] limit measured: threshold, window, and the block status recorded.
- [ ] the limiting key classified (IP, session, account, key, route).
- [ ] the bypass that works named and replayed.
- [ ] the real attack run through the bypass, outcome shown.
- [ ] request count exceeding the limit with no block in the evidence.

---
## Worker checklist (every run)

- Restate the intent in one line and do only that; no opportunistic detours.
- Measure the limit first; write the raw status/header series into the task directory.
- One hypothesis per request; log the identity used (IP, header, cookie, session) with each.
- Record each candidate as a fact with its evidence: identity, request count, status series.
- Stop on the first environmental failure (missing tool, blocked egress, TLS/proxy) and hand off with one copy-pastable command.
- Respect pacing: keep the per-identity rate sane even while rotating identities.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a bypass you did not observe; quote the raw status series.

## Penetration testing checklist

- [ ] threshold and window measured, block status identified.
- [ ] rate-limit response headers read and recorded.
- [ ] limiting key classified before any bypass attempt.
- [ ] `X-Forwarded-For` and the other IP headers tested, honoured header confirmed.
- [ ] path, case, encoding, and query-padding variation tested.
- [ ] session, account, and API-key rotation tested where the key allows.
- [ ] proxy, Tor, and tunnel egress tested when the key is the source IP.
- [ ] real attack run through the bypass, outcome shown.
- [ ] lockout window and any real-account impact noted.
- [ ] negative results recorded: "limit key is X, header ignored" is coverage.
