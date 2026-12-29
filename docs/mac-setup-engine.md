# Mac setup engine implementation status

This is developer documentation for `simplify-mac-user-setup`, not a claim that
the graphical installer is available or that public release gates have passed.
Automatic acceptance 9.1 is complete; integrated live acceptance remains open.
Live Excel/trust evidence is recorded separately in
`mac-setup-feasibility.md`; outstanding decisions are in the change's
`implementation-questions.md`.

Current approved checkpoint (2026-11-03 Moscow): **78/83 complete**. The wizard
compares the running taskpane/icons/local assets with the current embedded build,
offers a narrow typed journalled update of its own service, and guides saving,
closing and reopening Excel before explicit Add-in activation. New asset evidence
is required for workbook readiness. Protected real-install status and restart
preview/cancel were checked read-only; real restart and Excel activation were not
applied. The same five live/public gates remain open.
[Final packages and verification](mac-setup-verification.md#guided-service-update-and-excel-activation--2026-11-03-moscow).

Earlier approved branding (2026-11-02 Moscow): **65/70 complete**. Add-in and
panel now use Excel MCP with local 32/64 variants of the existing selected app
icon. Both exact manifest formats retain ownership guards; old status/no-op is
read-only and explicit refresh preserves the ID/pairing. Source/asset tests and
reproducible Mac packages PASS. Read-only new CLI verifies the real connected
legacy-branded install with 15 unchanged protected files. Actual visual update
is not applied yet. [Current packages and evidence](mac-setup-verification.md#excel-mcp-add-in-name-and-icon--2026-11-02-moscow).

Earlier correction (2026-11-02 Moscow): **64/69 complete**. The two bootstrap
POSTs now use cors mode with no-referrer to preserve browser Origin in Excel
WebKit, retaining exact local HTTPS destinations and all server checks. The
request-contract regression, 540 Add-in tests, production HTTP race ×3 and
reproducible Mac packages PASS. A subsequently approved journalled own-service
restart loaded the new assets and a fresh blank book completed first pairing;
authenticated-workbook status and native Ready PASS. Actual client connections
and original live/public gates remain open. [Current packages](mac-setup-verification.md#excel-webkit-bootstrap-origin-correction--2026-11-02-moscow)
and [live evidence](mac-setup-verification.md#approved-live-restart-and-corrected-bootstrap-smoke--2026-11-02-moscow).

Earlier correction (2026-11-02 Moscow): **63/68 complete**. Default native SSL
observation and the separately approved bounded EINTR read-open retry are
implemented and verified, without trust or setup writes. Real manifest reads
pass 3000/3000, final five-client status 20/20, and native presentation waits for
Excel. Scoped tests and reproducible final packages PASS; original gates remain
open. [Final checkpoint](mac-setup-verification.md#interrupted-read-open-correction--2026-11-02-moscow).

Earlier correction (2026-11-02 Moscow): **62/67 complete**. The approved default
native read-only SSL observer fixes unavailable status after successful install.
Fresh snapshot/CA/policy checks, 17 fixture scenarios and actual read-only status
PASS; successful status reports select Excel activation. A separate intermittent
manifest read-open EINTR refusal was separately approved and fixed above.
No production trust,
ownership or installation write changed. Current packages and limits:
[verification](mac-setup-verification.md#default-native-ssl-status-observation--2026-11-02-moscow).

Earlier extension (2026-11-01): **60/65 complete**. Tasks 12.1–12.6 implement and verify the approved four-stage normal flow,
explicit start and separate SSL permission, compact presentation, read-only
activation polling, diagnostic export and the exact native `sslServer`
metadata correction. There is no change to trust write/reconciliation,
ownership, Go workflow authority or the current partial installation. See
[linear-flow checkpoint](mac-setup-verification.md#linear-user-flow-and-native-ssl-metadata--2026-11-01).

Earlier extension (2026-11-01): **54/59 complete**. Tasks 11.1–11.6 cover verified
ChatGPT/Codex and Gemini/Antigravity aliases, the native Claude Code installer
link, corrected first-screen layout and the selected ivory/green icon. Two
independent final archives match. Read-only real-host discovery finds
all four installed clients without applying settings. See the
[current build checkpoint](mac-setup-verification.md#desktop-discovery-layout-and-selected-icon--2026-11-01).

Earlier extension (2026-11-01): **48/53 complete**. Approved system Applications
preflight and Gemini CLI/Antigravity tasks 10.1–10.5 are implemented and have
passing final software checks plus actual first-window observation after manual
Mac unlock. No setup was applied. See the
[current checkpoint](mac-setup-verification.md#approved-applications-policy-and-google-clients--2026-11-01).
Five client targets share the relay without changing the public workbook tools,
credentials or native approval policies. Real host/client gates remain open.

Historical checkpoint (2026-10-08): **43/48 tasks complete, five remaining**. The native GUI
8.1–8.5 now includes prerequisite/profile selection, install progress,
activation/expiry/re-pair, fresh diagnostics/add-client and resource-level
repair/uninstall. Software task 9.6 provides the current
[user guide](mac-user-setup-draft.md) and
[compatibility/release report](mac-setup-release-status.md).
Full automatic acceptance 9.1 is complete. Both separately approved fixture
corrections pass targeted repeats, concurrent full default/production suites
and full internal production race without exclusions or race detector findings.
Actual signing 8.6 and
clean-user/Excel/client/lifecycle acceptance 9.2–9.5 remain open. See
[current source-order results](mac-setup-verification.md#approved-91-fixture-corrections--2026-10-08).
This closes automatic software checks only, not new real
Keychain/service/client/book acceptance or public distribution.

The overview and implementation history below retain their earlier scope and
dates; descriptions of then-pending GUI/continuation are not new open tasks.

Historical checkpoint (2026-10-07): **38/48 tasks complete**. Task 7.2 completes
the ordered Go workflow and proven fresh pre-start continuation; current default
and production race ×2 acceptance, actual child exits/rerun/bind race, native
proof refusals and Swift/crossbuilds pass. See the
[workflow matrix](mac-setup-workflow-coverage.md) and
[source-order checkpoint](mac-setup-verification.md#approved-7172-workflow-checkpoint--2026-10-07).
7.1's separately approved maintenance-writer boundary fix is implemented and
verified; task 7.1 is closed. See [typed maintenance coverage](mac-setup-maintenance-ipc-coverage.md)
and [current boundary checkpoint](mac-setup-verification.md#approved-71-bug1-maintenance-boundary-checkpoint--2026-10-07).
unknown effects stay review rather than replay. No live/GUI/signing acceptance
or current full 9.1 PASS is claimed. Task 7.5 and all five
permanent R1–R5 blocks are implemented and final-source fixture-verified. Full
production/repeated race verification is recorded in
[the final-source checkpoint](mac-setup-verification.md#final-r1r5-source-checkpoint--2026-10-07).

Both early live gates
1.2 and 1.4 pass, including scoped cleanup. Certificate generation and the narrow
trust adapter and ordered setup workflow have software implementations; real
adapter authorisation and complete live setup remain unverified. The three
task 3.3 corrections below are approved, implemented and fixture-verified.
The separately approved test-only trust-helper deadline correction now passes
ten race repeats. Default/production full Go suites and the full affected race
run pass without exclusions. Personalised manifest task 5.4 is implemented and
fixture-verified. Task 5.5 now adds executable bootstrap security regressions;
wizard wiring and new live installation acceptance remain open.
Task 2.6 now closes private resource ownership publication and cross-generation
observation-only reconciliation; earlier partial-foundation notes below describe
their historical checkpoints, not the current checkbox status. Full approved
CLI boundary closure is now verified under task 7.1, not implicit effect authority; ordered
workflow continuation is now complete within the supported 7.2 matrix.
Task 6.6 now has the additive selected-client backend flow, including explicitly
previewed missing profile directories; CLI/GUI wiring is still separate below.
The new partial 7.1/7.2 foundation wires additive `setup apply` and invitation-only
`setup pair` into explicitly invoked owner subprocess IPC. The first
private/TLS/auth, separate SSL, owned plist, retained-listener startup and initial
enrollment/manifest/client phases now have an ordered native Go workflow,
connected to `setup apply` and the AppKit launcher through a separate exact-SSL
decision. Proven initial continuation is now implemented under 7.2; uncertain
native outcomes still use the supported resource-level 7.5 continuation/review.
The separately approved 7.5 maintenance backend now connects CLI uninstall,
exact SSL removal and optional separately approved recovery erasure. Its `repair`
legacy no-selector scope remains recorded uninstall metadata. Explicit native
resource selectors now cover the supported reconstruction/continuation paths;
task 7.5 is complete after final-source acceptance.
Task 8.1 has the thin AppKit launcher and bounded native subprocess bridge;
detailed prerequisite/profile UI and full diagnostics/repair UI remain separate.
Regression results and local-build provenance are recorded
in [Mac setup verification](mac-setup-verification.md).

Resource-level 7.5 includes client-entry provenance/removal and metadata-only
receipt repair, documented in [client uninstall coverage](mac-setup-uninstall-coverage.md).
It also has [exact SSL record review and separate consent](mac-setup-trust-removal-coverage.md):
the latest committed owned record is observed without a write, and a one-shot
native owner session binds its fingerprint/record digest, SSL scope and original
15-minute lifetime. Generic setup approval cannot approve removal; the owner
must acknowledge the no-concurrent-edits limitation. Expired historical anchor
inspection grants no current trust. Native SSL removal, its durable receipt,
fresh-process ownership observation and CLI uninstall ordering are implemented
in isolated fixtures. Resource repair has passed final acceptance, while wizard
maintenance wiring and live acceptance remain unfinished; no real Keychain is
changed. Current resource details follow; older sections retain their original
source checkpoints.

## Public resource repair contract — 2026-10-07

`excel-live-mcp setup repair` uses bounded newline-delimited JSON IPC, not a
saved executable plan. A request selects either `resource_repair` or
`resource_sequence`, never both. A sequence has at most 32 distinct selectors,
in dependency order. Each response carries a fresh `resource_preview`,
`plan_id`, `preview_sha256` and `choice_kind`; only the matching typed decision
in the same native child may dispatch that step. The parent deadline cannot be
extended by advancing or restarting children within a sequence.

| Resource family | Allowlisted operations |
| --- | --- |
| Recorded outcomes | `classify-file`, `classify-repair-file`, `classify-service`, `classify-trust`, `classify-client-directory`, `classify-wef-directory` (exact `effect_id`). |
| Original ownership | `complete-recorded-file`, `complete-early-service-file` (exact `effect_id`). |
| Missing directories | `missing-launchagents-directory`, `missing-wef-directory`, `missing-client-directory` (client only for the last). |
| Missing owned files/entries | `missing-plist`, `missing-manifest`, `missing-client-entry` (exact supported client). |
| Repair ownership metadata | `complete-plist-ownership`, `complete-manifest-ownership`, `complete-client-ownership`. |
| CA and service | `prepare-anchor`, `continue-anchor-bundle`, `approve-anchor-ssl`, `classify-anchor-ssl`, `select-anchor`, `continue-anchor-selection`, `start-owned-anchor`. |
| Early enrollment/manifest | `classify-enrollment`, `continue-enrollment`, `continue-early-manifest`. |
| Previous CA trust | `remove-historical-trust`, `classify-historical-trust` (optional exact protected edge `historical_generation`). |

For example, a fresh continuation may select:

```json
{"version":1,"discovery":{},"resource_sequence":{"steps":[{"operation":"continue-enrollment"},{"operation":"continue-early-manifest"}]}}
```

This frame alone grants no authority. Each step requires a separately correlated
decision of the kind specified by its preview, followed by EOF after the last
decision. There is no automatic retry of uncertain native effects. Early
enrollment continuation accepts only a positively NotApplied receipt and exact
staging inventory, publishes the same recorded document and never reissues a
credential. Early manifest derives actual service/owner HTTPS and protected
TLS/auth proofs, preserves healthy identities and issues a fresh limited invite.

Without selectors, legacy repair remains `recorded-uninstall-metadata-only`.
Its bounded `resource_review.suggested_selectors`/IDs are discovery hints, not
proof of eligibility, a saved plan or permission to execute. Missing/corrupt
provenance returns preserving `reason`/`next_action`; do not reconstruct a CA
or overwrite a client configuration from old JSON. Terminal uninstall cannot
be reopened by a resource selector. A completed step/sequence keeps global
`complete: false`: it is not client connection or Excel readiness.

Uninstall's current SSL removal and recovery erase remain separate choices.
Every protected historical root lacking a committed exact removal ACK is
reported as `historical-trust-removal-unconfirmed`. Even after logical erase,
such an uninstall remains `historical-trust-review-required`, not complete.
Historical display items do not create extra current-SSL CLI prompts.

## Previous approved maintenance backend and CLI — 2026-10-06

This section records the earlier metadata-only checkpoint; the current resource
contract above supersedes its statements about the absence of resource repair.

`setup repair` and `setup uninstall` now use a versioned bounded discovery
request and a correlated general effects choice in a single native child.
The public request cannot provide an executor, native proof, effect ID or
arbitrary removal list. Value copies share one-shot consumption, including
refusal/cancellation. The 15-minute deadline begins before discovery/entropy;
child scopes cannot refresh it. Exact private pair/journal inode and content
proofs are checked again before dispatch.

Uninstall closes bootstrap and revokes scoped identities, gracefully stops only
the owner-authenticated service, processes owned manifest/plist files and client
entries, then asks separately about the exact SSL record. Stop releases the
installation lock for TLS/PID verification and reacquires/rechecks it afterwards.
Already-unloaded jobs are not stopped again. Edited, missing, unsafe or unknown
resources remain owned/manual-review items; partial results do not claim full
uninstall. Original manifest/plist bytes are retained in exact private quarantine
directories, not recursively deleted. Native rename is not an atomic source-inode
CAS; the documented racing-writer limitation and post-move conflict retention
remain in force.

Fresh approved metadata scopes cover both an already recorded ownership pair and
a committed quarantine with no ownership pair yet. Only proven native commits
can remove ownership; lost native acknowledgements do not gain commit authority
from desired absence. Explicit outcome reconciliation records not-applied,
unknown or conflict, without moving files or calling a trust writer. A later SSL
attempt requires fresh separate consent and preserves the prior not-applied
history. Unknown/conflicting native outcomes cannot be replayed.

`repair` currently advertises `recorded-uninstall-metadata-only` and finishes as
`metadata-reconciled`. It does not recreate a missing manifest/plist/client entry,
repair an expired CA or mark a damaged installation healthy. Fresh-process SSL
ownership observation validates the fixed bundled helper and historical public
certificate under the retained installation lock. That observation-only factory
cannot grant SSL trust or remove it; the uninstall path enables removal only
after normal committed-state validation and still requires separate exact consent.

Recovery data is retained by default. `recovery_policy: "request-erase"` merely
requests a third, separate preview/choice; general effects and SSL consent do not
authorize erasure. The owner must acknowledge loss of restore signing/verification,
operation status/results and resume identities, plus the absence of forensic-wipe
guarantees. Only recognised current keyring/ledger/resume files and exact ledger-
bound result bodies are eligible, with a bounded inventory and an exclusive
existing relay lock. Unknown/orphan/corrupt/unsafe data blocks erasure.

Erasure operates on retained proven file descriptors using truncate and fsync,
with an intent and per-file receipts. Empty private shells and minimal auth,
installation/TLS metadata remain; workbook snapshots, backups and Office cache
are not erased. An interrupted erase is not automatically resumed. A fresh
process recognises the protected receipt and reports review-required, never
claims complete recovery retention or silently regenerates erased keys.

The GUI maintenance flow (8.4), complete resource repair (7.5), first-install
continuation (7.2) and final CLI coverage (7.1) remain open. Real macOS, Excel and
AI-client acceptance are separate from these fixtures. See
[uninstall coverage](mac-setup-uninstall-coverage.md) and
[verification](mac-setup-verification.md) for source-specific results.

## Partial owner workflow foundations — tasks 5.3/7.1/7.2/8.1

`setup apply` accepts one bounded newline discovery frame and derives/displays a
native preview. Existing healthy installations accept one correlated additive
approve/cancel frame and EOF, without trust/service/manifest work. An existing
installation missing those prerequisites still returns `SETUP_WORKFLOW_REQUIRED`;
it is not silently adopted as a first installation. Native source
snapshots remain in the single child and value copies share one-shot consent.
Read-only `plan/status` cannot use this choice as effect authority. Reports say
configuration applied and client restart/waiting, not actual client connection.

For a first installation, `BeginSetupApply` reserves the actual TCP lease and
rederives the unpublished preview if the probed port became occupied. No private
file is written before the first effects choice. The `first_install` preview
explicitly requires a later decision: after approved private/TLS/auth preparation,
the same child emits `ssl-trust-preview` with the actual CA fingerprint, validity,
user-domain SSL-only 127.0.0.1 scope, original deadline and no-atomic-CAS warning.
Only a distinct `approve-ssl` choice with exact plan/digest/fingerprint and the
no-concurrent-trust-edits acknowledgement can continue. This second choice ends
input with EOF. Generic effects JSON is not SSL consent; old unsupported launchers
reject the new tagged preview before any approved effect.

The Swift bridge accepts only this ordered two-decision flow, rejects unsolicited
or repeated trust previews and success before/after declined SSL, and never asks
for an OS password. The AppKit view displays only a shaped public fingerprint and
UTC dates alongside fixed scope/security copy. Declining trust reports the retained
private preparation as incomplete, not a no-effect cancellation. A successful
final frame is `configured-waiting-for-activation`, not live readiness.
[First-install IPC coverage](mac-setup-first-ipc-coverage.md) distinguishes the
native workflow fixtures, actual Go refusal subprocesses and mock Swift children.

`PrepareApprovedFirstInstallation` is the isolated first-install private phase:
it retains the actual TCP lease, rechecks selected sources/policies, publishes
the private journalled pair, CA/30-day leaf and owner/recovery stores, then
returns the exact public trust target for separate consent. Fresh-only auth
constructors reject existing or concurrently published credentials instead of
adopting/rotating them; legacy auth constructors retain their original behavior.
Interrupted phases preserve durable progress and never replay the old approval.
It has no Keychain, service, enrollment, manifest or client-write capability.

The next native continuation accepts separate informed consent for that exact
prepared CA, records narrow SSL evidence and publishes only its committed trust
ownership. Healthy preexisting SSL reuse does not acquire ownership. The owned
LaunchAgent file phase prepares only its final directory/plist with durable
receipts. First service startup rechecks protected TLS/owner/recovery prerequisites
and fresh exact trust before dispatch, transfers the retained TCP FD once, and
requires the durable consumer PID to equal launchd and owner-authenticated HTTPS
identity. Original preview expiry/cancellation guards all durable checkpoints;
native/TLS I/O holds no installation lock. Lost bootstrap replies preserve the
known consume and unknown service intent without stop/replay/rekey. These are
fixture-verified backend stages, not actual Keychain/launchd or Excel acceptance.

`setup connect` confirms one waiting panel. Its bounded stdin request carries
`version`, `discovery` (without clients) and `panel_request` (`identity`, `code`)
exactly as `setup status` reported them; the press on a compared code is the whole
approval, so there is no second preview. It changes no file: the running service
records the approval. The reply is `stage` `connected`, or `failed` with
`PANEL_REQUEST_CHANGED`, `PANEL_LIMIT_REACHED`, `CONNECT_REVIEW_REQUIRED` or
`CONNECT_FAILED`.

`setup pair` has its own native preview and one-shot owner-child approval. It
requires a healthy committed ledger and exact privately owned existing manifest,
then replaces only the pending invitation and owned XML revision. Active Add-in
credentials, TLS, owner/recovery keys and selected client configs are retained.
The ledger store rechecks consent expiry, exact private snapshot, manifest inode/
content and pending/capacity constraints under the installation lock on both
load and publish. Manifest native checkpoints recheck consent too. Invitation
bytes stay only in memory and the temporary owned manifest, never JSON/argv.
Expiry and partial issuance/file/ownership outcomes are reported without a
workbook/readiness claim or automatic retry/revoke/rollback.

The separately approved trust ownership correction avoids reacquiring the
installation lock during a fresh native observation. Only the local native
adapter gets a private read-only held-state path: snapshot, exact CA, helper
identity/content and public CA/leaf are checked before/after the helper. A
held-state request cannot dispatch `apply_ssl`. Ordinary observer behavior and
fail-closed unknown adapters remain unchanged; cached proofs are not substituted.
Fixtures cover actual local-native construction with a fake helper response,
not real Keychain access or a new live SSL/trust acceptance.

The first manifest continuation requires that same native child's successful
retained service start and fresh owner TLS/launchd/trust evidence. It initializes
only a proven missing or committed-empty enrollment ledger, issues a digest-only
15-minute invitation, and installs only the absent canonical owned XML. A typed
WEF-directory intent/receipt covers creation of the final `wef` directory; the
Office parents must already exist and are never created/adopted/cleaned. Both
ledger reads/writes and file checkpoints recheck original consent and protected
state. Interrupted work is retained without replay or invitation disclosure.
The [first-client continuation](mac-setup-first-client-coverage.md) now uses the
original sealed selection and unchanged expiry with shared journalled client
publishers. It rechecks protected preparation, exact trust, owned plist/PID,
manifest and committed enrollment at client-file checkpoints. Native owner HTTPS
observation runs outside the installation lock; held trust observation remains
read-only. All eight client subsets, missing directories, existing settings,
early enrollment and interrupted writes are tested in temporary fixtures.

`ApplyApprovedFirstSetup` connects the ordered native phases and requires a
separate informed callback decision on the exact prepared SSL anchor. Refusal,
expiry and cancellation stop dependencies; each failure retains individual
partial receipts, without replay or regeneration. A successful result means
configuration waiting for activation, not live Excel/client readiness. Full
first-install CLI/GUI IPC now uses this ordered workflow. Explicit interrupted-
installation continuation remains unfinished and requires fresh reconciliation,
not replaying the old in-memory session or resetting protected state.

The completed 8.1 launcher adds bounded newline/duplicate/depth/UTF-8 validation,
fixed native executable proofs, nonblocking pipes, correlated approval, delayed
outcome rendering and owned-child cancellation. Test-only executables and an
unshown AppKit view verify these boundaries without real setup effects. It does
not close full 7.1/7.2, detailed GUI 8.2–8.4 or live acceptance. Software 5.3 now
closes the existing managed taskpane statuses plus native no-copy re-pair action,
preserving advanced legacy pairing and denied-storage honesty. Packaging work
produces clearly labeled local-test artifacts, not a public-ready installation.

## Add-client-later backend — completed software task 6.6

`ApplyApprovedAdditionalClients` accepts an opaque in-memory approval produced
only from a coherent locally derived preview. JSON round-trip, substituted
effects/runtime/clients, missing internal snapshots, foreign platform and stale
or cancelled consent cannot construct that capability. Source bytes and edits
are copied internally and are never diagnostic JSON or command arguments.

The separately approved consent-expiry correction now rechecks the original
approval after effect-ID entropy and around durable intent/backup/prepared/commit
publication, including immediately before a native config write. Clock rewind
cannot renew consent. Known successful native writes remain in changed-client/
pending-ownership evidence if a later consent guard fails, without rollback or
automatic replay. Regression fixtures cover all three selected-client adapters.

All selected native before-images and Claude Code policy/profile restrictions
are rechecked before effects, again after directory work, and at each relevant
publication. Existing prerequisite metadata must be present; this phase has no
TLS, pairing, enrollment, manifest, trust or service capability. No checkbox
removes an existing client. Healthy reselection neither writes nor reads entropy.

Read-only discovery explicitly lists every missing profile component. The
workflow compares the existing native anchor and complete missing-path list,
then prepares each allowlisted component with intent, no-follow descriptor-
relative mkdir, fsync and exact committed inode/permission/metadata receipt.
Shared ancestors are created only once. Existing directories are never chmodded
or claimed as installation-owned removal resources. Private-state/app paths
cannot be repurposed as confirmed client profiles. Journal capacity is checked
before mkdir/config publication; every typed directory effect retains its
original protected runtime hash across later resource generations.

An interrupted mkdir without a receipt remains unknown, even if its name and
mode match. Classification never creates/removes/adopts a directory or replays
an operation. Cancel after durable intent leaves a not-applied record; an
explicit fresh approval/retry receives a separate intent. Earlier committed
directory/file changes remain visible on a later failure, and ownership-pending
file receipts require explicit reconciliation rather than rollback/clobber.

Fixtures cover all eight selections and all 64 existing-to-later transitions,
default/nested/overlapping profile directories, stale/changed/symlink/readonly
anchors, policy changes, cancellation, entropy/capacity failure, lost receipt,
same-mode replacement and historical classification. Native fixtures are not
real client connections or a completed graphical install. Tasks 7.1/7.2 and 8.x
still wire this backend into the complete approved workflow.

## Resource receipt publication — completed software task 2.6

`PublishCommittedFileResources` accepts locally selected capabilities and exact
latest committed effect IDs, never an executable JSON plan. Client backups must
verify; client/manifest/plist receipts must contain their prepared native identity
and match a fresh complete file proof. `PublishCommittedTrustResource` also
requires the exact locally loaded CA target, committed native receipt and fresh
narrow-SSL observation. Unowned no-ops, imports, desired bytes or a matching
command cannot establish ownership. Existing resource stamps must match the
effect's prior proof before replacement; unrelated/unselected resources remain.

Private ownership is published through the journalled runtime/installation pair,
with the same origin, CA, pairing/recovery and readiness state. Healthy repeats
write nothing. Interrupted publication resumes only the exact recorded pair,
without replaying the external file/service/trust operation. Native trust/plist
receipts remain separate from actual Excel/client readiness.

Historical service/trust runtime hashes come from the exact protected committed
pair history, not reconstruction with a newer leaf. Observation-only client,
manifest, trust and committed-service classification writes the current journal
head generation but preserves immutable dispatch hashes/generations. Uncommitted
service dispatch still cannot be reinterpreted across generation changes. Fresh
owner TLS/PID checks and unchanged native process/file proof remain mandatory.
No conflict record permits destructive repair or automatic replay.

Software fixtures cover three clients, owned-manifest revision replacement,
nine private-publication failure points, lost manifest commit versus substituted
same-byte inode, fresh trust conflicts, and service/trust history through offline
leaf renewal. Full suites/race results are in the verification document. This
does not implement the later wizard/CLI workflow or claim new native acceptance.

## Add-in bootstrap security regression — completed software task 5.5

The taskpane fixture now runs the actual early HTML bootstrap script before the
actual bundled entry. A successful mocked transport invokes the real workbook
identity function against synthetic metadata. Observable
`Office.context.document.settings` and `context.workbook.settings` APIs detect
method calls, direct writes and whole-settings replacements; positive controls
prove those observers work. Thirteen lifecycle scenarios exercise enrollment,
saved/pending identity, retry, lost success, expiry, revoke, storage/read-back/
crypto/history failures, hostile response/native-error text and explicit manual
owner submission. Console channels are captured throughout each scenario,
including forget and shutdown. Credentials remain absent from settings and
rendered/logged values; unrelated profile/settings entries are preserved.

Build tests inject synthetic credential-shaped `VITE_*` environment canaries
and scan all emitted artifacts, with all four integration flags disabled.
The generic manifest contains no invitation; a generated managed manifest may
contain ONLY the temporary invitation in its exact SourceLocation fragment.
Go regressions additionally exercise real logger redaction and rejection of
permanent owner/Add-in credentials as manifest invitations.

These are executable fixture/build checks, not real Office.js storage/SSE or
wizard acceptance. No production logic, real workbook, WEF, Keychain, service
or client configuration was changed. Task 5.3 and workflow/live/release gates
remain open. Detailed coverage is in
[Managed Add-in coverage](mac-setup-addin-coverage.md).

## Personalised WEF manifest — completed software task 5.4

`ManagedManifest` derives a stable public Add-in UUID and separate filename from
the existing installation ID. Native access is allowlisted to that exact user's
Excel WEF target, never an arbitrary UI-supplied path. The generated minimal XML
uses only runtime's numeric loopback HTTPS origin and a canonical short-lived
`invite-v1` fragment; permanent Add-in/owner credentials are not accepted. XML
material is opaque and redacted in formatting/JSON; only an explicit internal
`Bytes` call exposes it for file publication. Generic manifest/assets stay free
of installation invitations.

`LocalManifestFiles` reuses anchored no-follow publication with owner, regular
file, single-link, content, inode and metadata checks. The file must be `0600`.
An existing target requires the exact private `ResourceManifest` stamp AND
canonical generated XML; matching ID/bytes alone cannot establish ownership.
Changed, replaced, deleted or unowned targets are conflicts, not adopted or
repaired automatically. Other manifests are neither edited nor deleted.

An unchanged owned manifest is a no-op, even when its invitation is consumed or
expired: normal profile reuse does not issue a new invitation. An explicitly
issued fresh invitation updates only this manifest, retains Add-in ID/path and
advances `0.1.0.<revision>` independently of runtime/TLS generations; overflow
requires review. Pending invitation ID/origin/digest/TTL are rechecked before
intent, after intent and after the durable prepared-file receipt. Existing
credential/session authority is not modified by publication.

`NewJournalledManifestCheckpoints` reads committed enrollment through the SAME
already-locked private installation and uses the existing bounded CAS journal
for intent → prepared native proof → commit. The journal contains no XML/raw
invitation, only hashes/native evidence. Creation/update commit requires the
prepared proof; lost receipts can be classified with it, not by matching XML
alone. No effect replay, ownership adoption or cleanup is performed by this
adapter. The later workflow must separately publish the resource stamp in the
private installation pair before declaring configuration complete; fixtures
exercise that receipt and reject stale private snapshots.

Directory preparation can create only the final `wef` directory under an already
existing, safely anchored Excel `Data/Documents` parent. It has intent/commit
checkpoints; reads never mkdir. Existing safe shared directories are preserved
without a new ownership claim. Missing Office-container parents, unsafe modes
or symlink redirection require prerequisite/manual review; there is no recursive
container creation, chmod repair, cache clearing or workbook action.

This completes the native manifest capability, not setup CLI/GUI orchestration
or a new Excel-host acceptance test. Later workflow/UI must retain the approved
save-before-restart and explicit Home → Add-ins activation instructions. Gate
1.2 remains the historical evidence for fragment/version refresh; task 9.2/9.4
must verify the assembled production path.

## Leaf renewal — completed software task 3.3

The separately approved software block now generates a new leaf five days
before expiry and on offline startup, under the exact original still-valid
installation CA/key. It retains the initial four-file bundle and ownership
receipt. New private `tls-leaf-<generation>` directories contain only the
certificate chain/key; runtime's optional `leaf_generation` selects the pair
through the private-pair journal. Strict receipt validation, native identities,
content digests and explicit recovery prevent blind replay or adoption/deletion
of partial/foreign files. Unknown publication remains repair-required.

Managed `serve` starts the opaque certificate controller after validating
production assets, checks renewal hourly, and atomically swaps the in-memory
pair without restarting the relay. The controller releases the installation
lock before HTTPS is served. Enrollment coordination serializes normal
transport reads with renewal; successful renewal preserves scoped SSE,
dispatched mutation outcomes, owner/Add-in credentials and recovery state.
Certificate-worker errors are redacted repair diagnostics, not fatal host
maintenance errors; shutdown cancels and joins the worker. Legacy explicit
TLS CLI keeps its existing static loader/flags.

The three separately diagnosed and approved corrections are implemented:

1. A late failure in the TLS-only private-pair switch leaves durable auth bytes
   intact. A **read-only, exact-proof stable installation view** preserves
   enrollment transport; the ledger still uses fresh durable reads and normal
   CAS/revoke authority. Ordinary runtime/status stay unavailable until explicit
   reconciliation. Exact before/prepared file identities, the recorded TLS-only
   pair, original CA/key and all leaf lineage are verified without writes or
   replay. Changed/missing auth, foreign data and other pending updates refuse
   the exception.
2. TLS 1.3 ticket resumption can skip `GetCertificate`; with a two-minute client
   clock lag, the old behavior admitted a resumed connection after expiry.
   **Per-handshake `VerifyConnection` validity checks** now reject expired
   current leaf/CA for both full and resumed handshakes. TLS 1.2/1.3 session
   resumption remains enabled and works after renewal; existing requests and
   legacy CLI are unchanged.

3. The generic provider's default clock now uses UTC. Constructor, selection,
   reload and resumed-handshake validation work without an injected clock;
   explicitly invalid clock values still fail closed. The managed controller's
   existing UTC normalization remains unchanged.

This is unfinished developer code, not an accepted installer or release. No real
trust, WEF, client profile, LaunchAgent or workbook was changed by this block.

## Versioned private boundary

`internal/setup` defines version-1 installation, runtime, preview plan and
diagnostic report models. JSON is limited to 64 KiB and rejects unknown,
duplicate and case-aliased fields. Errors are fixed diagnostics, not raw input
or decoder exceptions. These models hold no credential, invitation or private
key bytes; the separate target-bound native request carries public DER only.

Managed runtime has a numeric IPv4 listener `127.0.0.1:<port>` and exactly
matching `https://127.0.0.1:<port>` origin. Bundle/state/TLS paths are canonical
absolute Mac paths, bound to the discovered user profile. Spaces/non-ASCII are
supported; relative/traversal paths and cross-origin combinations are rejected.
Models alone do not authorize effects: apply must rederive/revalidate targets,
generations, ownership and consent.

Reports distinguish configuration, wizard stdio command verification, actual
labeled client connection and authenticated workbook evidence. Passing a
command probe cannot validate a real client connection or workbook.

## Protected state

The private store creates a root/lock only on explicit creation of an empty
state location. It rejects manual/unowned state, missing/corrupt metadata and
mismatched runtime/installation generation/hash instead of adopting or repairing
them. Read-only load creates neither directories nor lock files. It never opens
or generates auth/recovery keys.

The Mac/Linux test backend uses anchored no-follow descriptors; checks current
user, file/directory type, exact 0700/0600 modes and file link count; and refuses
root/lock identity substitution. Setup masters are serialized with a nonblocking
OS lock, tested both across processes and after process exit. Other platforms
explicitly refuse setup; existing manual CLI cross-builds remain supported.

Private-file writes use a synced temporary file, identity/content conflict
checks, atomic publish and parent-directory sync. Advisory locks do not prevent
an arbitrary uncooperative external writer; no unconditional overwrite is
promised. Runtime and installation are not a two-file transaction: interruption
is fail-closed. Prepared native identities and bounded private-pair commit
history now support explicit resume, tested with real writer exits. Full workflow
recovery, including native trust effects, is still pending task 2.6/7.2.

## Managed CLI consumers

`serve`, `mcp` and `doctor` accept `--config <absolute runtime.json>`. In managed
mode, one validated private installation supplies endpoint/state/TLS paths;
endpoint/state/TLS overrides (and serve development asset/origin overrides) are
rejected even if an override happens to match. Protected auth/TLS/recovery paths
are checked before use, with no raw key contents in setup reports or arguments.
The legacy secret environment override is ignored in managed mode. Managed
serve cannot regenerate a missing owner credential. Doctor uses the recorded
owned manifest and still reports waiting/failure when no book is connected.

This is not a manual recipe for creating installation JSON or trusting a new
CA: the installer/workflow must prepare and approve owned resources first.
Without `--config`, legacy flags, defaults and manual pairing remain unchanged.
The public MCP registry is still ten tools; this change does not publish hidden
object/script tools. A shared direct stdio command supplies the absolute binary,
managed config and a distinct `--client-name` for each selected client. The flag
is validated informational input, not authority or workbook selection. The
label is sent only on authenticated registration in an optional allowlisted
header; the empty legacy request body and registration response are unchanged.

## Command verification and connection observations

The wizard-owned probe reloads the protected runtime and directly executes the
managed Go binary with `--client-name setup-probe`, never a selected client's
label. It performs MCP initialization and `tools/list`, validates the server
identity and exact canonical public tool schemas, and invokes no tools. It
advertises no roots/sampling/elicitation capability. Duration, aggregate stdin,
stdout and stderr are bounded; stderr is discarded and fixed failures contain
neither child payloads nor credentials. Only this child is terminated/reaped on
timeout; no application, relay or workbook is restarted. Ambient secret/profile
overrides are not inherited. A passing probe is `wizard-stdio-probe` evidence,
not actual client/workbook evidence. Initialization remains independent of relay
uptime. An assistant's process registers in the background so that an idle client
stays visible; a `setup-probe` process does not, so the probe neither contacts nor
wakes the service. It would register only if a tool were called.

Owner-authenticated `GET /v1/clients/status` returns at most 128 in-memory
registration observations, expiring after one hour or on relay restart. It does
not register the observer, expose workbook payloads/selection, change command
authorization, or add a public MCP tool. Legacy registrations have an empty
label; invalid/duplicate labels are rejected without echoing them. Unknown
outcomes, stale/malformed/over-limit responses and old relays never become
positive evidence. A configured client's matching label can produce
`labeled-client-connection` evidence; `setup-probe`, legacy and other client
labels cannot. This means “connection observed at”, not continuing liveness or
cryptographic proof of a particular AI application.

Task 7.4 fixtures include real CLI stdio subprocesses for all labels, registration
without label, authentication failure, no initial book, independent labeled
selections, concurrent bounded status, timeout/output overflow and reaping.
Setup/MCP/relay/CLI/host/protocol race suites pass. The later workflow and native
GUI still need to call these primitives and display the distinct evidence.

An additional Mac-only test builds the real production Go executable in an
isolated stable bundle/private profile and invokes the public managed probe for
each client. It verifies zero relay requests/tool invocations, protected runtime
and credential loading, and no regeneration of a removed fixture credential.
The expected tool list is the approved ten-tool production CLI surface, not the
larger canonical schema set (which includes unpublished experimental handlers).
The wizard must release its write-phase installation lock before this separate
read/probe phase; parent reload and child startup each acquire the normal lock.

## Verification so far

Task 3.4 now provides the software service boundary, tested without registering
a real LaunchAgent or changing macOS trust. A single installation-derived label
and owner-only plist in `~/Library/LaunchAgents` launch the absolute bundled Go
executable directly as `serve --config <runtime.json>`. All selected clients
share it; metadata-only generation updates do not create/restart another job.
Native parsing with Apple's `plutil` passes for the fixture plist.

Login startup uses `RunAtLoad`. `KeepAlive.Crashed` plus `ThrottleInterval=30`
rate-bounds crash-signal recovery, rather than retrying normal corrupt-state or
port-bind exits. Fixed `GOTRACEBACK=crash` includes unrecovered Go panics in that
policy; hard core limit zero and `/dev/null` stdio avoid installer-managed dumps
or unbounded logs. This is a rate bound, not a finite crash-attempt counter.
Policy semantics follow [Apple's launchd documentation](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html),
the installed `launchd.plist(5)`/`launchctl(1)` manuals and
[Go runtime environment documentation](https://pkg.go.dev/runtime#hdr-Environment_Variables).
Actual next-login/restart behaviour remains live acceptance task 9.4.
The throttle also delays a deliberate restart, so `ensure-service --update` and
`--restart` register the stopped job again instead of only starting it.

The exact-path file adapter uses the existing anchored publisher and native
prepared-inode checkpoint. Identical but unowned plists, deleted/edited owned
plists, symlink/hardlink substitutions and unsafe metadata fail closed. Directory
preparation creates only the missing last `LaunchAgents` component after intent;
existing shared directories are never chmodded or claimed for removal. Healthy
owned reruns do not write. Directory/file/start callbacks now have typed durable
service records and reconciliation within task 2.6; models and callbacks
themselves are not user consent. Full workflow integration is still pending.

Native service calls are allowlisted direct `/bin/launchctl` commands, bounded
and redacted. Current-user Aqua context is checked before consuming the legacy
PID/status/label table; unknown formats/context fail closed. The explicitly
non-API `launchctl print` output is never parsed. Metadata alone cannot establish
ownership: ready status also needs the unchanged privately recorded plist and
normal TLS against the protected installation CA, owner authentication, exact
installation/origin/generation and a matching serving PID, then a second
plist/service observation. Label/port collisions and stale/foreign jobs are not
stopped, enabled, overwritten or kickstarted. Real native table/context support
still needs isolated-user acceptance; fixture success is not that evidence.

Owner-only `GET /v1/installation/status` exposes just protocol version,
installation ID, current committed generation, origin and serving PID, with
`no-store`. Legacy unmanaged serve has no installation identity; absent or
Add-in-style credentials, query/body input and malformed responses are refused.
Managed serve reloads only protected nonsecret metadata, so adding a client does
not force a restart. Locked/uncommitted/changed runtime is unavailable, not stale
success. The TLS verifier has no redirect, proxy, custom transport or bypass;
it does not register clients, select books or prove Excel WebView trust.

Start records intent, rechecks absence/ownership and bootstraps once, then polls
read-only for bounded authenticated readiness. A loaded failed job requires
separate repair. Lost launch/commit receipts are unknown and never trigger an
automatic second bootstrap. Stop/restart is deliberately separate task 3.5.
Software tests cover collision/substitution, PID and publication races, startup
delay, cancellation, lost receipts, child reaping/output bounds, wrong CA/IP,
owner loss and dynamic generation. No real services or client profiles changed.

### Service effect journal and recovery (task 2.6, partial)

The same protected `setup/journal.json` now carries a separate typed
`service_effects` collection: shared-directory preparation, new fixed plist
publication and a single bootstrap. These are not client/manifest file effects,
arbitrary commands, stop/restart or trust records. The combined file/service
history retains at most 32 effects, with a 64 KiB document limit; it never prunes
old receipts to make room. Service records bind installation, runtime digest,
generation, exact locally rederived agent/domain/paths and numeric loopback
origin. Client updates preserve service history and vice versa. Private CAS
allows only one append/change at each durable boundary and retains prepared and
verified evidence; unresolved predecessors cannot be bypassed with a new ID.

`PrivateServiceEffectJournal` reacquires the normal OS lock, revalidates the exact
protected pair/stamps and releases the lock on each load/publish. It never holds
the write-phase lock through native or HTTPS I/O. The durable pending intent
serializes competing service actions across that unlocked interval. The normal
identity provider can therefore acquire its own protected metadata read lock.
A changed generation or replaced pair during verification cannot become a
successful commit; a later generation does not reinterpret an old TLS receipt.

The directory's receipt is an observation of native identity/mode/group/security
metadata, not exclusive ownership of shared `LaunchAgents` or its contents.
Existing safe shared directories get no intent or ownership claim and are not
chmodded. After a crash between mkdir and receipt, an existing directory remains
`unknown`: matching mode does not prove who created it. Explicit repair must
resolve that intent without blindly repeating mkdir or removing shared data.

Plist intent is durable before staging. The exact staged inode/content/native
metadata is durable before publication; a lost final receipt can be reconciled
only against that exact prepared proof, not matching bytes at a new inode.
Cleanup is a separate guarded operation for the exact recorded staging file
after durable reconciliation, never for the installed plist. Substituted or
externally edited staging files are preserved. The later workflow must still
publish private plist resource ownership before startup; these helpers do not
silently claim ownership from the journal or install trust/credentials.

Bootstrap intent is durable before the single native call. Recovery re-observes
the owned plist, service metadata and normal owner-authenticated TLS identity,
then commits only the matching serving PID/generation/origin. An unverified
loaded job remains unknown; edited/substituted files conflict. Current absence
can be classified not-applied, but is not retry-safe proof that bootstrap was
never dispatched. Neither classification nor a healthy-but-uncommitted process
automatically authorizes another bootstrap. Healthy committed shared relays are
reused without a new journal write or restart.

Tests include actual fixture-process exits after preparation/publication/start
intent/native dispatch/readiness (native launchd is represented by controlled
fixture files only); injected publication/receipt failures; changed files/PIDs,
ownership/origin/generation mismatch; history exhaustion before mkdir; preserved
auth/recovery fixtures; and client/service history coexistence. An additional
loopback TLS fixture uses the real protected CA/owner verifier and dynamic
identity provider, confirming lock release and lost-commit recovery. No fixture
CA is installed in macOS trust and no real LaunchAgent is registered.

Task 2.6 stays unchecked: the later typed trust journal and 3.2 sections record
software trust proofs; approved unknown-outcome repair and full workflow/resource
ownership wiring remain separate work.

Pure JSON adapters prepare only the named Claude Desktop/user-scope Claude Code
entry. They reject duplicate keys (including escaped aliases), invalid types,
unpaired Unicode escapes, over-limit input and same-name unmanaged entries.
Unknown settings/servers and exact numeric values survive; healthy reruns keep
the original bytes. Ownership binds the installation, client and whole entry,
so changed disabled/approval choices fail closed instead of being overwritten.
These are previews, not authorized writes. Preview bytes may contain unrelated client credentials and must
never be printed or sent through setup's diagnostic IPC.

Claude Code profile discovery uses injected read-only access and an explicit
override snapshot. A non-default or ambiguous profile needs a confirmed exact
`.claude.json`; discovery never runs Claude or reads its OAuth-bearing config.
It recognizes the known exclusive system MCP file and observes known policy
files without broadening permissions. Policy observation is not a permission
grant or complete MDM-policy evaluation. Project JSON and native restrictions
are preserved; actual platform-wide discovery/connection evidence remains
separate work. The locations/semantics were checked against [Claude Desktop
configuration](https://modelcontextprotocol.io/docs/2026-07-28/develop/connect-local-servers),
[Claude Code scopes and disabled choices](https://code.claude.com/docs/en/mcp),
[configuration override](https://code.claude.com/docs/en/env-vars) and
[exclusive managed MCP](https://code.claude.com/docs/en/managed-mcp).

The pure Codex adapter validates the full TOML document before and after each
edit, using pinned `github.com/pelletier/go-toml/v2 v2.4.3` (MIT, attribution and
license in `NOTICE`, module checksums in `go.sum`). Syntax ranges, not regexes,
identify quoted/dotted/nested managed entries and multiline values. Creation
retains the entire existing byte stream; updates replace only changed own
command/args values; removal retains unrelated entries and comments. Unknown
settings and native `enabled = false` choices are not reset. Unsafe inline
container edit shapes fail without returning writable output. The pinned
unstable parser API is isolated in one adapter; upgrades require its fixtures
and preservation fuzz tests, not just compilation.

JSON and TOML preview fixtures, full setup race/vet checks and both bounded
preservation fuzz runs pass. No real Codex/Claude user configuration was changed.

Client publication has an explicit selected-target capability, anchored no-follow
parent/file access, owner/type/link checks, private read-back-verified backup,
identity/content/permission/native-attribute rechecks, atomic publication and
directory sync. Existing modes/group/attributes are retained; new files are
0600. Read-only files are refused without changing permissions. On Mac,
descriptor-based native cloning preserves opaque provenance/other bounded
attributes; unsupported clone volumes, ACL-bearing or flagged files require
manual review, without a metadata-dropping fallback. Linux fixture writes
support metadata-free files only; the installer itself remains Mac-only.

Backups are installation-bound 0700 directories/0600 files, limited to twelve
retained client effects. Reaching that limit stops another write; it does not
silently delete backups. Corrupt/unknown/partial backups are fail-closed for
review by journal repair. A later setup workflow must rederive/approve targets
under the installation lock and durably journal intent before calling this
low-level effect. Task 2.6/7.2 still own cross-resource crash reconciliation.
No whole client file is removed during entry uninstall, and unknown outcomes
retain backup references instead of being blindly replayed.

The endpoint foundation binds IPv4 loopback port 3000 during first-install
planning and falls back to an OS-assigned high loopback port only on an actual
address-in-use failure. The temporary listener is closed; the result is
explicitly provisional. Installed runtime retains its existing origin without
searching for another free port. Startup validation rejects foreign/stale
installation identity and requires a trusted verifier that checks both normal
TLS and owner-authenticated installation identity, not `/health` or client
labels. First-install bind races request whole unpublished-plan reconstruction;
installed conflicts request repair without stopping a foreign listener. Fake
and real isolated loopback tests pass, including preservation of the occupied
listener. Task 2.4 is now software-complete with the retained-socket first-start
capability below; the complete approved workflow 7.2 remains open. These
primitives do not claim a running installed service or live host acceptance.

### First-start retained endpoint (task 2.4; 2026-10-04)

After the provisional preview, `ReserveFirstInstallEndpoint` retains an actual
IPv4 TCP listener. Only address-in-use permits a fallback; errors, cancellation
and an unexpected bind fail closed. `RebindUnpublishedPreview` rederives all
selected client edits and dependent manifest origin before private runtime
publication, preserving installation identity/selection. Published origins
never transition. Existing endpoint conflicts still require exact TLS/owner
identity and never authorize stopping a foreign process.

Before first service start, setup creates a 30-second private receipt and an
owner-only Unix socket in a canonical private temporary directory. The receipt
binds the runtime digest and exact directory/socket native identities. Only a
journalled installation with no previous service dispatch, file effects,
enrollment or workbook activity may prepare it. TLS/trust and the owned plist
may already be prepared. Setup releases its installation lock before IPC/start.

The actual managed `serve` consumes one TCP descriptor through `SCM_RIGHTS`,
checks the exact address and durably marks the receipt consumed before ACK.
Claim precedes TLS startup maintenance; normal TLS/auth/installation checks are
unchanged. Lost ACK is not replay permission. Ordinary restart uses the same
immutable endpoint only with an absent or consumed receipt. Expired, corrupt,
substituted or dead intent requires explicit reconciliation, never a second
bind. Cleanup removes only the exact proven temporary socket/directory.
These receipt/FD facts do not establish service readiness; owner-authenticated
TLS/PID verification remains required. Native handoff is Mac/Linux only; the
unsupported-platform stub preserves portable builds. No fd/secret is a JSON
plan argument. Orchestration/cancellation recovery remains task 7.2.

The file-effect journal foundation is a versioned, non-secret, 64-KiB-bounded
model plus private `setup/journal.json` storage under the loaded installation
lock. It records intent/commit and bounded history with installation/generation,
before/after inode identity, content and native-metadata hashes. CAS/read-back,
0600 files/0700 directory, restart persistence, immutable intents, malformed
and partial records, unknown entries and symlink substitution are fixture-tested.
Read-only load creates no journal files. Unknown outcomes cannot be reset to
writable intent or bypassed by another ID at the same target. No record is
silently pruned and no client/config bytes enter the journal.

The reconciler only classifies a trusted observation; it does not execute,
restore or replay a write. Desired content without publication identity remains
unknown, while a later changed target is a conflict. Any retry requires the
old writer to have stopped, durable reconciliation, fresh target validation and
workflow authority. File evidence cannot prove service/trust effects. Task 2.6
is still open: native service/trust evidence must be integrated before full
apply. The production internal client
effect boundary now records intent, a verified private backup reference, a
synced staging inode/native-metadata checkpoint, then the verified commit.
Both existing and newly created files are supported; new native attributes and
group are observed from staging, not guessed. Loss of the commit receipt can
be proven by that exact prepared inode, never by matching bytes alone.

A protected private-pair record makes both generation-1 initialization and
later `runtime.json`/`installation.json` updates recoverable. Ordinary consumers
reject an uncommitted pair. Explicit locked recovery retains the recorded
installation ID/origin/model bytes and publishes only against exact absent or
previous-file proofs. Matching bytes in a substituted inode are insufficient.
Formerly existing files that disappear are conflicts, not permission to
regenerate them. No auth/recovery keys are opened or generated. An orphan lock
without an ownership record still requires review, not adoption of arbitrary
state. Legacy initialization/manual states remain compatible; journalled
states require the journalled updater rather than an untracked two-file write.
Thirty-two prior private-pair commit proofs are retained without silent
pruning; exceeding that bound stops before another publication for review.

Failure fixtures cover every client checkpoint and both private-pair files;
real subprocess exits verify initialization/update lock release, pre/post-publication reconciliation,
and exact-identity-only staging cleanup. External edits, substituted staging
inodes, corrupt referenced backups and private-file substitutions are retained
or rejected without whole-file restoration or blind replay. These boundaries
remain internal and are not a finished setup CLI/GUI.

Mac fixture tests cover ordinary provenance, added native attributes, ACL/flags,
mode/group retention, backups, concurrent edit and unknown publication outcomes.
The Go CLI cross-build passes for Windows amd64/Linux arm64 and production
Darwin amd64 with these primitives included.

- Setup/auth/CLI/host full default race suites and vet pass.
- Targeted production-tag managed CLI tests pass, including embedded assets.
- The historical production-tag CLI asset-test assumption has since been
  corrected with complementary development/production tests. Both full Go
  suites and full CLI race variants pass; see the latest verification checkpoint.
- Full Add-in suite passes with loopback fixtures permitted, as do typecheck,
  default/diagnostic builds and focused history/probe/scaffold tests.
- Foundation package cross-builds for Darwin amd64, Linux arm64 and Windows
  amd64; manual CLI Windows cross-build passes. Full packaging/notarization and
clean-user installation acceptance remain open.

The approved service stop/restart boundary now journals a separate `bootout`
effect, requiring unchanged private-owned plist evidence plus freshly matched
owner-TLS installation/generation/origin/PID before removal of the exact GUI
service target. The native adapter rechecks file and service evidence; bare
bootout/kill/enable/kickstart commands remain disallowed. Failed/unverified jobs
are not forcibly stopped. Already absent owned jobs are read-only no-ops.
Restart reserves two journal slots and fresh IDs before stopping; it proceeds
to a single bootstrap only after the stop receipt is durably committed. Lost
receipts require read-only reconciliation, not an automatic restart/retry.

Relay shutdown closes command/session/reconnect admission, cancels queued work
before dispatch, and leaves existing SSE, ACK, result and recovery handling
available while dispatched work drains for at most three seconds within the
five-second shutdown budget. Remaining mutations are persisted as UNKNOWN
before transport closure. Completed results, recovery metadata, resume
credentials, owner credentials and recovery keys survive restart without
mutation replay. HTTPS and real writer-exit fixtures verify these boundaries;
actual launchd removal/relogin remains an isolated Mac acceptance gate.

Read-only discovery/preview/status now observes stable bundles, Excel and only
selected client profiles without running a toolchain/client executable, creating
directories/configs, repairing permissions, adopting a manual MCP entry, or
reading owner/recovery credentials. Ambiguous app/profile inventories require
an explicit location; symlink components and unsafe profile directory owners or
modes are rejected. Missing profile parents remain explicit diagnostics, not
directory-creation consent. Claude Code uses a confirmed observed CLI path;
the CLI is not executed to infer which user profile it uses.

Preview preserves installed identity/origin and does not probe an installed
listener as a free first-install port. Client edits are internal only: IPC
contains fixed effect kinds, pre-write stamps and non-secret diagnostics, not
config bytes/preferences. An owned entry requires an unchanged full-file stamp
from protected state; manual/changed same-name entries need review. Configuration
evidence is never elevated to SSL trust, stdio-probe or actual client/workbook
connection evidence. `setup status` now augments configuration with the separate
structured doctor described below. All effect execution remains separate work;
a valid preview is not an executable instruction list.

The independent read-only request boundary exposes:

```sh
excel-live-mcp setup plan < request.json
excel-live-mcp setup status < request.json
```

The request has `version: 1` and `discovery` containing selected `clients`
(`codex`, `claude-desktop`, `claude-code`) plus explicit confirmed app/profile
locations where needed. Request and response are capped at 64 KiB; duplicate,
unknown and case-alias fields are refused without echoing input. Stdin requires
EOF and is closed on cancellation or after five seconds of partial input.
The response's `ready_to_plan` flag is prerequisite readiness, not installation,
trust, workbook or actual-client verification. Running outside the stable bundle
produces a move diagnostic rather than silently selecting another application.
This read-only request cannot enable effects through an executable plan,
arbitrary argv or an approval boolean. Separate owner-child `setup apply` and
`setup pair` commands expose the first-install/add-client and invitation-only
phases described at the top of this document. First installation has an explicit
second exact-SSL decision, not generic trust approval. Interrupted-install
continuation and `setup repair/uninstall` remain unavailable.
Legacy `init/serve/mcp/doctor/pairing/perf` behavior is unchanged.

## Structured managed diagnostics (task 7.3)

`DiagnoseSetup` is a reusable Go read-only collector, used by `setup status` when
discovery has a healthy protected installation. Missing/conflicted private state
does not trigger credential/network probes. No tool or client executable is
called, no MCP registration or workbook selection is created, and no files,
permissions, service or trust entries are repaired during a diagnostic read.

The collector separates each component:

- TLS uses the protected explicit installation CA and normal numeric-loopback
  verification. It is not evidence of macOS/Excel WebView trust.
- Relay needs a fresh owner-authenticated installation ID/generation/origin and
  positive serving PID. `/health` alone cannot pass it. Dependent workbook/client
  probes do not run after an unverified/foreign relay.
- Workbook evidence uses a bounded authenticated session listing. An empty
  listing means waiting for a workbook, not an assertion about the cause.
  Names, active-sheet names and session IDs are discarded locally, never returned
  in the diagnostic report.
- Client file configuration and labeled registration remain separate checks.
  Only selected labels can produce observed-connection evidence, with the relay's
  original observation time. A label still does not prove an AI application's
  cryptographic identity or ongoing liveness. Stdio command verification is the
  separate explicit task-7.4 probe, not an implicit diagnostic action.
- Manifest checks require the exact unchanged private-owned WEF path/file stamp
  and owner-only mode. This is configuration evidence, not proof that Excel has
  loaded the current manifest, redeemed an invitation or refreshed its cache.
- Trust requires a dedicated read-only system SSL evaluator for the exact CA DER
  fingerprint. An imported-only certificate has no `system-ssl-trust` evidence.
  Gate 1.4 now passes; the production native evaluator still needs task 3.2.
  The current default
  reports `CHECK_UNAVAILABLE` instead of substituting Go's explicit roots.

Reports contain fixed optional `code` classifications and allowlisted next
actions, not exception text, certificate/key bytes, HTTP error bodies, connection
IDs or workbook/config contents. Live GETs revalidate the protected runtime,
have no proxies/redirects/ambient credential overrides, cap responses at 64 KiB,
and have three-second per-request / twelve-second total limits. Cancellation
does not publish stale partial success. No single summary flag asserts that
every setup/client/Excel component is verified.

Fake observer negatives and actual isolated HTTPS fixtures cover unavailable/
imported-only/denied/foreign-fingerprint trust, wrong SAN, owner/identity failure,
malformed/duplicate/oversized/trailing responses, zero books, wizard/legacy labels,
changed owned manifests and preservation of protected state. These tests do not
change macOS trust, launchd jobs, user client configurations or real Excel books.

## Protected enrollment registry (task 4.1)

After the successful live fragment/profile-storage gate 1.2, the Go registry
supports explicit private initialization, 256-bit cryptographic invitation
issuance with at most fifteen-minute TTL, pending replacement/cancellation and
irreversible credential-digest revocation. Invitation and Add-in token types
have distinct canonical prefixes and redacted formatting/JSON. Digests bind the
typed token to installation ID and exact origin. Raw invitations leave the
registry only after acknowledged durable publication; permanent credentials are
not generated or returned by it. Existing owner/recovery keys and installation
identity/origin remain unchanged.

`PrivateEnrollmentStore` holds the installation lock and stores fixed files in
owner-only `auth/bootstrap` under an already existing private auth parent. It
never creates that parent or owner/recovery keys. Only explicit initialization
of an empty bootstrap directory is allowed; missing/corrupt files or an orphan
lock are not regenerated. Native no-follow directory/file validation, exact
mode/owner/single-link proofs, bounded strict JSON and full content/inode CAS are
required. The digest-only authority file has a separate durable publication
ledger: intent first, then synced prepared-file proof, authority publication,
and committed ledger/read-back. An unresolved intent blocks ordinary reads
across registry instances, even if desired authority bytes are already visible.
Explicit outcome reconciliation is still task 7.5, not an automatic replay.

The registry retains at most 32 invitation and 16 credential records. Reaching a
bound is an explicit review-required failure, not silent history pruning or
revocation erasure. Refresh/cancel never revokes an active credential. A failed
publication withholds raw output and latches that registry unavailable; a new
instance still accepts only a durable committed protected record.

Model/unit/native tests cover typed-token redaction, clock/TTL/entropy errors,
binding, history limits, replacement preservation, durable irreversible revoke,
strict/corrupt/manual/missing state, inode substitution, unsafe modes/links, CAS,
injected publication/close failures and real writer exit at intent/prepared/
authority/commit boundaries. Full Go/vet, setup/auth/CLI race and focused final
enrollment race tests pass; strict decoding fuzz ran 161,999 executions without
failure. Production Windows amd64/Linux arm64/Darwin amd64 cross-builds pass.

This is an internal protected-state capability, not a public HTTP handler or
transport validator. Task 4.2 now implements the redemption/status boundary
below. Owner/exact-origin endpoints, authority separation and active-SSE
enforcement were separate tasks 4.3–4.5; all three are now connected below.
No public MCP tool is added by this block.
Unit fixtures do not establish those later behaviors or live bootstrap acceptance.

## Atomic redemption and authenticated status (task 4.2)

`EnrollmentRegistry.Redeem` validates both distinct token types and consumes an
exact pending invitation strictly before expiry for one taskpane-generated key.
It publishes the consumed invitation and linked credential digest in one
protected authority generation before returning success. An active or revoked
key cannot be rebound to another invitation; histories are never pruned to make
space. Same-registry claimants are serialized; separate instances must pass
the protected store's full snapshot/inode/content CAS. Publication failures
withhold success and latch that instance unavailable rather than blindly retry.

`Status` proves possession of the exact installation/origin-bound enrolled key
and returns only `valid` or `revoked`, with no token, digest or invitation data.
Unknown/wrong-type keys are denied. Reads do not consume/extend invitations or
write authority. A committed credential remains valid after invitation expiry.
Consumed invitations cannot be replayed even with the original key: a lost
success response is recovered using the pending credential saved by the later
taskpane workflow. Unresolved durable intents block all registry instances;
already committed but lost receipts allow a fresh instance to confirm possession.

Unit/race/native fixtures cover concurrency, strict expiry, unusable invitations,
revoked-identity reuse, bounded history, cancellation, commit acknowledgement,
corrupt/foreign state, eight injected publication failure points and five actual
writer-exit boundaries. Owner/recovery/installation fixtures are preserved and
no authority/staging file contains raw secrets. Full default Go and affected
race suites, vet, production-tag enrollment checks and four cross-builds pass;
bounded redemption fuzz completed 446,014 executions without failure. These
methods are now connected to the HTTP boundary below, but not to scoped
Add-in transport or the real setup workflow.

## Protected bootstrap HTTP boundary (task 4.3)

Only managed `serve --config` receives a protected enrollment-store capability
from `LoadManagedRuntime`. It constructs the registry without initializing or
repairing it and wires the following reserved namespace before generic CORS and
ServeMux redirects. Legacy/manual serve is unchanged. Managed bootstrap requires
the existing persisted owner pairing credential and matching runtime HTTPS
listen/origin; a credential environment override cannot enable administration.

All requests use the exact numeric-loopback HTTPS Host from runtime configuration.
Browser endpoints additionally require exactly one exact configured `Origin`;
missing, empty, `null`, malformed, foreign, DNS-alias and dev origins fail.
Owner administration is native-only: any `Origin` header is rejected and the
independent persisted owner bearer is required. No route returns the owner's
permanent credential or an Add-in credential.

| Path | Method | Authority and payload |
| --- | --- | --- |
| `/v1/bootstrap/enroll` | POST | Exact Origin, no Authorization header; JSON `version`, `invitation`, taskpane-generated `credential`; acknowledges durable redemption only. |
| `/v1/bootstrap/status` | POST | Exact Origin and scoped Add-in bearer; JSON `version`; only possession-bound `valid`/`revoked` state. |
| `/v1/bootstrap/request` | POST | Exact Origin, no Authorization header, its own rate budget; JSON `version`, `credential`; grants nothing. Replies `waiting` with a four-digit `code`, `busy`, or `valid` once approved; 409 when the enrollment history is full. |
| `/v1/bootstrap/admin/approve` | POST | Owner bearer, JSON `version`, `identity` (credential digest), `code`; connects only the exact request waiting now. No secret is returned. |
| `/v1/bootstrap/admin/invite` | POST | Owner bearer, JSON `version`; the sole intentional raw-secret response is a newly committed, at-most-15-minute invitation. |
| `/v1/bootstrap/admin/cancel` | POST | Owner bearer, JSON `version`; cancels only the pending invitation. |
| `/v1/bootstrap/admin/revoke` | POST | Owner bearer, JSON `version`, bound credential digest `identity`; persists revocation without returning credential material. |
| `/v1/bootstrap/admin/status` | GET | Owner bearer, empty body; bounded sequence/pending flag and credential digest/status identities for owner revocation, never invitation digest or raw secrets. |

JSON uses integer `version: 1`, exact field names and strict duplicate/unknown
field, UTF-8 and trailing-input rejection. POST bodies are limited to 4 KiB,
`application/json` (optional UTF-8 charset), without Content-Encoding. Query
strings and encoded-path aliases are rejected. OPTIONS does not grant bootstrap
preflight, and generic development CORS remains available only for ordinary
routes. Browser and owner each have a finite 60-request fixed-minute admission
budget and four simultaneous handlers; admission is non-queued with fixed 429
responses and no per-address map. Tests may tighten but not disable/enlarge limits.

Native read/write deadlines and cancellation bound slow bodies to five seconds,
including the unread-body drain after an early denial. This does not apply a
deadline to ordinary SSE routes. Every response has `no-store`, `no-cache`,
`nosniff`, no-referrer and no CORS permission headers. Errors are fixed versioned
codes, without token values, private paths, registry records or exception text.
Missing/corrupt/unresolved enrollment state returns unavailable without creating
auth/bootstrap files or regenerating owner/recovery keys. Uncertain publication
never receives success; a fresh instance can confirm only actually committed
authority after a lost acknowledgement.

Pure/native/HTTPS tests cover the negative Origin/auth/body/method matrix,
independent finite budgets, cancellation, max-history response size, 16 injected
publication failures, relay restart, dev-CORS isolation, slow-body/early-denial
drain and twelve real concurrent HTTP claimants establishing one identity.
Full default Go regression and affected race suites, vet, targeted production-tag
checks and four cross-builds pass. HTTP status-boundary fuzz ran 193,192 executions
without failure. These are software fixtures, not live Excel/bootstrap acceptance.

Tasks 4.4–4.5 now connect scoped transport and session revocation below. The
taskpane/manifest/setup workflow remains later work. No public MCP tools or real
Keychain/client/Excel resources changed. At that checkpoint the previously
recorded production-tag test mismatch was still open; the later approved
test-only correction and full-suite passes are recorded in the verification log.

## Scoped transport and durable authority cutoff (tasks 4.4–4.5)

Managed Add-in transport accepts an active enrolled `addin-v1` credential or
the existing owner `pair-v1` credential. The scoped credential never reaches
the owner validator, and invitation/resume tokens are not alternate bearer
authority. Control commands, client registration/status, installation status,
operation status, legacy `/v1/cursors` and all owner bootstrap administration remain
owner-only. The public MCP registry remains the approved ten tools; legacy
manual pairing and its session continuity are unchanged.

A scoped registration durably appends the server-issued session identity and
credential digest to protected `auth/bootstrap` authority before returning the
resume credential. The new optional version-1 `session_bindings` field does not
change the legacy session/recovery/journal formats. Older authority documents
with no bindings own no scoped sessions; legacy sessions cannot be adopted.
Bindings are immutable and retained, including after revocation. At most 64
bindings and 128 simultaneous scoped HTTP/SSE leases are accepted; reaching a
bound requires review, never silent pruning. Ordinary request/stream cleanup
releases its lease without revoking a credential or rewriting authority.

Resume first proves the durable session identity, then checks its protected
credential binding before reconnecting. Streams, acknowledgements, results and
recovery exchanges use that same ownership check. Recovery target/connection
authorization precedes signing/verification, and the actual protected session
action is serialized with revoke. The lock order is enrollment then sessions;
no enrollment lock is held while waiting for the next SSE delivery.

Owner HTTP revoke publishes irreversible authority first, then cancels all
matching request/SSE contexts and disconnects dependent workbooks before
returning success. Unrelated credentials remain live. Native response
deadlines interrupt blocked reads/writes; idempotent revoke repeats the safe
cutoff without another publication. Publication or session-journal failure
withholds success and closes uncertain authority. The host maintenance check
(normally once per second) also detects protected-state loss or a durable
revoke made through another local registry object while SSE is idle; normal
owner HTTP revoke does not wait for this tick. Unavailable protected state,
including a competing installation lock, is conservatively fail-closed, not
permission to use a cached credential indefinitely.

Queued work is cancelled before dispatch. Possibly dispatched mutations become
durable UNKNOWN with existing recovery metadata retained; they are not queued
again and the revoked key cannot submit results or reconnect. Owner operation
status remains available after restart. The existing bounded shutdown drain
can still time out on an unresolved UNKNOWN tombstone; it retains the journal
and does not replay it. No drain-policy change was included in this block.

Software tests include multi-book/multi-key HTTPS/SSE cutoff, foreign-key resume
and every protected transport/recovery target, native corruption while idle,
restart, admission/register versus revoke races, failed session publication,
all eight private-publication durability boundaries, finite history/lease
limits and scoped completion during graceful drain. See the verification report
for QA and unsigned local build provenance. This is not live Excel acceptance
or a completed no-copy pairing workflow; the next software slice is below.

## Managed Add-in profile and reconnect (tasks 5.1–5.2)

Before Office.js loads, the taskpane captures only the exact canonical invitation
fragment, removes it with the native History API and hands an opaque value to
the entry point once. Failed or ineffective removal stops enrollment. The
separate scoped and pending keys live only in origin/profile storage, never
workbook settings; typed values redact ordinary string/JSON/inspection output.
Web Crypto is required, and pending writes are verified before enrollment POST.

A saved active identity is checked before any stale invitation; a pending
identity can recover durable enrollment success even after the fragment/reply
is lost. Network retry uses the same pending identity, not a new permanent key.
Status denial/revocation does not autorotate keys or fall back to an owner key.
Promotion requires read-back before registering the book. Bounded same-origin
POSTs follow no redirects, accept no extra/duplicate response fields, read at
most 512 bytes and time out in eight seconds, including a stalled response body.

The taskpane distinguishes checking/enrolling, waiting, confirmed persistence
and repair-required states. Explicit profile forget is not relay revoke. The
manual owner form remains collapsed for managed profiles and can be entered
only deliberately; existing manual profiles remain compatible. Browser preview
does not enroll/register. Tests cover profile/HTTP/controller/DOM behavior, not
live Excel. Task 5.3 stays open for actual wizard re-pair binding; installation
and personalised manifest generation are not implemented by this slice.

## Session-bound Add-in cursor compatibility (separately approved correction)

The real Add-in requests pagination limits even for a small `get_range`; using
owner-only `/v1/cursors` with an enrolled key would block ordinary reads. The
approved correction adds `/v1/addin/cursors`, without widening the old cursor,
MCP/control/admin or bootstrap administration endpoints. The new route accepts
only an active enrolled key and a single `X-Excel-Session` / `X-Excel-Connection`
pair. Protected immutable ownership and the currently connected session are
checked before body admission and again around each state operation under the
same authority lock used by durable revoke. Caller-provided cursor state is not
the ownership source.

The Add-in selects this route only for a typed scoped credential, and supplies
the target only after a validated registration/resume response. Before that,
cursor requests fail locally without network access. The client follows no
redirects on this route; legacy owner cursors retain their old path/contract.

The shared ephemeral store separates unbound owner cursors from session-bound
cursors. Wrong books/authorities cannot consume or delete a token. Take remains
one-shot, kind mismatch does not consume state, expiry releases capacity and
restart invalidates all continuations without restarting a workbook read.
Limits are 32 outstanding bound cursors per book, 256 overall, the existing
64 KiB request-body cap and cursor TTL. Capacity returns a fixed 429 error; no
automatic eviction/replay was added. Normal requests and early-denial body
drain receive native five-second read/write deadlines; revoked admitted requests
receive immediate deadlines and recheck authority before saving/reading state.

Native HTTPS/race, in-flight revoke, store concurrency/TTL and actual Add-in
pagination-code fixtures pass. This restores software compatibility, not live
Excel acceptance or a completed setup wizard. The remaining 5.3 wizard binding,
5.4 personalised manifest and later workflow/integrated gates remain open.

### Typed SSL trust journal boundary (task 2.6, partial; 2026-10-03)

The shared protected journal now also retains `trust_effects`, within the same
32-effect/64-KiB limit. Empty/older journals without this optional collection
remain readable. Client and service publishers retain trust history, and the
restart capacity reservation includes all three collections. Each publication
changes only one effect; immutable consent, target, before-proof and verified
receipts cannot be replaced, pruned or reset for replay.

The target is locally derived from the fixed private `tls/ca.pem`: no-follow,
bounded descriptor reads, owner-only permissions, hard-link/ACL/flag rejection,
native identity and PEM-content digest plus a separate DER fingerprint. The
certificate must be a currently valid self-signed CA with path length zero,
serverAuth-only usage, critical `localhost` DNS and exact `127.0.0.1/32` IP
constraints. The journal binds the exact installation/runtime, user trust domain,
SSL purpose, numeric hostname and anchor validity. No private key is read.

`ApplyJournalledSSLTrust` requires target-matching owner consent, publishes intent
before calling a trusted target-bound adapter, releases the private lock across
native I/O, and revalidates the protected pair/anchor before dispatch. Existing
broad/foreign settings are preserved. An already narrow setting is reused, not
adopted into ownership or labelled as Excel verified. Errors from the native
boundary are redacted. The adapter contract requires native compare-before-write
and an exact observed SSL-only receipt, not success inferred from certificate
import or an OS command exit code. This block supplies only isolated fake/native-
file fixtures: **no macOS trust writer is implemented or exposed through IPC**.

Recovery observes and durably classifies without native writes. An exact saved
receipt remains committed; changed settings or native identity become conflict.
A lost receipt with apparently correct SSL settings stays unknown. Partial import
also stays unknown; absence/original state may be classified not-applied but never
proves native dispatch did not happen. None grants automatic retry/undo authority.
A fresh approved retry needs a separate effect ID after terminal reconciliation;
pending predecessors cannot be bypassed. Historical receipts stay readable after
anchor expiry, but a new apply cannot use expired consent/CA material.

Fixture tests cover real child-process exits after intent, native fixture publish
and committed-journal publish; injected/lost durability replies; concurrent
masters/native writers; later edits; private certificate/pair substitution;
capacity before dispatch; and client/service/trust history coexistence. Auth and
recovery fixture bytes remain unchanged. Neither whole-config restoration nor
Keychain/Office cleanup is performed.

Task 2.6 remains unchecked: the real narrow trust adapter/receipt mapping (3.2)
and approved workflow/resource-ownership recovery (7.2/7.5) still need wiring.
Unknown outcomes intentionally require review; tests do not grant automatic
resolution or replace the later live installer acceptance gates.

## Installation TLS generation and private publication (task 3.1; 2026-10-03)

`GenerateTLSMaterial` creates distinct ECDSA P-256 CA/server keys using the
secure system random source. The installation-specific CA is self-signed,
serverAuth-only, path-length zero, and has critical name constraints for
`localhost` and `127.0.0.1/32`. Its validity is one calendar year; the server
leaf has exactly 30 days of validity, with only the IP SAN `127.0.0.1`,
digitalSignature and serverAuth. Both start five minutes before generation to
allow clock skew. Injectable serial entropy supports bounded failure fixtures;
it does not select the source for key generation/signing.

`ValidateTLSMaterial` checks the complete CA/leaf/key bundle before use: strict
bounded PEM, matching PKCS#8 keys, distinct keys/serials, installation identity,
exact SAN/purpose/profile, current validity and chain verification. Formatting
and JSON of the opaque material redact private keys; `TLSMaterialInfo` exposes
only identity, DER fingerprints and validity, not effective OS trust or Excel
readiness. No key-bearing command-line or JSON executor interface was added.

`PrivateTLSMaterial` uses the existing protected installation directory and
exclusive installation lock. Four fixed mode-0600 files (`ca.pem`,
`ca-key.pem`, `server-chain.pem`, `server-key.pem`) live in mode-0700 `tls`.
No-follow native reads bind owner/type, directory/file identity, metadata and
content digests; redirected, linked, extra, replaced or unsafe files fail
closed. Initial publication has a bounded root receipt `tls-initial.json` and
one fixed private staging directory `tls-prepared`. Intent is durable before
creation, directory ownership is recorded before key writes, every file is
flushed/read back, and prepared proofs are durable before atomic no-replace
directory publication. The final receipt is flushed separately. Protected
state and the exact receipt stamp/content are checked before publication.

`Load` is read-only; healthy `Initialize` reuses the exact existing bundle
without new entropy or writes. Missing recorded keys, corruption, expiry,
foreign targets and incomplete publication never cause silent regeneration.
Explicit `Recover` can finish only a fully prepared identity/content-bound
bundle or record an already published exact bundle after a lost receipt. A
partial initial stage stays blocked for review; recovery neither deletes it
nor adopts a foreign directory. Later installation generations retain the
original CA. Native no-replace publication is implemented for Darwin/Linux;
other targets remain compile-compatible but do not gain a native setup writer.

Task 3.1 is complete (25/48). This is first-generation storage, not leaf renewal
(3.3), a macOS trust adapter (3.2), or setup-workflow wiring (7.2). Child-process
and filesystem fixtures do not change real Keychain/Excel state or close any
live installer acceptance gate. Task 2.6 remains partial as described above.

## Narrow native macOS trust adapter (task 3.2; 2026-10-03)

`MacSSLTrustAdapter` binds the exact private CA stamp/DER SHA-256, user domain,
SSL server hostname `127.0.0.1` and separately supplied informed consent. The
trusted native capability projects every rule/constraint; backend-chosen
`narrow_ssl=true`, wrong fingerprints/users/domains, foreign-domain records,
broad/empty/multiple rules, additional purposes and allowed-error/application/
key-usage/unknown constraints cannot qualify as narrow SSL trust. Actual system
SSL evaluation without supplied anchors must also pass. A successful import or
native reply alone is never a receipt: the Go adapter independently reobserves
the exact native proof after the return and checks approval validity again.

`LocalMacSSLTrustNative` derives only the fixed `excel-mcp-trust` helper in the
protected app bundle. Native file identity/content and safe bundle directories
are checked before/after execution; protected state is reloaded around the
child. Only strict public CA and server-chain files are read; private keys are
not required or passed. JSON/stdout/stderr/time are bounded, stderr discarded,
ambient overrides excluded, and no shell/arguments/generic executor are exposed.
The read action cannot gain write authority. Missing/changed helper, state or
malformed native evidence fails closed with fixed diagnostics.

The Swift Security.framework helper queries exact DER/persistent certificate
identity in the current user's native default keychain. Its path is checked
lexically and component-by-component without following symlinks. It observes
user/admin/system trust settings, canonical record hashes/modification proof,
and unrelated user-domain entries. The only write imports the exact public CA
if absent, then sets one user-domain SSL-server/127.0.0.1/trustRoot rule through
the OS authorisation API. It does not collect a password, change another
certificate, delete trust, restore an exported domain or bypass system trust.

The user separately accepted the native limitation: macOS provides no atomic
compare-and-set through the OS prompt. The wizard must explicitly prohibit
concurrent edits to this certificate's trust during authorisation. Exact
before/after checks and unrelated-record comparisons are not a global Keychain
lock. Cancellation after dispatch, changed proof, ineffective trust or a lost
reply remains unknown/conflict for the existing durable journal; no automatic
second write, adoption or cleanup is authorised. Existing healthy narrow trust
may be observed/reused, not claimed as newly installer-owned.

Go/native fixtures cover scope, denial/cancellation, expiry, import without
effective trust, stale replies, certificate/settings/other-entry substitution,
protected intent before dispatch, lost receipts and no replay. Native sources
compile for arm64/amd64 targeting macOS 13; in-memory policy/JSON/path fixtures
pass without opening a Keychain. SDK warnings for legacy default-keychain APIs
are recorded, not suppressed. The runtime path and positive OS authorisation
still require clean-user/live acceptance; compile/fixture success is not that.

Task 3.2 is complete as a software slice: **26/48**. No actual Keychain, Excel,
WEF, selected client profile or LaunchAgent was changed. Helper packaging,
GUI/workflow wiring, renewal, unknown-outcome repair and live acceptance remain
open. Build/fixture instructions are in
[the native README](../native/macos/ssl-trust/README.md). Luna's independent
[Add-in coverage audit](mac-setup-addin-coverage.md) and
[future user guide draft](mac-user-setup-draft.md) do not close 5.5/9.6.
