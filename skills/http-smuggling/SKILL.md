---
name: http-smuggling
description: "Invoke skill when the engagement authorizes HTTP desync testing: CL.TE, TE.CL, TE.TE and CL.0 detection, front-end/back-end parser differentials, request tunnelling, and impact from cache poisoning to credential capture."
---

# HTTP Request Smuggling

Companion to `api-security`. Standing finding quality gates apply — a desync is only real when a second request is affected by the first, not when a payload merely returns 200.

## Boundaries

- Smuggling is stateful and shared: a poisoned socket can break other users' requests. Test on one host at a time and note the mutation lease.
- Prefer the non-destructive probe (a `GET` to a path that 404s) before a full exploit.
- `smuggler` automates detection; verify the hit manually before reporting.

## Phase 1: confirm the parser differential

The precondition is a front-end and a back-end that disagree on message length. Signals:

- A CDN or reverse proxy in front (`cdncheck`, `Server` header, `Via`, `X-Cache`)
- HTTP/2 on the edge with HTTP/1.1 to the origin
- A 400/501 on a malformed `Content-Length`+`Transfer-Encoding` pair, or a hang

```bash
# baseline
curl -s -o /dev/null -w '%{http_code} %{time_total}\n' https://host/

# CL.TE probe: front uses CL, back uses TE
printf 'POST / HTTP/1.1\r\nHost: host\r\nContent-Length: 6\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\nX' \
  | openssl s_client -quiet -connect host:443 -servername host 2>/dev/null
```

A timeout on the CL.TE probe means the back-end is waiting for the chunk that never comes — that is the differential.

## Phase 2: classify

| Class | Front-end | Back-end | Probe shape |
|---|---|---|---|
| CL.TE | Content-Length | Transfer-Encoding | `CL: 6` + `TE: chunked` + `0\r\n\r\nX` |
| TE.CL | Transfer-Encoding | Content-Length | `TE: chunked` + `CL: 3` + `8\r\nSMUGGLED\r\n0\r\n\r\n` |
| TE.TE | TE | TE (one is ignored) | obfuscated TE: `Transfer-Encoding: chunked`, `Transfer-Encoding : chunked`, `Transfer-Encoding: xchunked`, `Transfer-Encoding:\tchunked` |
| CL.0 | Content-Length | ignores body | `POST` with a body the back-end treats as the next request |

## Phase 3: automate detection

```bash
# detection pass
smuggler -u https://host/

# single technique, verbose
smuggler -u https://host/ -m CLTE -v
```

`smuggler` reports a technique as vulnerable when the timing or the follow-up response diverges. Re-run the reported technique by hand before believing it.

## Phase 4: exploit

- **Bypass front-end controls**: smuggle a request to an admin path the proxy blocks
- **Capture the next user's request**: smuggle a `POST` with a large `Content-Length`; the victim's request lands in your body
- **Cache poisoning**: smuggle a request for a static path with a poisoned response, so the cache stores it for everyone
- **Credential capture**: combine the two — poison a login POST so the next victim's credentials are stored where you can read them
- **Request tunnelling** (HTTP/2 front-end): use the `:path` header to smuggle without chunked encoding

## Phase 5: prove the impact

- The proof is a *second* request whose response is wrong because of the first
- Record both raw requests and both responses, in order
- For capture, show the victim's headers/body appearing in your response
- For cache poisoning, show a third, clean request receiving the poisoned response

## Completion self-check

- [ ] The parser differential is demonstrated (timeout or divergent follow-up)
- [ ] The class is named (CL.TE / TE.CL / TE.TE / CL.0)
- [ ] The impact is shown on a second request, not inferred
- [ ] Raw bytes of both requests are in the evidence
- [ ] The front-end product is identified

## Worker checklist

- [ ] `cdncheck`/`Server` header checked first — no proxy, no smuggling
- [ ] Raw sockets via `openssl s_client` or `nc`, not `curl` (curl normalises the headers)
- [ ] One host at a time; mutation lease respected
- [ ] `smuggler` output saved and grepped
- [ ] Both raw requests captured verbatim
- [ ] `report_finding` only after a second request is affected

## Penetration testing checklist

- [ ] Front-end/back-end split confirmed
- [ ] All four classes probed
- [ ] TE obfuscation variants tried
- [ ] HTTP/2 front-end checked for tunnelling
- [ ] Control bypass, capture, and cache poisoning each attempted
- [ ] Impact proven on a follow-up request
- [ ] Raw request/response pairs recorded
- [ ] Cache state noted for cleanup
