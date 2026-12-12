#!/usr/bin/env python3
"""
pgsig.py — payment-gateway callback signature identification and forgery.

    pgsig.py identify --body cb.json --headers cb.hdr --secret S [--secret S2 ...] [--fields a,b,c]
    pgsig.py sign --scheme tripay --body cb.json --secret S
    pgsig.py sign --scheme digiflazz --body cb.json --secret S
    pgsig.py sign --scheme midtrans --body cb.json --server-key K
    pgsig.py sign --scheme snap --method POST --path /api/v1.0/debit/status \
                  --body cb.json --token T --client-secret S [--timestamp ISO]
    pgsig.py snap-token --client-key K --private-key key.pem [--timestamp ISO]

Stdlib only. `identify` recomputes ~90 constructions over one captured callback and
prints the one that matches; everything else builds the header the target expects.

The point of `identify` is that provider docs and provider implementations disagree.
Recomputing beats reading: a match names the scheme, the secret and the exact byte
range that was signed, which is what a forgery needs.
"""
import argparse
import base64
import hashlib
import hmac
import json
import sys
from datetime import datetime, timedelta, timezone


# ---------------------------------------------------------------- helpers ---

def read_bytes(path):
    with open(path, "rb") as f:
        return f.read()


def parse_headers(path):
    """Header file from `curl -D`. Lowercase keys, last value wins."""
    out = {}
    with open(path, "r", errors="ignore") as f:
        for line in f:
            line = line.rstrip("\r\n")
            if not line or line.startswith("HTTP/"):
                continue
            name, sep, val = line.partition(":")
            if sep:
                out[name.strip().lower()] = val.strip()
    return out


def minify(raw):
    """Minified JSON if it parses, else the raw bytes (a signature covers bytes)."""
    try:
        return json.dumps(json.loads(raw), separators=(",", ":")).encode()
    except Exception:
        return raw


def sorted_query(raw):
    """application/x-www-form-urlencoded body, keys sorted."""
    try:
        text = raw.decode()
        pairs = [p.split("=", 1) for p in text.split("&") if p]
        pairs.sort(key=lambda p: p[0])
        return "&".join("=".join(p) for p in pairs).encode()
    except Exception:
        return raw


def sorted_json_query(raw):
    """JSON body flattened to `k=v` in sorted key order (many local gateways)."""
    try:
        obj = json.loads(raw)
    except Exception:
        return None
    if not isinstance(obj, dict):
        return None
    parts = []
    for k in sorted(obj):
        v = obj[k]
        if isinstance(v, bool):
            v = "true" if v else "false"
        elif v is None:
            v = ""
        elif isinstance(v, (dict, list)):
            v = json.dumps(v, separators=(",", ":"))
        parts.append(f"{k}={v}")
    return "&".join(parts).encode()


def field_concat(raw, fields):
    """Concatenate named fields in the given order, no separator."""
    try:
        obj = json.loads(raw)
    except Exception:
        return None
    if not isinstance(obj, dict):
        return None
    vals = []
    for f in fields:
        if f not in obj:
            return None
        v = obj[f]
        if isinstance(v, bool):
            v = "true" if v else "false"
        elif isinstance(v, (dict, list)):
            v = json.dumps(v, separators=(",", ":"))
        vals.append(str(v))
    return "".join(vals).encode()


HASHES = {
    "md5": hashlib.md5,
    "sha1": hashlib.sha1,
    "sha256": hashlib.sha256,
    "sha384": hashlib.sha384,
    "sha512": hashlib.sha512,
}

HMACS = {
    "hmac-sha1": hashlib.sha1,
    "hmac-sha256": hashlib.sha256,
    "hmac-sha384": hashlib.sha384,
    "hmac-sha512": hashlib.sha512,
}


def encodings(digest):
    return {
        "hex": digest.hex(),
        "hex-upper": digest.hex().upper(),
        "base64": base64.b64encode(digest).decode(),
    }


def candidate_messages(raw, fields, timestamp):
    """Every byte string a provider plausibly signs."""
    msgs = {"raw": raw, "minified": minify(raw), "sorted_query": sorted_query(raw)}
    sq = sorted_json_query(raw)
    if sq is not None:
        msgs["sorted_json_query"] = sq
    if fields:
        fc = field_concat(raw, fields)
        if fc is not None:
            msgs["field_concat"] = fc
    if timestamp:
        ts = timestamp.encode()
        msgs["raw+timestamp"] = raw + ts
        msgs["timestamp+raw"] = ts + raw
    return msgs


