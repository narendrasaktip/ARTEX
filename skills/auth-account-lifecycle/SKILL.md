---
name: auth-account-lifecycle
description: "Invoke skill when the engagement authorizes testing of registration, login and account lifecycle: CAPTCHA assessment (reCAPTCHA v2/v3, hCaptcha, Turnstile — server-side vs client-only, token reuse, siteverify branch), OTP and email-activation abuse, and provisioning the second account that cross-tenant IDOR/BOLA needs."
---

# Auth and Account Lifecycle

Companion to `jwt-oauth`, `idor-bola`, `business-logic`. Standing finding quality gates apply — a bypassed CAPTCHA is a finding when the server proceeds without a valid token, proven by the account/OTP/action that follows.

This skill exists for one structural reason: **almost every authorization bug needs a second identity**, and most sites gate registration behind a CAPTCHA. Without a provisioning path, IDOR/BOLA stops at "404 uniform, cannot test". Provisioning is a first-class step here, not a preamble.

## Boundaries

- Two accounts minimum for any cross-tenant claim: one owner, one attacker. Name both in the evidence.
- Accounts you create are recorded immediately with `save_task_credential` — the session context rolls and an unrecorded account is a lost foothold.
- Use `list_task_credentials` before registering anything: a program-provided alias may already exist.
- Never brute-force a real user's OTP or password. Test the mechanism on accounts you own.
- Email inboxes: prefer a catch-all/plus-alias on a domain you control, or the platform-provided mailbox. Do not create accounts with a stranger's address.

## Phase 1 — Map the lifecycle surface

```bash
grep -rhoaE '"/[a-z0-9/_.-]*(register|signup|sign-up|verify|activation|activate|otp|otc|resend|forgot|reset|confirm|invite)[a-z0-9/_.-]*"' recon/js/*.js | sort -u
grep -rhoaE '(recaptcha|hcaptcha|turnstile|geetest|sitekey|site_key)' recon/js/*.js | sort -u | head -20
```

The full surface to enumerate before touching anything:

| Stage | Endpoints | What must be re-checked server-side |
|---|---|---|
| Register | `/register`, `/api/auth/signup` | email uniqueness, invite validity, captcha, rate |
| Activate | `/verify`, `/activate`, `/confirm` | token ownership, expiry, single use |
| OTP | `/otp/send`, `/otp/verify`, `/resend` | rate per identifier, attempt count, expiry, binding |
| Login | `/login`, `/api/auth/token` | captcha, lockout, credential stuffing limit |
| Reset | `/forgot`, `/reset-password` | token ownership, host-header in the link |
| Social | `/oauth/*`, `/callback` | state, nonce, redirect_uri |
| Delete | `/account/delete` | re-auth requirement |

## Phase 2 — CAPTCHA assessment

The question is never "is there a captcha" — it is **where the verification happens**.

### 2.1 Locate the gate

```bash
# widget present in the bundle?
grep -rhoaE 'grecaptcha\.(execute|ready|render)|hcaptcha\.(execute|render)|turnstile\.(render|execute)' recon/js/*.js | sort -u
# site key (public, that is fine) and any secret in the bundle (that is not)
grep -rhoaE '(6L[0-9A-Za-z_-]{30,}|0x4AAAAAAA[0-9A-Za-z_-]{10,})' recon/js/*.js | sort -u
grep -rhoaE '(RECAPTCHA_SECRET|CAPTCHA_SECRET|HCAPTCHA_SECRET|TURNSTILE_SECRET)[^,;}]{0,80}' recon/js/*.js
```

Three placements to distinguish:

| Placement | Meaning | Test |
|---|---|---|
| Token sent to the server with the request | Server may verify | Omit it, or send garbage |
| Widget only, no token in any request | Client-only | Replay the register request from curl |
| Token sent, server verifies | Real gate | Token reuse / expiry / action-scope tests |

### 2.2 The four tests, in order

1. **Omit the field entirely.** `{"email":...,"password":...}` with no `captcha`/`g-recaptcha-response`/`cf-turnstile-response` key. Many backends only verify when the key is present.
2. **Send a static string.** `"captcha":"x"`, `"g-recaptcha-response":"test"`, `"cf-turnstile-response":"1"`. If the server does not call `siteverify`, any string passes.
3. **Replay a real token.** Capture one token from a successful browser registration, then register five more accounts with the same token. reCAPTCHA tokens are single-use at Google's end; if all five succeed, the server is not calling `siteverify` at all — or is calling it and ignoring the failure.
4. **Expiry.** Replay the token 3 minutes later (tokens are valid ~2 minutes). Accepted → no verification.

Test matrix per captcha type:

| Type | Token field | Server check | Bypass signals |
|---|---|---|---|
| reCAPTCHA v2 | `g-recaptcha-response` | `POST siteverify` with secret | omitted field accepted |
| reCAPTCHA v3 | `g-recaptcha-response` + score | `siteverify`, score threshold | score not checked; `action` not matched |
| hCaptcha | `h-captcha-response` | `POST api.hcaptcha.com/siteverify` | same as v2 |
| Turnstile | `cf-turnstile-response` | `POST challenges.cloudflare.com/turnstile/v0/siteverify` | same as v2 |
| Custom / math | `captcha`, `code` | session compare | code reusable, code in response body |

