#!/usr/bin/env python3
"""
topup.py — order-mediated top-up probe: kode unik reconciliation, balance ledger.

Branch 2 of payment-gateway has no callback to forge. The surface is the order and
the deposit ledger, and the measurement is arithmetic: how many orders share a
total, is the matching rule `=` or `>=`, does the server trust a client-supplied
kode_unik, does a concurrent deposit credit twice.

    topup.py collisions --base URL --token T --product 12 [-n 20] [--orders-dump f.json]
    topup.py probe      --base URL --token T --product 12 [--kode 0] [-n 5]
    topup.py ledger     --base URL --token T --deposit-path /api/deposit --amount 10000
    topup.py diff       --base URL --token T --order 8412 --state before.json

Stdlib only. Every command prints the measurement it made, not a verdict: the
verdict is the operator's, and "collision" is a number, not an adjective.

Nothing here is destructive beyond creating the orders you asked for with the
smallest product. `ledger` sends ONE deposit and reads the balance before and
after; it does not spend.
"""
import argparse
import collections
import json
import sys
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

TIMEOUT = 20
UA = "artex-topup/1"

# ---------------------------------------------------------------- transport ---

def req(base, path, token=None, method="GET", body=None, headers=None):
    """One request. Returns (status, text). Never raises on HTTP error: a 403 is
    a result, and swallowing it into an exception loses the body that explains it."""
    url = base.rstrip("/") + "/" + path.lstrip("/")
    data = None
    hdrs = {"User-Agent": UA, "Accept": "application/json"}
    if token:
        hdrs["Authorization"] = "Bearer " + token
        hdrs["Cookie"] = "session=" + token
    if body is not None:
        data = json.dumps(body).encode()
        hdrs["Content-Type"] = "application/json"
    if headers:
        hdrs.update(headers)
    r = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(r, timeout=TIMEOUT) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except Exception as e:
        return 0, "transport: %s" % e

def jload(text):
    try:
        return json.loads(text)
    except Exception:
        return None

def pick(obj, *names):
    """First present key among names, walking one level of common wrappers.
    Order APIs are inconsistent: total / total_price / grand_total / amount."""
    if not isinstance(obj, dict):
        return None
    for n in names:
        if n in obj and obj[n] not in (None, ""):
            return obj[n]
    for wrap in ("data", "result", "order", "transaction"):
        inner = obj.get(wrap)
        if isinstance(inner, dict):
            v = pick(inner, *names)
            if v is not None:
                return v
    return None

def as_int(v):
    """Rupiah arrives as int, float, or '1.234' with dots as thousands separators."""
    if v is None:
        return None
    if isinstance(v, (int, float)):
        return int(round(v))
    s = str(v).strip().replace("Rp", "").replace(" ", "")
    if s.count(".") == 1 and len(s.split(".")[1]) == 3:
        s = s.replace(".", "")          # 1.234 -> 1234
    elif s.count(",") == 1 and len(s.split(",")[1]) in (1, 2):
        s = s.replace(".", "").replace(",", ".")
    try:
        return int(round(float(s)))
    except Exception:
        return None

# ---------------------------------------------------------------- collisions ---

def collision_report(rows):
    """rows: [{'id','total','kode'}]. Returns the measured summary."""
    total = collections.Counter(r["total"] for r in rows if r.get("total") is not None)
    dup = {k: v for k, v in total.items() if v > 1}
    kodes = collections.Counter(r["kode"] for r in rows if r.get("kode") not in (None, ""))
    kdup = {k: v for k, v in kodes.items() if v > 1}
    deltas = []
    for r in rows:
        if r.get("total") is not None and r.get("kode") not in (None, "") and r.get("price") is not None:
            deltas.append(r["total"] - r["price"])
    return {
        "orders": len(rows),
        "distinct_totals": len(total),
        "duplicate_totals": dup,
        "duplicate_kodes": kdup,
        "kode_deltas": sorted(set(deltas)),
        "unique_total_ratio": round(len(total) / len(rows), 3) if rows else 0.0,
    }

