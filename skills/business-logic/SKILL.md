---
name: business-logic
description: "Invoke skill when the engagement authorizes business-logic testing: workflow step skipping, price and quantity manipulation, coupon and refund abuse, state-machine violations, and limit bypass on multi-step transactions."
---

# Business Logic

Companion to `api-security`. Standing finding quality gates apply — a logic bug is only real when the outcome is a concrete gain (money, goods, privilege, quota), not when the flow merely looks odd.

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
- Currency swap after the total is computed
- Rounding: many tiny items, or a value that rounds down
- Coupon stacking, reuse after use, reuse across accounts, case/whitespace variants, expired coupon with a clock skew
- Refund more than paid; refund twice; refund to a different method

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
- [ ] Negative, zero, and overflow quantities tried
- [ ] Server-trusted price/total fields tried
- [ ] Coupon reuse, stacking, and cross-account reuse tried
- [ ] Refund and double-spend paths tried
- [ ] Rate, quota, trial, and seat limits tried with bypass variants
- [ ] Evidence carries the flow, the broken step, and the before/after numbers
