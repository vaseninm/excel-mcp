# macOS setup trust-removal coverage

Status: partial, 2026-10-06. Current repair/workflow evidence is in
[verification](mac-setup-verification.md); the removal checkpoint sections below
retain their original 2026-10-05 source boundaries.

## Current historical-root review boundary

The approved CA-replacement block now has a separate read-only review of the
initial root retained by the first replacement. It derives ownership from the
protected old source/dispatch history, while independently checking current
replacement SSL and owner-authenticated HTTPS/PID. It supports selected-root leaf
renewal, does not treat expiry as current trust, preserves edited/missing/broad
old records and returns display evidence without private native proof or keys.
Exact current private/helper/plist/auth/recovery/open-enrollment/journal checks
bracket native observations; the installation lock is released before HTTPS.
The final job comparison also covers a PID change during the last SSL observation.

This scope observes only: no trust consent, import/remove, service start/stop,
mkdir, receipt publication, active ownership mutation or automatic replay. It is
not the existing uninstall writer rebound to an old CA. Historical removal's own
separate exact-fingerprint consent, writer/native receipt and uncertain-outcome
classification, later roots and full public repair integration remain required.
No real Keychain/service/client/WEF/workbook changes or task completion are claimed.
Collected results and the negative-test correction chronology are recorded in
[verification](mac-setup-verification.md).

Final read-only review default PASS (111.350s); corrected review/renewed-leaf
production race x2 PASS (559.029s), including late-final-job-PID refusal; additional
missing-private-directory production race x2 PASS (76.417s). Affected vets,
all-package production test-binary compilation (not full suite execution), four
CGO-free production builds and strict OpenSpec pass. All processes finished;
software fixtures do not establish live Keychain or complete 7.5 acceptance.

## Covered

- The 7.5 work reviews an already-owned SSL trust record without changing Keychain or private setup state.
- A separate native owner session can preview consent to remove one exact user-domain SSL record, bound to its certificate fingerprint, record digest, and SSL server rule for `127.0.0.1`.
- Approval explicitly acknowledges that the owner will not edit this exact certificate's trust settings while an OS authorization prompt is open. The native flow checks exact before and after observations; this does not lock Keychain against other apps.
- The consent lifetime starts before native discovery and entropy and remains 15 minutes. The one-shot session is shared across value copies; a choice cannot be replayed.
- The JSON choice has strict fields, version, action, plan ID, and preview digest validation. JSON cannot reconstruct the private session or approval authority.
- Cancellation, expiry, changed native observations, and mismatched correlation data are rejected.
- Historical eligibility for inspecting an expired owned record is separate from current TLS or Excel readiness. It grants no current trust verdict and does not weaken setup readiness checks.
- The Go owner phase durably publishes an installation/runtime-bound `ssl-trust-removal.json` intent before a one-shot fixed `remove_ssl` helper request. Its separate removal consent preserves the original deadline and cannot import a replacement certificate or reuse install consent.
- The Swift boundary removes only the exact user-domain SSL trust record with `SecTrustSettingsRemoveTrustSettings`. It retains the certificate, private keys and other trust records, compares fresh native observations before/after, and does not replay a lost/uncertain reply.
- A committed removal receipt is required for metadata-only ownership repair. Fresh metadata consent does not extend native-removal consent. Exact before/candidate pair and prepared inode proofs permit continuation after interruption or lost final acknowledgement, with new native read-only observations and no second removal.
- Private-pair recovery recognises the receipt only when it binds to protected runtime-generation history and the latest exact committed install-trust receipt. Unknown fields, duplicate keys, substituted receipts, missing history and unrelated pending publications are not adopted.
- Tests use a fake native helper and protected temporary fixtures only. No live Keychain acceptance is claimed.

## Not covered yet

- Full CLI or wizard uninstall integration is not implemented.
- Metadata continuation is fixture-tested using retained native observation
  capabilities. A fresh-process production observer factory for a pending
  ownership pair and its CLI lifecycle still need integration; the fixtures do
  not prove that restarting the wizard can perform that continuation.
