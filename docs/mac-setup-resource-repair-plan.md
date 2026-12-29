# Resource repair audit and completion record — 2026-10-06/07

Task 7.5 and all five permanent R1–R5 blocks are complete as of the final
2026-10-07 software checkpoint: **36/48 tasks complete, 12 remaining**.
The original audit below describes an earlier source
checkpoint; its statements about unimplemented scopes are retained as history.
The permanent R1–R5 ledger is in the change's `tasks.md`, and current execution
evidence is in [verification](mac-setup-verification.md).

## Current public software checkpoint — 2026-10-07

Public `setup repair` now supports allowlisted single-resource selectors and a
bounded ordered sequence. Each child has fresh correlated typed consent;
effects consent cannot grant SSL, selection, service-start or historical SSL
removal authority. The original sequence deadline is not refreshed between
steps. Unknown/conflict/pending/cancel stops dependent steps with retained
per-resource outcomes, never overall client/workbook readiness. Legacy repair
without a resource selector remains `recorded-uninstall-metadata-only`.

Native lineage supports a second CA replacement, same-CA leaf renewal and
separate removal of each proved historical root while the current replacement
passes SSL/owner HTTPS/PID checks. General owned cold-start supports the initial
root (including before bootstrap), later roots and renewed leaves. It does not
initialize bootstrap or invent a new first-install approval. Typed service,
trust and client/WEF-directory outcome classification cannot replay native
effects or invent a lost ACK.

Separately approved BUG1 restart preflight and BUG2 common-uninstall current
SSL-target selection are fixed. BUG2 validates protected current/source lineage
before calling the observer and retains exact separate removal consent. Default
second-replacement/renewal retention and explicit erase plus substituted receipt
refusal pass. Early manifest/bootstrap continuation and retained historical trust
reporting are now implemented under the separately approved BUG3 and existing
R3/R4 scopes. Fresh `continue-early-manifest` never reconstructs first approval;
`classify-enrollment` is metadata-only, never replay of authority publication.
Separately consented `continue-enrollment` publishes only an exact recorded
NotApplied document, retaining its proved prepared inode; missing/unknown staging
or hash-only proof stays review. It generates no new credentials, rotates no
keys and does not recreate authority from a saved public request.
Discovery returns bounded informational selectors/IDs and concrete preserving
next-actions, not eligibility or write authority. Final integrated R1–R5
acceptance passed: full production setup 1603.829s, new-scope production race ×2
608.801s/CLI 14.342s and combined CA/maintenance race 510.787s. Task 7.5 is checked;
full CLI/install 7.1/7.2, GUI and live acceptance remain separate. All new effects are isolated
fixtures/fake native helpers, not real Keychain/launchd/WEF/client changes.

## Original audit checkpoint (historical)

The implemented `repair` scope at that checkpoint was
`recorded-uninstall-metadata-only`: reconciliation of proven recorded removal
effects, not reinstatement of missing managed resources or an installation-health
verdict. The requested order remains complete 7.5, then complete 7.1 and 7.2.
Overall progress remains **35/48**; no checkbox is closed by this audit.

The owner's subsequent «продолжай» approved the described full software repair
block under AGENTS.md. The dated agreement and implementation checkpoint are in
[implementation questions](../openspec/changes/simplify-mac-user-setup/implementation-questions.md).
Only isolated fixtures have been used. Real Keychain, LaunchAgent, WEF, client
configuration and workbook changes are outside this software block.

## Verified reuse boundaries

| Boundary | Current behavior | Consequence for full repair |
| --- | --- | --- |
| `LocalManifestFiles.Install`, `ownedManifestFile` | An existing file needs exact private ownership and canonical XML. An absent file is rejected when manifest ownership is still recorded. | Add a separate native repair capability; do not weaken normal install or fabricate a first-install snapshot. |
| `BeginSetupPair` | Requires the existing owned manifest before issuing an invitation. | It cannot repair an absent manifest merely by reusing the public `pair` command. |
| `LocalLaunchAgentFiles.Install` | An absent plist with retained service ownership is a conflict. | Use a separately approved repair write with fresh absence proof, not deletion of the old ownership record before writing. |
| `PublishCommittedFileResources` | The old ownership stamp must match the effect's native before proof. An absent before proof produces an empty previous stamp. | A recreated file needs a repair receipt binding both old ownership and the new absence/write proofs. The ordinary publisher must not silently accept the old/new mismatch. |
| `RuntimeConfig.Validate`, `TLSPaths` | Anchor/leaf selectors have distinct canonical syntax. Every private reader proves selected roots from native receipts/history. A separate opaque selection publisher refreshes exact SSL, owned plist, auth/enrollment and unloaded-job proofs while holding the installed endpoint bind. A distinct first cold-start now transfers the retained endpoint once and verifies owner HTTPS/PID. | Syntax/SSL approval is not selection or service-start authority. Generic leaf/private updates cannot change root. General service continuation and public repair ordering remain required. |
| `initialTLSAnchor`, `ownedTLSRecoveryNames` | Selected roots use proved immutable bundles and a separate anchor-scoped leaf journal; historical native receipts/dispatches are retained. Explicit root continuation promotes exact recorded prepared inodes and refuses unrecorded files. Consumed first repair handoff does not block same-root pending-leaf recovery. | Never overwrite the original CA/key/leaf journal or accept an unknown anchor/journal by basename. Historical trust handling, later-root lineage and broader start/continuation remain required. |
| `EnrollmentRegistry.Issue` | Replaces pending invitations, preserves credentials, rejects a terminally closed ledger. | Missing-manifest repair must not reopen an uninstalled installation or revoke active Add-in credentials. |
| `PrepareApprovedFirstLaunchAgentFiles` | Requires the private first-install approval, completed separate SSL child and retained endpoint lease. | Existing-install repair cannot forge/reuse a first-install approval from public JSON. |