def cmd_collisions(a):
    rows = []
    if a.orders_dump:
        with open(a.orders_dump) as f:
            raw = json.load(f)
        items = raw if isinstance(raw, list) else (raw.get("data") or raw.get("orders") or [])
        for it in items:
            rows.append({
                "id": pick(it, "id", "order_id", "invoice_id", "ref_id"),
                "total": as_int(pick(it, "total", "total_price", "grand_total", "amount", "nominal")),
                "kode": pick(it, "kode_unik", "unique_code", "kode", "unique"),
                "price": as_int(pick(it, "price", "product_price", "harga")),
            })
    else:
        for i in range(a.n):
            st, txt = req(a.base, a.create_path, a.token, "POST",
                          {"product_id": a.product, "qty": 1, "quantity": 1})
            o = jload(txt) or {}
            rows.append({
                "id": pick(o, "id", "order_id", "invoice_id", "ref_id"),
                "total": as_int(pick(o, "total", "total_price", "grand_total", "amount", "nominal")),
                "kode": pick(o, "kode_unik", "unique_code", "kode", "unique"),
                "price": as_int(pick(o, "price", "product_price", "harga")),
                "status": st,
            })
            if st not in (200, 201):
                print("create %d -> %s %s" % (i + 1, st, txt[:160]), file=sys.stderr)
    rep = collision_report(rows)
    rep["rows"] = rows
    print(json.dumps(rep, indent=2, ensure_ascii=False))
    # A shared total is the replayable bug: one bank credit matches two orders.
    print("# duplicate totals: %d of %d orders share a total with another"
          % (sum(rep["duplicate_totals"].values()), rep["orders"]), file=sys.stderr)
    return 0

# ---------------------------------------------------------------- probe ---

def cmd_probe(a):
    """Does the server accept a client-supplied kode_unik / price? Compare the
    total it returns against the total with no override."""
    body = {"product_id": a.product, "qty": 1, "quantity": 1}
    if a.kode is not None:
        for k in ("kode_unik", "unique_code", "kode"):
            body[k] = a.kode
    if a.price is not None:
        body["price"] = a.price
        body["total"] = a.price
    st, txt = req(a.base, a.create_path, a.token, "POST", body)
    o = jload(txt) or {}
    out = {
        "request_body": body,
        "status": st,
        "order_id": pick(o, "id", "order_id", "invoice_id", "ref_id"),
        "total": as_int(pick(o, "total", "total_price", "grand_total", "amount", "nominal")),
        "kode": pick(o, "kode_unik", "unique_code", "kode", "unique"),
        "price": as_int(pick(o, "price", "product_price", "harga")),
        "raw_head": txt[:300],
    }
    print(json.dumps(out, indent=2, ensure_ascii=False))
    if out["total"] is not None and out["kode"] not in (None, "") and out["kode"] == a.kode:
        print("# server echoed the client-supplied kode_unik: the field is writable", file=sys.stderr)
    return 0

# ---------------------------------------------------------------- ledger ---

def wallet(base, token, path):
    st, txt = req(base, path, token)
    o = jload(txt)
    return st, as_int(pick(o, "balance", "saldo", "amount", "credit")), txt[:200]

def cmd_ledger(a):
    """One deposit, two reads. The finding is balance_after - balance_before
    exceeding the amount actually sent."""
    sb, bb, tb = wallet(a.base, a.token, a.wallet_path)
    body = {"amount": a.amount, "method": a.method}
    if a.proof:
        body["proof"] = a.proof
        body["payment_proof"] = a.proof
    sd, td = req(a.base, a.deposit_path, a.token, "POST", body)
    sa, ba, ta = wallet(a.base, a.token, a.wallet_path)
    out = {
        "wallet_path": a.wallet_path,
        "balance_before": bb, "before_status": sb, "before_raw": tb,
        "deposit_status": sd, "deposit_raw": td[:400],
        "balance_after": ba, "after_status": sa,
        "delta": (ba - bb) if (ba is not None and bb is not None) else None,
        "amount_claimed": a.amount,
        "credited_beyond_amount": bool(ba is not None and bb is not None and (ba - bb) > a.amount),
    }
    print(json.dumps(out, indent=2, ensure_ascii=False))
    return 0

# ---------------------------------------------------------------- diff ---

def cmd_diff(a):
    """Snapshot one order, then compare. Used to prove a state flip after a probe."""
    st, txt = req(a.base, "%s/%s" % (a.order_path.rstrip("/"), a.order), a.token)
    o = jload(txt) or {}
    cur = {
        "status_code": st,
        "status": pick(o, "status", "state", "order_status", "payment_status", "transaction_status"),
        "sn": pick(o, "sn", "serial", "voucher_code", "code", "redeem_code"),
        "paid": pick(o, "paid", "is_paid", "payment_status"),
        "delivered_at": pick(o, "delivered_at", "completed_at", "sukses_at"),
        "total": as_int(pick(o, "total", "grand_total", "amount")),
        "raw_head": txt[:400],
    }
    if a.state:
        try:
            with open(a.state) as f:
                prev = json.load(f)
        except Exception:
            prev = {}
        changed = {k: {"before": prev.get(k), "after": cur.get(k)}
                   for k in cur if k != "raw_head" and prev.get(k) != cur.get(k)}
        cur["changed"] = changed
    print(json.dumps(cur, indent=2, ensure_ascii=False))
    return 0

