---
name: mobile
description: "Invoke skill when the engagement authorizes testing an Android or iOS app: APK/IPA acquisition, static analysis (manifest, exported components, hardcoded secrets, insecure storage), traffic interception with a custom CA, certificate pinning bypass, and dynamic runtime hooks."
---

# Mobile App Testing

Companion to `api-security` — the app is a client to the same API, so API findings still apply. Standing finding quality gates apply — a mobile finding is only real once you show the artifact (the exported component reached, the secret used, the pinned traffic decrypted).

## Boundaries

- Static analysis is free; do it fully before touching a device.
- Pinning bypass and runtime hooks need a rooted/jailbroken device or emulator you control. Record the exact hook and version.
- Do not install the app on a real user's device; use your own emulator.

## Phase 1: acquire

- Android: `adb shell pm path com.target` then `adb pull`, or download the APK from a mirror. Split APKs: pull every split and merge with `apkeep` or install all splits. **adb and apkeep are not in the image** — with no device attached, get the APK from a mirror (apkpure/apkcombo) and merge splits with `unzip` + `apktool` by hand.
- iOS: decrypt the IPA on a jailbroken device (`frida-ios-dump`, `bagbak`), or use a decrypted mirror. **Neither is in the image** — use a decrypted mirror.
- Record the version and build number — findings are version-specific.

## Phase 2: static (Android)

```bash
apktool d app.apk -o out
jadx -d jadx-out app.apk
```

- `AndroidManifest.xml`: `android:exported="true"` components, `android:debuggable`, `android:allowBackup`, `usesCleartextTraffic`, deep-link `intent-filter`s, custom permissions with weak `protectionLevel`.
- Exported activities/services/receivers/providers → `adb shell am start -n pkg/.Act`, `am startservice`, `content query --uri content://...` (no adb in the image — run these on a host that has it, or drive the component over its deep link with `curl`).
- Secrets: grep the decompiled tree and `res/values/strings.xml` for `api_key`, `secret`, `token`, `firebase`, `AWS`, `-----BEGIN`. Firebase URLs → try `/.json` unauthenticated.
- Storage: `SharedPreferences` XML, SQLite DBs, external storage writes, logs.
- Network config: `network_security_config.xml` — user-CA trust, cleartext domains, pin sets.

## Phase 3: static (iOS)

- `Info.plist`: `NSAppTransportSecurity` exceptions, URL schemes, `UIFileSharingEnabled`.
- Binary: `nm` for symbols, `strings` for endpoints and keys (`class-dump` is not in the image; `nm` covers the symbol table).
- Keychain access groups, `NSUserDefaults` contents, files in the app container.
- Linked frameworks: `otool -L` is not in the image — grep the Mach-O load commands with `strings -a` for `/System/Library/Frameworks/` and dylib names; a jailbreak-detection library is a hint at what to bypass.

## Phase 4: interception

- Install your CA: Android 7+ needs it in the system store (root + `mount -o rw,remount /system`, or a Magisk module) — user store is ignored by most apps.
- Proxy the device to Burp/mitmproxy. If traffic is empty, pinning is active.
- iOS: install the CA profile and trust it in `Settings > General > About > Certificate Trust Settings`.

## Phase 5: pinning bypass

- Frida: `frida -U -f com.target -l unpinning.js --no-pause`. Universal scripts cover OkHttp `CertificatePinner`, TrustManager, and NSURLSession.
- Objection: `objection -g com.target explore` then `android sslpinning disable`.
- If Frida is detected: rename the frida-server binary, use a gadget, or patch the APK by hand (`apk-mitm` and `apksigner` are not in the image: `apktool d`, edit `network_security_config.xml` to trust user CAs, `apktool b`, then sign on a host that has `apksigner` — an unsigned rebuild will not install).
- Confirm the bypass by seeing decrypted requests, not by the script printing "success".

## Phase 6: dynamic

- `frida-trace` on crypto and network APIs to see plaintext before encryption.
- Hook auth checks: `isLoggedIn`, `isPremium`, root/jailbreak detection.
- Deep links: `adb shell am start -a android.intent.action.VIEW -d "scheme://..."` — test for open redirect and token leakage. No adb in the image: read the `intent-filter` data schemes out of the manifest and drive them with `curl`/the browser instead.
- Task hijacking (Android): `taskAffinity` + `launchMode` on the exported launcher activity.

## Tools

| Tool | Use | Notes |
|---|---|---|
| apktool, jadx | decompile | in image |
| frida, objection | hooks, unpinning | in image; needs root/jailbreak |
| nm, strings | iOS symbols, endpoints | in image |
| adb | device control | **not in image** |
| apkeep, frida-ios-dump, bagbak, class-dump, otool, apk-mitm | acquire, iOS static, pin patch | **not in image**; workarounds inline above |
| mitmproxy / Burp | interception | local |

## Completion self-check

- [ ] version and build recorded.
- [ ] every exported component actually invoked, output captured.
- [ ] secrets verified live (the key works), not just grepped.
- [ ] pinning bypass confirmed by decrypted traffic.
- [ ] storage artifacts pulled to the work dir.

---
## Worker checklist (every run)

- Restate the intent in one line and do only that; no opportunistic detours.
- One command per hypothesis; write raw output into the task directory before summarising it.
- Record each candidate as a fact with its evidence: component, command, output, captured file.
- Stop on the first environmental failure (missing tool, blocked egress, TLS/proxy) and hand off with one copy-pastable command.
- Respect pacing: 2 req/s per host, one request in flight, unless the scan format needs more.
- Before finishing: list what was tested, what was skipped, and why.
- Never claim a result you did not observe; quote the raw line.

## Penetration testing checklist

- Acquire the APK/IPA and record the version.
- Manifest/plist: exported components, debuggable, backup, cleartext, deep links.
- Invoke every exported component.
- Secrets in code, resources, and Firebase endpoints, verified live.
- Storage: prefs, SQLite, keychain, external, logs.
- Interception with a system-store CA.
- Pinning bypass confirmed by decrypted traffic.
- Dynamic hooks on auth and crypto; deep-link abuse.
- Prove impact end to end; a suspected pattern is not a finding until the request and response show the outcome.
- Record negative results too: "not vulnerable" with the tested payload is coverage.
