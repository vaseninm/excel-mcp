# Mac setup uninstall coverage — 2026-10-06

Task 7.5 now has the approved maintenance backend/CLI and separately confirmed
recovery erasure; the setup change remains **35/48**. The `repair` command still
reconciles recorded uninstall metadata only, not all damaged managed resources.
Full resource repair, GUI integration and live acceptance remain open. The
historical sections below preserve their original, narrower checkpoints.

The full software resource-repair block was subsequently approved. Native
missing-plist/manifest/client-entry repair and separate fresh ownership-only
continuations are now implemented and tested in isolated fixtures. These preserve
old ownership/history, use absence/current-config CAS and exact prepared receipts,
and do not yet expand the public metadata-only `repair` scope. New manifest
invitations have the existing 15-minute lifetime and preserve active credentials;
client repair preserves current unrelated settings instead of restoring an old
whole-file backup. Latest evidence/remaining work is in
[verification](mac-setup-verification.md) and the
[resource repair plan](mac-setup-resource-repair-plan.md). No checkbox is closed
by this partial coverage.

## Current approved 1–5 block — 2026-10-06

- A committed quarantine without a recorded ownership pair can start a fresh
  metadata-only consent; recorded pending pairs can continue without another
  native file move.
- Uncertain native file/SSL effects have explicit not-applied/unknown/conflict
  reconciliation. Desired absence cannot fabricate a commit. Fresh SSL consent
  after a proven not-applied attempt preserves prior receipt history.
- Fresh-process SSL ownership repair derives an observation-only bundled helper
  capability under the held installation lock; ordinary pending runtime/auth and
  native trust writes stay unavailable.
- CLI maintenance uses strict bounded correlated frames, original consent expiry,
  bootstrap close, graceful authenticated own-service stop, owned files/client
  entries, and separate exact SSL consent. Missing/edited targets produce honest
  partial results without Office cache/container cleanup.
- Recovery retention is default. Optional erase requires an additional exact
  choice acknowledging restore/status loss and no forensic-wipe guarantee. Only
  proven current-format data is logically erased; unknown data blocks the attempt.
  Durable partial receipts survive restart and never authorize automatic replay.

New committed-quarantine plus existing recorded-recovery production race tests
PASS three repeats (367.830s), before the later outcome/maintenance/erase changes.
Combined maintenance/erase/outcome and CLI production tests PASS (27.103s /
3.116s) at an intermediate checkpoint. Latest nonempty result/error/unknown
operation inventory, tampered/missing/hard-linked body refusal and terminal
not-applied receipt checks PASS (7.940s). These are scoped results, not a current
full-race-suite or final host acceptance claim. The affected production run
without `-race` PASS (setup 499.500s), followed by three new-block production race
repeats PASS (setup 213.249s; CLI 7.018s). Missing-manifest/Office cache/container
preservation PASS (1.485s); fresh SSL observation-only removal refusal PASS three
race repeats (6.089s). Full default affected-package regression also PASS (setup
526.574s; CLI 22.127s). The final two test-only assertions have their own race
evidence after that binary's compilation. Complete chronology is in
[verification](mac-setup-verification.md).

Still open: recreation/repair of missing managed resources, fresh-consent CA
replacement, common continuation of other pending install/service/client effects,
first-install recovery integration, GUI maintenance and real Mac acceptance.
No task checkbox is closed by partial software coverage.

The [remaining resource-repair audit](mac-setup-resource-repair-plan.md) now maps
the exact existing adapter/publication/TLS boundaries to the proposed repair
sequence and acceptance tests. New test-only maintenance coverage verifies
read-only preview/close, exact native fixture preservation, invalid native
requests and public-preview tampering, including absence of manifest recreation
under the existing metadata-only scope. Final three tests/15 cases production
race x3 PASS (14.063s). This strengthens the approved boundary; it neither
implements full repair; policy approval came in the subsequent continuation
recorded above.

## Historical client-only foundation — 2026-10-05

The read-only client review derives each managed entry from its protected
ownership receipt and private backup. It preserves changed unrelated settings.
Changed managed entries, missing targets, and unsafe targets are retained for
manual review rather than overwritten, recreated, or adopted. The client-only
removal path has a separate explicit approval phase, but it is not integrated
into the wizard or full setup engine. It does not stop the service, remove
certificate trust, erase recovery data, or constitute host acceptance.

