# Mac candidate signing/notarization — developer opt-in

The reproducible local bundle build is `npm run mac:package`. It never signs,
opens a Keychain, executes the trust helper, installs an app or uploads anything.
Its output remains local-test/incomplete. Task 8.6 is still open: no real supplied
Developer ID identity, Apple credential profile or public-artifact verification
has been exercised. Signing does not close legal, clean-user, Intel/macOS 13,
Excel/client, chart/MVP or Windows gates.

## Read-only plan

```sh
npm run mac:sign -- --plan --source-dir /absolute/new-packaging-output
```

This validates the exact two source bundles/checksums/native architectures and
reports fixed stages. It creates no output, reads no signing identity or Apple
credentials, changes no source files and makes no network request. Only original
complete local-test packaging output is accepted; symlinks, unknown payloads,
changed files, unsafe metadata and inconsistent Info.plist are refused.
Every native payload must also have exactly one well-formed nonzero Mach-O
`LC_UUID`. Old checksum-matching packages that suppressed UUIDs are rejected;
they fail startup on the observed macOS 26 host. The approved correction and
reproducible replacement archives are recorded in
[verification](mac-setup-verification.md#approved-85-bug1-build-uuid-correction--2026-11-01).

## Explicit credentialed run — not executed in routine tests

Requires a Mac, an exact existing Developer ID Application identity fingerprint,
its expected team, an already configured notarytool Keychain profile, a new
absolute output directory and specific authorization to sign/upload these
artifacts. Do not supply passwords, private keys, API-key paths or Apple-account
secrets in argv or environment. This script has no options to store credentials.
Normal OS Keychain authorization stays with Apple tools.

```sh
npm run mac:sign -- \
  --source-dir /absolute/verified-packaging-output \
  --output-dir /absolute/new-candidate-output \
  --identity-sha1 <40-hex-existing-identity-fingerprint> \
  --team-id <10-character-expected-team> \
  --notary-profile <existing-keychain-profile-name> \
  --confirm-sign-and-upload
```

The confirmation authorizes signing fresh copies and submitting archives to
Apple's notarization service. It does not authorize public publication,
application installation, SSL trust changes or any Gatekeeper bypass. Do not
invoke the credentialed command merely to test parsing or a build.

The source is retained unchanged. The pipeline signs each fixed nested Mach-O
payload, then the bundle with hardened runtime/timestamp; verifies Developer ID,
expected team, runtime and timestamp; submits each archive with a bounded wait;
requires actual `Accepted`; staples and validates the ticket; checks the signed
bundle and Gatekeeper assessment; then writes final candidate checksums/report.
No shell wrapper, arbitrary executable, entitlement file or forced notary upload
is accepted. A signed candidate still visibly states local-test/incomplete setup.

`signing-report.json` records intent/completion, public submission ID/status and
bounded outcome evidence. It never stores notary response messages/paths,
credentials or profile names. Unknown/lost/timed-out submission results remain
unknown; there is no automatic resubmit, unstapling, rollback or cleanup. Apple
may still be processing after the local wait ends. Inspect the recorded
submission manually before deciding on any new request. A partial output is not
reused or overwritten; original artifacts and partial candidate are preserved.

## Verification scope

`node --test scripts/sign-macos.test.mjs` uses mock system commands and minimal
fixture Mach-O headers only. It verifies explicit authority, path/checksum
refusal, fixed argv/Keychain-profile-only credentials, signature metadata,
strict duplicate-aware bounded notary JSON, phase order, stop/no replay and
redacted reports. A read-only plan also passes on the actual generated bundles.
Neither check signs a real payload, accesses a Keychain or sends an Apple request.
Actual credentialed execution and independent artifact verification are required
before checking 8.6; public release remains separately gated afterward.