Native observations establish present state; they do not by themselves prove
that an earlier effect committed. Private ownership/history establishes scope;
it does not authorize overwriting a substituted or edited current resource.

## Approved sequence and current implementation

1. Build a fresh resource-repair preview from exact private pair, journal and
   native observations. Retain its original bounded deadline and installation
   generation. Explicitly separate metadata-only removal repair from resource
   reinstatement and reject a terminally closed enrollment ledger for the latter.
2. Recreate only absent, historically proven managed plist/client resources.
   For an existing client file, restore only the missing managed entry through
   the format adapter; preserve unrelated settings. Do not restore an entire
   older backup over the current config. Derive directories from exact supported
   paths and prove every creation separately. Preserve unsafe/edited/unknown
   resources for review.
3. Give manifest repair its own issuance/write boundary. If approved, issue a
   fresh invitation with the existing 15-minute lifetime, preserve active scoped
   identities, and bind the new canonical XML to the committed ledger. Decide
   and prove the revision derivation explicitly: existing receipts store native
   proofs/digests, not a recoverable old invitation or necessarily its XML bytes.
4. Journal a distinct repair intent and prepared inode before each native write.
   Publish replacement ownership only from a committed repair receipt bound to
   the retained old resource stamp and fresh native after proof. Keep both old
   and partial new evidence on refusal; never temporarily forget ownership just
   to pass the ordinary install publisher.
5. Design expired/unusable CA replacement separately. Candidate immutable anchor
   generations, runtime selection and exact history/recovery binding require
   coherent model validation before implementation. Keep endpoint, owner/Add-in
   auth and recovery keys stable. New TLS key material is not auth/recovery-key
   rotation. New exact-fingerprint SSL consent and OS authorization precede trust
   effects; old trust removal is an independent exact decision after replacement.
6. Integrate explicit continuation of supported pending install/service/client
   effects from their own prepared/committed receipts. Unknown outcomes stop for
   review; absence/hash alone never permits replay. Keep the stricter initial
   private-publication gate where no before-generation exists.
7. Complete the common CLI workflow and report per-resource outcomes without
   calling metadata reconciliation, partial resource repair, or a service start
   final client/workbook verification. Only then assess full 7.5 completion and
   remaining 7.1/7.2 wiring/cancellation/subprocess coverage.

The native missing-plist, missing-manifest and missing-client-entry foundations
are now implemented, including fresh metadata-only continuation from committed
repair receipts. They retain an exact old private-pair source, absence/current
file CAS, typed intent/prepared/commit and journalled ownership. The manifest
issues one fresh 15-minute invitation, retains active credentials, and proves
revision advancement from the complete successful native publication chain.
Client repair uses the current config before-image, not an older whole-file
backup, and checks both historical and new backup native proofs. Existing or
manually substituted managed entries remain review-only.

Explicit fresh repair-outcome classification passes isolated default/race checks;
native prepared proof, not matching desired bytes, is required for a commit.
Final-WEF-only directory recreation also passes isolated checks. It requires
fresh consent, keeps Office parents read-only, and cannot adopt an unacknowledged
mkdir from matching mode. Manifest issuance/write remains a separate scope.
LaunchAgents and all three client adapters now have a matching single-component
directory capability, with per-component fresh consent, full private pair stamp,
native parent/absence proofs and typed receipts. Library stays a prerequisite;
nested client profiles are not recursively created. These directory scopes do
not publish files, invitations, ownership, keys or service effects.
Original file publications now have a distinct classification-only capability.
An exact committed prepared inode can subsequently finish original file ownership
with another fresh metadata-only approval. Client after-images are reconstructed
from the exact backup; removal receipts cannot become installation ownership.
That ownership capability requires an already initialized open bootstrap and
does not solve early setup continuation before bootstrap initialization.
These internal native scopes are not yet wired into the public repair workflow.

