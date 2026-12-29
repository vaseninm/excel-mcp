# macOS first-install IPC coverage

Status: bounded first-install CLI and Swift IPC path; broader setup milestones remain open.

Current 2026-10-07 continuation: the owner approved 7.1/7.2. Fresh native
pre-start continuation now reuses proven private preparation, committed SSL and
owned plist without credential regeneration or recorded-write replay. Each
fresh child requires separate effects and exact SSL decisions; its optional
`resume_prepared` tag is included in the native preview digest and strict Swift
correlation. Actual process exit/retry/no-op and bind-race fixtures pass; final
combined verification is tracked in [the workflow checkpoint](mac-setup-verification.md#approved-7172-workflow-checkpoint--2026-10-07).
7.1's maintenance-writer correction is separately approved, implemented and
verified; its checkbox is closed. See [maintenance IPC coverage](mac-setup-maintenance-ipc-coverage.md).
7.2 is checked after current default and production race ×2 verification.
Overall 38/48. The original results/limitations
below describe earlier checkpoints, not newly discovered remaining blocks.

## Contract

- Generic `approve-effects` authorizes the reviewed setup effects only; it never stands in for SSL trust consent. After private preparation, the engine emits a separate exact-certificate SSL preview and accepts a separately correlated `approve-ssl` or cancel choice.
- The first preview is generation 1 from an uninitialized installation. The SSL preview binds the user trust domain, SSL purpose, `127.0.0.1`, certificate fingerprint, validity dates, and original preview expiry. Consent does not extend that original deadline.
- The endpoint lease retains the advertised socket through setup. Native approval is a one-shot in-process capability and is redacted from JSON; serialized input cannot recreate it.
- SSL approval requires an explicit acknowledgement not to edit trust for that exact certificate during a future OS authorization prompt. Before/after checks bind the operation to the observed record; they do not provide an atomic Keychain lock against other applications.
- Progress reports known receipts and pending effects honestly. Earlier effects and protected private state can remain after refusal or failure. The workflow does not claim automatic rollback, retry, or reconciliation.

## Coverage map

| Area | Files | Coverage |
| --- | --- | --- |
| Go setup wire/session | `internal/setup/setup_first_boundary.go`, `internal/setup/setup_first_boundary_unix_test.go`, `internal/setup/setup_first_wire_test.go`, `internal/setup/setup_first_response_test.go` | Separate effect and SSL choices, exact correlation and expiry, retained lease, one-shot/redacted session, full phase ordering with injected boundaries, refusal cases, partial receipts, strict wire and progress validation. |
| Go CLI subprocess | `internal/cli/setup_apply.go`, `internal/cli/setup_first_test.go` | Real Go child protocol for first preview, effects choice, separate SSL preview, decline and malformed consent, bounded frames, retained private preparation, and no dependent dispatch after refusal. |
| Swift wire | `native/macos/launcher/WizardWire.swift`, `tests/setup/mac-wizard-wire-test.swift` | Strict first-install and SSL frame parsing, exact metadata, approval acknowledgement, correlation/follows-effects, malformed scope/date/fingerprint/type, and incomplete final progress rejection. |
| Swift child bridge | `native/macos/launcher/WizardProcessBridge.swift`, `tests/setup/mac-wizard-bridge-test.swift` | Owned child launch, framed input/output, two correlated approval steps, cancellation, partial failure, EOF, and protocol violations. |
| Swift presentation | `native/macos/launcher/WizardPresentation.swift`, `tests/setup/mac-wizard-presentation-test.swift` | Separate exact-certificate decision, explicit acknowledgement, fixed copy, honest waiting/failure states, and no live-connection claim. |

Successful external phases in tests use injected trust and launchd fixtures. The Go subprocess tests decline or invalidate SSL consent. No real Keychain authorization, Excel interaction, LaunchAgent install/start, or selected-client connection was exercised.

## Results collected

- Setup first-boundary/wire focused run — PASS, 6.091s.
- Go first CLI subprocess focused run — PASS, 1.650s. An earlier 4.000s failure was a test-fixture filename typo (`signing-keys.json`); the test now uses `signing-keyring.json`.
- Focused race runs, count 3 — setup PASS, 59.566s; CLI PASS, 70.944s.
- Swift wire, bridge, and presentation tests — PASS. Both complete launchers compiled for arm64 and x86_64, macOS 13 target.
- Final production contract selection after response-validation tightening — setup PASS, 28.009 s; CLI PASS, 12.695 s. The earlier focused race run preceded those final guards and response-writer tests.
- Full default and production vets, strict OpenSpec validation, whitespace checks, three-target embedded-assets crossbuild and Add-in lint — PASS. Add-in tests pass all 540 cases after an initial sandbox loopback-listener permission failure; that first sandbox run was not a PASS.
- Full default Go suite — FAIL in `TestFirstManifestInterruptedStagesKeepDurableProgressWithoutReplay/manifest-prepared`, at fixture service startup with `ErrServiceOutcome` (setup 506.982 s).
- Full production Go suite — FAIL in `TestFirstClientsLocalNativeTrustUsesHeldLockWithoutApplyOrPrivateKeys`, at fixture service startup with `ErrServiceOutcome` (setup 486.362 s).
- Read-only diagnostic rerun of both failing tests, default build, count 20 — PASS, 206.912 s. Production rerun of the native-trust/client test, count 50 — FAIL, 83.535 s: this time the fixture started, but the client phase returned `ErrClientFileOutcome`. These results establish intermittence, not its cause or a stable full-suite result. No production guard, timeout or retry policy was changed in response.

At that earlier checkpoint tasks 7.1, 7.2 and 8.2–8.4 remained open. Repair,
uninstall and retry/reconciliation were not yet integrated; current Go coverage
is described above. Detailed selected-client profile UI remains in 8.2–8.4.

## Approved diagnostic follow-up

The owner approved bounded test-only diagnostics and the 7.5 backend required
by the remaining CLI/workflow tasks. Diagnostics wrap calls once without retries
or changed timeouts and report only allowlisted checkpoints/error classes and
known committed/pending flags. Failure output excludes raw errors, native
payloads, paths, credentials and configuration contents; redaction/bounds tests
pass. The original intermittent failures above remain unexplained.

- Diagnostic focused production selection — PASS, 14.180 s.
- Production native-trust/client scenario, 100 repeats — PASS, 210.786 s.
- Default manifest interrupted-stage scenario, 20 repeats — PASS, 217.466 s.
- Full production setup package with diagnostics — PASS, 318.409 s, before
  the later SSL-removal/ownership/closure backend changes. This is not a final
  full-repository PASS and does not establish that the intermittent defect was fixed.
- Diagnostic redaction/bounds fixture — PASS, 1.564 s. Initial sandbox attempts
  failed due to loopback/cache access and are not counted as passing evidence.

No production guard, retry or timeout was changed to hide the historical failures.
