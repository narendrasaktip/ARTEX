---
name: amass-recon
description: "Invoke this skill when a hunt task needs subdomain enumeration from passive OSINT sources with amass (OWASP Amass v5, installed in the image) and bbot is unavailable, banned by program policy, or already exhausted. Covers the v5 subcommand and flag surface that differs from every older amass guide: no `dir` subcommand, `-oA` prefix output instead of `-o`, `-norecursive` instead of `-recursive`. Passive by default; active/brute only when the program allows it."
---

# amass-recon: passive subdomain enumeration with amass v5

amass (OWASP Amass, pinned v5.1.3 at `/usr/local/bin/amass`) queries passive
OSINT sources and, when allowed, resolves and brute-forces. It is a
subdomain-only tool: it does not crawl, fingerprint, or scan ports. Use bbot
for breadth across asset types; use amass when you want subdomains from a
specific source set, or when bbot is banned.

## Hard gates (read before running anything)

1. **Authorization**: the apex domain must be inside the task's authorized
   scope. amass queries third parties *about* the target; it does not touch
   the target in passive mode.
2. **Program policy first**: passive mode is zero-touch and safe under a
   scanner ban. `-active` and `-brute` send traffic to the target and to
   resolvers — only with explicit permission.
3. **One domain per run.** amass takes `-d` (single) or `-df` (file). Do not
   mix apexes in one invocation; the output becomes unattributable.

## The v5 surface (this is where every older guide is wrong)

Subcommands: `assoc | engine | enum | subs | track | viz`. **There is no
`dir` subcommand** — `amass dir` exits 1. Enumeration is `amass enum`.

Flags that do not exist and will be rejected:

| Wrong | Right |
|---|---|
| `-o out.txt` | `-oA out` (path *prefix*) |
| `-recursive` | recursion is on by default; `-norecursive` disables |
| `-passive` as a requirement | default and deprecated; harmless to pass |

`-oA PREFIX` writes `PREFIX.txt`, `PREFIX.json`, `PREFIX.csv`. Read the
results from those files — amass prints almost nothing to stdout.

Real flags worth using: `-d DOMAIN`, `-df FILE`, `-silent`, `-timeout MIN`,
`-max-depth N`, `-min-for-recursive N`, `-w WORDLIST`, `-brute`, `-active`,
`-r RESOLVER`, `-tr`, `-bl`, `-log FILE`, `-dir DIR`, `-v`.

When a flag is rejected, run `amass enum -h` once and read it. Do not guess a
second time.

## Recipes

Run from your work directory. Always `-silent` and always `-oA` with a
relative prefix, so the output lands where you can read it.

1. Passive sweep (P, default):
   `amass enum -d example.com -silent -oA amass-passive`
2. Passive, capped depth (P, large apex):
   `amass enum -d example.com -max-depth 2 -silent -oA amass-shallow`
3. Brute force on top of passive (loud):
   `amass enum -d example.com -brute -w /opt/amass/wordlists/subdomains.txt -silent -oA amass-brute`
4. Active resolution (A):
   `amass enum -d example.com -active -timeout 10 -silent -oA amass-active`
5. Track an existing enumeration database:
   `amass track -d example.com` (diffs against the last run; needs `-dir`)

## Ingestion

There is no `ingest_amass` tool. Read the `-oA` output yourself and write it
back by hand:

- `PREFIX.txt` is one name per line — the working list.
- `PREFIX.json` carries the source and tag per name; use it to attribute.
- For each name, `insert_assets` as `subdomain` **only if it resolves and is
  in scope**; a name that does not resolve is a fact, not an asset.
- Record one consolidated `record_fact` per run: source set, count, and the
  output path. Do not write one fact per name.
- Names outside the apex are intel only (`source=third_party_intel`), never
  auto-scoped.

## Boundaries

- Never run `-brute` or `-active` under a passive-only program.
- Do not edit `~/.config/amass/config.yaml`; pass everything per run.
- amass is slow and single-threaded per source. Give it a `-timeout` and do
  not sit on it — start it, do read-only work, come back.
- If a source errors, drop that source; do not widen the run.

---
## Worker checklist (every run)

- Restate the intent in one line and do only that; no opportunistic detours.
- One command per hypothesis; write raw output into the task directory before summarising it.
- Record each candidate as a fact with its evidence: name, source, resolution state.
- Stop on the first environmental failure (missing tool, blocked egress, TLS/proxy) and hand off with one copy-pastable command.
- Respect pacing: passive sources only unless the program allows more.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a result you did not observe; quote the raw line.

## Penetration testing checklist

- Recon before action: technology, headers, robots/sitemap, JS bundles, API roots.
- Map the auth surface: login, registration, reset, session, admin, API tokens.
- Authorisation: IDOR/BOLA, role escalation, tenant separation, method override.
- Input handling: SQLi, NoSQLi, command injection, SSTI, XSS, traversal, mass assignment, schema-validation gaps.
- Sessions and tokens: fixation, cookie flags, JWT alg/none/weak key, leakage in URLs, Referer and logs.
- Server config: debug endpoints, default credentials, exposed backups and VCS, permissive CORS, verbose errors, Host-header handling.
- Prove impact end to end; a suspected pattern is not a finding until the request and response show the outcome.
- Record negative results too: "not vulnerable" with the tested payload is coverage.
