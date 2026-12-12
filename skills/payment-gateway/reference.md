# payment-gateway — reference

Signature constructions, canonicalisation traps, and the state machines that carry the money.

## A. Signature identification procedure

Order matters: the cheapest test that can falsify the hypothesis first.

1. **Is there a signature at all?** Re-send the genuine body with every header stripped except `Content-Type`. If the app acts on it, stop — that is the finding, no crypto needed.
2. **Is the signature over the body?** Flip one byte of a numeric field (`"amount":1000` → `"amount":1001`) and keep the original signature. Rejected → body-bound. Accepted → the signature is not what gates the action.
3. **Which header carries it?** Diff the genuine header set against a request the app accepts; the odd one out is the candidate. Names seen in the wild: `X-Callback-Signature`, `X-Signature`, `X-Hub-Signature`, `signature_key`, `security`, `X-Callback-Token`, `Xendit-Callback-Token`.
4. **Which construction?** Run `pgsig.py identify`.
5. **Which secret?** The harness takes several candidates. Sources, in order: the JS bundle (`js_deep.py`), a `.env` reachable through a misconfigured static path, a public repo of the same product, a support screenshot, a previous engagement's fact store.

## B. Constructions the harness tries

For each of `{raw_body, minified_body, sorted_query, body+timestamp, timestamp+body}` and each secret candidate:

```
HMAC-SHA1, HMAC-SHA256, HMAC-SHA384, HMAC-SHA512   → hex, hex-upper, base64
SHA1, SHA256, SHA512, MD5                          → over body+secret, secret+body
prefixed variants: "sha1=", "sha256=", "t=" + hex, "v1=" + base64
```

Plus, when `--fields` is given, the concatenation order over named fields (`order_id`, `status_code`, `gross_amount`, `amount`, `ref_id`, `merchant_id`, `timestamp`) — the Midtrans and Tokopay shapes.

The harness prints `MATCH` with the exact construction and stops, or `NO MATCH` with the constructions tried. `NO MATCH` is information: it means the body you captured is not the body that was signed (re-serialised by a proxy or by the app's own log), or the secret is wrong.

## C. Canonicalisation traps

| Trap | Symptom | Test |
|---|---|---|
| Body re-serialised | signature valid over pretty JSON, invalid over minified | send both, one will land |
| Key order | HMAC over `json_encode` differs from HMAC over the raw bytes | reorder keys, keep values |
| Unicode escaping | `\/` vs `/`, `é` vs `\u00e9` | send the escaped form |
| Trailing newline | PHP `file_get_contents("php://input")` keeps it | append `\n` |
| Content-Type | body read as form when the signature covers JSON | change the header only |
| Charset | `gross_amount` as number vs `"1000.00"` string | both |
| Timestamp format | `+07:00` vs `Z` vs epoch millis | all three |

## D. SNAP specifics

```
POST /api/v1.0/access-token/b2b
  headers: X-CLIENT-KEY, X-TIMESTAMP, X-SIGNATURE (base64 RSA-SHA256 over clientKey+"|"+timestamp)
  body:    {"grantType":"client_credentials"}
  → {"accessToken": "...", "expiresIn": 900, "tokenType": "Bearer"}

POST /api/v1.0/debit/payment-host-to-host
POST /api/v1.0/debit/status          {"originalPartnerReferenceNo": "...", "serviceCode": "54"}
POST /api/v1.0/debit/cancel
POST /api/v1.0/debit/refund
POST /api/v1.0/qr/qr-mpm-generate
POST /api/v1.0/qr/qr-mpm-query
POST /api/v1.0/emoney/topup
  headers: Authorization: Bearer <token>, X-TIMESTAMP, X-SIGNATURE (base64 HMAC-SHA512),
           X-PARTNER-ID, X-EXTERNAL-ID, CHANNEL-ID
```

- `X-EXTERNAL-ID` is the de-facto idempotency key. Reuse it with a changed body to test whether the key or the body wins.
- `originalPartnerReferenceNo` / `originalReferenceNo` are the app's order ids — usually guessable, always enumerable from the app's own list endpoint.
- `/debit/status` and `/qr/qr-mpm-query` are reads. If the merchant secret leaks, they read other customers' payments.

## E. Invoice state machines

```
create → pending → paid → fulfilled
                 ↘ expired
                 ↘ cancelled
                 ↘ refunded
```

Tests per edge:

| Edge | Broken when |
|---|---|
| pending → paid | accepted without a gateway re-query |
| paid → fulfilled | fulfilled twice on a duplicate callback |
| paid → refunded | refund without a reversal of the credited balance |
| pending → cancelled | cancel after fulfilment still delivers |
| expired → paid | expiry is a UI flag only |

The re-query test is the one to run first: send `paid`, then read the gateway's own status. Two different answers is the finding.

## F. Credential sources inside the target

```bash
# keys in the bundle
grep -rhoaE '(server_key|serverKey|client_secret|clientSecret|privateKey|api_key|apiKey|secret|merchantId|clientKey)["'"'"']?\s*[:=]\s*["'"'"'][^"'"'"']{8,}' recon/js/*.js | head -30
# Midtrans-shaped
grep -rhoaE '(SB-Mid-server|Mid-server|VT-server)-[A-Za-z0-9_-]+' recon/js/*.js
# Xendit
grep -rhoaE 'xnd_(development|production)_[A-Za-z0-9]+' recon/js/*.js
# DOKU
grep -rhoaE '(BRN|MCH)-[0-9]{6,}' recon/js/*.js
# RSA private keys
grep -rhoaE -- '-----BEGIN (RSA )?PRIVATE KEY-----' recon/js/*.js
```

A server key in a bundle is the whole merchant account: `GET /v2/<order_id>/status`, `POST /v2/<order_id>/cancel`, `POST /v2/<order_id>/refund`. Enumerate `order_id` from the app's own order list and from the timestamp pattern (`ORDER-20261212-0001`).

## G. What separates a note from a finding

| Observation | Verdict |
|---|---|
| Callback accepts a body with no signature header | hardening note unless the state changed |
| Signature recomputable with a leaked key, and the app credits the balance | finding |
| Static token compare with `==` and a measurable timing step | finding only when combined with the token leak; otherwise note |
| Expired invoice accepted as paid | finding, with the before/after state |
| Duplicate callback credits twice | finding, with both balances |
| App never re-queries the gateway | finding when the forged callback settles a real invoice |
