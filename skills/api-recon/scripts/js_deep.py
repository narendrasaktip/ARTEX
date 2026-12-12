#!/usr/bin/env python3
"""
js_deep.py <JSDIR> <OUTDIR> [--min-entropy 3.5]

Deep static review of harvested bundles, the step `harvest_static.py` does not do.
Reference template — adapt the regexes to the target before trusting the output.

  1. Source-map recovery: for every bundle, try <file>.map and the
     sourceMappingURL comment (inline base64 included), restore the original
     sources tree, and re-run endpoint extraction on the recovered files. A
     minified bundle with a source map is a code audit, not a guessing game.
  2. Deobfuscation: unescape \\xNN / \\uNNNN, and unpack the common
     `var _0xabc=["a","b"]; (function(_0x..,_0x..){...})` string-array pattern so
     later greps match plaintext.
  3. Secret hunting: high-entropy string literals, provider key prefixes, PEM
     blocks, and HMAC/HASH call sites together with the argument that looks like a
     key. This is what feeds `payment-gateway` signature forgery.

Stdlib only. Reads and writes files; makes no network request.
"""
import argparse
import base64
import json
import math
import os
import re
import sys
import urllib.parse

# ---------------------------------------------------------------- helpers ---

HEX_ESC = re.compile(r"\\x([0-9a-fA-F]{2})")
UNI_ESC = re.compile(r"\\u([0-9a-fA-F]{4})")
OCT_ESC = re.compile(r"\\([0-7]{3})")


def unescape_js(s):
    """\\xNN, \\uNNNN, \\NNN → real characters. Leaves everything else alone."""
    def h(m):
        try:
            return bytes([int(m.group(1), 16)]).decode("latin-1")
        except Exception:
            return m.group(0)

    def u(m):
        try:
            return chr(int(m.group(1), 16))
        except Exception:
            return m.group(0)

    def o(m):
        try:
            return chr(int(m.group(1), 8))
        except Exception:
            return m.group(0)

    s = HEX_ESC.sub(h, s)
    s = UNI_ESC.sub(u, s)
    s = OCT_ESC.sub(o, s)
    return s


STRING_ARRAY = re.compile(
    r"(?:var|let|const)\s+(_0x[0-9a-fA-F]+)\s*=\s*\[((?:\s*(?:\"[^\"]*\"|'[^']*')\s*,?)+)\]"
)
ARRAY_ITEM = re.compile(r"\"([^\"]*)\"|'([^']*)'")


def unpack_string_arrays(text):
    """Replace _0xabc[N] references with the literal at that index.

    Handles the flat obfuscator.io output: one array of strings, indexed by
    integer literals. A rotated array (the `(function(a,b){...}(_0xabc,0x1f3))`
    shuffle) is not reversed — the literals still land in the output, which is
    what the secret and path greps need.
    """
    count = 0
    for m in STRING_ARRAY.finditer(text):
        name = m.group(1)
        items = [a if a else b for a, b in ARRAY_ITEM.findall(m.group(2))]
        if not items:
            continue
        idx_re = re.compile(re.escape(name) + r"\[(\d+)\]")

        def sub(mm):
            i = int(mm.group(1))
            return json.dumps(items[i]) if 0 <= i < len(items) else mm.group(0)

        text, n = idx_re.subn(sub, text)
        count += n
    return text, count


def entropy(s):
    if not s:
        return 0.0
    counts = {}
    for ch in s:
        counts[ch] = counts.get(ch, 0) + 1
    n = float(len(s))
    return -sum((c / n) * math.log(c / n, 2) for c in counts.values())


# ---------------------------------------------------------------- sources ---

