# Maintenance IPC coverage — task 7.1 / 7.1-BUG1

This is software/fixture evidence for the Go setup boundary, not a live Mac,
complete wizard, public release or full change-acceptance claim. The owner
separately approved the correction with «делай» on 2026-10-07.

Task 7.1 is complete; 7.2 was already complete. Overall **38/48**, with GUI,
signing/distribution and integrated/live acceptance tasks still open. The first
combined race run failed during recorded Mac sleep; all original selection
groups then passed separately without code/deadline changes. The FAIL and
source-order results remain in the verification report.

`WriteSetupMaintenanceResponse` validates the entire response before writing,
counts the terminating newline in the 64-KiB frame limit and returns
`io.ErrShortWrite` for an incomplete write without an error. Writer errors are
preserved; there is no retry or native-effect replay. The caller's preview is
not mutated. Empty maintenance items are projected as the original hashed `[]`,
not the `null` introduced by copying an empty public slice.

## Typed contract

| Projection | Required boundary |
| --- | --- |
| Legacy repair/uninstall preview | Version, action-specific fixed scope, identity/generation, original bounded UTC lifetime, policy, typed resource items and exact preview digest. |
| SSL removal approval | Separate uninstall-only frame, exact fingerprint/record digest, user domain, SSL, `127.0.0.1`, non-atomic-CAS acknowledgement and exact correlation. |
| Recovery erase approval | Separate uninstall-only frame, bounded inventory and original lifetime, fixed restore/status/forensic warnings and exact correlation. |
| Resource preview | Allowlisted operation/scope/choice kind, exact concrete child schema, duplicate/unknown/null/missing/type rejection and metadata/digest correspondence. All current child projection shapes are covered. |
| Resource outcome/sequence | Operation-specific fields and bounded phase/counters. Prior outcomes and original parent deadline are retained. A completed resource step/sequence never means full installation readiness. |
| Partial maintenance report | Known checkpoint/error code, retained missing/edited/unknown/historical resources and truthful recovery erasure/retention. Native uncertainties are not suppressed. |
| Terminal uninstall | Core completed stages and owned-file result required; retained/pending resources cannot be full success. Erased recovery requires its committed result. Historical trust remains partial even after erasure. |

The deadline shown inside a later child preview may exceed the parent deadline:
the native sequence still enforces its original deadline, reported separately
in `resource_sequence.expires_at`. This validation does not extend either
capability. Declined service classification can retain its already observed
phase without claiming a performed/completed effect.

## Regression coverage

- Writer tests: nil output, error propagation, short writes, exact frame-size
  edge including newline, no bytes written for an invalid envelope and no
  untrusted marker in errors.
- All six setup actions: strict request/version/field/argv allowlists,
  unsupported platform, no serialized execution authority; existing stale,
  cancellation, typed approval and read-only plan/status tests retained.
- Every resource preview shape: concrete typed decoding, unknown/duplicate/
  mistyped/missing/null fields, mismatched scope/ID/generation/choice and extra
  JSON document rejection.
- Actual temporary native-state outcomes pass through the writer: stale and
  cancelled approval, edited/missing owned resources, interrupted phases,
  separate SSL decline/approve, partial and approved recovery erase, owned
  graceful stop, classification/ownership sequences and fresh-process exits.
- CA selection then separately approved actual fixture owner relay start;
  historical SSL lost reply/classification without replay; current and retained
  historical trust after second replacement and leaf renewal.
- CLI short preview output aborts repair/uninstall before dispatch and preserves
  installation/auth state.

Sources: `internal/setup/setup_maintenance_response*.go`, strengthened existing
maintenance/resource/sequence/lineage tests, and
`internal/cli/setup_maintenance_test.go`. Collected commands, failures and
corrective repeats are recorded in
[verification](mac-setup-verification.md#approved-71-bug1-maintenance-boundary-checkpoint--2026-10-07).

All affected native writes use temporary profiles/fake trust/launchd adapters.
Loopback owner HTTPS and child-process tests are fixtures. No actual Keychain,
LaunchAgent, Excel/WEF, client profile or workbook is changed; no commit,
archive, signing or publication is performed.
