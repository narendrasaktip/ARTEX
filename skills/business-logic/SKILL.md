---
name: business-logic
description: "Invoke skill when the engagement authorizes business-logic testing: workflow step skipping, price-token/HMAC integrity (forge, crack, replay), balance and ledger double-spend, order state-machine violations, quantity and line-item coercion, coupon and refund abuse, and limit bypass on multi-step transactions."
---

# Business Logic

Companion to `api-security`, `payment-gateway`, `auth-account-lifecycle`. Standing finding quality gates apply — a logic bug is only real when the outcome is a concrete gain (money, goods, privilege, quota), not when the flow merely looks odd.

Payment callbacks, invoice lifecycle and webhook signatures are in `payment-gateway`. A second identity for cross-tenant work is in `auth-account-lifecycle`.

## Boundaries

- Money-touching flows first, and always on the smallest denomination available.
- State-changing: record the before/after of every object you touch, and prefer sandbox/test payment methods.
- Do not leave dangling orders or unpaid invoices if the app has a cancel path.

## Phase 1: map the state machine

Write the intended flow down before touching it:

```
cart → address → shipping → coupon → payment → confirm → fulfil
register → verify email → set password → login
apply → approve → provision → bill
```

Then list, for each step, what the server must be re-checking and probably is not: price, quantity, ownership, step order, prior-step completion, total.

## Phase 2: break the order

- Skip a step: call step 4 directly with a step-1 object
- Replay a step: re-submit `confirm` twice
- Go backwards: return to `cart` after payment and add an item
- Parallel: two tabs at the same step with different values
- Abandon and resume: leave a cart, change the price elsewhere, resume

## Phase 3: break the values

- Negative quantity: `-1` (credit instead of debit), `-0.01`
- Zero quantity, or a huge quantity that overflows the total
- Price in the body: `{"price": 1}`, `{"total": 0}`, `{"amount": 0.01}`
- Price token present? → Phase 3b, not this list
- Currency swap after the total is computed
- Rounding: many tiny items, or a value that rounds down
- Coupon stacking, reuse after use, reuse across accounts, case/whitespace variants, expired coupon with a clock skew
- Refund more than paid; refund twice; refund to a different method

## Phase 3b: price-token and HMAC integrity

Many top-up / voucher / e-commerce carts do not trust the raw price — they send an opaque `price_token`, `sign`, `hash`, or `checksum` alongside it. Three ways to break it, in order of cost:

| Approach | When | How |
|---|---|---|
| **Forge** | The signing key is in the bundle, or the token is `base64(price)` / `md5(price)` / `price+secret` with a weak secret | Recompute for the price you want. `pgsig.py identify` covers the constructions |
| **Crack** | The token is HMAC over the price and the key is unknown | Offline dictionary over `rockyou` + the site's own strings; the key space is usually a product name or a short word |
| **Replay** | The token is bound to nothing but the price | Mint a token for Rp1.000 once, reuse it on a Rp1.000.000 order; or swap the token between two of your own carts |

Then check what the token actually binds:

```bash
# take a valid token for product A at price P, send it with product B at price P
# take a valid token for price P, send it with a different price
# take a valid token from another account
# truncate the token, flip one hex char, send an empty token
```

| Observation | Meaning |
|---|---|
| Token accepted with a different product | Binds price only — pair with a product swap for the gain |
| Token accepted with a different price | The server ignores the token |
| Empty token accepted | The check is `if token != ""` |
| Truncated token accepted | Prefix compare, or no compare |
| Token from another account accepted | Not session-bound; any user's token works |
| Token valid after expiry stated in it | Expiry not enforced |

A signature over `price` with a **truncated HMAC** (first 8 hex chars) is a 4-byte brute force — 4 billion is too many online, but a 10-minute offline run against a known payload is not.

## Phase 3c: balance and ledger

Every wallet/points/deposit system is a ledger with a balance cache. Break the cache, not the arithmetic.

| Test | Gain when |
|---|---|
| Two concurrent debits of the full balance | Both succeed → negative balance or double spend |
| Debit, then read before the write commits | Stale balance reused for a second purchase |
| Refund to a different method than the original | Cash-out of a non-refundable credit |
| Refund after delivery | Goods plus money |
| Transfer to self | Ledger nets to zero but the balance grows |
| Negative amount on transfer/withdraw | Credit instead of debit |
| `held` vs `available` confusion | Spend held funds |
| Rounding on a percentage fee | Accumulate a fraction per transaction |
| Currency swap after the amount is fixed | 1000 IDR vs 1000 USD |
| Overflow a 32-bit balance field | Wrap to a large positive |

The concurrency test is the one that pays. Two requests, same balance, fired together:

