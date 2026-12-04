---
name: jwt-oauth
description: "Invoke skill when the engagement authorizes testing token and identity flows: JWT structure and signature attacks (alg none, key confusion, weak HMAC secret, kid/jku injection), OAuth/OIDC redirect_uri and state abuse, PKCE downgrade, token leakage, refresh and revocation gaps, SAML assertion handling."
---

# JWT and OAuth/OIDC Testing

Companion to `api-security` phase 2. That skill names the checks; this one carries the mechanics. Standing finding quality gates apply — a token finding is only real once you show the forged or stolen token reaching a protected resource.

## Boundaries

- Cracking a weak HMAC secret is CPU work, not load: run it locally against the captured token, never against the target.
- Redirect_uri tests need a listener you control. Use a public webhook or a local tunnel; record the exact URL in the evidence.
- Do not register real accounts on third-party IdPs unless the engagement covers it.

## Phase 1: capture and decode

```bash
# split, base64url-decode header and payload
cut -d. -f1 <<<"$TOKEN" | tr '_-' '/+' | base64 -d 2>/dev/null | jq .
cut -d. -f2 <<<"$TOKEN" | tr '_-' '/+' | base64 -d 2>/dev/null | jq .
```

Record: `alg`, `kid`, `jku`/`x5u`, `iss`, `aud`, `exp`, `sub`, and every custom claim that drives authorization (`role`, `scope`, `tenant`, `is_admin`).

## Phase 2: signature attacks

- **alg none**: set `"alg":"none"`, drop the signature, keep the trailing dot. Try both `none` and `None`.
- **HMAC/RSA confusion**: re-sign with HS256 using the server's public key PEM as the HMAC secret.
- **Weak HMAC secret**: `hashcat -m 16500 token.txt rockyou.txt` (or `jwt_tool -C -d wordlist`). Any hit is a critical finding — you can mint arbitrary tokens.
- **kid injection**: `"kid":"../../../../dev/null"` (empty key), `"kid":"/proc/self/environ"`, or SQLi in `kid` when it is used in a lookup.
- **jku/x5u injection**: point at a JWKS you host, sign with your own key. Check whether the server fetches and trusts it.
- **Claim tampering without signature check**: flip `role`/`sub` and see if it is honoured — some services verify nothing.

For each: replay the forged token against a protected endpoint and capture the 200.

## Phase 3: OAuth / OIDC

- **redirect_uri**: exact-match bypasses — `https://app/cb/../evil`, `https://app/cb?x=@evil`, `https://app.evil.com`, subdomain takeover, `https://app/cb#@evil`. A loose match leaks the code to you.
- **state**: remove it, or reuse a stale one → CSRF on the callback. Check whether `state` is actually validated server-side.
- **PKCE**: `code_challenge` present but `code_verifier` not enforced; `plain` method accepted; downgrade by omitting PKCE on the authorize request.
- **code reuse**: replay an authorization code — it must be single-use.
- **scope escalation**: request a scope the client is not registered for; check whether the AS honours it.
- **implicit flow**: token in the fragment, leaked via Referer and history.
- **token leakage**: access token in query strings, in `Referer` to third parties, in logs, in the `postMessage` target origin.

## Phase 4: lifecycle

- Logout: does the access token still work after logout? Does the refresh token?
- Refresh rotation: is the old refresh token invalidated? Reuse detection present?
- Password change / role change: are existing tokens revoked?
- `exp` handling: is an expired token actually rejected, or only checked client-side?

## Phase 5: SAML (when present)

- Signature wrapping: move the signed assertion, add a second one with your `NameID`.
- `RelayState` open redirect.
- Comment injection in `NameID` (`admin@x.com<!-- -->.evil.com`).
- XXE in the assertion if the parser is naive.

## Tools

| Tool | Use | Notes |
|---|---|---|
| jwt_tool | decode, forge, all of the above | pip; verify before use |
| hashcat -m 16500 | HMAC secret cracking | local only |
| curl + jq | replay and diff | always available |

## Completion self-check

- [ ] every forged token replayed against a protected endpoint, response captured.
- [ ] redirect_uri bypass demonstrated with a listener you control.
- [ ] lifecycle checks done with the token, not just the UI.
- [ ] nothing claimed that was not actually run.

---
## Worker checklist (every run)

- Restate the intent in one line and do only that; no opportunistic detours.
- One request per hypothesis; write raw output into the task directory before summarising it.
- Record each candidate as a fact with its evidence: token, endpoint, status, response body, captured file.
- Stop on the first environmental failure (missing tool, blocked egress, TLS/proxy) and hand off with one copy-pastable command.
- Respect pacing: 2 req/s per host, one request in flight, unless the scan format needs more.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a result you did not observe; quote the raw line.

## Penetration testing checklist

- Decode and record every claim that drives authorization.
- alg none, HMAC/RSA confusion, weak secret, kid/jku injection.
- Claim tampering against a protected endpoint.
- redirect_uri bypass, state CSRF, PKCE downgrade, code reuse, scope escalation.
- Token leakage: query string, Referer, logs, postMessage origin.
- Lifecycle: logout, refresh rotation, password/role change revocation, exp enforcement.
- SAML: signature wrapping, RelayState, comment injection, XXE.
- Prove impact end to end; a suspected pattern is not a finding until the request and response show the outcome.
- Record negative results too: "not vulnerable" with the tested payload is coverage.