The initial expired-CA foundation now has separate read-only in-memory candidate,
immutable-bundle publication, exact-proof fresh continuation and SSL-observation
scopes. It keeps the initial bundle and complete private-pair/source stamps,
records partial native file proofs before preparation, and publishes only to a
new `tls-anchor-<generation>` directory with no-replace rename. Unknown partial
mkdir/writes are retained, not regenerated or adopted. A committed bundle is
**not** runtime selection or SSL trust. The original candidate deadline cannot
be refreshed by transferring its keys to a publication preview. Continuation has
new consent, owns no key generator/file writer, and requires all four native
proofs; expired new leaves require review, not automatic regeneration.

The committed-bundle SSL review derives a new exact public-certificate target
from its receipt and verifies source, helper and public bundle before/after the
fixed observation-only helper call. It supplies no private keys or apply/remove
consent to that helper and implements no trust writer interface.

The owner's 2026-10-06 «делай» approved the coupled root-selection software block
and the loaded-but-unverifiable service policy, in fixtures only. Its separate
replacement SSL phase is now implemented: read-only preview, exact fingerprint,
explicit SSL/no-concurrent-edits decision, original 15-minute deadline, durable
intent before fixed native dispatch, independently observed native after proof,
and bounded commit. Pointer copies and the internal native dispatcher share
one-shot state. The dedicated receipt preserves the previous complete leaf
publication/native proof and external-effect journal; the immutable anchor
publication already retains the full old private pair and exact old trust target.
Old active trust ownership, credentials and TLS files are not overwritten.
Fresh classification can record not-applied/unknown/conflict or confirm a known
commit; desired settings without an acknowledged After proof never gain ownership.
The original native acknowledgement time/deadline stays unchanged during later
fresh metadata-only classification. No recorded native attempt is replayed.

A separate pre-activation observer requires that committed exact SSL receipt
and a fresh matching native/system SSL observation, then two fresh observations
of the derived installation job as unloaded. A loaded job, even one with a
positive PID, is `loaded-manual-review`: no bootout, past-time TLS check or
cross-CA provider reload. This observer writes nothing and is neither root
selection nor proof of an available endpoint/connected workbook.

The distinct anchor selector model/native reader and consumer lineage are now
implemented. A separate production Go publisher/explicit continuation now writes
the private selection in isolated fixtures: runtime/enrollment/identity readers require exact
selection/bundle/SSL native proofs and the source pair's protected commit chain.
Old CA/leaf native provenance and exact archived trust dispatches remain bound;
same-CA renewal under the selected root uses a separate leaf journal and retains
the old one. Recovery recognises only receipt-derived names, not a canonical
basename. Cross-CA live reload and a pending-root enrollment exception remain
forbidden; selected-root pending leaf continuity/recovery is fixture-verified.
The publisher has a distinct exact-fingerprint choice and original 15-minute
deadline. It refreshes acknowledged SSL/native system trust, owned canonical
plist, retained key/enrollment/journal proofs and two unloaded-job observations
at publication checkpoints. The installed endpoint has no fallback: its actual
socket is held through private publication. Explicit continuation retains the
immutable original receipt, promotes recorded prepared private inodes and
refuses/retains unknown prepared files. Keyring checks use only a strict
read-only validator, not a directory-creating startup constructor.
This scope cannot bootstrap/bootout or write/remove SSL trust. Its committed
result is `waiting-restart`, not service/Excel readiness, and it is not public
repair/GUI integration. A separate bounded first cold-start is now implemented
below; general start/continuation and separate historical
trust removal remain unimplemented. Missing/corrupt old-CA
provenance is fail-closed review, not automatic replacement; later replacement
lineage still requires its repair/review work. These are not completion exceptions.

Full CA replacement, early pending-install/general service continuation and full
CLI ordering remain required work, not accepted exceptions.
In particular, implementing these foundations does not close full 7.5 or
silently defer its other required behavior.
The older service-restart preflight/capacity defect remains separately gated;
this audit does not authorize its fix.

### Approved controlled-service seam — bounded first cold-start implemented

The selected configuration is not start authority. The service phase must
derive a fresh separate choice from the committed protected selected pair,
recheck the current CA/leaf and exact acknowledged system SSL proof, owned
canonical plist, owner/recovery/enrollment state and unloaded derived job, and
preflight journal ID/capacity before dispatch. Its durable attempt must survive
lost replies without automatic bootstrap replay. Readiness requires the new
service's actual bind plus fresh owner-authenticated HTTPS installation/generation/
origin/PID evidence; a successful selector write or launchd label is insufficient.

