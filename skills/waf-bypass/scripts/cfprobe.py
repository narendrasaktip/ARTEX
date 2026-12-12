#!/usr/bin/env python3
"""Cloudflare bot-management probe: pass the fingerprint layer, then replay the clearance.

Why this exists: waf-bypass Phase 3/4 mutate the HTTP message, but Cloudflare decides
before it parses a single header — the TLS ClientHello and HTTP/2 settings are the
first thing scored. Python's ssl module emits a JA3 that no browser has ever emitted,
so every mutation gets blocked for a reason that has nothing to do with the payload.
curl_cffi wraps curl-impersonate and emits a real browser's ClientHello, which is the
cheap fix. The second half of the problem is state: once the browser clears a JS
challenge it holds `cf_clearance`, and that cookie is bound to the IP that earned it.

    cfprobe.py check  --url U [--impersonate chrome] [--proxy P] [--cookie J]
    cfprobe.py sweep  --url U [--proxy P]          # every fingerprint, report which passes
    cfprobe.py replay --url U --cookies cookies.json [--proxy P]
    cfprobe.py selfcheck

Exit code: 0 pass, 3 challenge, 4 block, 5 unknown, 2 error.
"""
import argparse
import json
import os
import sys

try:
    from curl_cffi import requests as creq
    from curl_cffi.requests import BrowserType
    # Newest first: an impersonation string this version does not know raises at
    # request time, and `sweep` skips it, so an over-new list degrades to the newest
    # one actually supported rather than failing the run.
    TARGETS = [b.value for b in reversed(list(BrowserType))]
except Exception:  # pragma: no cover - only when the image lacks curl_cffi
    creq = None
    TARGETS = []

# Fallback for when the enum is absent. Verified against curl_cffi 0.7.4 (the pinned
# version), whose newest chrome is `chrome124` — a `chrome136` here would only ever
# raise "Impersonating unknown browser". Keeping real strings means `list` is useful
# even in the degraded path.
FALLBACK_TARGETS = [
    "chrome", "chrome124", "chrome123", "chrome120", "chrome119", "chrome116",
    "chrome110", "chrome107", "safari17_2_ios", "safari17_0", "safari15_5",
    "edge101", "edge99",
]

CHALLENGE_MARKERS = (
    "just a moment",
    "cf-challenge-running",
    "challenge-platform",
    "/cdn-cgi/challenge",
    "cf_chl_opt",
    "enable javascript and cookies to continue",
    "checking your browser",
    "attention required",
    "verifying you are human",
    "cf-error-details",
)


def candidates():
    return TARGETS or FALLBACK_TARGETS


def parse_cookies(raw):
    """Playwright `context.cookies()` dump → {name: value}.

    Accepts the list form (each entry a dict with name/value), the flattened dict form,
    and a {"cookies": [...]} wrapper from a saved storage-state file. Anything else is
    rejected rather than silently producing an empty jar — an empty jar turns a real
    block into a false "no clearance" conclusion.
    """
    if isinstance(raw, dict) and "cookies" in raw:
        raw = raw["cookies"]
    if isinstance(raw, dict):
        return {str(k): str(v) for k, v in raw.items()}
    if isinstance(raw, list):
        out = {}
        for c in raw:
            if isinstance(c, dict) and "name" in c:
                out[str(c["name"])] = str(c.get("value", ""))
        # A Playwright jar carries cookies for every host the browser touched. Replaying
        # all of them puts the target's own CSRF/session cookies into an unrelated
        # request, which is how a working probe becomes an unexplained 403.
        keep = {k: v for k, v in out.items() if k.startswith(("cf_", "__cf"))}
        return keep
    raise ValueError("unrecognised cookie dump: expected a list of "
                     "{name,value,...} or a {name: value} map")


def load_cookie_file(path):
    with open(path, "r", encoding="utf-8") as fh:
        return parse_cookies(json.load(fh))


