# auth-account-lifecycle — reference

Endpoint shapes, captcha internals, token analysis, and the provisioning decision tree.

## A. Endpoint inventory (grep targets)

```bash
# registration and activation
grep -rhoaE '"/[a-z0-9/_.-]*(regist|signup|sign-up|sign_up|join|enroll)[a-z0-9/_.-]*"' recon/js/*.js | sort -u
# verification
grep -rhoaE '"/[a-z0-9/_.-]*(verify|verification|activate|activation|confirm|validate)[a-z0-9/_.-]*"' recon/js/*.js | sort -u
# otp
grep -rhoaE '"/[a-z0-9/_.-]*(otp|otc|code|sms|wa|whatsapp|resend|send-code)[a-z0-9/_.-]*"' recon/js/*.js | sort -u
# reset
grep -rhoaE '"/[a-z0-9/_.-]*(forgot|reset|recover|change-password)[a-z0-9/_.-]*"' recon/js/*.js | sort -u
# invite / referral
grep -rhoaE '"/[a-z0-9/_.-]*(invite|referral|affiliate|partner)[a-z0-9/_.-]*"' recon/js/*.js | sort -u
```

Mobile and partner APIs are the usual ungated sibling: `/api/mobile/v1/register`, `/api/partner/register`, `/v2/auth/signup`. Enumerate them from the same bundle or from `api_static.txt`.

## B. CAPTCHA internals

### B1. Field names per provider

| Provider | Request field | Verify endpoint | Response field |
|---|---|---|---|
| reCAPTCHA v2 checkbox | `g-recaptcha-response` | `https://www.google.com/recaptcha/api/siteverify` | `success`, `challenge_ts`, `hostname` |
| reCAPTCHA v3 | `g-recaptcha-response` | same | `success`, `score` (0.0–1.0), `action` |
| reCAPTCHA Enterprise | `g-recaptcha-response` | `https://recaptchaenterprise.googleapis.com/v1/projects/<p>/assessments` | `tokenProperties.valid`, `riskAnalysis.score` |
| hCaptcha | `h-captcha-response` | `https://api.hcaptcha.com/siteverify` | `success`, `hostname`, `credit` |
| Turnstile | `cf-turnstile-response` | `https://challenges.cloudflare.com/turnstile/v0/siteverify` | `success`, `hostname`, `action`, `cdata` |
| Geetest v4 | `lot_number`, `captcha_output`, `pass_token`, `gen_time` | provider-specific | `result` |

Some backends accept the field as a header (`X-Captcha-Token`) or inside a `meta` object. Check the recorded request in `runtime_api.json` — the actual key name is in the real outbound body, not in the docs.

### B2. What "client-only" looks like

- The register request has no captcha field at all, and the widget's callback only enables the submit button.
- The token is stored in a JS variable and never sent.
- The token is sent but the server's response to a garbage token is identical to a valid one.
- The widget is loaded from the provider but the site key is the provider's public test key (`6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI` for reCAPTCHA v2 — this key always passes).

### B3. The verification-branch audit

Read the code path when the source is available (`codeaudit`), otherwise infer from behaviour:

```bash
# send a token minted for a different site key
curl -s -X POST https://target/api/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"a@b.test","password":"...","g-recaptcha-response":"<token from another site>"}' -w '\n%{http_code}\n'

# send an expired token (>2 min old)
# send the literal provider test key response
```

Outcome table:

| Response | Meaning |
|---|---|
| 400 `captcha_invalid` | verified, branch is correct |
| 400 with a Google error string echoed | verified, but the secret is wrong (still a real gate) |
| 200, account created | not verified, or fail-open |
| 500 with a stack trace | verification crashed and the exception was not caught → check whether the account exists anyway |
| 429 | rate limit, not a captcha result |

After a 200, always confirm the account exists by logging in. An account created despite an invalid token is the finding.

### B4. Replay test