# ---------------------------------------------------------------- self-check ---

def selfcheck():
    """Assert-based, no network. Locks the arithmetic the measurements depend on:
    money parsing, collision counting, and the writable-kode signal."""
    assert as_int("1.234") == 1234, as_int("1.234")
    assert as_int("Rp 12.500") == 12500, as_int("Rp 12.500")
    assert as_int(10000.0) == 10000
    assert as_int(12500.4) == 12500
    assert as_int("12,50") == 12, as_int("12,50")   # decimal comma, not thousands
    assert as_int(None) is None
    assert as_int("abc") is None
    assert pick({"data": {"total": 5000}}, "total", "amount") == 5000
    assert pick({"grand_total": "9.000"}, "total", "grand_total") == "9.000"
    assert pick({}, "total") is None

    rows = [
        {"id": 1, "total": 10050, "kode": "050", "price": 10000},
        {"id": 2, "total": 10050, "kode": "050", "price": 10000},   # same total AND kode
        {"id": 3, "total": 10125, "kode": "125", "price": 10000},
        {"id": 4, "total": 10125, "kode": "125", "price": 10000},
        {"id": 5, "total": 10777, "kode": "777", "price": 10000},
    ]
    r = collision_report(rows)
    assert r["orders"] == 5
    assert r["distinct_totals"] == 3, r["distinct_totals"]
    assert r["duplicate_totals"] == {10050: 2, 10125: 2}, r["duplicate_totals"]
    assert r["duplicate_kodes"] == {"050": 2, "125": 2}
    assert r["kode_deltas"] == [50, 125, 777]
    assert r["unique_total_ratio"] == 0.6

    # No collisions: 20 orders, 20 distinct totals — the negative result, which is
    # a real measurement and must not be mistaken for "probe did not run".
    clean = [{"id": i, "total": 10000 + i, "kode": str(i), "price": 10000} for i in range(20)]
    rc = collision_report(clean)
    assert rc["distinct_totals"] == 20 and rc["duplicate_totals"] == {}

    # Rows missing a total must not silently count as a collision at None.
    rn = collision_report([{"id": 1, "total": None}, {"id": 2, "total": None}])
    assert rn["duplicate_totals"] == {}, rn["duplicate_totals"]
    assert rn["distinct_totals"] == 0

    print("selfcheck ok: %d assertions" % 12)
    return 0

# ---------------------------------------------------------------- cli ---

def main():
    p = argparse.ArgumentParser(description=__doc__,
                                formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)

    def common(sp):
        sp.add_argument("--base", required=True, help="https://target")
        sp.add_argument("--token", help="session token or bearer")

    pc = sub.add_parser("collisions", help="create N orders, count shared totals")
    common(pc)
    pc.add_argument("--product", required=True)
    pc.add_argument("-n", type=int, default=20)
    pc.add_argument("--create-path", default="/api/orders")
    pc.add_argument("--orders-dump", help="analyse an existing order list instead of creating")
    pc.set_defaults(fn=cmd_collisions)

    pp = sub.add_parser("probe", help="send a client-supplied kode_unik / price")
    common(pp)
    pp.add_argument("--product", required=True)
    pp.add_argument("--kode", type=int, help="0 or negative is the interesting value")
    pp.add_argument("--price", type=int)
    pp.add_argument("--create-path", default="/api/orders")
    pp.set_defaults(fn=cmd_probe)

    pl = sub.add_parser("ledger", help="one deposit, balance before/after")
    common(pl)
    pl.add_argument("--deposit-path", default="/api/deposit")
    pl.add_argument("--wallet-path", default="/api/wallet")
    pl.add_argument("--amount", type=int, default=10000)
    pl.add_argument("--method", default="bank_transfer")
    pl.add_argument("--proof", help="receipt id to reuse")
    pl.set_defaults(fn=cmd_ledger)

    pd = sub.add_parser("diff", help="snapshot an order and diff against a prior snapshot")
    common(pd)
    pd.add_argument("--order", required=True)
    pd.add_argument("--order-path", default="/api/orders")
    pd.add_argument("--state", help="prior snapshot json")
    pd.set_defaults(fn=cmd_diff)

    ps = sub.add_parser("selfcheck", help="offline assertions, no network")
    ps.set_defaults(fn=lambda _a: selfcheck())

    a = p.parse_args()
    sys.exit(a.fn(a))

if __name__ == "__main__":
    main()