def classify(status, headers, body):
    """Map one response to the layer that produced it.

    The distinction that matters operationally: `challenge` means the fingerprint and
    the JS execution are both fine but the score is not — retrying with another
    encoding is wasted work. `block` means the WAF rule fired — mutation may help.
    """
    h = {str(k).lower(): str(v) for k, v in headers.items()}
    mitigated = h.get("cf-mitigated", "").lower()
    text = (body or "")[:20000].lower()
    marker = next((m for m in CHALLENGE_MARKERS if m in text), "")

    if mitigated == "challenge" or marker:
        return "challenge", marker or "cf-mitigated:challenge"
    if status in (403, 429, 503) and ("cf-ray" in h or "cloudflare" in h.get("server", "").lower()):
        return "block", "cf-ray=%s server=%s" % (h.get("cf-ray", "-"), h.get("server", "-"))
    if 200 <= status < 400 and "cf-ray" in h:
        return "pass", "cf-ray=%s" % h.get("cf-ray", "-")
    if 200 <= status < 400:
        return "pass", "no cf headers (origin reachable directly?)"
    return "unknown", "status=%s" % status


VERDICT_EXIT = {"pass": 0, "challenge": 3, "block": 4, "unknown": 5}


def fetch(url, impersonate, proxy, cookies, insecure, timeout):
    if creq is None:
        raise RuntimeError("curl_cffi is not installed in this image "
                           "(pip install --break-system-packages curl_cffi)")
    kwargs = {
        "impersonate": impersonate,
        "timeout": timeout,
        "allow_redirects": True,
        "verify": not insecure,
    }
    if proxy:
        kwargs["proxies"] = {"http": proxy, "https": proxy}
    if cookies:
        kwargs["cookies"] = cookies
    r = creq.get(url, **kwargs)
    return r


def report(url, impersonate, r):
    verdict, why = classify(r.status_code, dict(r.headers), r.text)
    print(json.dumps({
        "url": url,
        "impersonate": impersonate,
        "status": r.status_code,
        "http_version": getattr(r, "http_version", ""),
        "verdict": verdict,
        "reason": why,
        "bytes": len(r.content or b""),
        "cf_ray": r.headers.get("cf-ray", ""),
        "cf_mitigated": r.headers.get("cf-mitigated", ""),
        "server": r.headers.get("server", ""),
        "set_cookie": [c.split(";")[0] for c in
                       (r.headers.get("set-cookie", "") or "").split(", ") if c],
        "body_head": (r.text or "")[:180].replace("\n", " "),
    }, ensure_ascii=False))
    return verdict


def cmd_check(a):
    cookies = load_cookie_file(a.cookie) if a.cookie else None
    r = fetch(a.url, a.impersonate, a.proxy, cookies, a.insecure, a.timeout)
    return VERDICT_EXIT[report(a.url, a.impersonate, r)]


def cmd_replay(a):
    cookies = load_cookie_file(a.cookies)
    if not cookies:
        print("empty cookie jar from %s — the browser never cleared the challenge, "
              "or the dump is the wrong shape" % a.cookies, file=sys.stderr)
        return 2
    names = sorted(cookies)
    print("jar: %s" % ", ".join(names), file=sys.stderr)
    r = fetch(a.url, a.impersonate, a.proxy, cookies, a.insecure, a.timeout)
    return VERDICT_EXIT[report(a.url, a.impersonate, r)]


def cmd_sweep(a):
    cookies = load_cookie_file(a.cookie) if a.cookie else None
    passed, tried = [], []
    for target in candidates():
        try:
            r = fetch(a.url, target, a.proxy, cookies, a.insecure, a.timeout)
        except Exception as exc:
            tried.append({"impersonate": target, "error": str(exc)[:120]})
            continue
        verdict = report(a.url, target, r)
        tried.append({"impersonate": target, "verdict": verdict, "status": r.status_code})
        if verdict == "pass":
            passed.append(target)
            if not a.all:
                break
    print(json.dumps({"passed": passed, "tried": len(tried), "order": tried},
                     ensure_ascii=False))
    if passed:
        print("WIN: curl_cffi impersonate=%s passes. Run every subsequent probe with "
              "--impersonate %s so the payload layer is the only variable left."
              % (passed[0], passed[0]), file=sys.stderr)
        return 0
    print("no fingerprint passed — the block is not TLS-shaped. Check cf_mitigated and "
          "the challenge markers; if it is `challenge`, harvest cf_clearance from the "
          "browser and replay it (cfprobe.py replay).", file=sys.stderr)
    return 3