def observe(secret, msg):
    """Yield (construction_name, value) for every construction over one secret/message."""
    for hname, hfn in HMACS.items():
        try:
            d = hmac.new(secret, msg, hfn).digest()
        except Exception:
            continue
        for ename, val in encodings(d).items():
            yield f"{hname}({ename})", val
            if hname == "hmac-sha1":
                yield f"sha1=+{hname}({ename})", "sha1=" + val
                yield f"sha256=+{hname}({ename})", "sha256=" + val
    for hname, hfn in HASHES.items():
        for label, payload in (("msg+secret", msg + secret), ("secret+msg", secret + msg)):
            d = hfn(payload).digest()
            for ename, val in encodings(d).items():
                yield f"{hname}({label},{ename})", val
    # base64(secret) compared verbatim, seen in hand-rolled callbacks
    yield "base64(secret)", base64.b64encode(secret).decode()


# ---------------------------------------------------------------- commands ---

def cmd_identify(a):
    raw = read_bytes(a.body)
    hdrs = parse_headers(a.headers) if a.headers else {}
    fields = [f.strip() for f in a.fields.split(",")] if a.fields else None

    # The observed value: the signature header, or any header whose value is not a
    # known non-signature. Prefer the explicit names first.
    preferred = [
        "x-callback-signature", "x-signature", "x-hub-signature",
        "signature_key", "signature", "security", "x-callback-token",
        "xendit-callback-token", "x-xendit-callback-token", "sign",
    ]
    observed = {}
    for name in preferred:
        if name in hdrs:
            observed[name] = hdrs[name]
    if not observed:
        for name, val in hdrs.items():
            if name.startswith(("x-", "content-", "user-agent", "accept", "host",
                                "connection", "date", "server", "vary", "cache")):
                continue
            observed[name] = val
    if not observed:
        print("NO SIGNATURE HEADER — the callback carries none of the known names.")
        print("headers seen: " + (", ".join(sorted(hdrs)) or "(none)"))
        print("Next: resend the body with no signature header. If it is still processed,")
        print("      the signature does not gate the action; report the state change instead.")
        return 1

    secrets = [s.encode() for s in (a.secret or [])]
    if not secrets:
        print("no --secret given: only structural checks ran")
        for name, val in observed.items():
            print(f"  {name}: {val[:16]}{'...' if len(val) > 16 else ''} "
                  f"(len {len(val)}, looks like: {guess_encoding(val)})")
        return 0

    ts = a.timestamp
    if ts is None:
        ts = next((v for k, v in hdrs.items() if "timestamp" in k or k == "x-date"), None)

    tried = 0
    for si, secret in enumerate(secrets):
        for mname, msg in candidate_messages(raw, fields, ts).items():
            for cname, val in observe(secret, msg):
                tried += 1
                for hname, hval in observed.items():
                    if val == hval or val == hval.strip():
                        print(f"MATCH  header={hname}")
                        print(f"       secret=--secret #{si + 1}")
                        print(f"       message={mname}  construction={cname}")
                        print(f"       value={val[:24]}{'...' if len(val) > 24 else ''}")
                        return 0
                    # digest inside a longer composite, e.g. "t=...,v1=..."
                    if len(val) >= 16 and val in hval:
                        print(f"MATCH(substring) header={hname} secret=--secret #{si + 1} "
                              f"message={mname} construction={cname}")
                        return 0

    print(f"NO MATCH after {tried} constructions over {len(secrets)} secret candidate(s).")
    print("Usual causes, in order:")
    print("  1. the body was re-serialised before hashing — try --body with the exact")
    print("     bytes from the gateway, not from a proxy or the app's log")
    print("  2. the secret is wrong — hunt it in the bundle (reference.md section F)")
    print("  3. the signature covers a timestamp you did not capture — pass --timestamp")
    print("  4. the concatenation is over named fields — pass --fields order_id,status_code,...")
    return 1


def guess_encoding(val):
    if val.startswith("sha1=") or val.startswith("sha256="):
        return "prefixed hex"
    if all(c in "0123456789abcdef" for c in val) and len(val) in (32, 40, 64, 96, 128):
        return "hex digest"
    if all(c in "0123456789abcdefABCDEF" for c in val) and len(val) in (32, 40, 64, 96, 128):
        return "hex digest (upper)"
    if len(val) % 4 == 0 and val.endswith("="):
        return "base64"
    return "opaque"


