# macOS setup first-client coverage

Status: 7.2 remains open; 2026-10-05.

## Current boundary

- `first_client_phase.go` continues the same native one-shot approval only after SSL trust, service start, and manifest preparation have completed.
- The original selected-client set and approval expiry remain unchanged. The phase does not manufacture a fresh additive-install approval or extend consent.
- It uses the shared journalled client publisher and rechecks service, trust, manifest, enrollment, and protected preparation before client writes.
- `Configured` reports configuration work only. It does not claim Excel readiness, an open workbook, or a real client connection.
- Private keys, enrollment credentials, and the committed manifest are retained; this phase does not rewrite or reissue them.
- Partial client and ownership effects remain recorded. The phase does not roll them back or replay them automatically.

## Test coverage

- All eight selected-client subsets.
- Missing client directories, with journalled directory receipts.
- Preservation of existing unrelated client configuration.
- Preflight refusal, including expired/cancelled approvals and invalidated trust across checkpoints.
- Nil/zero native authority and JSON-round-trip authority rejection.

Happy-path and public-authority tests passed in 15.982 s. The expanded first-client/add-client selection passed in 108.943 s. Three race repeats of the initial first-client/consent selection passed in 477.115 s.

Additional fixtures verify the actual local-native observer construction through an injected fake helper, without recursively acquiring the held installation lock or dispatching trust writes/private keys. They also preserve an already-redeemed enrollment and refuse changed service, manifest or enrollment after the prepared file receipt. This selection passed in 8.341 s.

The main agent corrected the expiry fixture to advance its clock through the captured clock function rather than replace that function. The first 48.488 s run was failing; only the corrected runs above are passing evidence.

## Ordered Go workflow

`ApplyApprovedFirstSetup` now orchestrates private/TLS/auth preparation, a separate exact SSL owner decision, trust, service files/start, manifest/invitation, and selected clients. Its trusted owner callback displays the exact certificate and no-atomic-CAS limitation. Callback errors are redacted; a decline, cancellation, expiry or clock rewind stops before trust/service dispatch. The original preview deadline is not extended.

Each failed phase retains its own partial receipts and blocks dependent steps. No old approval is used to retry or regenerate credentials. The successful result is only configuration waiting for activation, never an Excel workbook or real AI-client connection.

The isolated workflow/public-authority selection passed in 6.304 s. Three race repeats of the workflow plus the additional native/enrollment/prerequisite cases passed in 127.239 s.

The collected full default Go suite passed (setup 532.798 s, CLI 19.106 s, host 25.738 s), and the full production suite passed (setup 532.771 s, CLI 25.850 s, host 28.021 s). CLI/host/auth/relay race checks passed (CLI 36.756 s, host 30.164 s; auth/relay cached). Both full vets, strict OpenSpec/whitespace, three-target crossbuild/default assets, Add-in lint and all 540 Add-in tests passed.

One test was corrected to compare the original protected key files after bootstrap exists, instead of reusing a first-stage directory collector which deliberately rejects nested directories. No production protection was weakened.

## Still open

The first-install CLI and thin GUI now call this workflow through a separate, exact SSL consent step; see [first-install IPC coverage](mac-setup-first-ipc-coverage.md). Interrupted-install continuation, full repair/uninstall and detailed prerequisite/profile UI remain open. Overall status remains 35/48. No host-effects acceptance is claimed.