def selfcheck():
    # Cookie shapes that actually appear in practice.
    assert parse_cookies([{"name": "cf_clearance", "value": "abc", "domain": ".x.tld"},
                          {"name": "__cf_bm", "value": "def"}]) == \
        {"cf_clearance": "abc", "__cf_bm": "def"}
    assert parse_cookies({"cf_clearance": "abc"}) == {"cf_clearance": "abc"}
    assert parse_cookies({"cookies": [{"name": "__cf_bm", "value": "1"}]}) == {"__cf_bm": "1"}
    assert parse_cookies([{"value": "orphan"}]) == {}          # entry without a name
    assert parse_cookies([{"name": "PHPSESSID", "value": "x"},
                          {"name": "cf_clearance", "value": "y"}]) == {"cf_clearance": "y"}
    try:
        parse_cookies("cf_clearance=abc")
        raise AssertionError("string jar must be rejected, not silently emptied")
    except ValueError:
        pass

    # Verdict classification: the four shapes one run actually produces.
    assert classify(200, {"cf-ray": "8a1-HKG"}, "ok")[0] == "pass"
    assert classify(200, {"cf-ray": "8a1-HKG"}, "Just a moment...")[0] == "challenge"
    assert classify(403, {"cf-ray": "8a1", "server": "cloudflare"}, "")[0] == "block"
    assert classify(200, {}, "ok")[0] == "pass"                # origin reached directly
    assert classify(418, {}, "")[0] == "unknown"
    assert classify(503, {"cf-mitigated": "challenge"}, "")[0] == "challenge"

    # A challenge page that also carries cf-ray must not be scored as a pass — this is
    # the mistake that makes a worker report "Cloudflare bypassed" on a 200 refusal.
    assert classify(200, {"cf-ray": "x"}, "Checking your browser before accessing")[0] == "challenge"

    assert set(VERDICT_EXIT) == {"pass", "challenge", "block", "unknown"}
    assert candidates(), "no impersonation targets available"
    print("selfcheck ok: 15 assertions")


def main():
    p = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    sub = p.add_subparsers(dest="cmd", required=True)

    def shared(sp):
        sp.add_argument("--url", required=True)
        sp.add_argument("--impersonate", default="chrome")
        sp.add_argument("--proxy", default=os.environ.get("ARTEX_EGRESS_PROXY", ""))
        sp.add_argument("--cookie", default="")
        sp.add_argument("--insecure", action="store_true")
        sp.add_argument("--timeout", type=int, default=25)

    c = sub.add_parser("check", help="one fingerprint, one verdict")
    shared(c)
    c.set_defaults(fn=cmd_check)

    s = sub.add_parser("sweep", help="try every fingerprint until one passes")
    shared(s)
    s.add_argument("--all", action="store_true", help="do not stop at the first pass")
    s.set_defaults(fn=cmd_sweep)

    r = sub.add_parser("replay", help="replay a harvested clearance jar")
    shared(r)
    r.add_argument("--cookies", required=True)
    r.set_defaults(fn=cmd_replay)

    ls = sub.add_parser("list", help="impersonation targets this install supports")
    ls.set_defaults(fn=lambda a: (print("\n".join(candidates())), 0)[1])

    sub.add_parser("selfcheck", help="assert the parsing and classification logic")

    a = p.parse_args()
    if a.cmd == "selfcheck":
        selfcheck()
        return 0
    try:
        return a.fn(a)
    except Exception as exc:
        print("error: %s" % exc, file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