### 2.3 The siteverify branch

When the server does verify, the bug is in the branch around the call:

- `if resp.success || !strict` — a config flag makes failure pass
- error ignored: the HTTP call fails open on a timeout or a non-200
- `success` read from the wrong JSON path (`resp.data.success` vs `resp.success`)
- hostname not checked → a token minted for another site's key passes
- `action` not compared on v3 → a cheap action's token reused for registration
- the verification result is cached per IP or per session

Force the fail-open path: send a token for a **wrong site key**, or an obviously expired token, and watch whether the error is a 400 (verified) or a 200 with the account created (fail-open).

### 2.4 Provisioning when the gate is real

If the gate genuinely holds, do not stop — the engagement still needs a second account.

1. Ask the platform: many bug-bounty programs issue test accounts or a registration bypass for the tester's IP.
2. Register through the browser MCP (the widget solves in a real session), one account, then `save_task_credential`.
3. Look for an ungated sibling: a mobile API, a partner/reseller portal, an SSO path, an invite flow — registration is often gated on the web and not on `/api/v2/mobile/register`.
4. Check whether the invite acceptance path creates an account without a captcha.
5. Only then hand off to the operator with one copy-pastable request.

## Phase 3 — OTP abuse

| Test | Broken when |
|---|---|
| Response body contains the OTP | Code returned to the client |
| Same code accepted twice | No single-use check |
| Code valid after 10 minutes | No expiry |
| Unlimited verify attempts on a 4-digit code | No attempt counter → brute force in ~10k requests |
| Send rate unlimited per number/email | SMS/email bombing, cost |
| OTP bound to nothing | Code for A's number accepted with B's session |
| Verify endpoint accepts `phone` from the body | Change the identifier mid-flow |
| Numeric-only, 4 digits, no lockout | Enumerate with a bounded loop, on your own number |

```bash
# bounded attempt probe on your own identifier only
for i in $(seq -w 0000 0010); do
  curl -s -o /dev/null -w "$i %{http_code}\n" -X POST https://target/api/otp/verify \
    -H 'Content-Type: application/json' -d "{\"phone\":\"$MYNUM\",\"code\":\"$i\"}"
done
```

A 10-code probe that returns 400 ten times proves the counter exists; that is a negative result worth recording. A probe where one code returns 200 and the rest 400 with no lockout after 10 proves the counter is missing — extend to 50 and stop.

## Phase 4 — Activation and reset tokens

- Token in the URL: check entropy (16 bytes hex minimum), single-use, expiry, and whether it is bound to the account.
- Reset link built from the `Host` header → host-header injection puts the token in an attacker domain. Test with `Host: evil.test` and read the link in the email.
- Token predictable: sequential, timestamp-based, `md5(email)`, `base64(email)`.
- Token not invalidated after use or after a password change.
- Activation not required before login → register, never activate, log in anyway.
- Email change without re-auth → change the email, then reset the password.

## Phase 5 — Second-account provisioning for cross-tenant work

The deliverable is a **reusable identity pair**, recorded, so `idor-bola` can run.

```
identity A (owner)   → created via <path>, credentials in save_task_credential
identity B (attacker) → created via <path>, same tenant, different org/account
```

Same tenant, different org is the useful pair: it proves horizontal reach inside one installation rather than across installations.

Variants worth trying when a plain second registration is blocked:

- plus-alias: `you+2@yourdomain` (same inbox, different identifier)
- case: `You@yourdomain` if the uniqueness check is case-sensitive
- trailing dot in the domain: `you@yourdomain.`
- sub-addressing on the provider: `you.2@yourdomain` (Gmail-style dots)
- a second mailbox on the same domain
- the invite path from account A (invite B, accept, B is now in A's org — then create C in a new org)
- the mobile/partner API registration endpoint

## Worker checklist

- [ ] Lifecycle surface enumerated before the first request
- [ ] CAPTCHA placement classified: client-only / token-sent / server-verified
- [ ] All four bypass tests run, results recorded per test
- [ ] Fail-open branch probed with a wrong-key or expired token
- [ ] OTP mechanism tested on an owned identifier only, attempt count bounded
- [ ] Activation/reset token entropy and single-use tested
- [ ] Second account provisioned and recorded via `save_task_credential`
- [ ] Both identities named in every cross-tenant fact
- [ ] One fact for the bypass, one for the provisioning path

## Penetration testing checklist

- [ ] Register, activate, login, forgot, reset, OTP send/verify/resend, social callback all enumerated
- [ ] Captcha token omitted, garbage, replayed, and expired
- [ ] Siteverify branch forced to fail (wrong key, wrong hostname, wrong action, timeout)
- [ ] OTP: body disclosure, reuse, expiry, attempt counter, identifier swap, send rate
- [ ] Activation token: entropy, single use, expiry, binding
- [ ] Reset link host-header injection
- [ ] Second account obtained and stored; cross-tenant reach unblocked
- [ ] Evidence names the request that succeeded and the response that proves the account exists