Confirmed focused results:

- `go test -race ./internal/setup -run 'Test(UninstallClientReview|PrivateClientBackupRead)' -count=3` — PASS, 20.452s.
- `go test ./internal/setup -run 'TestUninstallClientRemoval(SuccessPreservesUnrelatedSettings|CancelAndDeclineLeaveStateUnchanged|RejectsInvalidCorrelationAndConsumesSession|PreviewCopyAndSessionRedaction)$' -count=1` — PASS, 5.919s. These are the basic cases in `uninstall_client_removal_basic_unix_test.go`.
- `go test ./internal/setup -run '^TestUninstallClientRemoval(RejectsSlow|Publication|Concurrent|PreviewEntropy)' -count=1` — PASS, 7.825s.
- `go test ./internal/setup -run '^Test(UninstallClientRemoval|UninstallClientReview|PrivateClientBackupRead)' -count=1` — PASS, 16.344s.
- `go test ./internal/setup -run '^TestUninstallClientRemoval(AllThree|Mixed|SecondClient|PrivatePair)' -count=1` — PASS, 6.271s. This covers preservation of metadata-only non-client resources, three client entries, mixed edited/missing targets, a second-client failure and interrupted private ownership publication. The explicit fixture recovery finishes only the recorded private generation, not an external config write.
- `go test -tags production ./internal/setup -run '^Test(UninstallClientRemoval|UninstallClientReview|PrivateClientBackupRead)' -count=1` — PASS, 27.050s.
- `go test -race ./internal/setup -run '^Test(UninstallClientRemoval|UninstallClientReview|PrivateClientBackupRead)' -count=3` — PASS, 118.142s.

An additional owner-approved `client-removal-receipts-only` repair phase now
reconstructs a latest committed removal from its private before-image and older
entry ownership. It confirms only exact native after proofs, publishes private
ownership metadata and does not write a config, save another backup or change
the external-effect journal. Manual absence, later unrelated edits, a different
inode or unknown external outcome cannot fabricate a completed removal. Repair
and removal native sessions are not interchangeable; both are one-shot and keep
the original bounded preview lifetime.

- `go test ./internal/setup -run 'TestUninstallClientOwnershipRepair(ConfirmsPendingRemovalWithoutReplay|CancelDeclineAndInvalidCorrelationDoNotWrite)$' -count=1` — PASS, 5.461s, before strengthening the helper to return the actual removal receipt.
- `go test ./internal/setup -run '^TestUninstallClientOwnershipRepair' -count=1` — PASS, 13.484s, including the corrected helper, changed sources/backup/proofs, scope separation, slow entropy, private-pair expiry and concurrent choices.
- Expanded focused removal/repair race suite, three repeats — PASS, 293.496s.
- Explicit lost-receipt classification without replay, and fresh approved intent
  after a not-applied receipt, three default repeats — PASS, 3.551s. These two
  tests were added after the preceding full-suite compilation.

Full default and production Go suites also pass at that source checkpoint
(setup 429.820s / 425.495s); later add-client consent checks have separate evidence
in [Mac setup verification](mac-setup-verification.md).

The two Luna subagent contributions were reviewed by the parent. The first
basic test's assumed non-client/TLS resources did not exist in its fixture;
that test was corrected, not treated as evidence of a production defect. A
mistaken race flag in the documentation was also corrected to match the actual
basic command. No real host resource or private recovery key was changed.

Remaining checks include full CLI/wizard integration, complete bootstrap/service/
manifest/trust/recovery removal ordering, and real-host repair/uninstall and live
acceptance. No result above closes those checks or marks task 7.5 complete.

## Additional approved backend — 2026-10-05

Exact SSL record removal now has separate consent, a durable intent/commit
receipt, a fixed native helper action and metadata-only ownership repair/
continuation. It retains the public certificate, private keys and other trust
records. Full ordering/integration remains open; see
[trust-removal coverage](mac-setup-trust-removal-coverage.md).

`CloseBootstrap` adds one terminal digest-only authority publication for owner
uninstall: pending invitations are cancelled and all scoped identities revoked,
while prior revocations, invitations and immutable session bindings are retained.
After restart no invitation issuance or enrollment can reopen that ledger.
Transport cancellation/disconnection never replays workbook work. Publication or
disconnect failures keep fail-closed authority and do not trigger automatic
repetition. This primitive is not exposed as a new public HTTP action.