- The enclosing uninstall workflow still must close bootstrap/revoke enrolled authority, stop the authenticated owned service, remove unchanged service/manifest/client resources, and integrate all partial-effect reconciliation. The SSL phase is not independently exposed as a user command.
- Unknown native-removal outcomes remain pending; they cannot be converted into a committed removal merely because a later observation finds the record absent. Native retry/classification integration remains open.
- Recovery data erasure is not implemented.
- Live Keychain behavior and end-to-end acceptance remain unverified.

## Collected test results

- `go test ./internal/setup -run 'TestUninstallTrustReview|TestUninstallSSLRecordProof' -count=1` — PASS, 9.359s.
- `go test -race ./internal/setup -run 'TestUninstallTrustReview|TestUninstallSSLRecordProof|TestAdditionalClientsApprovalInvalidated' -count=3` — PASS, 33.608s.
- `go test ./internal/setup -run 'TestSSLTrustRemovalConsent|TestReadSSLTrustRemovalChoice|TestSSLTrustRemovalChoice' -count=1` — PASS, 8.603s.
- Full default Go runs before the final acknowledgement field: setup PASS, 445.369s; CLI PASS, 23.655s; host PASS, 27.262s.
- Full production Go runs before the final acknowledgement field: setup PASS, 439.193s; CLI PASS, 24.040s; host PASS, 25.356s.
- Extended SSL review/consent `-race -count=3` run before the final acknowledgement field — PASS, 108.233s.
- These broader runs predate the final acknowledgement-field change.
- `go test -race ./internal/setup -run 'TestSSLTrustRemoval|TestReadSSLTrustRemoval|TestUninstallTrustReview|TestUninstallSSLRecordProof' -count=3` — final acknowledgement contract PASS, 82.955s.
- `go test -tags production ./internal/setup ./internal/cli -run 'TestSSLTrustRemoval|TestReadSSLTrustRemoval|TestUninstallTrustReview|TestUninstallSSLRecordProof|TestAdditionalClients|TestSetupClientApply|TestSetupApply' -count=1` — final contract and add-client/apply selection PASS, setup 80.553 s / CLI 9.040 s.
- Overall progress remains 35/48. No full uninstall or host acceptance is inferred.

The main agent corrected its test fixture to use journalled state rather than plain state; this was a fixture correction, not a production bug.

## Removal/ownership backend checkpoint

- Native removal fixtures and unchanged install-trust fixtures — PASS; neither fixture constructs the actual Keychain adapter. Complete helpers compile for arm64 and x86_64, macOS 13 target; expected SDK deprecation warnings remain visible. Compilation is not live authorization evidence.
- Initial removal selection failed because the new local-helper fixture had not created its `Contents/MacOS` parent; after the fixture-only correction, `go test ./internal/setup -run '^TestSSLTrustRemoval' -count=1` — PASS, 15.055 s.
- Removal/history binding selection — PASS, 13.399 s. Additional removal selection — PASS, 15.470 s.
- Ownership/strict-record selection — PASS, 10.520 s; after explicit interrupted-publication continuation, PASS, 10.970 s.
- Combined removal/ownership/review race selection, three repeats — PASS, 154.144 s. This precedes the final closed-state/effect-ID guards and local metadata-helper test extension.
- Final removal/ownership selection after those guards — PASS, 24.714 s. Broader final race/production checks are recorded when their processes finish, not inferred from launch.

Subsequent combined close/removal/ownership race selection — PASS three repeats
(179.265 s). An extended production run FAILED in the local-helper metadata
fixture with `ErrStateDurability` (setup 487.187 s). A further repeated run FAILED
before native removal (61.782 s), with read-only native observations only.
Expanded bounded diagnostics were then added; 200 production repeats PASS
(166.207 s), and full production setup PASS (385.524 s). The intermittent cause
remains unknown. Neither failing scenario was excluded and no production guard,
timeout or replay rule was weakened. See [verification](mac-setup-verification.md)
for source-checkpoint boundaries; later passes are not claimed as a fix.

Task 7.5 and setup CLI/workflow tasks remain open; overall progress is still 35/48. All new changes were tested only with temporary profiles, injected helper calls and loopback fixtures. No real certificate, Keychain trust, workbook, Office cache, service or AI-client setting changed.