The first-install listener handoff cannot be reused by passing this installation
as fresh: it deliberately excludes existing listener receipts, sessions,
operations and prior start/stop effects. Existing setup resources and scoped
credentials must remain retained. A repair handoff needs its own exact native
scope/lifecycle and truthful uncertain-outcome handling, not weakened first-install
guards. The separate first cold-start now has its own `tls-anchor-listener.json`
receipt, exact current protected scope and original fresh deadline. ID/capacity/
size preflight precedes allocation/publication; prepared pre-rename and bootstrap
checks refresh native prerequisites and unloaded state. A durable start intent,
single bootstrap, durable consume and independent current-clock owner HTTPS/PID
verification provide distinct partial/ready outcomes. Lost replies and dead or
unknown prepared intents never permit automatic replay or bind fallback. Old
listener receipts and sessions/operations directories are preserved. Consumed
receipts allow same-root restarts and exact pending-leaf recovery.

This supports only the just-committed first replacement root with its retained
selection prerequisites. It is not authority for later-root/renewed-leaf repair,
general service retry, trust removal or public repair/GUI integration. No service
start/stop is implemented by the selection publisher itself, and no real service
authority is inferred from this software agreement. The new default fixture
suite, repeated full production setup/CLI/host/auth and focused production
cold-start race x2 pass; failure/correction chronology is retained in verification.

### Historical-trust review foundation — observation only

`ObserveHistoricalAnchorSSLTrust` now derives the previous exact root/owned
trust record from the protected source and archived committed dispatch, not
the active new-root ownership entry. It checks exact native current private,
helper, owned-plist and auth/recovery/enrollment/journal facts, current replacement
crypto/selected leaf and system SSL, then actual owner HTTPS with job/PID
correlation. The installation lock is released before HTTPS. Final job checks
also cover changes during native SSL observation. Unknown prepared state and
changed resources refuse review without adoption/cleanup/mkdir.

An expired old anchor's native record can be inspected without asserting its
current TLS readiness. Missing/edited/reimported/broad entries remain missing or
manual-review; display evidence has no native write/removal consent. Public DER
only reaches the fixed observe helper, and key buffers used in crypto validation
are cleared. The review supports ordinary leaf renewal beneath the selected root
without rebinding the archived old dispatch. It creates no durable removal receipt.

Separate old-fingerprint removal consent, one-shot writer/receipt and explicit
uncertain-outcome classification, later-root lineage and complete repair ordering
remain required. This is not a completion exception for 7.5/7.1/7.2. New fixture
checks and source-order chronology are tracked in verification: final default
PASS (111.350s), corrected review/renewal production race x2 PASS (559.029s), and
separate missing-private-directory production race x2 PASS (76.417s). These
software checks do not close removal, public integration or live acceptance.

## Acceptance matrix for the new logic

- Fresh preview and cancellation: no files, invitations, keys, receipts,
  directories, service or trust mutations; public-copy tampering cannot expand
  native scope, targets, recovery policy or consent lifetime.
- One resource missing at a time, combinations, absent parent directories and
  existing client configs with unrelated settings: exact restoration only;
  active scoped identities and owner/recovery/TLS material unchanged unless the
  separate approved TLS replacement requires new TLS material.
- Manual/edited/unsafe resources, symlink/hardlink/substitution, foreign bytes
  equal to desired bytes and concurrent target creation: preserve/review, no
  adoption or overwrite; no Office container/cache cleanup.
- Entropy failure, ID collisions, exhausted effect/history capacity and slow
  callbacks: fail before the relevant effect, keep original approval lifetime.
- Fault/real child exit at intent, preparation, native write, commit, private
  pair and final acknowledgment: truthful durable partial result; fresh approved
  exact-proof continuation without blind replay or key regeneration.
- Missing-manifest invitation issuance failure/expiry and changed target during
  released installation lock: no success claim; do not revoke active identities
  or reuse an expired invitation; preserve evidence of a committed issuance.
- Expired CA, changed helper/certificate/trust snapshot, declined OS authorization
  and uncertain native trust write: exact separate consent, fail closed, retain
  old/new evidence and other certificates; no automatic uncertain-effect retry.
- Terminal uninstall/recorded erasure and corrupt initial state: no reopening,
  reinitialization, recovery-key regeneration or generic acceptance of unknown
  setup directories.
- Strict versioned/bounded CLI frames, stale/tampered approvals, unsupported
  platform and subprocess cancellation: no arbitrary execution or authority
  from paths/commands/public JSON; proportionate default/production/race checks
  plus four-platform compilation. Live Mac acceptance remains separate.