Memory/temporary-store fixtures cover concurrent issue/redeem/close, restart,
retained owner/recovery keys, lost replies, disconnect failure, history tampering
and prohibited reopening. The combined final closure/removal/ownership race
selection passes three repeats (179.265 s). A later broad production run fails
in the new native-helper metadata fixture; other package passes do not make it
green. Full ordered uninstall and real-host acceptance remain unverified.

Further closure crash/redaction race checks PASS three repeats (5.013 s),
including five subprocess interruptions of the real temporary-store writer.
A later full production setup run PASS (385.524 s), and the expanded SSL helper
diagnostic selection PASS 200 repeats (166.207 s); previous intermittent failures
remain unexplained, not fixed. A journalled quarantine boundary for unchanged
owned service/manifest files was subsequently approved and its internal native
foundation implemented; see the current checkpoint below. It is not complete
uninstall or real-host task-completion evidence. No real file was removed.

Final broad software checks: full default Go PASS (setup 425.102 s), affected
production race PASS after a complete setup rerun with a 25-minute test-harness
budget (621.891 s; preceding setup run hit its default global 10-minute timeout),
affected default/production vets PASS. The diagnostic-only forwarding/redaction
self-check passes 100 race repeats (2.382 s); three-target production crossbuild
and eleven packaging/signing mock tests PASS. None of these local checks grants
real host mutation or completes the missing workflow integration.

## Approved file quarantine foundation — 2026-10-05

The private journal now retains typed own-file quarantine receipts. Its source
is derived from protected runtime state and an exact committed installation
receipt, not a supplied JSON path. Separate durable intent, prepared 0700
directory proof and commit publications surround a no-replace native rename.
The same inode, bytes and native metadata are retained under a fixed non-XML,
non-plist name. No unlink/copy fallback, overwrite, restore or cleanup exists.
Destination exclusivity is not a source-inode CAS: a source replaced in the last
native gap may be moved before post-check rejection, and all such unknown data
and receipts remain for manual review. Read-only observation never authorises
retry or fabricates a missing native commit.

Focused default tests PASS (12.188 s). Expanded production race tests PASS three
repeats (56.304 s), including both resource types, thirteen preflight refusals,
six publication refusal/lost-response cases, eight native races, original
consent deadline/clock rewind, late post-commit failure and six child-process
interruptions. Affected production vet PASS. A broad sandbox selection cannot
bind the TLS test socket (13.645 s); the full production command was not executed
because automatic escalation review was unavailable (model capacity). Neither
result is reported as a full-suite pass.

This private foundation is not exposed as a standalone public removal command.
Bootstrap closure and owned-service stop must precede it in the enclosing
approved workflow. The metadata-only ownership completion foundation is now
implemented separately: only a committed exact quarantine receipt permits
removing that one resource. Live source/retained/journal proofs and the original
consent guard are checked at private-pair checkpoints without recursively locking
state. Failures retain the original before pair and private publication record,
with no external writer, key rotation, native replay or implicit recovery.

Metadata fixtures PASS (8.835 s); complete expanded quarantine production race
selection PASS three repeats after final checks (121.353 s). Three real fixture
writer-preservation tests PASS (2.228 s), and restored-commit/same-source-writer
regressions PASS ten repeats (6.155 s). Decoder fuzz smoke PASS (8.157 s), only
eight executions. The explicit non-loopback production legacy file-effect
selection PASS (17.751 s); latest four-target compile checks, affected vets,
strict OpenSpec and formatting/whitespace PASS. The expanded SSL-related
selection FAILS (67.949 s) on the ordinary sandbox's required loopback endpoint
precheck, not a full-suite pass or proof of fixing prior intermittent failures.
Final complete default quarantine selection, including decoder seeds, PASS
(23.474 s).

Repair/CLI wiring and full close/stop/file/client/SSL ordering remain open,
as do default-retained recovery
state's separately confirmed erase and actual Mac acceptance. Task 7.5 and tasks
7.1–7.2 remain unchecked; overall progress remains 35/48.

The separately requested owner-session phase was approved by the owner's latest
«продолжай» and is implemented below. These fixtures did not change real host
resources, stage or commit user work.

## One-shot owned-file phase — 2026-10-05