```bash
# both read balance=100000, both withdraw 100000
for i in 1 2; do curl -s -X POST https://target/api/wallet/withdraw \
  -H "Authorization: Bearer $U" -H 'Content-Type: application/json' \
  -d '{"amount":100000,"to":"'"$MY_ACCT"'"}' & done; wait
# then read the balance and the ledger
curl -s -H "Authorization: Bearer $U" https://target/api/wallet/ledger | jq '.entries | length, .balance'
```

Two ledger entries and a negative balance is the finding. Two entries and a zero balance means the second was compensated — a note, not a finding.

## Phase 3d: order state machine

Write the states and the transitions the UI offers, then call the transitions the UI does not:

```
created → paid → processing → delivered → completed
                              ↘ refunded
        ↘ cancelled (only before paid?)
        ↘ expired
```

| Test | Broken when |
|---|---|
| Cancel after `delivered` | Refund without return |
| Cancel after `paid` but before `delivered`, twice | Double refund |
| Complete a `cancelled` order | State guard missing |
| Re-open a `refunded` order | Refund twice |
| Move to `delivered` as the buyer | Vertical state control |
| Skip `paid` → `delivered` | Payment not re-checked |
| Set the state via mass assignment (`{"status":"delivered"}`) | Server trusts the body |
| Replay the delivery callback | Duplicate goods |
| Two parallel `cancel` calls | Both refund |

Every state transition is a `PATCH`/`POST` with a state field. Enumerate the field names from the bundle: `status`, `state`, `order_status`, `payment_status`, `fulfillment_status`.

## Phase 3e: quantity and line-item coercion

The cart is an array; the total is computed from it. Break the computation.

| Test | Payload |
|---|---|
| Negative quantity | `{"qty":-1,"price":50000}` → total −50000 |
| Zero quantity | `{"qty":0}` with a per-item fee → fee only |
| Fractional quantity | `{"qty":0.5}` when only integers are valid |
| Huge quantity | `{"qty":2147483648}` → int32 overflow |
| Duplicate line items | Same SKU twice with a coupon applied per line |
| Item not in the catalog | `{"sku":"nonexistent","price":1}` |
| Price per line | `{"sku":"A","price":1}` overriding the catalog price |
| Discount on the line | `{"discount":50000}` greater than the line total |
| Remove the last item after applying the coupon | Coupon value applied to an empty cart |
| Swap the SKU after the price token is minted | Token binds the price, not the product |
| Array length change between quote and confirm | Recompute mismatch |

Measure the gain in the server's own total, then confirm it at checkout and, if a payment exists, in the invoice amount. A total that is wrong in the UI but correct on the invoice is not a finding.

## Phase 4: break the limits

- Rate limit: burst past it, then check whether the counter resets on a header change (`X-Forwarded-For`), a case change, or a trailing slash
- Quota: exceed the plan limit and check whether the check is on create or on read
- Trial: re-register with `user+1@`, a different case, or a trailing dot in the domain
- Invite/seat limits: accept an invite after the seat count is full
- File size/count limits: bypass with chunked upload or a second request

## Phase 5: prove the gain

- The gain must be visible in a server response: a lower total, a credit balance, an extra seat, a fulfilled order at the wrong price
- Measure it: "total 249.00 → 1.00", "balance 0 → 50", "3 of 3 seats used, 4th accepted"
- Check whether the gain survives a page reload (server-side) or only exists in the UI (client-side)

## Completion self-check

- [ ] The intended flow is written down
- [ ] The broken step and the broken value are both named
- [ ] The gain is shown in a server response, with before/after numbers
- [ ] Server-side vs client-side is determined
- [ ] Touched objects recorded and cleaned up where possible

## Worker checklist

- [ ] Flow mapped before the first request
- [ ] Smallest denomination used for money tests
- [ ] Before/after captured for every state change
- [ ] One fact per broken invariant, with the numbers
- [ ] `report_finding` only after the gain is server-visible

## Penetration testing checklist

- [ ] Every step of every money/privilege flow enumerated
- [ ] Step skipping, replay, and backwards navigation tried
- [ ] Negative, zero, fractional, and overflow quantities tried
- [ ] Server-trusted price/total fields tried
- [ ] Price-token/HMAC: forged, cracked, replayed, truncated, empty, cross-account
- [ ] Balance ledger: concurrent debit, stale read, refund-after-deliver, self-transfer, held vs available
- [ ] Order state machine: every transition the UI does not offer, called directly
- [ ] Line-item coercion: duplicate SKU, unknown SKU, per-line price, line discount, SKU swap after quote
- [ ] Coupon reuse, stacking, and cross-account reuse tried
- [ ] Refund and double-spend paths tried
- [ ] Rate, quota, trial, and seat limits tried with bypass variants
- [ ] Evidence carries the flow, the broken step, and the before/after numbers