def recover_source_map(path, jsdir, outdir):
    """Try <file>.map, then the sourceMappingURL comment. Returns (saved, files)."""
    saved, files = 0, 0
    try:
        with open(path, "r", errors="ignore") as f:
            body = f.read()
    except Exception:
        return 0, 0

    candidates = []
    m = re.search(r"sourceMappingURL=(\S+)", body)
    if m:
        url = m.group(1).strip()
        if url.startswith("data:application/json;base64,"):
            try:
                raw = base64.b64decode(url.split(",", 1)[1])
                candidates.append(("inline", json.loads(raw)))
            except Exception:
                pass
        else:
            local = os.path.join(os.path.dirname(path), urllib.parse.unquote(url))
            if os.path.isfile(local):
                try:
                    with open(local, "r", errors="ignore") as f:
                        candidates.append((local, json.load(f)))
                except Exception:
                    pass

    sibling = path + ".map"
    if os.path.isfile(sibling) and not candidates:
        try:
            with open(sibling, "r", errors="ignore") as f:
                candidates.append((sibling, json.load(f)))
        except Exception:
            pass

    for origin, sm in candidates:
        sources = sm.get("sources") or []
        contents = sm.get("sourcesContent") or []
        base = os.path.basename(path)
        for i, src in enumerate(sources):
            content = contents[i] if i < len(contents) else None
            if not content:
                continue
            rel = re.sub(r"^[a-zA-Z]+://", "", str(src)).lstrip("/")
            rel = rel.replace("..", "_")
            dest = os.path.join(outdir, "srcmap", base + "__" + rel)
            os.makedirs(os.path.dirname(dest), exist_ok=True)
            try:
                with open(dest, "w", errors="ignore") as f:
                    f.write(content)
                saved += 1
            except Exception:
                pass
        files += 1
    return saved, files


# ---------------------------------------------------------------- secrets ---

PROVIDER_PATTERNS = [
    ("midtrans-server-key", r"(?:SB-Mid-server|Mid-server|VT-server)-[A-Za-z0-9_-]{10,}"),
    ("xendit-key", r"xnd_(?:development|production)_[A-Za-z0-9]{10,}"),
    ("doku-merchant", r"(?:BRN|MCH)-[0-9]{6,}"),
    ("tripay-key", r"(?:DEV|PROD)-[A-Za-z0-9]{8,}-[A-Za-z0-9]{8,}"),
    ("aws-key", r"AKIA[0-9A-Z]{16}"),
    ("google-api-key", r"AIza[0-9A-Za-z_-]{35}"),
    ("recaptcha-sitekey", r"6L[0-9A-Za-z_-]{38}"),
    ("turnstile-sitekey", r"0x4AAAAAAA[0-9A-Za-z_-]{10,}"),
    ("jwt", r"eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}"),
    ("pem-private", r"-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----"),
    ("slack", r"xox[baprs]-[0-9A-Za-z-]{10,}"),
    ("github-pat", r"ghp_[0-9A-Za-z]{36}"),
    ("stripe", r"(?:sk|pk)_(?:live|test)_[0-9A-Za-z]{16,}"),
]

ASSIGNMENT = re.compile(
    r"([A-Za-z_$][A-Za-z0-9_$]{2,40})\s*[:=]\s*[\"'`]([^\"'`]{8,120})[\"'`]"
)
HMAC_SITE = re.compile(
    r"(?:HmacSHA(?:1|256|384|512)|createHmac|hmac|hash_hmac|crypto\.subtle\.sign)"
    r"[^;{}]{0,160}", re.I)
QUOTED = re.compile(r"[\"'`]([^\"'`]{6,200})[\"'`]")


def hunt_secrets(text, min_entropy):
    hits = []
    for name, pat in PROVIDER_PATTERNS:
        for m in re.finditer(pat, text):
            hits.append((name, m.group(0)[:120], "provider-prefix"))

    for m in ASSIGNMENT.finditer(text):
        var, val = m.group(1), m.group(2)
        if not re.search(r"key|secret|token|pass|sign|salt|hmac|cred|auth|priv", var, re.I):
            continue
        if entropy(val) < min_entropy:
            continue
        if val.startswith(("http://", "https://", "/", ".")):
            continue
        hits.append((var, val[:120], "assignment-entropy"))

    for m in HMAC_SITE.finditer(text):
        window = m.group(0)
        strings = [s for s in QUOTED.findall(window) if entropy(s) >= min_entropy * 0.8]
        if strings:
            hits.append(("hmac-key-candidate", " | ".join(strings)[:200], "hmac-callsite"))
    return hits


def dedupe(hits, limit=200):
    seen, out = set(), []
    for kind, val, why in hits:
        k = (kind, val)
        if k in seen:
            continue
        seen.add(k)
        out.append((kind, val, why))
        if len(out) >= limit:
            break
    return out


