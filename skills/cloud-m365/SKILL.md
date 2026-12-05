---
name: cloud-m365
description: "Invoke skill when the engagement authorizes Microsoft cloud testing and a tenant credential, app registration, or device-code login is available: enumerate Entra ID, Exchange Online, SharePoint, Teams, Purview and Azure subscriptions with Monkey365, then triage the JSON for the misconfigurations that actually grant reach — over-permission, missing MFA, stale app secrets, open federation, public storage, NSG holes."
---

# Microsoft 365 / Entra / Azure configuration assessment

Exploitation / Privilege Escalation, cloud credential access. Companion `cloud-k8s`, `credential-dumping`, `active-directory`. Monkey365 is a read-only collector: it issues GETs against Graph, Exchange, SharePoint and ARM and writes findings to disk. It proves configuration, not exploitation — a finding is only real once you show the reach the misconfiguration grants.

## Boundaries

- Read-only. Monkey365 never writes to the tenant. Do not "fix" anything mid-assessment.
- One collection pass, then triage offline. Graph throttles hard and a re-run inside the window returns 429 for everything.
- Worker rootfs is read-only: `-ExportPath` must be under `/tmp` or `/home/exec`, and the output must be pulled out before the task ends.
- Record the auth mode, the identity used, the tenant ID and the exact `-Instance`/`-Environment` pair in the fact. A finding with no identity provenance is unusable.
- `pwsh` and the module are baked in the image. Never install PowerShell on the target.

## Phase 1: pick the auth mode before the tool

| Position | Auth | Command shape |
| --- | --- | --- |
| App registration with a secret | client credentials | `-ClientId ID -ClientSecret SECRET -TenantId TID` |
| App registration with a certificate | certificate | `-ClientId ID -CertificatePath /tmp/c.pfx -CertificatePassword PW -TenantId TID` |
| Username + password, no MFA | credential | `-Credential $cred -TenantId TID` |
| Interactive / MFA tenant, no app | device code | `-DeviceCode -TenantId TID` |
| Token already captured | bearer | `-AccessToken TOKEN` |

No credential and no device-code path → go back to `credential-dumping` or `cloud-k8s` first. Monkey365 with no auth returns nothing.

## Phase 2: scope the collection

`-Instance` selects the workload, `-Environment` the cloud. Both are required and they must agree.

```bash
# Entra ID + Exchange + SharePoint + Teams + Purview, one pass
monkey365 -Instance Microsoft365 -Environment o365 -TenantId TID \
  -ClientId ID -ClientSecret SECRET \
  -ExportPath /tmp/m365 -OutDir run1 -ExportTo JSON -ReportOptions FULL

# Azure subscriptions only
monkey365 -Instance Azure -Environment azure -TenantId TID \
  -ClientId ID -ClientSecret SECRET \
  -ExportPath /tmp/m365 -OutDir run1 -ExportTo JSON
```

- Narrow with `-Include*` when the window is short: `-IncludeEntraID -IncludeConditionalAccess -IncludeServicePrincipals -IncludeDirectoryRoles -IncludeApplications -IncludeUsers -IncludeGroups -IncludeDomains -IncludeOrg`.
- Azure side: `-IncludeSubscriptions -IncludeKeyVault -IncludeStorageAccounts -IncludeNetworkSecurityGroups -IncludeVirtualMachines -IncludePublicIPs -IncludeAppServices -IncludeSQL -IncludeAKS -IncludeACR`.
- `-Ruleset default` runs the shipped rules. `-RulesPath /opt/monkey365/rules` with `-Ruleset custom` runs only yours.
- `-PromptBehavior Auto` keeps it non-interactive; `-NonInteractive` is implied by the wrapper.

## Phase 3: triage the output

The JSON lands under `-ExportPath/-OutDir`. Read it, do not eyeball the console.

- Rank by reach, not by rule severity: a `Global Administrator` service principal with a 2-year client secret outranks a hundred "MFA not enforced" rows.
- Entra: `ConditionalAccess` gaps, `ServicePrincipals` with `Directory.ReadWrite.All` or `RoleManagement.ReadWrite.Directory`, app secrets with no expiry, `Users` with `PasswordPolicies` disabling expiry, federated domains with `FederationBrandName` pointing off-tenant.
- Exchange: transport rules forwarding externally, `AuditDisabled` on mailboxes, shared mailboxes with `FullAccess` to executives.
- Azure: NSGs with `0.0.0.0/0` on 22/3389/1433, storage accounts with `allowBlobPublicAccess`, Key Vaults with no purge protection, AKS with local accounts enabled.
- Every hit becomes a fact with the object ID, the property, and the JSON path. Then prove reach: `Connect-AzAccount` (pwsh is in the image) or a Graph GET as the same identity. `az` is not in the image — `pip3 install --break-system-packages azure-cli` if you need it.

## Phase 4: escalate what the config allows

- App secret + `RoleManagement.ReadWrite.Directory` → grant your own SP Global Administrator, re-auth, re-collect as admin.
- `Application.ReadWrite.All` → add a credential to an existing high-priv app, use that instead of yours.
- Mailbox `FullAccess` → `Get-Mailbox` / Graph `/messages` read, harvest password resets and invoices.
- Public storage account → list containers, download, look for `.env`, `terraform.tfstate`, connection strings.
- NSG hole + reachable VM → hand to `local-privesc` with the open port and the credential.

## Phase 5: handoff

- Credentials found in the tenant go to `credential-dumping` for provenance and reuse testing.
- On-prem sync (`AzureADConnect`, `DirSyncEnabled`) means the tenant credential is also a domain credential — hand to `active-directory`.
- Call `record_capability` with the identity, the tenant, and what it can reach.

## Tools

| Tool | Use |
| --- | --- |
| `monkey365` | the collector; wrapper over `Invoke-Monkey365` |
| `pwsh` | PowerShell 7, only needed if you drive the module directly |
| `nxc smb` | reuse a synced on-prem credential |
| Graph via `curl` | prove reach as the collected identity |
| `az` | CLI reach proof | **not in image**; pip install or use Graph |

## Completion self-check

- [ ] auth mode and identity recorded, tenant ID in the fact.
- [ ] `-Instance` and `-Environment` agree; output path under `/tmp` or `/home/exec`.
- [ ] JSON pulled out of the worker before the task ended.
- [ ] every finding carries object ID, property and JSON path.
- [ ] reach proven for at least the top finding, not just the rule hit.
- [ ] negative results recorded: which workloads were skipped and why.

---

## Worker checklist (every run)

- Restate intent in one line and do only that; no opportunistic detours.
- One collection pass; write raw JSON into the task directory before summarising it.
- Record each candidate fact with evidence: object ID, property, JSON path, identity used.
- Stop on first environmental failure (no auth, blocked egress, throttled) and hand off one copy-pastable command.
- Respect pacing: Graph allows roughly 10 req/s per app; do not run two collections at once.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a result you did not observe; quote the raw JSON line.

## Penetration testing checklist

- [ ] auth mode chosen and working; identity and tenant recorded.
- [ ] Entra: CA gaps, over-permissioned SPs, non-expiring secrets, federation.
- [ ] Exchange: external forwarding, audit disabled, mailbox delegation.
- [ ] Azure: NSG `0.0.0.0/0`, public blob access, Key Vault purge, AKS local accounts.
- [ ] reach proven for the top finding as the collected identity.
- [ ] credentials handed to `credential-dumping`; on-prem sync checked.
- [ ] prove impact end to end; a suspected pattern is not a finding until a request shows the outcome.
- [ ] record negative results too: "not vulnerable" with the coverage tested.
