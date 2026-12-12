---
name: exposed-config
description: "Invoke when a web target's own routing may serve config, secrets, or logs directly — Laravel .env, storage/logs/laravel.log, .git/config, Ignition, Telescope, Spring actuator, phpinfo, backups — fetched over plain HTTP, not through an inclusion parameter."
---

# Exposed config and secrets (direct fetch)

This is not LFI. There is no `?file=`, no `../`, no wrapper. You ask the web server
for a path it was never supposed to route, and it hands the file back. On Indonesian
top-up and e-commerce stacks — Laravel on shared cPanel hosting, deploy done by
dragging the whole project into `public_html` — this is the shortest path from
nothing to full compromise, because one leaked `.env` is `APP_KEY`, `DB_PASSWORD`,
the payment gateway's server key, and the notification bot token in a single
response.

Companion to `lfi-traversal` (which reads files through an inclusion sink) and
`api-recon` (which reads the JS bundle). This skill reads what the document root
left lying around.

## Boundaries

- Read only. Do not write to `.env`, do not `PUT` a webshell into `storage/`, do not
  run `git pull` against the exposed repo. Fetch, prove, hand off.
- One request per path, `Accept-Encoding: identity`, body capped at 256 KB. A 40 MB
  `laravel.log` is not more proof than its first page and it will burn the egress.
- Redact on output by default. `--show` exists for the operator's own evidence file,
  not for the transcript.
- A `403` is a real result: the path exists, the server refuses it. Record it — it
  tells the planner a vhost misconfig is one rewrite rule away.

## Phase 1: kill the three false positives first

Every path list produces garbage unless these three are eliminated before the first
candidate is scored:

| Fake hit | What it looks like | How it is killed |
|---|---|---|
| SPA fallback | Every path returns `index.html`, status 200 | Fetch a random 24-hex path first; hash its normalized body. Any candidate whose body hash matches is `fallback`, not `found` |
| Soft-404 | The error page also returns 200 | Same hash comparison — the error page is the baseline |
| WAF challenge | 200, body is "Just a moment" | Challenge markers checked before the status code |

```bash
python3 skills/exposed-config/scripts/secretfetch.py sweep https://host
# exit 0 found / 3 nothing / 4 all blocked / 5 baseline unreachable
```

`sweep` does the baseline, then every path, and prints a JSON table with
`verdict: found|protected|fallback|blocked|absent` per path. `fallback` is the one
that matters: without it, a React SPA reports 32 hits and all 32 are the same
`<div id="root">`.

If the whole sweep comes back `blocked`, stop — the block is not path-shaped. Go to
`waf-bypass` Phase 2b and settle the TLS/HTTP2 fingerprint question before spending
another request.

## Phase 2: what actually leaks on this stack

Ordered by what it buys, not by alphabet.

**Laravel (the top-up default):**

| Path | What comes back | Why it ends the engagement |
|---|---|---|
| `/.env` | `APP_KEY`, `DB_*`, gateway server keys, `TELEGRAM_BOT_TOKEN` | `APP_KEY` decrypts every serialized cookie and session → forge an admin session. `DB_*` → direct SQL. Gateway server key → Phase 2 signature forgery in `payment-gateway` |
| `/storage/logs/laravel.log` | Stack traces with full query text, sometimes request bodies | SQLi confirmation without blind timing, plus tokens users pasted into support forms |
| `/.env.backup`, `/.env.old`, `/.env.save` | Same content, older key | The rotation happened but the old file stayed — the old `APP_KEY` still validates old cookies |
| `/_ignition/health-check` | 200 with `can_execute_commands` | Ignition CVE-2021-3129 shape. Read `payment-gateway` before touching it: RCE on a live payment host is a different authorization conversation |

**Source and history:**

| Path | What comes back |
|---|---|
| `/.git/config` | Remote URL, sometimes credentials in the URL. `[core]` is the signature |
| `/.git/HEAD` | `ref: refs/heads/main` — confirms the repo is fetchable; a full clone follows |
| `/composer.json`, `/composer.lock` | Exact package versions → CVE mapping, and the app's own namespace |

**Framework debug surfaces:**

| Path | Framework | Signal |
|---|---|---|
| `/telescope/requests` | Laravel | Every request the app served, with headers and payloads — other users' tokens included |
| `/horizon/api/stats` | Laravel | Queue state; jobs often carry order payloads |
| `/actuator/env`, `/actuator/heapdump` | Spring Boot | `propertySources` in the body; heapdump is a memory dump, treat it as a large binary and range-fetch |
| `/phpinfo.php`, `/info.php` | PHP | `DOCUMENT_ROOT`, env vars, loaded extensions, `disable_functions` |
| `/server-status` | Apache | Live request lines — other users' URLs, with query strings |