def cmd_sign(a):
    raw = read_bytes(a.body)
    scheme = a.scheme

    if scheme == "tripay":
        sig = hmac.new(a.secret.encode(), raw, hashlib.sha256).hexdigest()
        print(f"X-Callback-Signature: {sig}")
        return 0

    if scheme == "digiflazz":
        sig = hmac.new(a.secret.encode(), raw, hashlib.sha1).hexdigest()
        print(f"X-Hub-Signature: sha1={sig}")
        return 0

    if scheme == "midtrans":
        try:
            obj = json.loads(raw)
        except Exception:
            print("midtrans needs a JSON body with order_id, status_code, gross_amount")
            return 1
        order = str(obj.get("order_id", ""))
        status = str(obj.get("status_code", "200"))
        gross = obj.get("gross_amount", "")
        if isinstance(gross, (int, float)):
            gross = f"{float(gross):.2f}"
        gross = str(gross)
        payload = (order + status + gross + a.server_key).encode()
        print(f"signature_key: {hashlib.sha512(payload).hexdigest()}")
        return 0

    if scheme == "snap":
        ts = a.timestamp or iso_now()
        body_hash = hashlib.sha256(minify(raw)).hexdigest()
        sts = f"{a.method.upper()}:{a.path}:{a.token}:{body_hash}:{ts}"
        sig = base64.b64encode(
            hmac.new(a.client_secret.encode(), sts.encode(), hashlib.sha512).digest()
        ).decode()
        print(f"X-TIMESTAMP: {ts}")
        print(f"X-SIGNATURE: {sig}")
        print(f"Authorization: Bearer {a.token}")
        return 0

    if scheme == "snap-body":
        # The symmetric signature over a body you supply, printing the stringToSign
        # too: when the target rejects it, the diff between your stringToSign and
        # the one its error names is the answer.
        ts = a.timestamp or iso_now()
        body_hash = hashlib.sha256(minify(raw)).hexdigest()
        sts = f"{a.method.upper()}:{a.path}:{a.token}:{body_hash}:{ts}"
        sig = base64.b64encode(
            hmac.new(a.client_secret.encode(), sts.encode(), hashlib.sha512).digest()
        ).decode()
        print(f"stringToSign: {sts}")
        print(f"X-SIGNATURE: {sig}")
        return 0

    print(f"unknown scheme: {scheme}")
    print("known: tripay, digiflazz, midtrans, snap, snap-body")
    return 1


def cmd_snap_token(a):
    """B2B access token: base64(RSA-SHA256(clientKey|timestamp)) over a PEM key."""
    ts = a.timestamp or iso_now()
    sts = f"{a.client_key}|{ts}"
    try:
        from cryptography.hazmat.primitives import hashes, serialization
        from cryptography.hazmat.primitives.asymmetric import padding
    except ImportError:
        print("needs the cryptography package: pip3 install --break-system-packages cryptography",
              file=sys.stderr)
        return 1
    pem = read_bytes(a.private_key)
    key = serialization.load_pem_private_key(pem, password=None)
    sig = key.sign(sts.encode(), padding.PKCS1v15(), hashes.SHA256())
    print(f"X-CLIENT-KEY: {a.client_key}")
    print(f"X-TIMESTAMP: {ts}")
    print(f"X-SIGNATURE: {base64.b64encode(sig).decode()}")
    print("POST /api/v1.0/access-token/b2b  body: {\"grantType\":\"client_credentials\"}")
    return 0


def iso_now(offset_hours=7):
    """Jakarta offset by default: SNAP rejects a timestamp outside the gateway's window."""
    tz = timezone(timedelta(hours=offset_hours))
    return datetime.now(tz).strftime("%Y-%m-%dT%H:%M:%S%z")[:-2] + ":" + \
        datetime.now(tz).strftime("%z")[-2:]


def main():
    p = argparse.ArgumentParser(description=__doc__,
                                formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)

    pi = sub.add_parser("identify", help="recompute the callback signature")
    pi.add_argument("--body", required=True)
    pi.add_argument("--headers", help="curl -D dump")
    pi.add_argument("--secret", action="append", help="repeatable secret candidate")
    pi.add_argument("--fields", help="comma-separated field order for concatenation")
    pi.add_argument("--timestamp")
    pi.set_defaults(fn=cmd_identify)

    ps = sub.add_parser("sign", help="build the signature header for a body")
    ps.add_argument("--scheme", required=True,
                    choices=["tripay", "digiflazz", "midtrans", "snap", "snap-body"])
    ps.add_argument("--body", required=True)
    ps.add_argument("--secret")
    ps.add_argument("--server-key")
    ps.add_argument("--client-secret")
    ps.add_argument("--token")
    ps.add_argument("--method", default="POST")
    ps.add_argument("--path")
    ps.add_argument("--timestamp")
    ps.set_defaults(fn=cmd_sign)

    pt = sub.add_parser("snap-token", help="SNAP B2B access token (RSA-SHA256)")
    pt.add_argument("--client-key", required=True)
    pt.add_argument("--private-key", required=True)
    pt.add_argument("--timestamp")
    pt.set_defaults(fn=cmd_snap_token)

    a = p.parse_args()
    sys.exit(a.fn(a))


if __name__ == "__main__":
    main()
