---
name: csrf
description: "Invoke skill when the engagement authorizes cross-site request forgery testing: token binding analysis (session vs double-submit vs HMAC), Origin/Referer enforcement, SameSite cookie behaviour, JSON and multipart content-type bypasses, and state-changing GET."
---

# CSRF

Companion to `api-security`, `jwt-oauth`. Standing finding quality gates apply — CSRF is a finding only when a cross-origin request the victim's browser makes **actually changes state** on the server, proven by a before/after on the victim's account.

## Boundaries

- Prove on your own two accounts first: victim session in one browser profile, attacker page in another.
- One state change per test, restored afterwards (revert the email, cancel the order, delete the added key).
- The attacker page is a local file or a page you host. Never point a PoC at a third party.

## Phase 1 — Which defence is present

Every request that changes state, classified:

| Defence | How to tell | Where it breaks |
|---|---|---|
| None | No token, no Origin check | Any cross-origin form works |
| Token in body/header, session-bound | `csrf_token`, `_token`, `X-CSRF-Token`, `authenticity_token` | Token not rotated, or accepted from a GET, or validated only when present |
| Double-submit cookie | Cookie `XSRF-TOKEN` + header/body copy | Subdomain can set the cookie; cookie not signed |
| HMAC/signed token | Token changes per request, contains a timestamp | Replay window, key leak |
| Origin/Referer allowlist | 403 on a foreign `Origin` | `null` origin, missing header, substring match, suffix match |
| SameSite=Lax/Strict | Cookie lacks the cross-site send | `Lax` still sends on top-level GET navigation |
| Custom header required | `X-Requested-With` | Flash/PDF/`<form>` cannot set it — but a same-site gadget can |

```bash
curl -s -D- -o /dev/null https://target/ | grep -i 'set-cookie'
# look at SameSite and the token cookie
```

## Phase 2 — The checks that actually decide it

1. **Remove the token entirely.** Absent ≠ invalid. Many frameworks only validate when the parameter is present.
2. **Empty token.** `csrf_token=` — same class of bug.
3. **Token from another session.** Session-bound tokens fail here; global tokens pass.
4. **Token from a GET on the same endpoint.** Some apps mint a token on `GET /form` and accept it on `POST /form` for any session.
5. **Method override.** `POST` with `_method=PUT`, or a `GET` that changes state.
6. **Content type.** If JSON is required, `text/plain` with a JSON body is still parsed by some frameworks (Rails, older Express with `body-parser` loose mode, Laravel with `Content-Type: application/json` unset).
7. **Origin absent.** Strip `Origin` and `Referer` completely. A check written as `if origin and origin not in allowlist: reject` fails open.
8. **Origin `null`.** A sandboxed iframe or a `data:` URL sends `Origin: null`.
9. **Origin substring.** `https://target.com.evil.test` passes a `contains("target.com")` check.
10. **Origin suffix.** `https://eviltarget.com` passes an `endswith("target.com")` check.
11. **Case and port.** `https://TARGET.com`, `https://target.com:8443`.
12. **SameSite=Lax + top-level GET.** A `<a href>` or `window.location` navigation sends the cookie on a state-changing GET.
13. **SameSite=Lax + 2-minute window.** Chrome's "Lax+POST" grace period applies to cookies younger than 2 minutes — a freshly set cookie is POSTed cross-site.

## Phase 3 — The PoC

Three carriers, in order of reliability:

```html
<!-- 1. plain form: urlencoded, no preflight -->
<form action="https://target/api/account/email" method="POST">
  <input name="email" value="attacker@evil.test">
</form>
<script>document.forms[0].submit()</script>
```

```html
<!-- 2. text/plain body: still a JSON-looking payload, no preflight -->
<form action="https://target/api/account/email" method="POST" enctype="text/plain">
  <input name='{"email":"attacker@evil.test","x":"' value='"}'>
</form>
<script>document.forms[0].submit()</script>
```

```html
<!-- 3. fetch with credentials: needs a permissive CORS or a same-site gadget -->
<script>
fetch("https://target/api/account/email", {
  method: "POST", credentials: "include",
  headers: {"Content-Type": "application/x-www-form-urlencoded"},
  body: "email=attacker@evil.test"
});
</script>
```

A JSON-only endpoint with a strict `Content-Type` check and no CORS is usually not CSRF-able through a form; the remaining paths are a same-site XSS gadget, a `text/plain`-parsing framework, or method override.

## Phase 4 — Verify it is real

```
victim: logged in, session cookie set
attacker page: opened in the same browser
server: state changed
```

Capture all three. The state change must be visible in the victim's own session afterwards:

```bash
curl -s -b victim.jar https://target/api/account/me | jq .email
```

If the change is only in the response to the attacker's request, or the victim's own session does not reflect it, it is not a CSRF finding.

## High-value targets

| Action | Why |
|---|---|
| Email change | Leads to password reset → account takeover |
| Password change without current password | Direct takeover |
| Add API key / personal token | Persistent access |
| Add admin/team member | Privilege escalation |
| Change 2FA / disable 2FA | Removes the second factor |
| Change payout/bank account | Money |
| Create order / top-up with saved balance | Money |
| Delete account or resource | Availability |

Read-only CSRF is not a finding. Record it as a note only when it leaks a token that enables one of the above.

## Worker checklist

- [ ] Every state-changing endpoint listed with its defence
- [ ] Token-absent, token-empty, and foreign-token variants tried
- [ ] Origin/Referer stripped, `null`, substring, and suffix variants tried
- [ ] SameSite value read from the cookie and its behaviour tested
- [ ] Content-type and method-override bypasses tried where the direct form fails
- [ ] PoC executed with two real sessions and the state change captured
- [ ] Change reverted; the touched object recorded
- [ ] One fact per endpoint, with the before/after

## Penetration testing checklist

- [ ] Token binding: session-bound, global, or absent
- [ ] Token rotation after login and after privilege change
- [ ] Token accepted from a GET
- [ ] Double-submit cookie: subdomain can overwrite, cookie unsigned
- [ ] Origin allowlist: absent, `null`, substring, suffix, case, port
- [ ] SameSite=Lax top-level GET and Lax+POST grace window
- [ ] JSON endpoint via `text/plain` form
- [ ] Method override `_method`
- [ ] State-changing GET endpoints
- [ ] Impact chained to a takeover path, with the full chain proven