**Config by stack:** `/config.php` and `/wp-config.php` (PHP), `/.aws/credentials`,
`/docker-compose.yml`, `/Dockerfile`, `/backup.sql`, `/dump.sql`, `/.htpasswd`.

A `/.htpasswd` hit is not the win — it is a bcrypt file for offline cracking, which
is `credential-dumping`'s job. Record it, do not crack it inline.

## Phase 3: confirm the hit is real, not a template

A `200` on `/.env` that returns `APP_NAME=Laravel\nAPP_ENV=local` is the framework's
own committed example file, not the deployment's. Three checks before calling it:

1. **Does it carry a value only this deployment could have?** `DB_PASSWORD=` empty,
   `APP_KEY=` empty → example file. `APP_KEY=base64:` + 44 chars → real.
2. **Does the extracted key work?** For `APP_KEY`, decrypt one of your own session
   cookies with it and re-encrypt a modified payload. If the app accepts the
   re-encrypted cookie, the key is live. That is the proof; the file is the lead.
3. **Does the gateway key match the provider's shape?** `SB-Mid-server-` is sandbox,
   `Mid-server-` is production. A sandbox key on a production host means the operator
   can charge test cards against the sandbox — a finding of its own, and it changes
   which `payment-gateway` phase applies.

```bash
# one path, extracted, with the head of the body for eyeballing
python3 skills/exposed-config/scripts/secretfetch.py check https://host /.env --show
```

## Phase 4: chain it, do not report the file

A leaked `.env` on its own is an information disclosure of medium value. What makes
it critical is the next step, and that step is a different skill:

| Leaked | Chain into | Proof that it worked |
|---|---|---|
| `APP_KEY` | Laravel cookie forgery → admin session | An admin-only endpoint returns data as the forged user |
| `DB_*` | Direct DB access (if the port is reachable) or SQLi confirmation via the log | A row you did not create, read back |
| Gateway server key | `payment-gateway` Phase 2 — sign your own callback | A forged callback flips an order to paid |
| `TELEGRAM_BOT_TOKEN` | `getUpdates` reads the operator's chat; `sendMessage` posts into it | A message you sent arriving in the operator's channel |
| Old `APP_KEY` | Replay a previously captured cookie | The old cookie still authenticates |

Write the fact with the file content and the chain, and let the planner dispatch the
follow-up. Do not do the follow-up inside this intent unless it is the same intent's
stated goal.

## Tools

| Tool | Purpose | Notes |
|---|---|---|
| `secretfetch.py sweep <base>` | Baseline + full path list, per-path verdict | exit 0/3/4/5; JSON to stdout, log to stderr |
| `secretfetch.py check <base> <path>` | One path, secrets extracted, body head | `--show` for unredacted values |
| `secretfetch.py selfcheck` | Offline assertions | 13 assertions, no network |

Both take `--proxy` (default `$ARTEX_EGRESS_PROXY`) so the sweep rides the same
egress as the rest of the run — a different IP mid-engagement invalidates every
`cf_clearance` you harvested.

## Completion self-check

- [ ] Baseline random-path hash taken before any candidate was scored
- [ ] Every `200` classified against that baseline — `fallback` was not counted as a hit
- [ ] At least one hit confirmed with a value only this deployment could have
- [ ] For `APP_KEY`: the key was used to forge or decrypt something, not just read
- [ ] The chain target is named in the fact (which skill consumes the leak)
- [ ] Secrets redacted in the transcript, full values in the evidence file only

## Worker checklist

- [ ] `secretfetch.py sweep` run against the base URL, not against a path
- [ ] Exit code read: 0 found, 3 clean, 4 blocked, 5 baseline unreachable
- [ ] On `blocked` for every path: handed to `waf-bypass` Phase 2b, not retried
- [ ] `storage/logs/laravel.log` range-fetched, never fully downloaded
- [ ] `--show` used only when writing the evidence file
- [ ] Any RCE-shaped hit (`_ignition`, `actuator`) recorded as a fact for the planner, not executed

## Penetration testing checklist

- [ ] SPA-fallback and soft-404 both eliminated with the random-path baseline
- [ ] Laravel set tried: `.env` family, `storage/logs`, `_ignition`, `telescope`, `horizon`
- [ ] Source set tried: `.git/config`, `.git/HEAD`, `composer.json`, `composer.lock`
- [ ] Debug set tried: `phpinfo`, `server-status`, `actuator/env`, `actuator/heapdump`
- [ ] Backup set tried: `backup.sql`, `dump.sql`, `.env.bak`, `.env.old`
- [ ] `403` responses recorded as "path exists" evidence
- [ ] Every leak mapped to the skill that consumes it, in the fact's detail