```bash
TOKEN='<captured from one browser registration>'
for i in 1 2 3 4 5; do
  curl -s -o /dev/null -w "$i %{http_code}\n" -X POST https://target/api/auth/register \
    -H 'Content-Type: application/json' \
    -d "{\"email\":\"probe$i@yourdomain.test\",\"password\":\"Str0ng!pass\",\"g-recaptcha-response\":\"$TOKEN\"}"
done
```

5/5 created → no `siteverify` call. 1/5 created, 4 rejected → correct. 2–4/5 → the result is cached or the check is per-IP.

## C. OTP mechanics

### C1. Where the code is generated and checked

| Pattern | Weakness |
|---|---|
| Code in the session, checked against the body | Session is the binding; a second session invalidates or duplicates |
| Code in a DB row keyed by identifier | Identifier from the body → swap it |
| Code in a signed cookie | Cookie replay, no expiry if the signature has none |
| Code = `rand(1000,9999)` with no attempt counter | 9000 requests, no lockout |
| Code returned in the send response (`debug: true`) | Instant |
| Code leaked in a response header (`X-OTP`) | Instant |

### C2. Bounded probes

```bash
# does the code come back?
curl -s -X POST https://target/api/otp/send -H 'Content-Type: application/json' \
  -d "{\"phone\":\"$MYNUM\"}" | tee /tmp/otp_send.json
grep -oiE '"(otp|code|pin)"\s*:\s*"?[0-9]{4,8}' /tmp/otp_send.json

# reuse
curl -s -X POST https://target/api/otp/verify -d "{\"phone\":\"$MYNUM\",\"code\":\"$CODE\"}" -w '%{http_code}\n'
curl -s -X POST https://target/api/otp/verify -d "{\"phone\":\"$MYNUM\",\"code\":\"$CODE\"}" -w '%{http_code}\n'

# expiry: wait 10 minutes, verify
# identifier swap: send the code to your number, verify with a second account's session
```

Attempt-counter probe: 10 wrong codes, then the correct one. If the correct one still works, there is no counter. If it returns locked, record the threshold (the count at which it locked).

## D. Token analysis

```bash
# entropy
python3 - <<'EOF'
import math, sys
t = sys.argv[1] if len(sys.argv) > 1 else ""
EOF
```

Practically: collect 5 reset tokens for 5 accounts you own and compare.

| Observation | Meaning |
|---|---|
| Same length, same charset, high entropy | random, fine |
| Sequential or differing in the last bytes | predictable |
| Contains base64 of the email or id | forgeable: `base64("user:1042")` |
| Contains a timestamp | forgeable within the window |
| Valid twice | no single-use |
| Still valid after the password changed | not invalidated |
| Works on another account | not bound |

Host-header injection on the reset link:

```bash
curl -s -X POST https://target/api/auth/forgot -H 'Host: evil.test' \
  -H 'Content-Type: application/json' -d '{"email":"you@yourdomain.test"}'
# then read the email and inspect the link host
```

Also try `X-Forwarded-Host`, `X-Host`, and a `Host` with a trailing dot or a port.

## E. Provisioning decision tree

```
Can you register through the browser MCP?
├─ yes → register one account → save_task_credential → done
└─ no (captcha hard, email gated, invite only)
   ├─ program-provided account? → list_task_credentials → use it
   ├─ ungated sibling endpoint (mobile/partner/v2)? → register there
   ├─ invite path without captcha? → invite from account A
   ├─ plus-alias / case / trailing-dot variant? → retry the same form
   └─ none → ask_operator with ONE copy-pastable registration command
```

When asking the operator, name exactly what is needed: one account on host X, with the role/plan that has the feature under test, and the email inbox to read the activation link.

## F. Negative results worth recording

- "Captcha verified: 5 replay attempts, 1 created, 4 rejected (400 captcha_invalid)" — proves the gate holds.
- "OTP attempt counter present: locked at attempt 6" — proves the counter exists.
- "Reset token single-use: second use returned 400" — proves the invalidation.
- "Registration gated, no ungated sibling found across 4 candidate paths" — proves provisioning is blocked, which is why IDOR stays unproven.

A precise negative is coverage. Write it as a fact with the numbers.