# ---------------------------------------------------------------- main ---

ENDPOINT_RE = re.compile(
    r"[\"'`]((?:https?://[^\"'`\s]+)?/(?:api|v\d|rest|graphql|internal|admin|service)"
    r"[A-Za-z0-9/_.\-{}\$:]{2,120})[\"'`]"
)
ROUTE_RE = re.compile(r"path\s*:\s*[\"'`](/[^\"'`]{2,120})[\"'`]")


def main():
    ap = argparse.ArgumentParser(description=__doc__,
                                 formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("jsdir")
    ap.add_argument("outdir")
    ap.add_argument("--min-entropy", type=float, default=3.5)
    ap.add_argument("--no-srcmap", action="store_true")
    a = ap.parse_args()

    os.makedirs(a.outdir, exist_ok=True)
    srcmap_dir = os.path.join(a.outdir, "srcmap")
    deob_dir = os.path.join(a.outdir, "deob")

    files = []
    for root, _, names in os.walk(a.jsdir):
        for n in names:
            if n.endswith((".js", ".mjs", ".cjs")):
                files.append(os.path.join(root, n))

    if not files:
        print(f"no .js under {a.jsdir}", file=sys.stderr)
        return 1

    recovered = maps = 0
    endpoints, routes, secrets = set(), set(), []
    unpacked_total = 0
    deob_written = 0

    for path in files:
        if not a.no_srcmap:
            r, m = recover_source_map(path, a.jsdir, a.outdir)
            recovered += r
            maps += m

        try:
            with open(path, "r", errors="ignore") as f:
                text = f.read()
        except Exception:
            continue

        unescaped = unescape_js(text)
        unpacked, n = unpack_string_arrays(unescaped)
        unpacked_total += n
        if n:
            os.makedirs(deob_dir, exist_ok=True)
            dest = os.path.join(deob_dir, os.path.basename(path))
            try:
                with open(dest, "w", errors="ignore") as f:
                    f.write(unpacked)
                deob_written += 1
            except Exception:
                pass
        for m in ENDPOINT_RE.finditer(unpacked):
            endpoints.add(m.group(1))
        for m in ROUTE_RE.finditer(unpacked):
            routes.add(m.group(1))
        secrets.extend(hunt_secrets(unpacked, a.min_entropy))

    # Re-extract from recovered sources: a source map carries the unminified code,
    # where the endpoint literals are readable and the secret assignments are named.
    if recovered:
        for root, _, names in os.walk(srcmap_dir):
            for n in names:
                p = os.path.join(root, n)
                try:
                    with open(p, "r", errors="ignore") as f:
                        text = f.read()
                except Exception:
                    continue
                for m in ENDPOINT_RE.finditer(text):
                    endpoints.add(m.group(1))
                for m in ROUTE_RE.finditer(text):
                    routes.add(m.group(1))
                secrets.extend(hunt_secrets(text, a.min_entropy))

    with open(os.path.join(a.outdir, "api_deep.txt"), "w") as f:
        f.write("\n".join(sorted(endpoints)) + "\n")
    with open(os.path.join(a.outdir, "routes_deep.txt"), "w") as f:
        f.write("\n".join(sorted(routes)) + "\n")

    hits = dedupe(secrets)
    with open(os.path.join(a.outdir, "secrets.json"), "w") as f:
        json.dump([{"kind": k, "value": v, "why": w} for k, v, w in hits], f, indent=2)

    print(f"bundles={len(files)} sourcemaps={maps} sources_recovered={recovered} "
          f"string_refs_unpacked={unpacked_total} deob_files={deob_written}")
    print(f"endpoints={len(endpoints)} routes={len(routes)} secret_candidates={len(hits)}")
    print(f"→ {os.path.join(a.outdir, 'api_deep.txt')}")
    print(f"→ {os.path.join(a.outdir, 'secrets.json')}")
    if hits:
        print("\ntop secret candidates:")
        for kind, val, why in hits[:10]:
            print(f"  [{why}] {kind} = {val[:60]}")
    if maps == 0:
        print("\nno source maps recovered — the bundle is the only source. "
              "Proceed with deob/ only; note the limitation in the report.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
