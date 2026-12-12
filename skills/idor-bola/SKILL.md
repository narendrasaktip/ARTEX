---
name: idor-bola
description: "Invoke skill when the engagement authorizes broken object-level authorization testing: identifier enumeration across REST, GraphQL, and file endpoints, horizontal and vertical reach, mass-assignment and forced-browsing checks, and cross-tenant impact measurement."
---

# IDOR and Broken Object-Level Authorization

Companion to `api-security`. Standing finding quality gates apply — a 200 on someone else's ID is not proof; the body must contain their data.

## Boundaries

- Two accounts minimum: one owner, one attacker. Without a second identity you are testing guessability, not authorization.
- No second account yet? `auth-account-lifecycle` Phase 5 gets one — captcha bypass, OTP/activation abuse, plus-alias and partner/mobile registration endpoints. Record it with `save_task_credential` so later intents reuse the session instead of re-registering.
- Read before write. Prove the read boundary first, then the write boundary on at most three non-owned objects.
- Restore anything you modify. Record every touched object ID.
- Sequential IDs are the easy case; test UUIDs and slugs too, because a UUID that leaks in a list response is just as broken.

## Phase 1: map the object surface

- Path IDs: `/api/users/1042`, `/api/orders/9f3a...`, `/files/8821/download`
- Query IDs: `?id=`, `?user_id=`, `?account=`, `?org=`, `?tenant=`, `?project=`
- Body IDs: `{"userId": 5}`, `{"ownerId": 5}`, `{"companyId": 5}`
- GraphQL node/ID arguments and relay global IDs (`base64("User:5")`)
- Nested resources: `/api/orgs/7/members`, `/api/teams/3/invoices`
- Bulk endpoints: `?ids=1,2,3`, `POST /api/batch`
- Export/report endpoints that take an ID and return a file

## Phase 2: establish the baseline

```bash
# as owner A
curl -s -H "Authorization: Bearer $A" "https://host/api/users/1042" -o /tmp/own.json

# as attacker B, same object
curl -s -H "Authorization: Bearer $B" "https://host/api/users/1042" -o /tmp/other.json

diff /tmp/own.json /tmp/other.json
```

- Identical body → no object-level check. Confirmed.
- 403/404 → check exists, but the object may still be reachable by another route (nested path, GraphQL, export).
- 200 with a *different* body → you are reading a different object than requested; that is a routing bug worth its own note.

## Phase 3: enumerate

- Sequential: `for i in $(seq 1000 1010); do curl -s -o /dev/null -w "$i %{http_code}\n" -H "Authorization: Bearer $B" "https://host/api/users/$i"; done`
- UUID: harvest from list responses, exports, JS bundles, emails, and error messages
- GraphQL: `{ node(id:"VXNlcjo1"){ ... on User { email } } }`
- Encoded IDs: base64, hex, hashids — decode, increment, re-encode
- Method swap: `GET` blocked but `POST`/`PUT`/`PATCH` with the same ID allowed
- Content-type swap: JSON body accepted where form is checked, or vice versa
- Version swap: `/api/v1/` checked, `/api/v2/` or `/api/internal/` not

## Phase 4: vertical and mass assignment

- Vertical: call an admin-only object with the low-privilege token (`/api/admin/users/1`)
- Role in body: `{"role":"admin"}`, `{"isAdmin":true}`, `{"verified":true}` on your own profile update
- Field injection: add fields the UI never sends (`tenantId`, `orgId`, `ownerId`, `price`, `balance`)
- Nested ownership: move your object into another org, or add a foreign object to your own collection

## Phase 5: measure the impact

- How many objects are reachable? Sample 20, report the hit rate ("18 of 20 sequential IDs returned other-tenant rows").
- What is in them? PII, tokens, invoices, internal notes — name the fields.
- Can you write? Prove one update on a non-owned object and record the before/after.
- Can you chain? A leaked email + a password-reset endpoint is account takeover; a leaked API key is a pivot.

## Completion self-check

- [ ] Two identities used, and both are named in the evidence
- [ ] The response body of the foreign object is captured, not just the status code
- [ ] Hit rate measured over a sample, with the denominator
- [ ] The fields exposed are named
- [ ] Write reach proven or explicitly ruled out
- [ ] Every touched object ID recorded

## Worker checklist

- [ ] Owner baseline saved before the attacker request
- [ ] `diff` used to prove the body differs, not eyeballed
- [ ] Enumeration capped (10–20 IDs) unless the goal needs more
- [ ] Writes limited to three objects, originals recorded
- [ ] One fact per endpoint, with the hit rate
- [ ] `report_finding` only after foreign data came back

## Penetration testing checklist

- [ ] Every ID-bearing parameter enumerated: path, query, body, GraphQL, nested, bulk
- [ ] Horizontal reach tested with a second identity
- [ ] Vertical reach tested with the low-privilege token
- [ ] ID encoding schemes decoded and re-encoded
- [ ] Method and content-type swaps tried where the direct call is blocked
- [ ] Mass assignment fields tried on the update endpoint
- [ ] Impact measured as a hit rate plus the exposed fields
- [ ] Evidence carries both identities, both bodies, and the touched IDs
