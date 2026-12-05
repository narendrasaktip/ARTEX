---
name: subdomain-takeover
description: "Invoke skill when the engagement authorizes subdomain takeover testing: dangling DNS detection, provider fingerprinting, claim verification, and impact from cookie scope to OAuth redirect abuse."
---

# Subdomain Takeover

Companion to `bbot-recon`. Standing finding quality gates apply — a dangling CNAME is a candidate; a page you control on the target's hostname is the finding.

## Boundaries

- Claiming a resource is a state change on a third-party account. Use a throwaway account and record the credentials in the task credential store.
- Do not claim a resource the client may still be using without noting it — check the DNS record age and whether the app still references the host.
- One claim per finding; release it after proof if the engagement is short.

## Phase 1: collect candidates

- Every subdomain from recon, then resolve it: `dnsx -silent -a -cname -resp`
- A CNAME pointing at a provider host that no longer exists is the signal
- Also check `NS` delegation to a dead provider, and `MX` to a dead mail host
- Wildcard DNS hides takeovers — compare a random label against the real one

## Phase 2: fingerprint the provider

```bash
# bulk check
subjack -w subs.txt -t 100 -timeout 30 -ssl -c /path/to/fingerprints.json -v

# manual: resolve, then fetch
dig +short CNAME sub.target.com
curl -s -o /dev/null -w '%{http_code}\n' https://sub.target.com
```

Provider error strings that mean "unclaimed":

| Provider | Signal |
|---|---|
| GitHub Pages | `There isn't a GitHub Pages site here.` |
| Heroku | `No such app` |
| AWS S3 | `NoSuchBucket` |
| Azure | `404 Web Site not found` |
| Shopify | `Sorry, this shop is currently unavailable` |
| Fastly | `Fastly error: unknown domain` |
| Netlify | `Not Found - Request ID` |
| Vercel | `The deployment could not be found` |
| Tumblr | `Whatever you were looking for doesn't currently exist` |
| Zendesk | `Help Center Closed` |

A 404 alone is not a takeover — the provider must also let you claim that exact name.

## Phase 3: verify the claim is possible

- S3: the bucket name must be free — `curl -s -o /dev/null -w '%{http_code}' https://name.s3.amazonaws.com/` returns 404 when unclaimed (the `aws` CLI is not in the image)
- GitHub Pages: create a repo, add the CNAME, confirm the claim prompt
- Heroku: `heroku apps:create <name>` succeeds (the `heroku` CLI is not in the image — the dashboard create form is equivalent)
- Azure: the app name must be available in the region

## Phase 4: claim and prove

1. Create the resource with the exact name
2. Publish a marker page (`<title>ARTEX-TAKEOVER</title>`)
3. Fetch the target hostname and show the marker
4. Record the DNS record, the provider, the claim, and the marker response

## Phase 5: state the impact

- Cookie scope: a parent-domain cookie (`.target.com`) is now readable by you
- OAuth: if the host is a registered redirect URI, you can receive codes
- CORS: if the host is in an `Access-Control-Allow-Origin` allowlist, you can read cross-origin responses
- Phishing: a legitimate-looking URL on the real domain
- CSP: if the host is in `script-src`, you can serve script to the main app

## Completion self-check

- [ ] The dangling record is shown (`dig` output)
- [ ] The provider is named and its unclaimed signal quoted
- [ ] The claim actually succeeded
- [ ] The marker is served from the target hostname
- [ ] The impact is stated concretely (cookie, OAuth, CORS, CSP, phishing)

## Worker checklist

- [ ] `dnsx` CNAME sweep run over the full subdomain list
- [ ] `subjack` run with the fingerprint file, output saved
- [ ] Every candidate manually re-fetched — subjack false-positives on generic 404s
- [ ] Claim credentials saved with `save_task_credential`
- [ ] Marker response captured verbatim
- [ ] `report_finding` only after the marker is served

## Penetration testing checklist

- [ ] All subdomains resolved with CNAME output
- [ ] NS and MX delegations checked
- [ ] Wildcard DNS ruled out
- [ ] Provider fingerprints matched against the table
- [ ] Claim feasibility verified per provider
- [ ] Claim executed and marker served
- [ ] Impact mapped to cookie/OAuth/CORS/CSP/phishing
- [ ] Evidence carries the DNS record, the provider signal, and the marker response
