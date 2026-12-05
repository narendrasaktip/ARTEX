---
name: graphql
description: "Invoke skill when the target exposes a GraphQL endpoint and the engagement authorizes testing it: introspection, schema abuse, field-level authorization (BOLA/BFLA on nodes and mutations), batching and alias amplification, depth/cost limits, subscription abuse, and resolver-level injection."
---

# GraphQL Testing

Companion to `api-security`. That skill covers the REST/GraphQL/WebSocket surface generically; this one is the GraphQL-specific depth. Standing finding quality gates from the system prompt apply throughout — an access-control finding exists only once a second account or role proves the boundary is real.

## Boundaries

- Introspection is a read; run it first and freely. If disabled, fall back to field-suggestion probing (`did you mean`) and error-message mining before brute force.
- Alias amplification and batching are the only places you may exceed the normal 2 req/s pacing — a single HTTP request carrying 100 aliases is still one request.
- Mutations that write: only against records you created, unless the engagement says otherwise.

## Phase 1: schema acquisition

```bash
# full introspection
curl -sS -X POST "$URL" -H 'content-type: application/json' \
  -d '{"query":"query{__schema{types{name kind fields{name type{name kind ofType{name kind}}}}}}"}' | jq .
```

- Disabled? Send `{"query":"query{__typename}"}` to confirm the endpoint is live, then probe `{ user { id } }`, `{ users { id } }`, `{ me { id } }` and read the `did you mean` suggestions — they leak field names one at a time.
- Record the schema to the work dir. Every later step cites a field from it.

## Phase 2: authorization (the money phase)

- **Node-level BOLA**: take an object ID from account A, request it with account B's token. Test every type that has an `id` argument, not just the obvious one.
- **Mutation-level BFLA**: call admin-only mutations with a low-privilege token. `createUser`, `updateRole`, `deleteX`, `inviteMember` are the usual gaps.
- **Field-level leak**: request fields the UI never shows (`email`, `phone`, `internalId`, `token`, `passwordHash`) on a type you can reach.
- **Nested traversal**: `{ order(id:1){ customer { user { email } } } }` — authorization often checks the root node only.
- Confirm each with a second session. A 200 with data is not proof; the data must belong to the other account.

## Phase 3: cost and depth

- Depth bomb: nest a self-referential type 15 levels deep. A missing depth limit is a real DoS finding.
- Alias bomb: 500 aliases of the same expensive field in one request.
- Batch query array (`[{...},{...}]`) — check whether the batch is authorized per-item or once.
- Report the measured response time and payload size, not just "no limit".

## Phase 4: injection at the resolver

- GraphQL is a transport; the resolver still hits SQL/NoSQL/template/command. Reuse the payloads from `api-security` on every string argument.
- Argument injection into filters: `filter: {name: {eq: "x"}}` → try `$ne`, `$regex`, `$where` for Mongo-backed resolvers.
- Check for SQLi in `orderBy`/`sort` enums that are interpolated rather than parameterized.

## Phase 5: subscriptions and transport

- WebSocket subscriptions: connect, subscribe, then check whether events for other users' objects arrive.
- Check whether the WS handshake authenticates at all (many do not).
- GET-based GraphQL (`?query=`) bypasses CSRF protections that only guard POST.

## Phase 6: error and debug surface

- Force errors: wrong types, missing required args, huge ints. Stack traces, resolver names, and file paths are coverage.
- `__type(name:"X"){fields{name}}` works even with introspection "disabled" on some servers.

## Tools

| Tool | Use | Notes |
|---|---|---|
| curl + jq | everything | always available, no dependency |
| graphql-cop | common misconfig sweep | **not in image**: `pip3 install --break-system-packages graphql-cop` |
| clairvoyance | schema recovery when introspection is off | **not in image**: `pip3 install --break-system-packages clairvoyance`; slow, use only if suggestions stall |

## Completion self-check

- [ ] schema (or recovered field list) saved to the work dir.
- [ ] every authorization finding confirmed with a second account/role.
- [ ] depth and alias limits measured, with numbers.
- [ ] nothing claimed that was not actually run.

---
## Worker checklist (every run)

- Restate the intent in one line and do only that; no opportunistic detours.
- One request per hypothesis; write raw output into the task directory before summarising it.
- Record each candidate as a fact with its evidence: query, variables, status, response body, captured file.
- Stop on the first environmental failure (missing tool, blocked egress, TLS/proxy) and hand off with one copy-pastable command.
- Respect pacing: 2 req/s per host, one request in flight, unless the scan format needs more.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a result you did not observe; quote the raw line.

## Penetration testing checklist

- Introspection or field recovery before any attack.
- Authorization on every node type and every mutation, with a second session.
- Field-level exposure on reachable types.
- Depth, alias, and batch cost limits measured.
- Resolver injection on every string argument and every sort/filter enum.
- Subscription authorization and WS handshake auth.
- Error surface: stack traces, resolver names, paths.
- Prove impact end to end; a suspected pattern is not a finding until the request and response show the outcome.
- Record negative results too: "not vulnerable" with the tested payload is coverage.