The native session binds its metadata-only preview to protected installation
state, a committed journal and the exact closed bootstrap authority/publication
proofs. A read-only service capability checks only the exact derived own job:
loaded, invalid, unavailable or changed evidence prevents further effects.
There is no service start/stop or bootstrap-write capability in this file phase;
the enclosing workflow must complete those prerequisites first.

Approval is one-shot, including failure/cancellation and copied session handles.
Its original 15-minute deadline starts before discovery and entropy and spans
native quarantine plus ownership publication. All IDs, typed journal capacity
and ownership-history slots are checked before the first external effect.
Neither JSON preview paths nor foreign paths in ownership metadata become
native targets. Changed, missing and unsafe sources are retained for review;
absence alone never authorises forgetting ownership.

Each committed native quarantine is followed by metadata-only removal of that
exact resource. Results distinguish proven quarantine, retained files, unknown
external effects and incomplete ownership publication. If the second file
changes/fails, the first completed result stays visible without rollback or
replay. Closed-ledger and unloaded-job proofs are refreshed at native and
state.mu-held private-pair checkpoints without recursively acquiring the state
lock. Recovery keys, client configs, other ownership and trust remain untouched.
The native exclusive-destination rename is still not an atomic source-inode CAS;
unknown/racing retained data needs manual review, as documented above.

Focused owner-session default PASS (48.344 s) with the capacity guard;
production race PASS three repeats (182.364 s). Earlier combined native/session
race PASS three repeats (300.543 s) predates that guard. Additional foreign-path
and unrelated-client preservation default PASS three repeats (6.808 s).
The full production Go run PASS (setup 524.652 s) predates the capacity guard
and final two preservation tests. The final-source full production setup rerun
PASS (395.376 s); the additional preservation production race selection PASS
three repeats (8.709 s). Latest four-target production builds also PASS.
Initial fixture checkpoint-name failure was corrected in the test, not treated
as a production defect. Affected default/production vets and strict OpenSpec PASS.

Full CLI/wizard ordering, explicit unknown reconciliation, separately confirmed
recovery erase and actual Mac acceptance remain open. The owner's subsequent
«поехали» approved recorded owned-file metadata recovery, implemented below.
Overall 35/48; tasks 7.1/7.2/7.5 remain unchecked.

## Fresh recorded metadata-only recovery — 2026-10-05

A new one-shot preview/session can finish exactly the existing private pair
that removes one committed quarantined resource. It cannot initiate an
unrecorded ownership update, classify an uncertain native move or invoke a
file/service/trust writer. The original quarantine consent is never renewed;
fresh consent covers only this metadata pair for 15 minutes from before
discovery/entropy. Every approval attempt consumes the shared native session.

The held-lock reader derives the exact journal from protected committed
before-history while ordinary pending runtime/auth access stays fail-closed.
Source absence, retained native proof, exact closed bootstrap, unchanged journal
and the derived unloaded job are checked around read-only native observations
and private publication checkpoints. The native factory for a nil observer is
read-only. Record publication pins the prepared inode before rename and accepts
only the publisher's known immutable-record advances; identical-byte foreign
inode replacement fails closed. No unrelated metadata, TLS or keys change.
Lost final acknowledgement is confirmed with a fresh read-only session, without
another publication, file move, generation increment or private cleanup.

Corrected eight fresh-process crash/refusal fixtures PASS (9.464 s); complete
recovery default selection PASS (150.122 s), including 48 midflight guard faults
and copied-session concurrency. The initial crash fixture FAIL (3.435 s) used a
clock earlier than closure; only that test clock was corrected. A corrected
production race selection hit its 8-minute timeout (480.640 s) during fixture
fsync; corrected final-source full production setup PASS (756.699 s), followed
by sequential production recovery race PASS (309.396 s), all tests/three repeats
with only a 25-minute harness budget. Production guards/timeouts/retries did not
change. Stale binaries containing
the old test-clock defect are not green evidence. Affected vets, four-target
builds, strict OpenSpec and final tracked/untracked whitespace PASS. No test/build
process remains from this block.

The separate committed-quarantine/no-recorded-pair case awaits its own approval.
Unknown-native classification, pending SSL factory, ordered public workflow,
recovery erasure and real Mac acceptance remain open. No real host settings,
books, keys, staging or commits changed; overall **35/48**, no task closed.
