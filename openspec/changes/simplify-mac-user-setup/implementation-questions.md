# Implementation questions and handoff

## Current: iterative native visual correction complete — 2026-11-03 Moscow

The owner rejected the previous visual fidelity and requested several iterations.
Four passes now compare like-for-like native waiting/connected/missing states
against the original unchanged prototype's geometry. Final images and JSON
measurements are `.cache/fidelity-i4-{waiting,connected,missing}.{png,json}`;
earlier passes are retained. Presentation/setup/operation/continuation fixtures,
14 packaging mocks, production assets, both native architectures, archive hashes
and read-only signing-source plan PASS. **74/79**, task 18 complete; original
five live/public gates remain open. See
[verification and v3 packages](../../../docs/mac-setup-verification.md#iterative-native-visual-fidelity--2026-11-03-moscow).

No installed application, real manifest, service, trust, client setting or workbook
was changed. The owner previously declined real repair/restart; do not perform
those as part of this software-only block. Do not claim fixture images establish
live Excel acceptance. The prior 5%-remaining rule applies; no reset consumed.
Following sections are historical checkpoints.

## Earlier: continuation correction complete — 2026-11-03 Moscow

Owner approved the pending test-only SSL expectation correction and requested
continuation. The Darwin fixture now expects CHECK_FAILED/repair-required with
no trust evidence/time; authenticated workbook evidence remains independently
required. No production source or packaged bytes changed for this last correction.
Exact default test PASS (0.717s); final affected production-race setup PASS
(38.010s), CLI PASS (1.631s). Logs `.cache/continuation-approved-test-default.log`
and `.cache/continuation-go-race-final.log`; original failed log retained.
17.3 complete: **71/76**, original five live/public gates unchanged. Archives
remain `.build/mac-setup-continuation-v2` with the hashes recorded below;
ZIP integrity and final read-only signing-source plan PASS. No installation,
real manifest repair, service restart, trust/profile/client/workbook change,
signing, upload or commit occurred. See
[verification](../../../docs/mac-setup-verification.md#missing-add-in-continuation-and-native-fidelity--2026-11-03-moscow).

The temporary 5% exception was only for finishing this correction/build; that
block is now finished. The prior stop-at-5%-remaining rule applies to further
work unless the owner changes it again. Reset credits were not consumed.
The following sections are historical checkpoints, including the old stop and
pending-test descriptions; they do not reopen completed task 17.3.

## Unified missing-Add-in continuation implemented; v2 built — 2026-11-02

Owner explicitly lifted the 5% rule for finishing this correction/build only.
Software-only scope remains: DO NOT restore real WEF or restart the real service.
17.1 and 17.2 complete (**70/76**); 17.3 final verification is pending a separately
asked test-only correction. Read-only missing-file classification is distinct
from edited/unsafe/cancelled reads and constrained in Go/native report validation.
The primary action is «Продолжить настройку». It authorizes one matching fresh
missing-manifest/effects preview bound to the installation ID from status; other
operations/installations are refused. After the owned child completes the exact
resource step, the GUI performs status again instead of claiming a connected book.
Cancellation clears the consent. Existing Go preview/proof/journal checks remain.

Native column capped at 520 points, heading reduced, default window shorter;
primary actions use explicit cream fills and empty control groups collapse.
The missing-Add-in screen includes both connection endpoints. Real AppKit view
images were generated/inspected in fixtures, including the actual approved app
icon and installed Excel icon: `.cache/continuation-missing.png` and
`.cache/continuation-waiting.png`. These are fixture renders, not a live repair.

New targeted Go tests PASS; native presentation, setup UI (32 choices, resize,
focus/keyboard, separate trust/cancel) and maintenance/continuation (normal,
wrong-installation, conflict) PASS. Go vet setup/CLI PASS. Production Add-in build/
embed and both architecture packages PASS. The diagnostic production-race run
found a PRE-EXISTING stale expectation in
`TestSetupStatusSharesStructuredDoctorWithoutRunningClientOrMutatingState`:
it expects CHECK_UNAVAILABLE despite the previously enabled default Mac trust
observer returning CHECK_FAILED for the fake trust fixture. Adjacent earlier
native diagnostic test already expects CHECK_FAILED. A test-only correction
was requested asynchronously; do not change it before the owner answers.
The production-race CLI selection passed; failed setup log retained at
`.cache/continuation-go-race.log` (not a complete passing selection).

Built, not installed: `.build/mac-setup-continuation-v2`. Archive SHA-256:
arm64 `22547391a396f5142ccf9380dde7522f779d443ffb448c734ec0df205b35d07c`;
amd64 `3ab5771bb5b3be2bbf95360d97d44e00d00cdb1473533f77dc0f4fbbaebe8b84`.
Production code did not change after packaging; subsequent tests/notes do not
require a new package. Await the test decision, then rerun affected diagnostics,
finish package/strict validation/report and task 17.3. Original five gates remain.

## STOP at 5% weekly remaining — approved follow-up partly implemented

Owner approved software-only correction/build and explicitly declined live
manifest restoration/service restart. Then approved the unified flow: a missing
Add-in offers «Продолжить настройку» and the wizard uses the existing checked
missing-manifest mechanism, without a separate recovery section. Ordinary
status remains read-only. No live changes are authorized by these approvals.

At the stop checkpoint usage is 95% weekly used / 82% five-hour used. Work must
remain stopped under the owner's 5% rule until the limit condition changes or
the owner explicitly changes that rule. The reset credits were not consumed.

UNVERIFIED source edits since the last delivered warm-graphite-v1 package:
`diagnostics.go`/`diagnostics_local.go` introduce an exact missing-file diagnostic;
`models.go` allows MANIFEST_MISSING; `WizardWire.swift` retains/validates this code;
`WizardPresentation.swift` shows the missing Add-in; `WizardWindow.swift` begins
smaller heading/window and primary-action styling with an explicit missing-file
repair route. That temporary button still says «Восстановить надстройку» and must
be reconciled with the newly approved unified flow. No tests/compile/package
have yet run for these edits; only whitespace was checked. Do NOT treat them
as shipped, tested or finished. The prior v1 ZIP does not contain this fix.

Resume: add coherent task/spec updates; preserve context cancellation before
calling manifest observers and narrow Go code validation to the same missing
manifest shape as Swift; add missing/edited/unsafe/cancelled read-only regressions
and native unified-flow/approval tests; refine remaining geometry against the
actual approved prototype; run checks and build a fresh output. Preview/approval
must still precede any actual restoration. Installed app/service, WEF, trust,
credentials, clients and books were not changed by this correction turn.

## Owner reports visual mismatch and blocked setup — read-only diagnosis 2026-11-02

After installing warm-graphite-v1 the owner reported «не так красиво и не
работает» with the native generic failure screen. Both installed launcher and
Go executable hashes match the delivered arm64 package exactly. Installed CLI
read-only setup status and existing strict readers establish: private state/TLS/
system SSL trust/authenticated relay verified; no connected workbook; **the exact
owned WEF manifest is missing**, not an edited file. The current diagnostic
collapses the missing target into manifest `IDENTITY_CONFLICT`, then the native
screen reports generic incomplete setup. No repair/write/restart occurred.
The actual service still serves old `taskpane-BNwCd9VQ.js`; the new package
contains `taskpane-BWkN3ikB.js`. Trust observation was repeated and stable.
Evidence: ignored `.cache/noir-live-status-result.json`; existing read-only
`.cache/mac-state-diagnosis` and `.cache/mac-bootstrap-origin-inspect` outputs.

Proposed follow-up for owner agreement under AGENTS: faithfully refine native
geometry/primary actions and implement an actionable missing-Add-in display using
the existing missing-manifest resource repair boundary. Separately obtain exact
approval to restore only the missing owned manifest and restart only the own
service. Preserve TLS/owner/Add-in/recovery state and client configs; do not
silently recreate a missing manifest during status, reset setup or clear Office
cache. The prior automated fixtures did not establish visual fidelity to the
approved prototype. No new task closed for this report.

## Approved warm graphite implementation complete — 2026-11-02 Moscow

The owner approved implementation with «реализуй». Tasks 16.1–16.3 are complete;
**68/73**, with the original five live/public gates unchanged. Native AppKit
and the production taskpane now use the warm approved palette, Excel endpoint
icons, connection indicators and consistent completed/current/future markers.
No timer creates success. Taskpane pairing-ready remains separate from stream
ready; its existing identity metadata supplies only a textContent book label.
Native status keeps its ten-second read-only polling after connection, so later
workbook loss can return to waiting. Separate processes do not share an exact
animation clock. Both respect reduced motion; trust and maintenance decisions
retain their existing explicit authorization boundaries.

542 Add-in tests, lint/typecheck/build, native presentation/setup UI/operations,
14 package/signing mocks, production embed verification and both architecture
packages PASS. The first targeted test attempt failed because the old fake DOM
omitted the new display nodes; the fixture was updated and full tests pass.
The signing-plan command requires an absolute source path; its final read-only
verification passed. New local-test artifacts are `.build/mac-warm-graphite-v1`;
[hashes and evidence](../../../docs/mac-setup-verification.md#warm-graphite-connection-design--2026-11-02-moscow).
No live visual smoke, installation/service restart, trust/client/profile edits,
workbook action, signing/publication or commit was performed. The installed
service still serves its previous assets until separately updated/restarted.
The bundled Excel identification PNG was mechanically converted from the local
installed Excel app icon; this adds no public distribution license claim.

## Black design and two synchronized connection surfaces: prototype — 2026-11-02 Moscow

**Latest design feedback and revision:** the owner accepted the structure, but
asked for a more elegant, human and technological feel. The current review
fragment is `excel-mcp-quiet-connect.html` in the same thread visualization root;
the previous version remains available for reference. The revision keeps both
windows and the four steps, uses warm graphite, a light primary action, restrained
jade confirmation, simpler language and fine animated connection lines. One demo
state still drives both surfaces; green success appears only at the final demo
phase, and motion settles after connection. Configuration and actual client
connection remain separate in the details. Static/syntax checks and offline DOM
verification of shared phases, retry, controls and host-state echo pass. This is
a design revision for review, not approved production logic. No browser rendering
or live connection is claimed, and no application or Mac settings were changed.
Further owner feedback retained this structure and requested two brightness
increases, warmer yellow accents and an Excel icon. The same review fragment now
uses warm graphite, champagne controls/light and the installed Excel application
icon at both Excel connection endpoints. That icon is a local preview asset
converted from `Microsoft Excel.app/Contents/Resources/Excel_macOS.icns`; it has
not been added to a distributable package. Existing Excel MCP branding is
preserved. Demo logic is byte-identical; embedded PNGs and text contrast checked.

The owner requested an effective black design with animated connection, clarified
that it covers BOTH the native setup wizard and Excel taskpane, and emphasized
that they are two ends of one connection and must be synchronized. A contained
interactive design prototype is prepared at the thread visualization path
`excel-mcp-noir-connect.html` (thread root ending
`01a084d9-2a43-72b3-9516-8b155c3b8376`). It presents both windows together in black
graphite with the existing selected icon and light green connection accents.
One local demo state drives request, Excel acknowledgement, connected, failure
and retry on both surfaces. Reduced-motion handling and narrow-width reflow are
included. Current production code, live installation, manifests, service, keys,
profiles and workbooks are unchanged by this design work.

The fragment has no network calls and uses embedded public icon bytes. Syntax,
HTML/resource checks and offline DOM simulation of both state views, retry and
host-state persistence echo PASS. A browser inspection of the local file was
blocked by its protocol policy; no alternate browser surface, HTTP proxy/server
workaround or policy bypass was attempted. Therefore pixel/layout rendering is
not claimed as browser-verified. The inline preview is the review surface.

Production implementation must follow an agreed visual design and use one real
authenticated workbook/relay fact for success on both surfaces. A demo timer
must never become proof of live readiness. Preserve the four-stage wizard,
separate native trust consent, exact approved permission actions, truthful
client-vs-workbook status, no-copy pairing, hidden manual/technical controls,
ownership checks and existing no-replay/recovery semantics. No new checkbox is
closed or live gate claimed; design approval precedes a concrete implementation
block under the owner's AGENTS rule. The pre-existing release gates are unchanged.

## Approved Excel MCP Add-in branding package complete — 2026-11-02 Moscow

Task **15.1 complete; 65/70 overall**, original five gates unchanged. The owner
approved Excel MCP name and the selected light app icon. Generic/managed
manifests, panel title/heading and local 32/64 PNGs are updated. Internal IDs,
credential/storage keys, endpoint and provider attribution remain unchanged.
The canonical parser recognizes the exact old and new generated formats with
unchanged private stamp/native identity requirements. Legacy status/no-op does
not rewrite files; the existing explicit refresh path emits new branding with
the same Add-in ID. Unknown/hybrid/foreign-icon/unowned/edited/replaced cases
remain refused. No new automatic migration or invitation issuance was added.

Default/prod-race manifest checks, short fuzz, vet, 541 Add-in tests, lint/
typecheck/build, PNG embed checks, 17 package mocks and two reproducible Mac
builds PASS. Initial asset-test failure and review timeout are retained in
[evidence and current archives](../../../docs/mac-setup-verification.md#excel-mcp-add-in-name-and-icon--2026-11-02-moscow).
The new packaged CLI's read-only status accepts the real old manifest and
verifies the already connected book; all 15 protected files remain unchanged.

The new package has NOT replaced the installed origin-fix app or its relay.
The existing generation-12 book/profile remains healthy and its visible old
branding is expected until a controlled app/own-service update and explicit
owned-manifest refresh; restart Excel only after saving user work. Do not
overwrite XML manually, reset pairing/trust/client settings or remove legacy
g1 XML. No live icon/name render is claimed yet. Keep the connected empty test
book open and do not expand to the original live gates without authorisation.

## Approved own-service restart and successful Excel pairing — 2026-11-02 Moscow

The owner explicitly approved restarting only the existing Excel MCP service
through the implemented checked/journalled boundary and rechecking empty Книга1.
The ignored one-shot driver `.cache/mac-approved-relay-restart-20261102/main.go`
first completed read-only `ObserveLaunchAgent` and private-journal preflight.
The actual dispatch used only `RestartJournalledLaunchAgent`, with two fresh
effect IDs and an exclusive synced dispatch receipt preventing blind repeat.
Exact owned plist and owner-authenticated TLS/PID were verified by production
code. The stop and start both committed: old PID 45971, new PID 56113, new
service ready. No force kill, arbitrary launchctl target or replay was used.

After restart a CA-verified public asset read confirms **taskpane-BNwCd9VQ.js**
with the corrected cors/no-referrer policy. All **15** captured protected files
retained bytes, identities and modes immediately after restart, including
certificates/keys, owner/recovery state, configs, manifest and private pair.

The old invitation expired while waiting for approval. Confirmed the only
Excel window was the agreed empty Книга1, quit and discarded it without saving,
then used the existing wizard's explicit repeat-connection action while Excel
was fully closed. The invitation was renewed to 15:11:48 UTC and generation
advanced to 12. Opened Excel via the wizard, created a new blank Книга1 and
opened the second/current managed developer tile via Home > Add-ins.
The pane now reports that its key is verified/saved and **«Книга подключена»**.
The durable ledger confirms **one credential, one session binding, consumed
invitation and committed enrollment publication**. Installed owner-authenticated
status returns TLS/trust/relay/workbook verified, with workbook evidence
`authenticated-workbook`; native wizard now displays **«Готово / Excel подключён»**.

The final preservation comparison has ten of fifteen files entirely unchanged;
the other five are the expected runtime/installation generation, owned manifest,
enrollment registry and enrollment publication receipt updates from explicit
renewal/enrollment. An initial comparison omitted the publication receipt and
flagged it; inspection confirmed the expected committed receipt, with no owner,
TLS, recovery or client-config changes. No workbook cell content/formula/format
was read or changed, no workbook was saved, and no diagnostic preference was
enabled. The new empty Книга1 is left open with its connected pane; the wizard
is left on its compact Ready screen, details collapsed.

This verifies the new package's first pairing on this existing developer Mac,
not clean-user gate 9.2 or the multi-client/two-book/login/repair acceptance
gates. Both selected Codex/Antigravity configs are configured but their actual
connections remain unobserved; clients were not restarted. Software progress
remains **64/69**, with the same original five gates open.

Open UX follow-up, not an approved implementation: application replacement does
not reload an already running relay, and the GUI has no direct normal-path
service-update action. A simple, safe update/restart path would need separate
design/owner agreement. Current duplicate legacy/current **Excel Live MCP**
tiles and the wizard's **Excel MCP** wording also remain unchanged.

## Owner installed current package; old relay still serves old assets — 2026-11-02 Moscow

Fresh hashes confirm both installed arm64 executables match
`.build/mac-bootstrap-origin-v1`. Protected installation generation is 11.
Actual user-launchd observation and installed owner-authenticated status confirm
the existing relay is running, TLS and native SSL are verified, both selected
client configurations are configured, and there is no connected workbook.
An ordinary restricted launchctl/status invocation falsely lacked access;
the permitted read-only invocation established the actual healthy state.
Do not reset installation based on the restricted result.

The owner's «Открыть Excel» action opened Excel with a single **Книга1**; its
AX content reports one empty sheet and no Add-in pane. The button only opens
Excel; Home > Add-ins activation remains necessary. Opened the second current
managed developer tile in this empty book via keyboard, without changing cells.
It still reports invitation denial. At the matching-ledger check the current
manifest invitation was pending, domain-bound digest matched and 278 seconds
remained. No real workbook content was read or changed.

Decisive additional evidence: a CA-verified Go HTTPS GET of public taskpane and
its referenced local JS shows the running relay still serves
**taskpane-ycKO4mka.js**, with the old bootstrap policy. The new archive embeds
**taskpane-BNwCd9VQ.js**. Thus replacing the app has not yet reloaded the process;
do not describe this as failure of the new cors-mode fix. The ignored helper
`.cache/mac-bootstrap-origin-inspect/main.go` reads only runtime/public CA and
public assets, refuses redirects and retains full TLS verification. Python's
older OpenSSL refused the CA's name-constraint type; no TLS bypass was used,
and Go verified the same endpoint successfully.

A separate owner question requests authorization to use the existing
`RestartJournalledLaunchAgent` boundary for exactly this authenticated service,
then recheck the empty book. No restart or code change has been performed yet.
Do not force-kill arbitrary PIDs or manually rewrite journal/keys/trust/configs.
The previously temporary diagnostic preference remains restored; no new
diagnostic setting was enabled in this investigation.

## Approved WebKit bootstrap correction and packages complete — 2026-11-02 Moscow

The owner explicitly approved correction, regression checks and packaging after
the investigation below. Task **14.1 is complete; 64/69 overall**, with the same
five original live/public gates open. Both BootstrapClient POSTs now use cors
mode with unchanged no-referrer/no-store/omit, redirect refusal, numeric HTTPS
origin and all server authority/Origin guards. Existing request-contract tests
now require the compatible policy for both enrollment and credential status.
All 540 Add-in tests, lint/typecheck, production enrollment HTTP race ×3,
17 packaging/workspace/signing mocks and production embedded-asset checks PASS.
Two independent arm64/amd64 builds match manifests, files, UUIDs and ZIP bytes.
Only the Go executable with embedded assets differs from the prior v2 package.
[Current packages and evidence](../../../docs/mac-setup-verification.md#excel-webkit-bootstrap-origin-correction--2026-11-02-moscow).

At this software-delivery checkpoint the corrected app had NOT replaced `/Applications/Excel MCP.app`; its relay had
NOT been restarted. It still serves old embedded assets until a controlled
update/restart. Do not claim successful enrollment of the new package from the
earlier invalid-body policy probes. The next live step is a controlled installed
bundle update and own-service restart followed by the current managed tile in
a new disposable book. The setup/repair boundary must determine the permitted
service restart; do not kill arbitrary PIDs, reset installation state, change
certificates, erase the profile, remove legacy XML or reopen the user's books.
The diagnostic preference is restored absent, Excel is closed, and all test
books were discarded without saving. No new key/session was enrolled.

## Excel activation: confirmed WebKit Origin rejection — 2026-11-02 Moscow

The owner unlocked the Mac, then saved and fully quit Excel. The installed
final v2 app was used to renew the invitation while Excel was closed. A fresh
unsaved empty **Книга1** and the second/current managed developer tile still
reported invitation denial after a complete Excel restart. Its Security Details
showed current manifest version **0.1.0.5**; stale-version caching is not a
confirmed explanation. Further renewal for diagnostics also failed normally.
The on-disk invitation matched the pending registry entry using the domain-bound
enrollment digest and was unexpired during the earlier failure; zero credential
identities/session bindings were created. Do not use plain SHA-256 of the token
when comparing it with this registry's installation/origin-bound digest.

With separate explicit owner approval, `OfficeWebAddinDeveloperExtras` was
temporarily enabled only for Excel. Web Inspector captured a real managed
`POST /v1/bootstrap/enroll`: **403 Forbidden, Origin: null**, with
`Sec-Fetch-Mode: same-origin` and `Sec-Fetch-Site: same-origin`. This is the
combination of BootstrapClient's `mode: same-origin` and `referrerPolicy:
no-referrer`, which conflicts with the server's required exact configured
Origin. The frontend maps this 403 to its generic expired/used/cancelled
invitation message. The same defect affects bootstrap credential-status POSTs.

Safe console probes in the actual Excel WebKit used only the invalid body `{}`,
no invitation/credential/Authorization and no workbook API. Results:

- current same-origin/no-referrer: 403 `ORIGIN_DENIED`;
- same-origin/strict-origin with `referrer: ""`: also 403 `ORIGIN_DENIED`;
- same-origin/strict-origin without an empty referrer: 400 `INVALID_REQUEST`;
- same-origin/same-origin-referrer-policy: 400 `INVALID_REQUEST`;
- cors/no-referrer, with and without an empty referrer: 400 `INVALID_REQUEST`.

The 400 is expected for `{}` and proves passing the Origin gate without
redeeming anything. The separate in-app browser did not reproduce WebKit's
current-policy rejection, so that fixture alone is insufficient acceptance.
Ordinary RelayClient requests already use fetch's default cors mode; do not
broaden the proposed fix to scoped cursors solely because they use no-referrer.
The intended narrow correction is bootstrap fetch mode cors while retaining
the exact local page origin, no-referrer/no-store/omit, redirect refusal and all
server origin/authority checks. At this investigation checkpoint the correction
was not yet approved or implemented. The subsequent separate approval and
completed software block are recorded above; live recheck remains pending.

Cleanup is complete: Excel and the inspector were closed, the known empty test
book discarded without saving, and the originally absent diagnostic preference
was restored and verified absent. Temporary loopback probe contained no keys
and had a three-minute bound; its agent-created browser tab was closed. Final
registry read still showed **zero credentials and zero session bindings**.
Existing valid installation, Keychain, service, clients and legacy XML were not
reset, removed or overwritten. Invitation renewal changed only the existing
explicit repeat-connection workflow's owned invitation/manifest state.

The earlier investigation below is historical and superseded by these findings.

## Earlier Excel activation investigation — 2026-11-02 Moscow

Owner updated to the final v2 app (installed launcher hash matches) and reports
that opening Excel / refreshing connection does not show anything. Fresh state
is generation 7, all recorded effects committed; fixed installed status exits 0
with TLS, system SSL and relay verified, manifest configured, NO_WORKBOOK.
Two manifest XMLs are present: the current owned installation manifest has a
bootstrap fragment; legacy `excel-live-mcp-g1.xml` has no bootstrap fragment.
Both advertise **Excel Live MCP**, while the wizard says **Excel MCP**. Neither
manifest was changed/removed. This naming mismatch/duplicate is an observed UX
issue, not yet an approved code fix.

Excel currently reports build 16.114.1027.1000 in its own Office Add-ins dialog.
The owner had a populated working book open; do not connect it or inspect its
contents without choosing that target. A new unsaved empty **Книга1** was created
solely for setup diagnosis; no cell values/formulas/formats were changed and
no book was saved or closed. Home > Add-ins shows two identically named developer
tiles. Their AX button elements are disabled, but focusable; clicks did not
produce a task pane. Other Add-ins opens the gallery, whose My Add-ins contains
only the unrelated store add-in; no unrelated add-in was opened or installed.
Do not infer a product rejection/crash from AX disabled labels or failed automation.

The last attempted keyboard navigation failed as the Mac became locked. CUA
explicitly reports locked and cannot unlock automatically. A manual-unlock
question is pending; do not perform more UI until the owner replies. CUA binding
`excelSetupCheck` exists but must be refreshed after unlock; its window/indices
are stale. Before compaction, focus was in the Add-ins popover of Книга1 after
Tab moved from search to the first section/header and unrelated store tile;
no unrelated tile was activated. Re-inspect and use only the empty test book.

Bootstrap authority has zero credentials and zero session bindings. The current
pending invitation is expired (two older invitations cancelled). No invitation
was issued/redeemed/refreshed by this investigation. A fresh explicit renewal
will be needed before testing the current tile. Service, trust, profiles, XML,
workbook contents and original working book remain untouched. Do not reset the
valid installation or use/remove the legacy manifest without authorization.
The normal activation step requires the user to select the add-in; opening
Excel or issuing an invitation does not itself show its pane. Official route:
https://learn.microsoft.com/en-us/office/dev/add-ins/testing/sideload-an-office-add-in-on-mac

Quota was read as 28% five-hour used / 61% weekly used; no reset credit consumed.
The ordinary 5% stop rule remains for subsequent work.

## Approved SSL and read-only EINTR corrections complete — 2026-11-02 Moscow

Task 13.3 is complete after separate explicit owner approval. Current progress
is 63/68, with the same five live/public gates open. Root cause was confirmed:
4/3000 strict manifest reads refused ErrUnsafePath while independent raw traces
reported 20 file-openat + 11 parent-openat EINTR errors / 30000 reads. This is an
interrupted read-only open, not changed permissions/content. The earlier claim
that the manifest refusal did not reproduce is superseded by this evidence.

The read-only opener now allows at most eight attempts on EINTR, keeps the
same parent/name and fixed read-only/no-follow/close-on-exec flags, and retries
no write/remove/close/publication. All prior ownership/mode/inode/hash/metadata
checks and other errno refusals remain. Twenty deterministic flags/errno vectors,
existing client/manifest guards, affected default/production-race/vet and
Windows/Linux compile PASS. After the fix, 3000/3000 strict manifest reads pass
while raw syscalls still observe EINTR (48 file + 18 parent / 30000).

The final packaged CLI passes 20/20 full five-client GUI status requests:
SSL and relay verified, manifest configured, workbook waiting. Native decoding
and presentation select Excel activation without false completion. All 26
checked protected/owned files are unchanged. Independent final builds match
complete manifests, seven bundle files, UUIDs and ZIP bytes for both Mac
architectures. [Final archive and evidence](../../../docs/mac-setup-verification.md#interrupted-read-open-correction--2026-11-02-moscow).

The installed app has not been replaced. No service, manifest, client config,
trust, invitation, key or book changed. The owner can update the application
without resetting the valid generation-five installation; an expired invitation
still needs the explicit «Подробности → Обновить подключение Excel» action.
The old generation-one backup remains inactive. Stop after these approved fixes;
this is no authority to continue other live/public gates or use reset credits.

## Approved status SSL observer fix completed — 2026-11-02 Moscow

Tasks 13.1–13.2 are complete; 62/67 overall, with original live/public gates open.
The default Mac status path now uses a read-only native observer with exact
snapshot/CA/helper/policy binding, fresh before/after checks and no trust write,
replay or receipt adoption. Seventeen scenarios, default and production-race
selected diagnostics/CLI, vet, native presentation and Windows compile PASS.
Two independent arm64/amd64 packages are byte-reproducible and include the quiet
Details row. [Current artifacts and source-order checks](../../../docs/mac-setup-verification.md#default-native-ssl-status-observation--2026-11-02-moscow).

The owner's current generation-five install is valid: read-only fixed status
returns SSL/relay verified, manifest and two selected configs configured, workbook
waiting. All 26 checked state/owned files retain bytes, identities and modes.
The later intermittent manifest refusal is traced to EINTR as recorded above;
its separately approved fix is complete as recorded above; no file guard was relaxed. Do not reset this installation or restore its earlier
generation-one backup. No installed app, service, certificate, client setting,
invitation, key or book was changed. The owner must update the installed app to
use the corrected GUI status path. Renewing an expired invitation is still an
explicit action through «Подробности → Обновить подключение Excel».

The owner's 5% stop was lifted only for this fix; reset credits were unused.
This completes that scope; it is not authority to continue unrelated open gates.

## Owner-requested reversible reset — 2026-11-02 Moscow

After the owner asked to start setup again, fresh observation confirmed only
the original generation-one preparation and a single uncommitted trust intent:
no service, manifest, client or other journal effects and no owned resources.
No Excel MCP process was running. Both existing setup locks were acquired and
the exact CA fingerprint/unchanged private inventory were checked before the
state directory was atomically moved to a private adjacent backup. All 13
files retain their bytes and inode identities; no secrets were printed.
The ignored local receipt is
`.cache/mac-user-reset-20261101T212322Z-af311e6a99b74733b2ec989e47de56d8.json`.
It records the backup path; do not ship that backup, its CA key, pairing or
recovery keys. Keychain/trust, services, WEF, client configs and books are
unchanged. The old CA remains trusted and unused; no ownership receipt was
invented and no old trust action replayed.

The installed launcher matches the final v2 build. Opening it read-only shows
stage 1 with all four installed clients available and «Начать настройку».
The runtime state directory remains absent after that check. The app is left
open for the owner; no setup was applied. This is a fresh wizard start, not the
clean-user acceptance gate 9.2 (the old CA and protected backup still exist).
The partial-installation descriptions below are historical; they do not mean
that its runtime directory is still active. Never merge or restore the backup
over a new installation without a separately agreed plan.

## Approved restart-fixture date correction — 2026-11-01

Expanded verification of the new native UI found both trust-ID cases in
`TestJournalledServiceRestartPreflightsTrustAndDirectoryIDsBeforeStop` failing
before the tested service boundary. The old helper combined a current-time
service journal with `testTrustEffect()` validity fixed around October 1;
on November 1 the dummy certificate is expired. A focused run reproduces it.
The owner explicitly approved the test-only fix: derive that dummy target's
validity from the journal time, retaining the same consent/scope/ID checks.
Only `internal/setup/service_stop_test.go` changes; no production or host state.
Default 20 repeats, affected production race three repeats, final expanded
production selection and production vet PASS. Earlier failed/timeout attempts remain
recorded in the verification report. This is not a new implementation task or
permission to change production trust/restart behavior.

## Native SSL receipt failure: policy-name metadata — 2026-11-01

The owner's actual install advanced from SSL consent to generic repair status.
Read-only inspection found one trust effect in `setup/journal.json`, phase
`intent` (20:03:49 UTC), with no committed after receipt. Host-authorized ordinary
state open/load succeeds; `setup status` correctly returns `reconcile-effects`.
The first diagnostic attempt inside the restricted executor returned
`private-state-conflict` because opening an existing O_RDWR lock was denied;
that environmental result is not evidence of damaged installation files.

Existing native Observe confirms the exact managed certificate is installed,
has one user-domain SSL trust rule for 127.0.0.1, and system SSL evaluation
succeeds. Foreign-domain record, application/key-usage/allowed-error bindings
are absent; two observations have stable proof. However `other_constraints`
is true. Target-only Security.framework inspection identifies the sole extra
dictionary key: `kSecTrustSettingsPolicyName = sslServer`. The policy has the
SSL OID `1.2.840.113635.100.1.3`; its property dictionary contains only
`SecPolicyOid`. No unrelated trust entries were exported or changed.

Root cause: Swift `projectTrustRule` does not recognize that returned policy-name
metadata key, so `exactSSL` rejects the successful write. The helper returns an
unknown outcome and the Go trust journal intentionally remains uncommitted;
the workflow stops before service/manifest/client phases. Pure observation
reconciliation cannot promote a lost after receipt to owned committed trust.

Approved in the linear-flow proposal and implemented in task 12.2: recognize
only the exact supported native `sslServer` metadata shape alongside the
already verified SSL policy/hostname/result. Unknown keys, values, types,
client/foreign policies and extra constraints remain rejected. Native
regressions and a read-only observation of the exact live dictionary PASS.
No Keychain write or production ownership/reconciliation change was made.
Current partial installation continuation still requires a separately reviewed
recovery plan; do not replay SSL writes or manufacture an after receipt.
[Current software evidence](../../../docs/mac-setup-verification.md#linear-user-flow-and-native-ssl-metadata--2026-11-01).

## Read-only installer observation and diagnostic visibility — 2026-11-01

Owner asked whether the agent can read logs because the current behavior is
unclear. At 20:01 UTC (23:01 Moscow), native AX observation of the installed
master shows the separate SSL consent preview: private state and HTTPS keys
complete, trust/service/relay/manifest/client configuration still pending. The
`Не менять доверие параллельно` acknowledgement is off, so SSL approval is
disabled. No action was clicked and no new setup command was started.
Read-only bounded parsing confirms committed initial-publication and TLS
receipts. This is an expected consent wait, not evidence of a hung operation.

There is no ordinary persisted installer error log: the bridge consumes typed
stdout frames and deliberately discards bounded raw stderr; the service plist
routes stdout/stderr to `/dev/null`. Existing durable receipts record effects,
not a complete human-readable event history. No missing log can be used to
claim an earlier error did not occur.

Subsequently approved and implemented in tasks 12.3–12.5: four normal user
stages, explicit start, separate accent Allow/Decline and abort, stopped wait
spinner, concise status/next action and Details. The 128-event per-run ring,
native OSLog and user-requested JSON export contain only typed events/codes;
raw stderr, tokens, keys, invitations, configs and workbook data stay excluded.
Fixture, native-window and package checks are documented in the current report.
This closes the software proposal, not recovery of the existing trust intent
or the original live/public acceptance gates.

## Approved desktop discovery, layout and clarified icon — 2026-11-01

The owner answered «Давай пока возьмем 3 иконку и собирай» to the proposed four
fixes, then clarified the actual icon with an image: the ivory/green sheet and
connection, **Лист и мост**, `02-sheet-bridge.png`. The explicit image is the
selection authority. The final build includes that light icon and all four
fixes, not the superseded dark-icon intermediates.

**11.1–11.6 complete; 54/59 overall**, original five gates 8.6/9.2–9.5 unchanged.
Exact alias identities, bounded metadata, native Claude installer link and
unchanged profile/permission guards are regression-tested. Actual read-only
discovery finds all four installed clients without issues. Final Swift setup /
32-choice / geometry / scroll / natural-row checks and operation routes pass.
The actual final first window was observed without setup apply; final native
payloads match the observed layout payloads. Two independent light-icon builds
match all manifests/files/ZIP bytes. Source-order failures, results and archives:
[verification](../../../docs/mac-setup-verification.md#desktop-discovery-layout-and-selected-icon--2026-11-01).

No installed app, real client settings, trust, service, WEF or workbook was
changed; no signing, upload, publication or commit. Native plist formats other
than supported XML for the new aliases require review. No actual client MCP
connections or integrated 9.x acceptance is claimed. The separately recorded
legacy standalone CLI UUID issue remains unapproved and unchanged.

## Initial user-test diagnosis before approval — 2026-11-01

Read-only investigation of the owner's screenshot confirms additional real-host
discovery gaps after the completed 10.5 first-window smoke. At this initial
checkpoint no implementation change was yet approved or applied; counts were
48/53. The approved implementation and final status are recorded above.

- **Layout:** the screenshot shows the main heading substantially below the
  sidebar's first step and a clipped focus outline on the Claude Desktop
  checkbox. Current Swift layout puts a leading-aligned stack directly in the
  clip view without a padded document container. Existing fixture bounds check
  label widths only; it does not prove initial top alignment or focus clearance.
  Proposed correction: consistent top alignment and content/focus padding,
  aligned status rows, and resize/scroll/focus geometry checks.
- **ChatGPT / Codex:** `/Applications/ChatGPT.app` has bundle identifier
  `com.openai.codex`, version `26.1021.31345`; `/Applications/Codex.app` is absent.
  Discovery currently checks only the latter name and its user-Applications
  counterpart. Official OpenAI documentation confirms ChatGPT Desktop / Codex
  CLI / IDE share the Codex MCP configuration. Proposed correction: discover
  known ChatGPT/Codex bundles with identity validation, display a clear
  `ChatGPT / Codex` label, and retain one existing Codex profile/connection.
- **Gemini Desktop / Antigravity:** `/Applications/Gemini.app` has bundle
  identifier `com.google.GeminiMacOS`, version `1.135.1.1291`. Native CUA
  observation confirms an Antigravity surface inside this exact app; no message
  was sent or setting changed. The current detector checks only Antigravity.app
  and Antigravity IDE.app names. The supported global Antigravity MCP path
  exists on this host. Proposed correction: recognize the known Gemini Desktop
  bundle as an Antigravity host, validate the matching profile, display
  `Gemini Desktop / Antigravity`, and keep Gemini CLI as a distinct target.
- **Claude Code:** the only observed CLI candidate is `.local/bin/claude`, a
  normal final symlink to the owner's executable `.local/share/claude/versions/2.1.261`.
  Its target and parent directories have the expected ownership and no
  group/world writes. The current `discoverExecutable` rejects every symlink,
  so this presence check returns `unsafe-location`. Proposed correction:
  narrowly validate the native installer link/target and recheck its identity,
  without executing Claude or accepting config/directory symlink redirects.

After owner approval: update the affected OpenSpec planning scope, implement
these four blocks with regressions for real bundle aliases/native CLI links and
layout, build a new local-test package, and perform first-window/read-only
discovery checks. Real client configuration, trust, service, WEF and workbooks
stay outside this proposed code/packaging block.

Sources: [OpenAI MCP configuration](https://learn.chatgpt.com/docs/extend/mcp?surface=cli),
[Antigravity MCP](https://antigravity.google/docs/mcp), installed public bundle
metadata, bounded filesystem metadata, native Gemini/Antigravity UI and the
owner's supplied screenshot. No client config contents are reproduced here.

## Approved Applications policy and Google clients — 2026-11-01

Owner answered «давай» to the explicit package-preflight fix and Gemini CLI /
Antigravity extension, with OpenSpec reconciliation first. Proposal, client/Mac
specs, design and task section 10 now describe five clients. Tasks **10.1–10.5
complete; 48/53 overall**. Final software checks and actual first-window
observation have passed. This is not integrated live acceptance. Existing 8.6
and 9.2–9.5 remain open.

The exact root:admin `/Applications` `0775` layout is accepted without chmod or
loosening bundle/private path checks. Google adapters preserve owned-entry
boundaries, JSON comments and foreign settings; refuse malformed JSON/trailing
commas and duplicate keys; recheck policies/profiles; use existing backups,
ownership/journals, repair/uninstall and separate informational labels. Gemini
means CLI, not the web/desktop app or an Antigravity model selector. Legacy and
current Antigravity profiles require a clear or explicitly confirmed choice.

All 32 preview/add-client/initial-setup/native GUI choices and five-client native
publication/removal/missing-entry repair have passing checkpoints. Final
transport/CLI/host/MCP production and race suites, 540 Add-in tests, 16 packaging
mocks, native metadata fixtures and reproducible final local archives PASS.
Broad setup production/race PASS (613.890 s); the separate final-source integration
repeats after the grammar correction PASS: default 99.783 s and production/race
263.723 s. All processes finished. Source-order failures and final
archive paths/hashes are in
[verification](../../../docs/mac-setup-verification.md#approved-applications-policy-and-google-clients--2026-11-01).

After the owner manually unlocked the Mac and answered «готово», CUA opened the
exact final arm64 bundle. Actual AX/screenshot evidence shows all five clients
and the expected move-to-Applications guard for the build-directory launch,
with configuration controls disabled. The test process was ended using normal
Quit, and read-only inspection confirmed the pre-existing installed app remained.
No bypass or automatic install was used. No installed app, real client config,
Keychain trust, service, WEF or workbook was changed;
no signing, upload, publication or commit. The legacy standalone CLI crossbuild
UUID issue 8.5-BUG2 remains separately unapproved and unchanged.

## Approved 8.5-BUG1 packaging correction — 2026-11-01

Owner approved fixing the reported `DYLD: missing LC_UUID load command` launch
crash, package verification, fresh archives and first-window-only smoke. Mac
packaging no longer suppresses Swift UUIDs or clears the Go build ID. All three
payloads on both architectures require one valid nonzero UUID; matching checksums
do not bypass this requirement in the shared read-only/signing-source verifier.
16 workspace/package/signing tests PASS after their expected pre-fix failures;
two independent package builds produce identical complete manifests, payloads
and ZIP bytes. Actual native arm64 first-window launch PASS with the expected
move-to-Applications guard; the test instance was closed without applying setup.
New archive paths/hashes, native child checks and limits are recorded in
[verification](../../../docs/mac-setup-verification.md#approved-85-bug1-build-uuid-correction--2026-11-01).

**43/48 remains unchanged; 8.6 and 9.2–9.5 remain open.** No installed app,
Keychain trust, service, WEF, client configuration or workbook was changed; no
Developer ID signing, Apple upload, publication or commit was performed.

Separate **8.5-BUG2**, pending owner approval: `scripts/workspace.mjs` legacy
`crossbuild` still passes `-ldflags=-buildid=` and can emit standalone Mac CLI
artifacts without UUID. It is outside the corrected direct Mac package build
and was not changed silently. Do not use the old standalone artifacts to infer
macOS 26 launch compatibility.

## Approved 9.1 fixture corrections — 2026-10-08

Owner answered «исправляй» to the explicit proposal to fix both test scenarios.
**9.1-BUG1/BUG2 approved, fixed and verified**. Only two
test files changed: a fresh post-restart TLS client plus exact atomic publication
hook count; selection-family ephemeral endpoint plus exact injected checkpoint/
error checks and stronger occupied-port classification. Production auth,
transport, endpoint, CA and trust guards are unchanged; no real host settings,
books, signing or publication effects.

Full default/production vet, gofmt and whitespace PASS. Failed-binding default,
production and production/race each PASS ×100 (37.022/58.205/42.554 s).
Full default/production host PASS (38.278/36.029 s). Add-in lint/typecheck/default
build and 540/540 tests, 14 packaging/signing mock tests, three-platform crossbuild,
both strict OpenSpec validations and documentation link checks PASS.
Five affected production selection groups PASS ×3 (459.879 s), including exact
continuation, actual process exits, late changes and occupied-port refusal.
Full internal production race host PASS (30.944 s). Concurrent full default and
production suites PASS, both exit 0: setup **2286.763/2286.729 s**, CLI
**53.676/53.957 s**, all other packages PASS/no-test as reported. No exclusions,
fixture retries or source edits during those runs. Full internal production
race PASS, exit 0: setup **4391.618 s**, host **30.944 s**, CLI **50.143 s**,
all other internal packages PASS; no race detector findings or exclusions.
All test/build processes started for this checkpoint have finished.
**43/48 complete; 9.1 closed**, five remain: 8.6 and 9.2–9.5. The earlier
failures and then-pending approvals below are historical source-order evidence,
not the current approval status. See [verification](../../../docs/mac-setup-verification.md#approved-91-fixture-corrections--2026-10-08).

No clean-user/real Excel/client/lifecycle/repair-uninstall acceptance is inferred
from these automatic tests. Actual signing credentials and an agreed isolated
host environment remain unavailable here. No commit or release was made; the
5% rule for both usage windows remains active, and no reset credit was used.

## Automatic acceptance and documentation — 2026-10-08

Owner request: «сделай все что ты можешь сам». Documentation **9.6 complete**:
current install/add-client/status/re-pair/resource-repair/uninstall user guide,
separate Mac compatibility/release report and updated README/historical MVP
report. **42/48 complete, six remaining**: 8.6, 9.1–9.5. Existing signing pipeline
is implemented/mock-tested; it is not newly missing code, but actual credentialed
signature/notarization/stapling/assessment acceptance still blocks 8.6.

Full default/production Go finished **FAIL** (setup 2176.949/2162.790 s).
Full internal production race also finished **FAIL**, exit 1: host BUG1
29.111 s; setup **PASS 4337.202 s**, all other internal packages PASS,
no race detector finding reported. All test/build processes for this
checkpoint have finished; no failed attempt is relabelled by a green subset.
Add-in lint/typecheck/default build and 540/540 tests, default/production vet,
14 workspace/package/signing mock tests, three-platform crossbuild, two native
bundles and read-only signing plan PASS. No host trust/client/service/book writes,
signing, upload or publication. First sandbox Add-in attempt failed on loopback
EPERM; it is preserved separately, not hidden by the successful permitted repeat.

New **9.1-BUG1** requires separate approval: after restarting the fixture server,
`TestScopedTransportFailedBindingNeverAcknowledgesResumeCredential` sometimes
observes zero sessions and fails its expected-one-disconnected assertion. Default
and race full host runs failed; 30 isolated repeats and production host passed.
The reused client can suffer a pre-dispatch restart/old-connection failure, but
the test accepts arbitrary HTTP errors without proving the failure hook ran.
Proposed fix is test-only fresh connection + explicit injected-publication
hook evidence, retaining every no-ack/no-live-authority check. Approval requested;
**no logic fix applied**. See [source-order verification](../../../docs/mac-setup-verification.md#integrated-automatic-acceptance--2026-10-08).

New **9.1-BUG2** also requires separate approval: expired-anchor selection
continuation/crash/late-native fixtures share preferred endpoint 3000 across
concurrent suites, release it during preparation and later require the same
endpoint. They sometimes receive legitimate endpoint-repair refusal before
the intended hook, then incorrectly inspect a missing checkpoint receipt.
The proposal is the existing ephemeral-fixture option plus explicit hook-hit
checks, keeping actual occupied-port refusals and all production guards.
Approval requested; no logic patch. Exact failed subcases and diagnostic
three-repeat production **PASS (273.710 s)** and complete production race setup
**PASS (4337.202 s)** without a source change are recorded in verification;
these passes do not resolve the earlier default/production failures. These are issues
inside existing 9.1, not new OpenSpec task boxes or changes to completed R1–R5 IDs.

No clean Mac user/VM or actual signing credentials/authorization is available
within this checkpoint. Those host/public gates remain open; diagnostic CA
permissions from prior work are not generalized. The 5% remaining usage rule
for both five-hour and weekly windows stays active; reset credit is not used.

## Approved GUI 8.3-8.4 checkpoint — 2026-10-08

Owner approval: «делай 8.3 и 8.4». Both software tasks are complete;
**41/48 complete, seven remaining** (8.6, 9.1–9.6). Go remains the only setup
writer. GUI adds opt-in receipt progress, expiry without diagnostic renewal,
explicit re-pair/save/Home → Add-ins, independently sourced status, rerun and
add-client, fresh individual resource plans, separate SSL/CA/service decisions,
default recovery retention and a distinct three-acknowledgement erase screen.
It preserves partial/recorded-erasure outcomes without replay or readiness claims.

Final exact Go-writer/native operation suite: **41 envelopes, all 29 resource
types, 19 unshown AppKit/owned-child flows ×3 PASS**. Existing 14-envelope UI
suite ×3, wire/bridge/presentation, affected production/race, both production
Swift architectures, four Go builds, vet/packaging/OpenSpec checks PASS.
Source-order records retain the initial Swift type-check failure and the race
regexp that accidentally selected no setup tests, plus corrected executions.
See [verification](../../../docs/mac-setup-verification.md#approved-gui-83-84-checkpoint--2026-10-08)
and [coverage](../../../docs/mac-setup-gui-coverage.md#approved-83-84-software-checkpoint--2026-10-08).

No real Keychain/service/WEF/client/workbook writes, signing, publication,
commit or archive. Software Tab-cycle/accessible labels/help/default-button
checks are not real keyboard/VoiceOver acceptance. Full 9.1 and host-dependent
9.2–9.5 remain open. GUI status opts into Go's bounded protected-runtime stdio
initialize/tools-list probe; it calls no tools and is separate from actual
client connections. CLI without the explicit boolean still runs no command.
No new issue or consent request is required inside the completed block. Any
new logic/bug or next implementation block still needs owner agreement under
AGENTS.md; the current request does not authorize 8.6 or 9.x.

## Approved GUI design and 8.2 checkpoint — 2026-10-07

The owner approved the native GUI after choosing «Список этапов». Task **8.2
is complete; overall 39/48, nine remaining**. The thin Russian AppKit view now
has independent three-client selection, read-only prerequisites/profile inputs,
stable-location guidance, concrete effects/target preview and separately gated
exact SSL consent. The existing Go engine remains the only setup writer.

Final wire/bridge/presentation fixtures pass; exact 14 Go-writer envelopes plus
native UI scenarios pass three complete repeats, including all eight checkbox
combinations, missing clients/Excel, private/profile/location review, no-op,
existing-file preview, SSL decline and owned-child cancellation/recheck. Both
production launcher architectures compile for macOS 13. Targeted CLI read/apply
tests pass after ordinary approval for isolated loopback endpoints; their earlier
sandbox failure and two corrected fixture-layout assertions are preserved in
the [verification checkpoint](../../../docs/mac-setup-verification.md#approved-gui-82-checkpoint--2026-10-07).

This adds no new approval for real Keychain/service/WEF/client/workbook writes
or release. Detailed install progress/activation/expiry is still 8.3; subsequent
status/diagnostics/repair/uninstall/accessibility is still 8.4. The next software
block needs the owner's agreement under AGENTS.md before new logic begins.
See [GUI coverage and design agreement](../../../docs/mac-setup-gui-coverage.md).

## Approved 7.1/7.2 continuation — 2026-10-07

The owner explicitly approved both tasks. **7.1 and 7.2 are complete; overall
38/48, 10 remaining.** The ordered workflow now has a fresh
native continuation for verified private/TLS/auth preparation and committed
pre-start SSL/plist prefixes; current production fixture/subprocess and CLI
tests pass. Original address and protected keys are retained, SSL consent stays
separate, and unknown effects require the existing resource reconciliation,
never replay. Current affected default PASS (setup 43.676s, CLI 2.277s), final
production race ×2 PASS (setup 210.049s, CLI 9.895s); native resume race ×3 PASS
(131.188s), Swift wire/bridge/presentation and both Mac launcher/four Go builds
PASS. The old compiled shared-port complete-suite FAIL (1542.437s) is preserved
with its fixture/source-order correction; full acceptance 9.1 is not checked.
All processes finished. GUI/live/signing remain separate tasks.

New separately recorded **7.1-BUG1**: maintenance response writing lacks a
short-write check, newline-inclusive size limit and strict typed envelope
validation. The owner separately approved the correction with «делай» on
2026-10-07. It is implemented and current default/production CLI, writer race
×10 and all groups of the affected race ×2/×3 selection pass. 7.1 is closed.
The first combined run failed during recorded Mac sleep with an unknown native
quarantine outcome; its FAIL is preserved, while the exact case passed three
fresh isolated repeats without source/deadline changes. No native outcome guard
is weakened. It does not reopen 7.2 or claim full acceptance 9.1.
Details/results, including corrective failed attempts, are in
[the maintenance boundary checkpoint](../../../docs/mac-setup-verification.md#approved-71-bug1-maintenance-boundary-checkpoint--2026-10-07).

All new effects/tests remain temporary fixtures and fake native adapters. No
real Keychain, LaunchAgent, WEF, client profile or Excel workbook is changed.

## Completed R1–R5 checkpoint — 2026-10-07

All five permanent blocks **7.5-R1–R5 are closed** without changing their IDs or
closure criteria; checkbox 7.5 is checked. Overall **36/48 tasks complete,
12 remaining**. Work stops after the requested five. Tasks 7.1/7.2, GUI 8.x and
full/live acceptance 9.x remain
separate; completing the repair engine is not a finished graphical installer.

Final-source full production PASS (setup 1603.829s, CLI 25.691s); new-scope and
actual bounded-stdio CLI production race ×2 PASS (setup 608.801s, CLI 14.342s);
combined CA/history/maintenance/public TLS race PASS (510.787s). Four CGO-free
production builds, default/production touched-package vets, Add-in typecheck and
540 unit tests, formatting, strict OpenSpec and whitespace PASS. Every final
process completed. Source-order, fixture corrections and interrupted attempts
are retained in [verification](../../../docs/mac-setup-verification.md#final-r1r5-source-checkpoint--2026-10-07).

BUG1/BUG2/BUG3 each received separate approval and are fixed/regression-verified.
Supported exact continuation/classification is implemented, while unknown,
edited, missing-staging and corrupt-provenance cases preserve evidence for
manual review, never replay. This is the agreed behavior, not a newly accepted
exception. There is no new unanswered decision within the closed R1–R5 scope.

All mutations were in isolated fixtures/fake native adapters/loopback tests.
No real Keychain, LaunchAgent, WEF, client config or workbook changed; no staging,
commit, signing or publication was performed. The owner disabled quota stop
thresholds for this session; provider limits were not bypassed or reset.

## Previous in-progress checkpoint — 2026-10-07

The following paragraphs retain the pre-acceptance source status, not the current
checkbox count or an outstanding R1–R5 blocker.

2026-10-07 current run: the owner explicitly approved **7.5-BUG3** (reporting
unconfirmed historical trust, without automatic removal) and requested all
five permanent R1–R5 blocks, ignoring quota thresholds for this session.
BUG3 now reports each exact old CA from protected lineage unless its separate
removal has a valid committed native ACK. Pending/missing records are review,
not proof of native presence or absence. Uninstall remains partial even after
separately approved recovery erase. Initial report regressions PASS (16.046s),
combined production maintenance/BUG2/report regressions PASS (105.442s).
No real Keychain, launchd, WEF, client configuration or workbook changed.

Fresh `continue-early-manifest` now derives an independent native scope from
owned service/TLS/trust/owner/recovery proofs and actual owner HTTPS/PID. It
initializes only a genuinely absent bootstrap, issues a fresh limited invite,
prepares only the final WEF directory and finishes original manifest ownership.
It preserves healthy Add-in credentials and never reconstructs first-install
approval from JSON. `classify-enrollment` acknowledges only the exact recorded
prepared inode already published at the authority target; no rename/issuance
replay. NotApplied/Unknown/Conflict stays unresolved for review. Public repair
also has separately consented `continue-enrollment`: positive exact NotApplied
can publish only the recorded document from proved staging (or a newly journalled
publication when no prepared file was recorded). Missing staging, unknown files
and digest-only targets remain review. It generates no credential, resets no key
and cannot extend an invitation expiry. Public repair includes these scopes,
concrete preserving next-actions and bounded ID selectors.
Initial early continuation PASS (15.513s); corrected enrollment/legacy
maintenance production regression PASS (26.310s). Full final-source Go tests
and repeated race verification are running again after the final continuation
extension and correction of the native-promoter test's private temp mode;
R1–R5 and checkbox 7.5 are still
open until their final results are recorded. Four CGO-free production crossbuilds
PASS in `.cache/r1-r5-build.HDxVLt`; Add-in typecheck and 540 unit tests PASS.

Current in-progress update: the permanent R1–R5 IDs in `tasks.md` are unchanged.
The owner approved all five remaining blocks and separately answered
«Да, исправь BUG1 и проверь» and «Да, исправь BUG2 и проверь». BUG1 is fixed
with default/repeated race preflight tests. BUG2 now derives the active uninstall
SSL target from the verified selected-root lineage instead of only the initial
generic journal; second replacement/renewal retain and explicit erase PASS,
substituted receipts/stale snapshot refuse before the native observer (combined
default PASS 53.857s; production/race x2 PASS 396.012s). Actual fixture exit and
fresh-process retained uninstall PASS 23.527s / race x2 PASS 134.124s. Final
fixed production factory/negative lineage race x2 PASS 93.940s, current-source
combined production maintenance/public sequence PASS (setup 90.759s, CLI 6.789s),
four-platform crossbuild and strict OpenSpec PASS at that preceding checkpoint.
R1 now independently selects/removes both historical roots; R3
also supports initial-root cold-start before bootstrap and typed auxiliary
classification without replay. R4 single-resource and bounded ordered sequence
are connected to CLI. Early manifest/bootstrap continuation is now implemented;
R5 final-source integrated acceptance is running. No whole block or task 7.5 is declared complete. See the new first
checkpoint in `docs/mac-setup-verification.md`; paragraphs below retain the
previous checkpoint's limitations and should not be read as current absence
of these newly implemented foundations.

**35/48 tasks complete, 13 remaining.** The remaining planned programming blocks
were explicitly approved («делай, пункты до конца согласованы»). Newly discovered
unrelated defects still need separate approval under AGENTS.md; the add-client
consent defect received that approval and is now fixed/fixture-verified.

The paragraphs from here through the following older dated sections describe
earlier checkpoints. In particular, "only metadata-only repair" and "no later
root/removal" below are historical limitations, not the current API inventory.

First private/TLS/auth, separate SSL, owned service/start, initial manifest and
selected-client phases now have an ordered native Go workflow, connected to the
CLI and thin AppKit launcher through separately correlated exact SSL consent.
Interrupted-install continuation, detailed prerequisite/profile UI and full
resource repair remain incomplete. Approved 7.5 items 1–5 now add fresh
committed-quarantine ownership, explicit uncertain-native classification,
fresh-process SSL observation, ordered maintenance CLI/backend and separately
confirmed recovery erasure. Default retention and exact SSL consent remain
independent. `repair` currently exposes only the truthful
`recorded-uninstall-metadata-only` scope, not reinstatement of damaged resources.
This partial scope does not complete task 7.5. Current details and decisions are
in the dated section below; older sections remain historical evidence.
The subsequent «продолжай» approved the full described resource-repair software
block. Native plist/manifest/client reinstatement and fresh ownership-only
continuations are implemented in isolated fixtures; public repair integration,
CA replacement and general pending-effect continuation
remain incomplete. The missing-manifest policy is a fresh 15-minute invitation
without revoking active scoped credentials, not reuse of an expired fragment.
Final/single-component directory scopes and original file classification/ownership
are now also implemented. Initial expired-CA candidate, immutable bundle, fresh
exact-proof continuation and public-only SSL observation are internal foundations.
The subsequent «делай» approved the coupled root-selection software block.
Separate exact replacement SSL consent/intent/native-after/commit, retained
previous leaf/effect-journal history and fresh classification are implemented.
Read-only pre-activation checks refuse loaded or unknown jobs without bootout;
the protected anchor selector reader/cross-consumer lineage now passes isolated
fixtures, including same-CA renewal with retained old history. A production Go
one-shot selector publisher/explicit native crash continuation now selects the
private pair in isolated fixtures, retaining actual endpoint/key/history scope
and refusing loaded/unknown jobs. A separate first cold-start now transfers the
stable endpoint once, journals its single bootstrap and verifies current-clock
owner HTTPS/PID in isolated fixtures. A distinct read-only historical-trust
review now derives old ownership from archived dispatch/source proofs and
checks current replacement SSL plus owner HTTPS/PID, including after same-CA
leaf renewal. It grants no removal authority. General/later-root service
continuation, separate old-trust removal and full CA repair remain incomplete.
Real Keychain/LaunchAgent/WEF/client-config mutations and final live acceptance
need their exact authority; signing/publication gates are unchanged.

Latest evidence is in `docs/mac-setup-verification.md`, the first-client coverage
note and the two uninstall/trust-removal notes. The user explicitly disabled
both 5% stop thresholds for the current run; older quota notes below are historical.
No new subagent was started in this block; prior simple Luna work is retained.
Reset credits
and unrelated user changes remain untouched.

## Approved 7.5 items 1–5 and remaining repair decision — 2026-10-06

The five explicitly requested software blocks are implemented and their
combined verification has completed. All native boundaries run only on temporary
fixtures/fake helpers/loopback TLS. No real Keychain, LaunchAgent, WEF, client
configuration or workbook has been changed; no staging/commit/publication occurs.

Current CLI/backend orders terminal bootstrap closure, authenticated graceful
own-service shutdown, committed native outcome/ownership reconciliation,
owned-file quarantine and client-entry removal, separate exact SSL removal,
then default recovery retention or separately confirmed logical recovery erase.
One-shot native sessions retain exact protected proofs and the original bounded
deadline; no general JSON request conveys execution or erasure authority.
Interrupted erase receipts prevent blind restart and misleading retention claims.

The previous broad test attempt failed in automatic approval review because
the account limit was reached: it did not execute and was not a security-policy
rejection. After the user's continuation, account usage shows ordinary usage
available (96% five-hour / 99% weekly remaining); the same fixture-only production
test was submitted through normal escalation review and passed: setup 499.500s,
CLI 27.075s, auth 3.105s, operations 9.264s, sessions 17.233s. Later test-only
inventory/container additions have separate focused checks and race coverage. No
approval mechanism was bypassed and no reset credit was used.

Final new-block production race selection PASS three repeats (setup 213.249s;
CLI 7.018s), including real fixture result/error/unknown operation data and
Office-container/cache preservation after a missing manifest. Fresh SSL observer
removal-capability refusal additionally PASS three race repeats (6.089s).
Affected vets, four-platform production builds, strict OpenSpec/whitespace,
eleven packaging/signing mock tests and native install/removal/wire fixtures PASS.
Full default affected-package regression PASS (setup 526.574s; CLI 22.127s;
auth 1.512s; operations 2.304s; sessions 11.071s). The final two test-only
assertions have separate three-repeat race passes after compilation of that
default binary. All test/build processes from this continuation have finished.
Software checks do not close live acceptance or establish a fix for older
intermittent durability errors.
Additional bounded maintenance CLI rejection checks PASS three production race
repeats (2.652s), before any discovery/native environment call. Final default and
production vets, formatting, strict OpenSpec and tracked whitespace also PASS.

### Resource-repair policy — subsequently agreed (AGENTS.md)

The implemented maintenance `repair` scope is deliberately metadata-only. It
cannot be relabelled as full 7.5 repair. Completing the specified resource repair
needs the following explicit implementation policy, not silent narrowing:

1. A fresh native repair preview derives current resource proofs and desired
   bytes from protected installation/journal history. Unchanged resources are
   no-ops; absent proven managed resources may be recreated only under a new
   approved intent with absence CAS and journalled ownership publication. Edited,
   unsafe, unknown or manually substituted resources remain untouched/manual-review.
2. Missing manifest repair must decide the invitation policy explicitly. Do not
   silently reuse an expired invitation, revoke healthy taskpanes, or turn repair
   into first installation. Preserve endpoint, owner/Add-in credentials and
   recovery keys; any new invitation uses the existing bounded no-copy flow.
3. Expired/unusable CA replacement needs a fresh exact-certificate SSL preview
   and OS consent; generic repair consent is insufficient. Old fingerprint removal
   remains a separate exact decision. No trust broadening or key regeneration.
4. Other pending service/client/install effects need their own exact-proof
   continuation in the common workflow, not blind repetition. Pending initial
   private publication with no before-generation retains its stricter recovery
   gate; do not relax it to close 7.2 by accepting unknown setup directories.

The current request sets the order: finish 7.5, then finish 7.1/7.2. The policy
above was recorded before coding and the owner's subsequent «продолжай» approved
the described full software repair block. Task checkboxes remain **35/48**, including unchecked
7.5, until the complete specified behaviour and proportionate tests exist.

### Follow-up repair audit and existing-boundary checks — 2026-10-06

At this earlier audit checkpoint the policy had not yet been agreed and no new
repair production logic was implemented. The read-only audit is recorded in
`docs/mac-setup-resource-repair-plan.md`, with the exact adapter/publication/TLS
reuse boundaries, proposed dependency order and acceptance matrix. In particular,
the existing install adapters reject missing resources whose ownership remains
recorded, and the ordinary ownership publisher cannot replace that stamp from
an absent-before receipt. Full repair must not bypass either guard by forgetting
ownership or presenting a synthetic first-install snapshot. CA selection/history
currently supports the initial fixed anchor plus leaf generations, not anchor
replacement; the plan explicitly records that separate design boundary.

Test-only additions strengthen the already approved maintenance block. Fifteen
cases verify read-only preview/close, unchanged directory membership/inodes/modes/
bytes, unsupported/native-invalid requests, and public preview-copy tampering.
Changing public action/scope/path/erase policy or extending public expiry cannot
expand native repair authority. Metadata-only repair of a fixture with an absent
manifest stays metadata-only and preserves the missing resource's ownership.
Initial focused default PASS (3.232s), first two tests production race x3 PASS
(12.466s), final three tests/15 cases production race x3 PASS (14.063s).
Final three-test default repeat PASS (3.764s). Affected default/production vet,
formatting, tracked and changed-untracked whitespace, and strict OpenSpec PASS.
These are focused tests, not a
new full-suite/live-acceptance claim. No real host settings, staging or commit
changed; task count and the requested 7.5 then 7.1/7.2 order remain unchanged.

### Approved resource-repair native foundations — 2026-10-06

The owner continued after the explicit full repair-policy proposal. New typed
repair sources bind the retained old ownership to exact runtime/installation
native proofs and protected commit history. Normal install and normal ownership
publishers were not weakened. Fresh bounded one-shot scopes recreate only a
proven absent plist/manifest or absent managed client entry, and independently
publish new ownership from the committed prepared inode. Read-only preview,
cancel, stale/foreign/edited/unsafe data and terminal bootstrap closure refuse
effects. Interrupted native outcomes retain evidence and never reuse old consent.

The manifest derives its next canonical revision from the full successful native
receipt chain, issues a fresh 15-minute invitation through guarded protected
enrollment, and preserves all active credentials/session bindings. Ownership-only
continuation issues nothing and may record exact ownership after invitation
expiry; it does not claim pairing readiness. All three client adapters preserve
current unrelated settings and use verified current-before backups. Historical
disabled/custom entry hashes are not reset. Fresh client ownership verifies the
historical receipt, reconstruction of the exact repair after-image, and both
backup native proofs; it cannot rewrite a config or save another backup.

Focused plist/source/model production race x3 PASS (54.348s). Manifest focused
default PASS (15.791s), including fresh ownership and monotonic repair/ordinary
pair revisions; combined plist/manifest/source/models production race x3 PASS
(151.304s). Client focused default PASS (25.844s), then PASS (34.036s) with backup
native proofs, then PASS (42.065s) with fresh ownership/substitution coverage.
Initial fixture failures (journal generation, embedded environment initializer,
noncanonical synthetic credential and symlink inventory) were corrected only
in tests; no production security guard was relaxed. Explicit repair-outcome
classification and later combined regression are recorded in verification.
Combined missing-resource/source production race x3 subsequently PASS (430.262s),
before the later outcome/fresh-retry additions. Outcome/source/retry default
PASS (13.703s), production race x3 PASS (70.872s). Truthful client late-commit
acknowledgment default PASS (12.477s). Final-WEF-only directory default PASS
(11.658s): no Office parent/cache creation or cleanup, no invitation/file write,
and unknown mkdir outcomes are not adopted from mode alone.

Full default and production setup/CLI attempts exceeded the default ten-minute
package timeout (600.229s / 601.094s), in existing late-suite native fsync/rename
fixtures; CLI passed (18.754s / 20.492s). Neither timed-out run is green. The
longer default repeat subsequently PASS (setup 847.813s, CLI 23.791s), compiled
before outcome/late-acknowledgment/directory additions. The longer production
repeat also PASS (setup 722.973s, CLI 21.615s), compiled after outcome/fresh-retry
but before late-acknowledgment/directory additions. Latest WEF/outcome/client
interruption production race x3 PASS (91.233s), before service/client directory
scopes; source compilation checkpoints remain distinct.
Default/production affected vets, strict OpenSpec and four-platform CGO-free
production compilation pass at the native foundation checkpoint. Real host
resources, keys, staging/commit and reset credits were not changed. The separately
unapproved older restart preflight/capacity defect is still not modified.

Subsequent directory scopes now cover only final WEF/LaunchAgents and one missing
recorded-client component at a time, with exact native parent/absence and full
private-pair stamps. Library/Office parents remain prerequisites; no recursive
creation, cache cleanup, ownership, invitation or file write is hidden in mkdir.
Expanded directory default PASS (22.110s); directory plus WEF/existing service
directory production race x3 PASS (126.937s). A valid identical pair replacement
before preview is current evidence, not a stale preview: that fixture assumption
was corrected. Replacement after preview is rejected by exact stamp.

Original recorded file classification default PASS (11.614s), production race
x3 PASS (64.093s), including repair/source/retry regressions. A separate fresh
metadata-only original ownership capability now requires a committed prepared
inode, exact client backup reconstruction and an existing open bootstrap; it
cannot convert a removal into installation ownership or initialize missing auth.
Original ownership default PASS (6.549s), production race x3 PASS (30.368s).
Combined latest directory/original ownership/outcome/repair default PASS
(47.903s); default/production affected vets, strict OpenSpec and four CGO-free
production builds PASS at this source checkpoint. Bootstrap fixture preparation
was corrected without adding an automatic production initialization fallback.

At the earlier candidate/bundle/observer checkpoint, the initial expired-CA
foundation staged a separate immutable bundle under
exact bounded consent, preserving old TLS, complete private source proofs and
owner/recovery/bootstrap data. Unknown mkdir/writes remain review-only; exact
four-file prepared proof allows a fresh continuation with no key generator/file
writer. Real child exits at eight boundaries preserve native identities. A
committed bundle is not selected TLS or installed SSL trust. A separate read-only
SSL review derives the new exact fingerprint from public certificates and runs
only the fixed observation request, with helper/source/bundle checks before/after;
it implements neither trust writer interface and sends no private keys/consent.
Current runtime/private-pair/trust/recovery acceptance is not expanded to root
selectors or arbitrary basenames. The private publisher admits only the new
literal anchor receipt filename. Later anchor lineage, missing/corrupt old-CA
provenance, selected-root history, native exact SSL apply and separate old-trust
removal were still unimplemented. The subsequent approved SSL/history subphase
is recorded below; actual selection and full replacement remain open.

Initial candidate production race x5 PASS (30.234s); staging/continuation race x3
PASS (112.140s), before the SSL observer. Combined anchor/original TLS/leaf default
PASS (49.089s) including that observer and immediate native consent hooks, before
the last two test-only native-boundary expiry assertions. SSL observer default
PASS (14.704s). An earlier observer race FAILED (161.075s): a test incorrectly used
the Go model decoder for native base64 DER requests; only the test request parser
was corrected. Production codecs were not relaxed. Other new test failures and
the new closed-state guard repair are recorded in verification.
Full default setup/CLI PASS (990.953s / 28.948s) and production PASS (992.056s /
28.281s), compiled with the in-memory candidate before staging/continuation/SSL
observer. They are not final new-anchor full-suite results. No actual Keychain,
WEF, client/service/workbook settings or existing keys were changed.

This is partial 7.5, not completion: CA replacement with separate exact SSL
consent, early pending-install/general service continuation and common resource
repair CLI/workflow are still required before 7.1/7.2 closure. Public repair
continues to report its metadata-only removal scope, not these internal scopes.

Final new-anchor production race x3 PASS (169.608s); final anchor/original TLS/leaf
default PASS (51.917s). Default/production affected vets, strict OpenSpec,
whitespace and four CGO-free production builds PASS. All test/build processes
from this checkpoint have finished. No checkbox was closed: **35/48**.

### Root-selection boundary — approved software block, 2026-10-06

The approved repair policy remains in force. Its initial candidate/bundle and
read-only SSL foundations were implemented without selecting a new root or
changing trust. The owner's subsequent «делай» approved the following coupled
model/runtime block and safe service policy under AGENTS.md. The design records
that agreement; the authority is software/isolated fixtures only, not a real
Keychain, service, client configuration or workbook change:

- Add a distinct installation-bound anchor-generation selector and immutable
  anchor history. Do not treat root replacement as leaf renewal or relax generic
  private-pair update rules to accept a path from JSON. Selected CA/leaf paths
  require exact protected source/bundle/selection receipts and native proofs.
- Retain the old exact trust ownership, previous leaf receipts and full before
  scope in protected history. The current installation model permits only one
  `ssl-trust` resource; replacing that current entry must not forget an old owned
  Keychain record. Removal of each old exact fingerprint remains independent.
- Wire a separate fresh exact-fingerprint SSL write consent with native before/
  after verification, then journalled runtime selection. Keep endpoint, owner,
  scoped Add-in and recovery keys stable. Every runtime/enrollment/identity/
  journal/recovery reader must validate that lineage; no syntax-only activation.
- Do not live-reload another CA through the same-CA certificate provider. Use a
  controlled owned-service transition and truthful restart/reconnect states.
  Existing status verification cannot authenticate a loaded service when its
  TLS certificate is expired. The proposed safe policy is **manual-review with
  no bootout for a loaded service that cannot be authenticated**, and continuation
  after the service is demonstrably unloaded. No historical-time TLS bypass,
  label/PID-based stop or arbitrary-process authority is proposed.

This agreement is not a completion exception. Later anchor
lineage and missing/corrupt provenance still require their specified repair/
review paths; full 7.5/7.1/7.2 remains open. Tests for the coupled selection block
would be isolated fixtures/fake helpers only, not real trust/service changes.

The separate replacement SSL subphase is implemented in
`expired_anchor_ssl_trust.go`. It has a distinct exact-fingerprint consent,
15-minute original deadline, protected immutable-bundle/native receipt binding,
one-shot intent/apply/independent observation/commit, and fresh classification
without another native write. Old leaf and external-effect journal snapshots
are retained using a canonical bounded history codec. Native acknowledgement
time remains within the original SSL deadline; later fresh classification does
not extend it or fabricate a missing After receipt. Runtime/active ownership,
old trust and auth/recovery keys are unchanged by this subphase.

`expired_anchor_activation_review.go` checks only the prerequisites: committed
exact replacement SSL and current matching native trust, then the exact job
observed unloaded twice. Loaded (including PID-less), changed or unavailable
service evidence refuses activation review without any bootout, root selection,
TLS bypass, service start or private publication. It is not endpoint/workbook
readiness. The actual journalled runtime selector and its cross-consumer lineage
are still required; the coupled block is not complete and remains approved for
continued implementation. No fresh software approval is being requested here.

Final new SSL/pre-activation default PASS (49.673s); production race x3 PASS
(234.724s), including one-shot native refusal after lost replies. All anchor
phases race x3 PASS (322.088s) at the preceding checkpoint; combined anchor/
original TLS/leaf default PASS (106.868s). Final affected vets, four CGO-free
production builds, strict OpenSpec, formatting and tracked/untracked whitespace
PASS. The broader production setup/CLI/host/auth run PASS (722.336s / 21.703s /
24.020s / 3.668s), compiled before the final new native-dispatch gate. That gate
passes the final focused default/race checks; no full final-source installer or
live acceptance claim is made. All test/build processes from this checkpoint
have finished. Test fixture failures/corrections are preserved in verification.

Next approved implementation seam (not a task-completion exception): keep root
selection separate from `validPrivatePairUpdate`'s leaf-only TLS branch. All
ordinary runtime/identity/enrollment readers must prove a selected anchor from
protected selection/bundle/SSL receipts; syntax alone must never activate it.
Leaf renewal must use the selected root while retaining the previous root's
leaf journal, rather than overwrite/reuse its same-CA history. Old generic trust
effects and historical ownership must stay bound to their actual dispatch scope,
not be rebound to the new CA by basename. Recovery/uninstall allowlists must
derive new and historical names only from those exact native receipts, preserving
unknown directories. The pre-activation observer establishes only target-local
SSL and an unloaded job: it does not prove owned plist/endpoint availability or
replace the transition's own native resource checks. Actual selection/start and
separate historical trust removal are still not implemented.

Subsequent protected consumer checkpoint: the distinct `anchor_generation`
model, immutable `tls-anchor-selection.json` receipt and native selection reader
are implemented. Every private pair read proves exact selection/bundle/SSL
receipts, source commit history, old/new native TLS material and historical leaf
receipts. The selection preview/digest has a distinct scope/plan ID and original
15-minute clock; SSL approval cannot be reused as selection approval. Generic
private/legacy update and generic root resume remain refused.
Serve/MCP/doctor/identity/enrollment readers and selected-root leaf renewal use
the proved CA. A separate anchor-scoped leaf journal retains the old one;
historical trust effects remain bound to exact archived dispatch facts rather
than merely an old CA path/hash. Recovery allows only receipt-derived names and
does not delete unknown data. Same-CA pending-leaf enrollment continuity and
exact recovery work after a selected-root fixture; cross-root continuity fails.

This checkpoint uses only package-local committed-selection fixtures. There is
no production selector writer/resume yet, and no controlled service start/stop
or actual runtime switch has been performed. The next approved step is the
one-shot journalled selector publisher and fresh exact native owned-plist,
unloaded-service, endpoint/auth/recovery checks, followed by explicit crash
continuation and separate historical trust handling. No additional software
approval is being requested for that already-approved block. Later-anchor and
missing/corrupt provenance/full public repair remain required; 7.5/7.1/7.2 stay
unchecked at 35/48. Current test checkpoints are recorded in verification.

Final combined selector/leaf/pending-enrollment default PASS (87.637s); final
new selector/model production race x3 PASS (167.342s). Final affected vets,
four-platform CGO-free production builds, all-package production test-binary
compilation (no suite execution), strict OpenSpec and touched-source formatting/
whitespace PASS. Broader production setup/CLI/host/auth PASS (863.995s / 19.109s /
21.534s / 2.725s), compiled before the last dispatch-history/preview/key-clear
guards, which pass final focused checks. Intermediate wider TLS/SSL/pre-activation
race x2 PASS (363.796s); not a final-source full installer/live acceptance claim.
All processes from this checkpoint have completed; actual user resources,
staging/commits and reset credits are unchanged.

Subsequent native publication checkpoint: an opaque one-shot selection session
with distinct exact-fingerprint consent now publishes the immutable selector
receipt and journalled root pair. Native SSL/system verdict, helper, owned plist,
two unloaded-job observations, retained owner/keyring, enrollment and full old
journal metadata are refreshed at checkpoints. A real installed endpoint bind
is held throughout private publication, without fallback or stopping any process.
The keyring format check is strictly read-only, including directory loss.
Fresh explicit continuation can promote only recorded prepared private inodes;
unknown prepared files/substitutions are retained and require review. Generic
pending-root resume and ordinary runtime/enrollment continuity remain refused.
Root recovery chooses the leaf journal from the proved intent, not partially
visible old runtime JSON. Original selector/SSL clocks and acknowledgements
are unchanged by continuation.

This is an internal production Go boundary verified only in fixtures, not
public `setup repair`/GUI integration. It returns `waiting-restart`, not service,
client or Excel readiness. Controlled own-service start, historical trust removal,
later-root lineage, missing/corrupt provenance, early/general pending effects
and full public ordering still remain. No checkbox is closed: 35/48.
Initial process-exit recovery failure and corrections are recorded in verification.
Final-source full production setup/CLI/host/auth PASS (820.594s / 23.719s /
25.252s / 4.158s); final vets, four CGO-free builds, all-package production test
compilation (not all suite execution), strict OpenSpec and touched checks PASS.
Final focused publisher/selector/model production race x2 PASS (839.113s).
All checkpoint processes have completed; no live/GUI or full all-package suite
acceptance claim is made. No real
Keychain/WEF/client/service/workbook changes, staging or commits were performed.

Subsequent selected-anchor cold-start checkpoint: a separate opaque session
derives its own fresh 15-minute exact-fingerprint start choice from the committed
first replacement pair. Exact SSL/system/helper, canonical plist, existing-only
keys/enrollment and journal proofs remain pinned. Capacity, ID and bounded full
intent/commit headroom are preflighted before allocation/publication. A distinct
`tls-anchor-listener.json` receipt transfers the stable actual endpoint once;
first-install guards/history are not reused or weakened. Prepared pre-rename
and final bootstrap checkpoints refresh prerequisites and unloaded job facts.
A durable service intent precedes the single native bootstrap. Durable consume,
actual current-clock TLS/owner authentication and exact install/gen/origin/PID
evidence are all needed for success, with no setup OS lock across IPC/HTTPS.

Lost replies/dead intents/unknown prepared anchor state require review, not
automatic retry or bind fallback. Clean returned pre-rename refusals are distinct
from crashes and do not fabricate durable dispatch. Consumed receipts preserve
same-root restarts, ordinary generations and pending-leaf recovery. Original
listener, CA/leaf/SSL history, credentials and sessions/operations directories
are retained. This is only the just-selected first replacement root's cold-start,
not general/later-root or renewed-leaf start authority, historical trust removal,
full resource repair or public CLI/GUI ordering. Those remain required work;
progress is still 35/48 and 7.5/7.1/7.2 remain unchecked.

The final new default fixtures pass (151.275s), including four real process exits,
lost bootstrap replies, late native changes and same-root leaf recovery. Initial
snapshot/locking/test-cleanup failures and fixes are retained in verification.
Final affected vets, all-package production test-binary compilation (not all
suite execution), four CGO-free builds and strict OpenSpec pass. The first full
production run failed only in one new crash child at occupied-endpoint refusal
(setup 973.302s); CLI/host/auth passed. Read-only inspection afterwards observed
an unrelated Node listener on 3000; it was not changed. New cold-start fixtures
now derive separate actual OS-assigned endpoints before publication, without
altering production fixed-endpoint/refusal behavior or older fixture defaults.
Repeated full production setup/CLI/host/auth PASS (1019.391s / 17.724s /
21.531s / 4.490s) after the fixture-only endpoint isolation. Focused production
cold-start race x2 PASS (1020.034s). Both processes finished; no real settings
changed, task checkbox closed, staging or commit was added.
No actual Keychain/service/WEF/client/workbook settings, reset credits,
staging/commits or public registry changed; no new subagent was started.

### Approved historical-anchor review foundation — 2026-10-06

The next part of the already-approved coupled block adds
`ObserveHistoricalAnchorSSLTrust`, a fixed native **read-only** review for the
initial root retained by the first replacement. It derives that old target and
owned entry from the protected source pair and archived latest committed trust
dispatch, not the active installation's new `ssl-trust` resource or desired
Keychain settings. It retains exact current native pair/selector/bundle/SSL,
helper, canonical owned plist, existing-only auth/recovery/open enrollment and
effect-journal proofs. Historical certificate dates are used only for old
ownership/record inspection; replacement crypto, selected leaf, actual system
SSL and owner-authenticated HTTPS use current time.

The bounded review releases the installation lock before HTTPS, compares its
response to the job PID and rechecks the derived service before and after native
SSL observation. Only public CA/leaf DER reaches the fixed observe helper; it
receives no before/write/removal consent. Missing, edited, reimported and broad
old entries stay missing/manual-review, never adopted or removed. Display JSON
contains no private native proof or key. Every read is existing-only, and changed
resources or unknown prepared state refuse review without cleanup or mkdir.

This is **not** an old-trust removal consent, writer, native receipt, outcome
classifier, later-root workflow or public CLI/GUI integration. Those remain
required work, not task-completion exceptions. Task 7.5 remains unchecked; overall
35/48, and 7.1/7.2 follow complete 7.5. Verification chronology/results are in
`docs/mac-setup-verification.md`: final default review PASS (111.350s), corrected
review/renewed-leaf production race x2 PASS (559.029s), and additional missing-
private-directory production race x2 PASS (76.417s). A separate late-final-PID
negative initially failed (4.624s); the concluding native job/guard comparison
now refuses it. Earlier source checkpoint passes are not presented as covering
that later case. Affected vets, all-package production test-binary compilation
(not all suite execution), four CGO-free builds, formatting/whitespace and strict
OpenSpec pass. No real settings, task checkbox, staging or commit changed.

### Approved 7.1–7.2 dependency work

The latest «делай» approved the required 7.5 backend and bounded test-only
diagnostics, in isolated fixtures only. New unrelated defect fixes remain
separately gated. No real Keychain, Excel, client settings or service mutation
is authorised by this software block.

Diagnostic traces forward calls once and expose only allowlisted checkpoints,
error classes and receipt flags. Production native-trust/client repeats (100)
pass in 210.786 s, default manifest-fault repeats (20) pass in 217.466 s, and a
full production setup run passes in 318.409 s at the diagnostic-only source
checkpoint. This does not establish the cause or fix of older intermittent
service/client failures.

New SSL removal/ownership/review race checks pass three repeats (154.144 s);
the final combined close/removal/ownership race selection passes three repeats
(179.265 s). Swift install/removal fixtures pass without constructing a real
Keychain adapter. Exact historical expired certificates may be inspected/
removed, but this never grants new trust or a current readiness verdict.
Only a committed removal receipt authorises ownership repair; pending native
outcomes cannot be completed from absence alone. Eight metadata publication
fault checkpoints have fresh-approved continuation without another SSL call.

The extended production run at the newer source checkpoint is **FAIL**: setup
487.187 s, `TestSSLTrustRemovalLocalHelperHasExactSeparateConsentAndNoKeys`
returned `ErrStateDurability` during metadata repair. CLI/host/auth/relay pass
(18.354 / 25.891 / 0.895 / 4.768 s). The new failing fixture has checkpoint/
receipt diagnostics and is being repeated. No timeout, retry or production
guard has been relaxed; do not call the broad suite green.

Subsequent collected checks: full default setup PASS (377.284 s), before the
final closed-ledger initialization guard/crash cases; full production setup
PASS (385.524 s), after those changes. Expanded native-helper/removal diagnostics
PASS 200 production repeats (166.207 s). An earlier 100-repeat run FAILED
(61.782 s) before a native removal call, with only read-only native observations
in its trace. The diagnostics were subsequently extended to cover removal as
well as ownership checkpoints, private publication failures and clock-rewind
flags. These passing repetitions do not establish or fix the intermittent
cause. No production guard, timeout or retry policy changed for diagnostics.
Closure crash/redaction race checks PASS three repeats (5.013 s); install and
removal Swift fixtures PASS without Keychain calls, and both complete helpers
compile for macOS 13 arm64/x86_64 with visible SDK deprecation warnings.

The subsequent full default Go suite PASS (setup 425.102 s). The test-only
diagnostic self-check PASS 100 race repeats (2.382 s), including unchanged
input/result/error identity, exactly one underlying call, callback forwarding
and native refusal of a nil callback. The wrapper was corrected to preserve
that nil-callback refusal; no production code was changed. Affected default/
production vets, three-target crossbuild, eleven packaging/signing mock tests,
strict OpenSpec and whitespace checks PASS. The affected production race run
FAILED at the standard global setup package timeout (601.322 s), while
`TestTrustJournalSharedCapacityStopsBeforeNativeMutation` had just started.
Auth/CLI/host/relay/sessions PASS (6.683 / 37.678 / 30.825 / 6.181 / 24.066 s).
This stack snapshot does not prove a test deadlock or a harmless timeout. The
entire production setup race suite is being repeated without exclusions, with
a 25-minute test-harness budget; relay/helper timeouts are unchanged.

That complete production setup race rerun PASS (621.891 s), with no skipped or
excluded tests. Combined with the five other package results above, all affected
production race packages pass; the first global-timeout failure remains recorded.
This does not establish a fix for the earlier intermittent fixture errors.

Bootstrap closure has a durable terminal `closed_at`, cancels pending invites
and revokes all scoped identities in one exact transition while retaining
history/session bindings. Closed ledgers cannot issue/redeem/reopen after
restart; active streams/sessions lose authority, and owner/recovery keys remain.
Its initial adversarial fixture mistakenly treated a valid single revoke from
an OPEN ledger as invalid; the fixture was corrected while preserving that
existing transition. Full uninstall ordering and explicit recovery erase remain
open. Unknown/edited external files must be retained, not cleaned by basename.

### Approved file-quarantine boundary — 2026-10-05

The owner's latest «продолжи» approved the previously requested boundary for
isolated implementation and fixtures, not changes to real host resources.
A pre-unlink identity check is not an atomic comparison against replacement of
the source during removal. The proposed alternative is a journalled move of
only own unchanged files into a protected adjacent quarantine, with a
no-replace destination and exact before/after proofs. Changed inputs are skipped;
uncertain or racing moves retain the file and receipt for manual review, without
automatic deletion, restoration or replay. The destination exclusivity does
not constitute an atomic source-identity compare-and-swap. The OpenSpec coherence
review found this compatible with the existing resource-level reconciliation
contract; proposal/design/spec/tasks were not rewritten or narrowed.

Implemented an internal native foundation, not a public uninstall command:
typed journal receipts bind the exact preceding committed installation proof,
protected generation and derived target. Intent precedes creation of an adjacent
0700 directory, its exact proof is durably prepared before a no-replace native
rename, and commit requires source absence plus unchanged inode/content/native
metadata and an exact bounded inventory. The retained filename has neither XML
nor plist extension. A source replacement in the unavoidable native gap may be
moved before mismatch detection; both the unknown moved file and original are
retained for manual review, never deleted/restored/replayed. Journal writers
retain the new history, pending same-source writers are refused, capacity and
IDs share the bounded journal namespace. A late failure after commit preserves
the historical receipt while reporting non-success. The separate metadata-only
private-pair phase is now implemented internally: it removes only the resource
bound to a committed quarantine, rechecks source absence/retained native proof,
the unchanged journal and original consent at every publication checkpoint,
and retains before/partial-pair evidence on refusal. It has no external file
writer and does not automatically resume a pending pair. Enclosing close/stop
ordering and CLI wiring are not yet implemented; the separately approved
owner-session phase below now encloses these two foundations.

Collected current foundation checks: focused default quarantine tests PASS
(12.188 s); expanded production race selection PASS three repeats (56.304 s),
including six real child-process interruptions of temporary fixture writers.
Affected production vet PASS. No real Keychain/WEF/LaunchAgent/client setting was
changed. A broad ordinary-sandbox selection reached the real TLS fixture and
failed because loopback socket bind is forbidden (13.645 s); this is not a
runtime regression result. The full production Go command was not executed:
automatic escalation review twice returned model-at-capacity, not an unsafe
action determination. No approval check was bypassed and no test guard weakened.

Further collected checks, in order: metadata success/refusal/publication
checkpoint tests PASS (8.835 s); expanded quarantine production race selection
PASS three repeats (85.361 s); restored-commit observation and manifest-writer
bypass regression selection PASS ten repeats (6.155 s); all three real fixture
client/service/manifest writer-preservation tests PASS (2.228 s). After the final
five consent/native/journal rechecks at private-pair preparation, the complete
quarantine production race selection PASS three repeats (121.353 s). Decoder
fuzz smoke PASS (8.157 s), only eight executions, not an extensive fuzz campaign.
The explicit non-loopback legacy journal/client/service/manifest production
selection PASS (17.751 s); default and production affected vets PASS. Latest
production binaries compile for Mac arm64/amd64, Windows amd64 and Linux amd64;
the extra Linux build checks native rename compilation, not Mac setup support
on Linux. Strict OpenSpec and formatting/whitespace checks PASS.
Final complete default quarantine selection including decoder seeds also PASS
(23.474 s). No running test/build process remains at this handoff.

The later expanded related selection also FAILS (67.949 s): SSL fixtures cannot
pass their required loopback endpoint check inside the ordinary sandbox. This
does not replace the earlier real intermittent-failure history with a pass.
No full current-source Go/race suite or live Mac acceptance is claimed.

The owner's latest «продолжай» approved the requested one-shot file phase,
with closed bootstrap and stopped-service prerequisites, bounded preview,
original-deadline consent and isolated fixtures. It is implemented in
`uninstall_owned_files_unix.go`. Quarantine unknown classification/private-pair
fresh-process continuation and the full workflow are still required, not
silently waived.

### Approved owned-file owner session — 2026-10-05

`BeginUninstallOwnedFiles` produces an exact metadata-only preview and a native
capability; JSON cannot construct authority or supply executable target paths.
`ApplyApprovedUninstallOwnedFiles` consumes every approval attempt, including
decline/cancel/error, and preserves the original 15-minute deadline across
discovery, entropy, native effects and private ownership publication. Copies
share the same consumption lock. All effect IDs and journal/private-pair history
slots are checked before the first file is moved.

The caller retains the installation lock. A separate held-lock reader proves
the exact durably committed closed bootstrap ledger/publication without calling
state.Load inside state.mu-held callbacks. Fresh observation of the exact
derived own job must remain unloaded. This phase has no service start/stop,
trust, client-config, enrollment-write or recovery-erase capability.

Only source-derived files with exact native installation receipts are eligible.
Changed/missing/unsafe/foreign targets are retained without forgetting ownership.
Each verified quarantine precedes its own metadata-only resource removal;
partial results remain visible if a second file changes, consent expires or a
native/private publication fails. No uncertain external effect is replayed.
The previously documented exclusive-destination/source-inode race limitation
still applies; this session does not claim an atomic source-inode CAS.

Focused default checks PASS (22.269 s), then PASS (48.344 s) after adding the
all-resources private-pair capacity guard. Combined foundation/session production
race checks PASS three repeats (300.543 s) at the pre-capacity checkpoint;
the capacity-inclusive owner-session race selection PASS three repeats
(182.364 s). Additional foreign-path/unrelated-client preservation tests PASS
three default repeats (6.808 s). The initial new test run FAIL (16.499 s)
because four fixtures used a nonexistent publication checkpoint name; the test
was corrected to `pair:runtime.json:after`, not a production guard relaxed.

The full production Go run now executes successfully with authorised fixture
loopback sockets: PASS (setup 524.652 s) at the owner-session pre-capacity source
checkpoint. Earlier reviewer-capacity/sandbox failures remain chronological
evidence, not current blockers or unexplained defects declared fixed. The fresh
full production setup run on the final source PASS (395.376 s). Final additional
foreign-path/unrelated-client production race checks PASS three repeats (8.709 s).
Latest four-target production builds, affected default/production vets, strict
OpenSpec and formatting/whitespace checks PASS.
No real host resources, staging or commits changed. Overall 35/48; no checkbox
is closed by this partial backend. The owner's subsequent «поехали» approved the
recorded metadata-pair continuation; its implementation is described below.

### Approved recorded owned-file metadata recovery — 2026-10-05

`BeginUninstallOwnedFileRecovery` and `RecoverApprovedUninstallOwnedFile` bind a
fresh 15-minute one-shot native capability to exactly one committed quarantine
and its already recorded private ownership pair. A protected committed before
history proves the journal without making pending state available to ordinary
runtime/auth consumers. The candidate is exactly the recorded generation with
one resource removed; unrelated ownership, runtime/TLS, owner/recovery keys and
native quarantine receipts remain unchanged. A nil observer constructs only
the native read-only capability for the derived own job.

Exact retained-file proofs, source absence, unchanged journal, terminal closed
bootstrap and unloaded own job are refreshed at metadata checkpoints under the
held installation/state locks, without recursive state.Load. Private record
publication captures the prepared native inode before rename; same-byte inode
substitution is not adopted as a successful write. Only the fixed publisher's
known record advances are accepted. Fresh consent does not extend the expired
original file-move authority. Cancellation/failure/copies consume the session;
a lost final acknowledgement needs another fresh preview. An already committed
pair is confirmed read-only, without republishing or incrementing generation.

Initial fresh-process fixtures FAIL (3.435 s): their synthetic approval clock
predated bootstrap closure. Only the fixture clock was corrected to follow
both installation and closure; no production consent guard was relaxed.
Corrected fresh-process checks PASS (9.464 s), covering seven recorded metadata
interruptions and refusal of an unknown native move. Final complete recovery
default selection PASS (150.122 s), including 48 midflight consent/native-proof
fault cases, one-shot copied concurrency, redaction and read-only confirmation.
Affected default/production vets, four-target production builds and strict
OpenSpec checks PASS.

The first corrected production recovery race run FAILS at its 8-minute package
timeout (480.640 s); its stack was in fixture fsync, not evidence of a proven
deadlock or a harmless timeout. Two runs compiled before the test-clock fix are
not current-source passes: the combined race run reported those fixture failures
and a 12-minute timeout (724.919 s); the stale full production run was interrupted
after the same failures. Corrected final-source full production setup PASS
(756.699 s). Sequential final-source production recovery race PASS (309.396 s),
with every recovery test and three repeats; only its harness budget was raised
to 25 minutes. No production guard/timeout/retry changed, and both earlier
timeout failures remain recorded. Final formatting and tracked/untracked
whitespace checks PASS. No test/build process remains from this block.

Quarantine committed before any ownership pair was recorded remains a distinct
unimplemented case. Its own fresh metadata-only session was requested separately
and still awaits approval. Unknown-native classification, the fresh-process SSL
factory, full ordered CLI/wizard uninstall and separately confirmed recovery
erasure remain required. No real host settings, keys, books, staging, commits or
reset credits changed; overall **35/48**, tasks 7.1/7.2/7.5 stay unchecked.

Separate pre-existing issue observed while integrating the new journal type:
restart's old capacity preflight omits directory receipts, and its old fresh-ID
preflight omits trust/directory IDs. This turn only added the new quarantine
namespace to the existing checks; broader corrections remain unimplemented
pending their own approval/regression scope. Journal publication still refuses
invalid history, but a restart could stop before discovering a conflicting
start ID. This is not claimed fixed by the quarantine work.

Integration checkpoint: SSL metadata continuation fixtures retain their
native observer capability. A fresh-process production factory for an exact
pending SSL-ownership pair is not yet wired. CLI repair/uninstall, first-install
interruption continuation, full close/stop/file/client/SSL ordering, explicit
native-unknown classification and separately confirmed recovery erasure remain
required. The default is still recovery retention; none of these gaps is an
accepted exception to tasks 7.1/7.2/7.5.

No task checkbox was changed; progress remains **35/48**. Reset credits, real
host resources and unrelated user edits remain untouched; no staging/commit.

## Historical summary after task 5.5 — 2026-10-04

**29/48 tasks complete.** Gates 1.2 and 1.4 now pass with observed scoped
cleanup; earlier entries below are chronological, not the current unresolved
status. Exact diagnostic CA/SSL-only user trust is retained until the approved
2026-10-30 expiry. Generation (3.1) and the narrow trust adapter (3.2) now have
software implementations; real adapter authorisation and complete installer
acceptance remain open. Renewal 3.3 and the explicitly approved A/B/C corrections
are now complete as software/isolated fixtures, not live renewal acceptance.
The two recovery fixtures and the production CLI asset-test expectation are now
fixed with separately approved test-only changes. Full default/production Go
and both CLI race suites pass. Block 3.3 is separately approved for code and
isolated fixtures, not real installation/trust/service changes. Current 3.3
default/production full Go suites and four cross-builds pass. The subsequent
continuation approved the test-only trust-helper deadline correction and the
isolated manifest block 5.4. Ten trust-fixture race repeats and final full affected
race pass WITHOUT exclusions. Production trust logic and real Keychain were not
changed by that correction. Personalised manifest 5.4 is complete as a native
capability with durable proofs, not an assembled installer or live acceptance.
The complete software block 4.1–4.5 is now implemented and fixture-tested,
including scoped transport and active-stream/session revocation. Add-in no-copy
pairing primitives 5.1–5.2 and test-only bootstrap security block 5.5 are complete;
wizard re-pair/assembled workflow integration remains pending (5.3 and workflow/UI).
The endpoint-transition decision for 2.4/7.2 and further implementation blocks still
need scoped approval under AGENTS.md. Continue approved testing and read-only
review without interpreting the overnight request as permission for new logic.
The 5% stop threshold applies to either usage window.

## 2026-10-01 overnight run

The user asked to continue approved work without questions until either Codex
usage window reaches 5% remaining. New logic beyond the agreed plan and real
security-sensitive trust changes are not inferred as approved.

### 1.2: final disposable-book cleanup verification

The approved history workaround is implemented. Live fragment delivery/removal,
read-back, shared storage between two open blank books, pane reopening and
marker-B manifest refresh after normal Excel restart pass. See
`docs/mac-setup-feasibility.md`.

The Mac locked at the final Don't Save action for the post-restart newly
created blank `Книга1`. Its save dialog was observed; final action unverified.
After manual unlock, inspect Excel and close only this disposable book without
saving if its dialog remains. Do not close existing user books or mark 1.2
complete before checking cleanup.

Other cleanup is complete: marker removal/read-back, own relay stopped, exact
probe manifest moved out of WEF to recoverable private ignored backup, default
Add-in build restored, original manifest unchanged, no trust changes.

### 1.4: separate consent needed; no broader trust

Diagnostic root prepared, not imported/trusted:

- CN: `Excel MCP Setup Probe 297d2615f8c81846de0a76f294bca10b`.
- SHA-256: `d56cd027e5e09bebc3d14500f4caa20ebf70f525b6416e0ac26bb48d2ea50e47`.
- Valid through 2026-10-30 18:07:50 UTC.
- Private files: ignored `.cache/setup-cert-probe-2026-09-30`.

Before actual user-domain SSL-only trust installation, obtain exact informed
approval (fingerprint, purpose, expiry, CA key consequences and retention/removal).
Earlier consent applies to `.cache/mac-live-11-6` only, which stays intact.
Explicit-anchor constraint tests pass but are not system-trust/Excel HTTPS
evidence. Production CA/trust tasks 3.1–3.3 remain gated.

### Approved foundation work completed

Tasks 2.1 and 2.2 have passing unit/race/vet checks and compile for Darwin amd64,
Linux arm64 and Windows amd64 (Windows setup backend explicitly unsupported;
legacy CLI is unchanged). The model codec is bounded, rejects duplicate/unknown
and case-aliased JSON fields, uses fixed redacted errors and exact IPv4 origin.

Private state uses no-follow anchored descriptors, owner/type/mode/link checks,
an OS installation lock (tested across processes and process exit), atomic
durable per-file publication, identity/content CAS and fail-closed interrupted
generation. It never opens or generates auth/recovery keys. Read-only open
creates neither the root nor lock. Directory/lock substitution is rejected.

Runtime+installation publication is intentionally not represented as an atomic
two-file transaction: interrupted/mismatched generations fail closed. Task 2.6
must add journal reconciliation before the complete workflow. Generic state
publish preserves the established endpoint; first-install bind-race replanning
must be implemented explicitly with proof that dependent service/manifest/
client/enrollment effects have not committed, per tasks 2.4/2.6. Do not use an
unconditional endpoint-change escape hatch for healthy installations.

### 2.5 completed; separate production test assumption to review

Managed `serve/mcp/doctor --config` use one validated runtime, refuse conflicting
endpoint/state/TLS/asset flags, ignore legacy credential environment overrides,
and check owner-only/no-follow auth/TLS/recovery paths without returning their
contents. Managed serve uses an existing-only pairing validator. Legacy manual
mode and the ten-tool public registry are unchanged.

Default full race suites (`setup/auth/cli/host`) pass. Targeted production-tag
managed tests pass, including embedded assets and no-book waiting diagnostics.
The full production-tag CLI suite found a pre-existing test assumption:
`TestServeCommandRequiresEmbeddedOrExplicitDevelopmentAssets` expects assets
not to be embedded even when built with `-tags production`; that single test
fails because production embedding is present. No production logic change is
needed/implemented for this result, and the existing test was not silently
weakened. A development-only guard or split test should be reviewed/approved
before changing it. Full production suite is **not** recorded as passing.

Full Add-in tests pass when loopback fixture listeners are allowed; the first
sandbox run failed transport tests solely with `listen EPERM 127.0.0.1`.
# Pure client adapters (6.1–6.4)

Completed common absolute stdio argv and pure Codex/Claude Desktop/Claude Code
configuration previews. No actual client settings were changed. Task 7.4 now
supplies authenticated registration observations and a separately labeled,
bounded initialization/tools-list probe; observations are not app identity or
ongoing liveness. Task 6.5 now supplies
protected backup/CAS/atomic publication primitives, tested only with isolated
fixtures. Full setup race/vet and bounded JSON/TOML fuzz runs pass.

Claude Code override discovery deliberately requires an explicitly confirmed
exact user `.claude.json` for non-default/ambiguous homes. Current official
override documentation does not unambiguously specify the relocated global
JSON path for every host/version. Do not infer one from the existence of a
default profile or from shell aliases, and do not run Claude against a real
profile just to discover it. Task 2.3 must supply the actual profile snapshot
and platform policy observations; known-file observations alone are not a
claim of complete MDM policy evaluation.

Mac client writes preserve bounded native attributes via descriptor cloning;
ACL-bearing/flagged files and unsupported clone volumes are refused for manual
review, not copied with weakened metadata. Twelve private client backups are
retained before further writes stop for explicit review. Partial/corrupt backup
reconciliation and cross-resource journaling are still tasks 2.6/7.2; do not
expose raw config/backup bytes in the later GUI IPC.

### Endpoint foundation: actual-start integration still required

Task 2.4 has tested real IPv4 bind/fallback and fail-closed startup policy
primitives. It remains unchecked: task 3.4 now supplies the normal-TLS plus
owner-authenticated installation identity verifier, but task 2.6/7.2 must prove
no endpoint-dependent effects committed before whole first-install replanning.
Do not turn the `firstInstall` workflow classification or a successful port
probe into an unchecked endpoint-change override; installed runtime publication
still freezes its origin. No real service or foreign process was changed.

### Effect journal foundation is not yet complete workflow recovery

Protected file-effect intent/commit storage and pure identity/content/native
metadata reconciliation are implemented and fixture-tested. Task 2.6 remains
unchecked. The client publisher now has a journalled prepared-publication
inode/native-metadata checkpoint and verified backup references, including
new-file metadata learned from actual preparation. Initial and later-generation
runtime/installation publication now has explicit private recovery with real
crash fixtures and bounded commit-proof history. Native service/trust effects
still need dedicated proof/adapters and failure injection.
The foundation is not exposed as a setup apply CLI/GUI and
did not modify actual client settings.

### Continuation checkpoint — 2026-10-01

OpenSpec progress: **11/48** completed. Tasks 6.1–6.5 and 7.4 are complete in
addition to the existing 1.1/1.3/2.1/2.2/2.5 foundation. Tasks 2.4 and 2.6 have
tested foundation code but are intentionally unchecked, with remaining wiring
listed above. No installer/public release/live trust acceptance is claimed.

Verification: full default Go suite; affected setup/auth/CLI/host/MCP/relay/
protocol race suites and vet; 486 Add-in tests, typecheck, lint and default
production build; strict OpenSpec validation. Journal decoding fuzz ran over
260,000 executions without a failure. Native Mac test builds and executes the
real production CLI for all three wizard command checks, without relay/tool
calls or owner credential regeneration. Ten-tool public probe validation now
explicitly excludes the larger unpublished canonical schema set.

The internal client effect boundary now durably records intent, backup and
prepared native identity before each of three adapter writes. It reconciles
lost commit receipts using that exact inode, preserves later external fixture
edits, and classifies backup/pre-publication failure as not-applied. Real
process-crash fixtures cover existing/new client files and initial/update
private-pair publication, retaining ID/origin and refusing substitutions or
disappeared formerly-existing files. This is not a
completed installer workflow. Real Codex/Claude configs, trust store and running
services were not modified in this continuation; temporary Go/test files stay
in ignored build/cache or test directories. No new commit was made.

Next: native service/trust journalling and endpoint/service identity integration,
then read-only discovery/plan/status. Those new logic blocks must be agreed
before implementation under the current AGENTS instruction; real trust still
requires separate exact-certificate approval, not broad installer consent.
Bootstrap/GUI remains behind final live-probe cleanup (1.2); real
narrow trust remains behind exact diagnostic-CA consent (1.4). The Mac was
locked, so final disposable-book close verification is still outstanding.

Latest software verification after private-pair update recovery: full default
Go suite, setup/CLI/host race suites and vet passed; the final targeted setup
race/crash run also includes preservation of the existing `serve.lock` and
untouched auth/recovery fixtures. Production cross-builds passed for Windows
amd64, Linux arm64 and Darwin amd64. Strict OpenSpec validation and diff checks
passed. Task 2.6 stays unchecked until native service/trust evidence is wired.

### Task 3.4 approved software block

The user approved installation-owned relay identity/status and LaunchAgent
generation/start/status, code and isolated tests only. Implemented the exact-path
plist publisher, bounded allowlisted launchd boundary, current-user GUI-context
checks, PID/owner-TLS identity correlation and single-bootstrap/read-only polling.
Healthy resources/shared multi-client relay are reused; unowned/edited plists,
stale/foreign jobs, interrupted receipts and unsupported metadata fail closed.
No native stop/kill/enable capability is provided by this block.

OpenSpec software progress is now **12/48**. Full default Go suite and affected
setup/relay/host/CLI/protocol/MCP race suites pass; final startup-delay fixtures
also pass under race. All 486 Add-in tests, typecheck/lint/default production
build, targeted managed production CLI, vet and strict OpenSpec checks pass.
Production cross-builds pass for Windows amd64, Linux arm64 and Darwin amd64.
Identity and legacy-metadata parser fuzz checks completed about 370,000 and
154,000 executions respectively without failure. Apple's plist parser accepts
the generated fixture. Full production CLI remains separately limited by the
previously documented development-only asset test; no claim of its full pass.

Restart policy is crash-signal-only and rate-bounded to one spawn per 30 seconds,
not a finite attempt counter. Fixed Go panic-as-crash plus hard zero core limit
are in the plist; normal validation/bind exits do not create a restart loop.
Neither actual launchd startup/relogin nor system/WebView trust is claimed from
fixtures. The native legacy table/Aqua context must still be verified in the
isolated Mac acceptance environment; non-API `launchctl print` is not parsed.

Task 2.6/7.2 must provide durable service-specific records/reconciliation behind
the required directory/file/start intent/prepared/commit callbacks, persist plist
ownership before startup and release the write-phase setup lock before HTTP
identity checks. The managed identity provider reloads current committed metadata
and needs that same normal lock; holding it through verification fails closed.
First-install whole-plan bind-race recovery (2.4) and native trust records remain
unfinished, not inferred from healthy endpoint identity.

The next proposed software block (dedicated service effect journal/reconciliation
within 2.6) was subsequently approved by the user's continuation. See the next
checkpoint. Real LaunchAgent/trust mutations still require their separate exact
authority. No new commit was made.

### Task 2.6 approved service journal software block — 2026-10-01

Implemented typed directory/plist/bootstrap records in the existing private
bounded journal, exact protected runtime/agent binding and single-boundary CAS.
The service accessor releases the OS write-phase lock between checkpoints;
pending intent prevents another master or a healthy-but-uncommitted job from
bypassing reconciliation. The native file adapter is an exact installation
capability, including explicit directory target binding. Existing shared
directories and healthy committed relays are unchanged, not adopted/restarted.

Recovery only observes and durably classifies. Plist publication can be proved
from the recorded prepared inode/native metadata. Start requires freshly
correlated native PID and normal owner-TLS installation/generation/origin proof;
plist bytes or `Loaded=true` are insufficient. Directory receipt is not ownership
of shared directory contents; lost mkdir receipt remains unknown, never inferred
from mode or repaired by deletion. Current unloaded state is not proof that a
bootstrap was never dispatched, so start not-applied is deliberately not marked
retry-safe. Old IDs/evidence cannot be repurposed, and no automatic replay/undo
or foreign PID stop was introduced.

The later approved workflow must persist plist resource ownership before start,
handle explicit resolution of unknown directory outcomes, and reconcile a
generation change during a pending bootstrap. These are fail-closed conditions,
not permission to erase/recreate directories or reinterpret an old receipt.
Native trust still needs its dedicated adapter/journal after gate 1.4; service
records never stand in for trust evidence. Task 2.6 stays unchecked, progress
remains **12/48**. No real service, trust, Excel book or selected client profile
was changed, and no new commit was made.

Verification for this block: final `go test ./...`, full affected setup/CLI/relay/
host/protocol/MCP race suites and vet pass, including cancellation during durable
checkpoints before mkdir/plist publication. Service-journal decoding fuzz completed
121,461 executions without failure. Production cross-builds pass for Windows
amd64, Linux arm64 and Darwin amd64. Strict OpenSpec validation and diff checks
pass. Add-in application code was not changed in this block; its previously
recorded 486-test/lint/typecheck/build evidence is not a new live acceptance run.

Next proposed software block: **3.5**, bounded graceful stop/restart for only the
proven installation-owned relay, code and isolated tests. Obtain approval under
the current AGENTS before implementing that new logic. Real native service/trust
acceptance remains separately gated.

### Task 3.5 completed software block — 2026-10-01

The user's “continue all blocks to completion” approves the remaining planned
software blocks; no per-block pause is needed. New out-of-plan logic or exact
real service/trust/profile/book changes retain separate authority requirements.
The 5% stop rule remains active for both usage windows.

Implemented bounded command/session admission drain with queued cancellation,
live ACK/result/recovery routes and durable UNKNOWN fallback before closure.
Read reconnect/replay is disabled during shutdown. Installation-owned stop and
explicit restart now have separate typed intent/commit receipts; both fresh
restart IDs and bounded journal capacity are checked before stopping. Native
bootout requires fresh owner-TLS PID plus unchanged exact plist/native service
proof. No arbitrary PID kill, forced restart, origin/config/key regeneration or
automatic replay was introduced. Pending/lost stop receipts block bootstrap.

Full Go suite, full affected setup/host/sessions race suite and final focused
race regressions pass, including actual HTTPS results during drain and real
writer exits before stop dispatch and before its commit receipt. Fixture tests
cover timeout, foreign port/TLS/PID, changed files, unchanged keys/recovery,
session continuity and absent-job no-op. Vet/strict OpenSpec/diff checks pass.
Production cross-builds pass for Windows amd64, Linux arm64 and Darwin amd64.
Task 3.5 is checked: **13/48**.
No actual installed service, trust store, user client config or Excel workbook
was changed by this software block. No new commit was made.

Next independent planned block: **2.3**, read-only discovery/plan/status. Gates
1.2/1.4 and public signing/live acceptance remain open, not bypassed by fixtures.

### Task 2.3 completed software block — 2026-10-01

Read-only discovery, effect preview and configuration-only status are implemented
for stable app/Excel locations and selected Codex/Claude Desktop/Claude Code
profiles. Ambiguity needs exact confirmation; observed overrides are explicit,
not inferred from a GUI's shell environment. Parent symlinks/owner/mode conflicts,
manual/malformed/pending private state and unowned/edited client entries block
planning without writes. Missing parent directories are diagnostic only.
Raw client contents, internal edits and credentials never enter serialized
preview/status. Existing installation ID/origin and protected file proofs remain
unchanged. Toolchains, client execution and authenticated connection evidence
are not prerequisite shortcuts. Full Go suite, affected setup/host/sessions/CLI/
relay race suites, vet, strict validation and Windows/Linux/Darwin production
cross-builds pass. Task 2.3 is checked: **14/48**. No new commit or real external
resource mutation was made. Next is the independent read-only CLI/JSON boundary
within 7.1; mutation/gate-dependent commands will not be faked as complete.

### Workflow design question retained for 2.4/7.2

Private-pair publication currently freezes origin/listen permanently. Native
LaunchAgent startup requires a committed runtime; a bind race can occur after
that commit, and an unloaded/failed PID=0 job cannot be stopped using 3.5's
positive owner-TLS PID authority. Before wiring automatic first-install whole-
plan replan, choose a durable unpublished-runtime/endpoint transition or another
explicitly reviewed design that proves no endpoint-dependent effects are
committed and does not weaken ownership or erase/recreate private state. Do not
silently permit endpoint mutation, adopt a foreign listener, or force bootout a
failed/unverified job. Existing installed endpoints continue to require repair.

### Task 7.1 independent read-only CLI boundary — 2026-10-01

`setup plan/status` now consume strict version-1 bounded JSON from owned stdin
and emit a single bounded non-secret response. Unknown/case-alias/duplicate
fields, injected executable plans/argv/secret fields/consent booleans are rejected
before discovery. Partial stdin is closed on parent cancellation or five-second
input timeout, without leaving a decoder goroutine. Output readiness means only
`ready_to_plan`; configuration is not promoted to live verification.

Mutating setup actions remain unexposed until effect approvals, gates and native
workflows are connected. Task 7.1 stays unchecked; progress remains **14/48**.
Full Go suite, affected setup/CLI/host/sessions/relay race suites and vet pass.
Subprocess injection/redaction and cancellation fixtures pass. Request decoding
fuzz completed 202,163 executions without failure. Strict validation/diff checks
and Windows amd64/Linux arm64/Darwin amd64 production cross-builds pass.
No real service/trust/client/book change or new commit was made.

### Task 7.3 completed software block — 2026-10-01

Implemented a reusable structured managed diagnostic collector and connected it
to the read-only `setup status` boundary. Protected explicit-CA TLS, exact fresh
owner relay identity, authenticated workbook session count, selected client
registration and unchanged owned WEF-file configuration are independent checks.
Names/active-sheet names, session/connection IDs, raw HTTP errors/config bytes and
credentials are not included in report IPC. No client registration/subprocess,
tool invocation, workbook selection or repair occurs during diagnostics.

Only a dedicated exact-fingerprint system SSL observer may supply trust evidence.
Imported-only certificates do not pass trust. The native trust observer remains
gated by 1.4/3.2; the current default explicitly reports CHECK_UNAVAILABLE, never
substitutes explicit Go roots for macOS/WebView trust. An unchanged manifest
is configured, not proof that Excel activated its current invitation/cache.
Unknown/unavailable/failed observations have fixed codes and next actions.

Full Go regression, setup/CLI race suites and vet pass. Tests include real
isolated HTTPS sessions/client reads, wrong SAN/owner/identity, bounded malformed
responses, cancellation, zero books, wizard/legacy labels, imported-only or
foreign trust observations, changed owned manifests and preserved private state.
The additional shared `setup status` HTTPS fixture also passes. Strict OpenSpec
validation and diff checks pass. Final focused diagnostic/status race tests and
production cross-builds for Windows amd64, Linux arm64 and Darwin amd64 also pass.
Task 7.3 is checked: **15/48**, 33 remaining.
No actual user trust/job/client/book change or new commit was made.

### Current native/design blockers — 2026-10-01

- Gate 1.2 functional evidence already passed, but the final owned blank-book
  cleanup remains unverified. Native read-only app inspection returned a locked
  Mac with automatic unlock unavailable. No book was saved/discarded/opened or
  closed by this check. User unlock plus observed cleanup is still required.
- Gate 1.4 requires exact new diagnostic CA SSL-only/user-domain consent. The
  pending question identifies CN Excel MCP Setup Probe
  297d2615f8c81846de0a76f294bca10b, SHA-256
  d56cd027e5e09bebc3d14500f4caa20ebf70f525b6416e0ac26bb48d2ea50e47,
  expiry 2026-10-30 18:07:50 UTC, and requested retention until expiry. Earlier
  approval for the different month-long Mac-live certificate is not reused.
- Automatic bind-race recovery in 2.4/7.2 still needs the design choice recorded
  above: a narrow first-install journalled endpoint transition and separate
  bootstrap-ownership proof for an inactive own job, or an explicit decision to
  require repair instead. No origin-freeze/positive-PID ownership guard was
  weakened. The pending design question must be answered before that new logic.
- Signing/publication and isolated clean-user/real-client acceptance remain
  separate gates. Neither fixture tests nor continued software authority grant
  signing credentials or permission for arbitrary native/external mutations.

### Native checkpoint and task 4.1 — 2026-10-01

Gate 1.2 is now checked: after unlock, read-only Excel Window-menu inspection
observed no disposable test book/save dialog, only the untouched non-test book.
The probe manifest is absent, original manifest hash is unchanged, recoverable
test copy retained, and diagnostic port has no listener. This verifies current
cleanup, not the unobserved historical last Don't Save click. Combined with the
previous functional results, progress advanced to **16/48**.

The user separately approved the exact gate-1.4 CA fingerprint above, only SSL
trust for 127.0.0.1 in the user domain, retained until 2026-10-30 expiry. The
effect was completed with the native constrained interface; the installed SHA-256
matches and exported trust has exactly sslServer + 127.0.0.1. Protected before/
after comparison proves unrelated user trust records unchanged. System evaluation
without explicit anchors passes both loopback leaves and all six negative
IP/DNS/purpose/sub-CA/basic cases. Evidence is in `docs/mac-setup-feasibility.md`.
**1.4 stays unchecked:** actual Excel WebView and replacement-leaf HTTPS are not
yet observed. Separate permission is pending for a new trust-probe manifest,
test relay and one unsaved blank book, with no forced host restart or interaction
with the currently open non-test book. No broad-trust fallback was used.

The previously approved software block 4.1 is complete: protected digest-only
registry, typed/redacted 256-bit invitations, fifteen-minute maximum TTL,
installation/origin binding, bounded retained histories, pending replacement/
cancellation and durable irreversible revoke. Existing auth/recovery bytes are
preserved. Initialization requires an existing private auth parent and cannot
adopt manual/orphan/corrupt/missing registry state. The publication ledger blocks
every unresolved intent across instances; acknowledgement/raw output follows
durable commit/read-back only. Recovery/reconciliation remains explicit task 7.5.

Native failure and actual child-exit fixtures cover intent, prepared bytes,
authority rename, commit/lost receipt and lock release. Full Go regression/vet,
setup/auth/CLI race plus final enrollment-specific tests/race pass. Strict JSON
fuzz completed 161,999 executions; Windows amd64/Linux arm64/Darwin amd64
production cross-builds and strict OpenSpec/diff validation pass. Sandbox-only
failed attempts (default cache access, uncached isolated module cache and denied
test listeners) were not interpreted as code failures; successful runs used
the existing module cache, project build cache and approved local test execution.
Task 4.1 is checked: **17/48**, 31 remaining. This code is not wired into public
endpoints/validators yet; tasks 4.2–4.5 remain open. No new commit was made.

The endpoint-transition design question for 2.4/7.2 is still pending; no frozen
origin, positive-PID ownership or journal guard was weakened. Public signing and
clean-user/real-client acceptance are also separate unresolved gates.

### Gate 1.4 WebView test — waiting for user host restart

The exact separate manifest/relay/one-blank-book test was approved, with no forced
Excel restart. Diagnostic assets/binary/state are isolated in ignored
`.cache/trust-live-1-4-3XRmEt`, not production dist or real installation state.
The new `excel-live-mcp-trust-probe.xml` has unique ID
399aafdb-55dd-49ee-96d0-d025bbb29d13, mode 0600 and unchanged read-back. The test
relay served the verified original diagnostic leaf at 127.0.0.1:33017; taskpane
HTTP 200/no-store is server evidence only. The native Home list did not show
the new Trust Probe even after one My Add-ins refresh. No cached alternative
tile was activated and no WebView trust result is claimed.

The sole created blank `Книга2` was closed without saving or a save prompt.
The non-test book was not saved, edited, closed or discarded. The own test relay
is stopped and the port has no listener. Original manifest hash and default
production assets remain unchanged; no new trust/settings effect occurred.
The exact new test manifest remains installed **only for the pending restart**.
After the user saves/closes their own books and restarts Excel, resume the
original/replacement-leaf test and then retire only this test manifest. Approved
CA/trust remains until expiry. Task 1.4 is unchecked; progress **17/48**.

### Gate 1.4 after user restart — manual activation needed

The user restarted Excel; the exact `Excel MCP Trust Probe` tile now appears in
Home → Add-ins in the sole new disposable `Книга1`. The original leaf read-back
matches and system-policy trust still passes 8/8 cases without changing trust.
Original manifest and production assets remain unchanged. Automated native
activation did not launch a WebView; all gallery tiles are labelled disabled in
accessibility, so no root-cause claim about Excel/certificate trust is warranted.
No other Add-in, user workbook or workbook API was used.

Next action is user activation of this exact test tile in `Книга1`, then observe
the diagnostic report and repeat with the already-prepared replacement leaf.
For that handoff only, the own loopback relay is running in terminal session
6717 and the owned test manifest/book remain available. Scoped marker/book/
relay/recoverable-manifest cleanup is still pending; CA/trust remains until the
approved expiry. Task **1.4 stays unchecked, 17/48**. No production trust logic,
broad-trust fallback or new implementation was applied.

### Native-control blocker on continuation — 2026-10-02

No test taskpane was observed after the user's continuation request. The latest
readable UI showed the sole disposable `Книга1`; automated activation remained
unreliable. The native Dock focus-management attempt returned Computer Use
`-10005: timeoutReached`; its effect is unverified. No unsupported UI automation
or settings/security workaround was used, and no HTTPS rejection is inferred.

Own relay session 6717 has now exited successfully and port 33017 has no
listener. The exact diagnostic manifest remains byte-identical in WEF for later
resumption; original manifest hash is unchanged. Current test-book/profile
cleanup remains unverified because native control failed. CA/trust and fixtures
are retained as approved. Gate **1.4 remains open, 17/48**, including both actual
WebView leaf observations and final scoped cleanup. The quota service is now
unavailable (last successful remaining: 87% five-hour, 27% weekly), so further
implementation is paused rather than assuming the 5% threshold can be monitored.

### Gate 1.4 completed and cleanup observed — 2026-10-02

Native focus was restored using an ordinary title-bar click. The exact developer
tile could be activated using gallery search → Tab → Tab → Return despite its
AX disabled label. The real Excel WebView loaded the original diagnostic leaf,
then loaded again after closing the pane and restarting only the isolated relay
with the prepared replacement leaf. Peer fingerprints match the two recorded
fixtures; marker history cleanup/write/reuse was observed with no new trust
prompt. No workbook API, unrelated Add-in or user book was used. System-policy
trust evaluation again passes 8/8 positive/negative cases, with no store change.
Detailed reports, versions and fingerprints are in `docs/mac-setup-feasibility.md`.

The own marker removal/read-back was observed. The exact disposable `Книга1`
save dialog was handled with Don't Save and Excel returned to its start screen.
Both own test relays exited successfully; port 33017 is free. The byte-compared
own Trust Probe manifest is absent from WEF and retained as a recoverable 0600
backup in `.cache/trust-live-1-4-3XRmEt`. Original manifest and production assets
remain unchanged. Approved CA/trust is retained until expiry. Gate **1.4 is now
checked, progress 18/48**; this is not production installation acceptance.

Quota reads recovered: at the start of this continuation, 77% five-hour and
25% weekly remained. Further work is bounded by fresh quota observations and
the required scoped approval for any new logic.

### Regression checkpoint and approvals needed — 2026-10-02

Full default Go, affected setup/auth/CLI/host/relay/sessions/MCP race suites,
vet/formatting, 486 Add-in tests, lint/type/protocol checks and default build
pass. Seven existing bounded fuzz targets pass without failure. Four production
Go cross-builds pass, and two native Darwin arm64 builds are byte-identical.
Results, commands, toolchain versions and hashes are recorded in
`docs/mac-setup-verification.md`. Default assets contain no diagnostic probe.
No new code, commit, real client configuration or native service/trust effect
was introduced by this regression block. Progress remains **18/48**.

The full production-tag suite still fails the known development-only asset
expectation; it is not recorded as green. Proposed approval scope: move that
development assertion to an explicitly non-production test and add an explicit
production legacy-serve embedded-assets assertion, keeping both behaviors
covered rather than skipping the failing case. No runtime logic change is
proposed for this test mismatch, and no test code was changed without approval.

Next independent implementation is task 4.2: atomic one-identity redemption and
authenticated enrollment status with concurrent claimant, TTL, cancel/consume,
lost-response, flush-failure and restart tests. This needs scoped approval
before coding; passing 1.4 is not that approval. Endpoint transition in 2.4/7.2
still needs the separate recorded design decision. Production trust tasks
3.1–3.3, real resource effects and public signing remain separately scoped.
During the overnight request, record these blockers rather than ask new
questions or infer broader authority. Do not consume quota with repeated
unchanged tests after the safe approved verification scope is exhausted.

Final strict validation passes for both active OpenSpec changes; diff/whitespace
checks pass. The last successful quota observation has **56% five-hour and 22%
weekly remaining**, so the 5% rule has not triggered. The continuation stops at
the scoped-approval boundary after the approved live/QA work, not at a claimed
usage limit. No automatic reset credit was used. All own live test relays and
bounded QA processes are finished; the test manifest is absent, its recoverable
backup remains, and the original manifest hash is unchanged.

### Task 4.2 completed software block — 2026-10-02

After the user requested continuation of the recorded next block, implemented
registry `Redeem` and authenticated `Status`. The exact typed invitation can
consume only once, strictly before expiry, for one taskpane-generated credential
identity. Active/revoked identities cannot be rebound to a new invitation.
Successful acknowledgement follows the existing durable protected publication;
status returns only `valid`/`revoked` after proving possession of the bound key,
without tokens/digests, writes or invitation-TTL extension. Unknown/malformed/
wrong-type keys are denied. Consumed invitations are never replayed, even by
the original identity; lost responses recover via status of the retained key.

Tests cover same/different concurrent claimants, forced cross-registry CAS,
strict final-nanosecond/expiry boundaries, cancellation/replacement/revocation,
history limits, unavailable/corrupt/foreign state, cancellation during load,
withheld success while publication is blocked, eight native failure checkpoints
and five actual writer-exit boundaries. Unresolved intent blocks authentication
in a fresh registry; a durable lost commit receipt is recoverable only by the
enrolled identity. Existing installation/owner/recovery bytes remain unchanged
and every authority/ledger/staging fixture contains digests only.

Full default Go regression, affected setup/auth/CLI/host/relay/sessions/MCP race
suites, vet/formatting and production-tag enrollment tests pass. The new bounded
redemption fuzz ran **446,014** executions without failure. Four production
cross-builds pass; fresh unsigned artifacts are in ignored
`.build/enrollment-4-2-ZsKa4n`, with hashes in `docs/mac-setup-verification.md`.
Task **4.2 is checked: 19/48**, 29 remaining. This is not an HTTP/SSE authority
or live bootstrap acceptance claim. No real auth/client/trust/service/book
resource or public MCP tool changed, and no new commit was made.

Next scoped block to approve is 4.3: owner-authenticated invitation/admin/status
endpoints and exact-origin bounded POST enrollment/status, with method/body/
rate/concurrency limits and fixed redacted no-store errors. Authority separation
and active-stream/session revocation remain separate 4.4/4.5 tasks. The endpoint
transition decision and known production-test split remain independently pending;
the 4.2 approval was not treated as approval for either of those changes.

### Task 4.3 completed software block — 2026-10-02

The user's continuation following the explicit 4.3 proposal was treated as
approval for that HTTP block. Managed serve receives the protected store
capability, without initialization, and exposes exact-origin bounded enrollment
and possession-bound status plus native owner-authenticated invitation/cancel/
revoke/redacted status. The reserved namespace bypasses generic dev-CORS and
redirect handling; no key-discovery endpoint, secret logs, auth regeneration or
public MCP tool was added. Limits are finite (4 KiB JSON, 60 admitted requests
per fixed minute and four handlers per independent browser/owner budget), with
five-second native read/write deadlines including early-denial body drain.

Full default Go and affected-module race suites, final focused HTTP race, vet,
formatting and targeted production checks pass. Tests cover native restart,
twelve HTTPS claimants producing one identity, slow/denied bodies, max-history
responses, strict input/auth/Origin negatives and sixteen injected HTTP durable
publication failures. HTTP status fuzz ran **193,192** executions without error.
Four production cross-builds pass; unsigned local artifacts/hashes are recorded
in `docs/mac-setup-verification.md`. Task **4.3 is checked: 20/48**, 28 remaining.

This is not scoped transport, active-stream revocation, a completed installer or
live Excel acceptance. No real client/trust/service/auth/book resource changed,
and no commit was made. The known full-production-tag test mismatch and endpoint
transition decision remain separately pending. Approval for the next linked
4.4–4.5 validator/stream/session block was requested asynchronously under
AGENTS.md. The user answered **finish only 4.3**; work stops at this completed
boundary, not because the quota threshold was reached. Neither 4.4 nor 4.5 was
started or checked. Latest observed remaining usage was 18% weekly and 72%
five-hour; no reset credits were used.

Read-only preparation for 4.4/4.5 identified the integration points, without
changing them:

- `relay.TransportHTTPHandler` currently validates a boolean bearer once before
  entering its SSE loop. Accepting scoped credentials here alone cannot close
  an already authenticated stream or establish a trusted credential/session
  binding; enrollment identity must come from protected validation, not JSON.
- `sessions.Registry.RegisterNew`/`Resume` own durable session continuity, and
  stale-connection `Disconnect` is already safe. Bind scoped registration,
  resume, stream and recovery exchanges consistently; preserve existing legacy
  owner/resume behavior and reject cross-identity access.
- Durable revoke needs admission/stream-race coverage: a stream attaching while
  revocation commits must not escape cancellation. An uncertain publication
  receipt must not leave an in-memory accepted authority running unchecked.
- Reuse disconnected/unknown-outcome journal semantics and preserve owner
  operation-status access. Do not implement revocation by removing whole
  session/recovery directories, replaying mutations, or widening Add-in
  authority to owner control/cursor/admin endpoints.

### Tasks 4.4–4.5 completed software block — 2026-10-02

After the prior "finish only 4.3" boundary, the next request "do everything you
can until the limit" was explicitly interpreted as approval of the proposed
4.4–4.5 block. It was not used to authorize a production-test rewrite, endpoint
transition, real trust/client/book effects or unrelated implementation.

An active enrolled key now authenticates only Add-in transport/recovery.
Owner-only control/admin/cursor/client paths reject it, and manual owner pairing
still works. New scoped sessions receive immutable digest ownership bindings in
the optional bootstrap-authority `session_bindings` field before registration
is acknowledged. Legacy continuity and operation/recovery formats stay intact;
foreign-key or legacy-session adoption is denied before reconnect changes state.

Durable owner HTTP revoke cancels matching request/SSE leases and disconnects
all dependent books before success. Queued mutations are cancelled; dispatched
mutations retain UNKNOWN/recovery status without replay, including after restart.
Other enrolled identities stay connected. Protected-state corruption/loss while
idle is detected by host maintenance (normally one-second interval). Publication
failure disconnects unacknowledged sessions and withholds resume credentials.
Bounds are 64 retained session bindings and 128 concurrent scoped HTTP/SSE leases;
there is no automatic pruning, authority resurrection or session-directory erase.

Full default Go regression, affected-module race, targeted production checks,
three repetitions of scoped native HTTPS scenarios, vet/formatting and strict
OpenSpec pass. All eight binding durability failures are covered. Enrollment
document fuzz including the new binding seed ran **466,197** executions without
failure. Add-in 486/486 tests, lint/typecheck/default build and four production
cross-builds pass; repeated native build matches. Artifact hashes and scope are
in `docs/mac-setup-verification.md`. Tasks **4.4–4.5 are checked: 22/48**, 26
remaining. No new commit or real profile/book/trust/service effect was made.

Observations for later review (not silently changed):

- Bootstrap store reads share the existing nonblocking installation lock. A
  concurrent independent protected-state access can be unavailable; enforcement
  remains conservative fail-closed. Owner admin and transport share one registry
  lock. Any different busy-lock/retry policy needs a separate scoped approval.
- The existing shutdown drain counts unresolved UNKNOWN tombstones until its
  bounded timeout, even after a credential cutoff. Status/recovery survives and
  no replay occurs. An optimization to exclude permanently expired tombstones
  was not approved or implemented as part of 4.5.
- The known full-production CLI asset-test mismatch and endpoint-transition
  decision remain independently open.

Next proposed software scope: tasks 5.1–5.3 (early fragment cleanup, separate
scoped/pending key storage with Web Crypto/read-back, enrollment/status/reconnect,
and managed taskpane statuses retaining the legacy form). Approval was requested
asynchronously under AGENTS.md; no work on that logic starts before an answer.
Real WEF/client/trust changes, new live acceptance and packaging remain separate.

Last successful quota observation for this checkpoint: **13% weekly and 44%
five-hour remaining**. The 5% threshold has not been reached and no reset credit
was used. The approved 4.4–4.5 implementation and verification are finished;
continuation is at the next scoped-approval boundary, not a claimed quota stop.

### Tasks 5.1–5.2 complete; 5.3 partial — 2026-10-02

The user answered "делай" to the proposed 5.1–5.3 software block. Early
fragment capture/removal, typed scoped/pending storage, bounded bootstrap HTTP,
status/enrollment/reconnect state machine and the taskpane binding are now
implemented. Full Add-in regression is 518/518, lint/typecheck/default build
pass. Detailed scope/negative-case evidence is in `docs/mac-setup-verification.md`.
Tasks 5.1/5.2 are checked: 24/48 at this checkpoint. No commit or real
book/profile/manifest/trust/client/service change was made.

Task 5.3 remains unchecked: its statuses and explicit advanced legacy form are
implemented, but an actual wizard re-pair action cannot be truthfully connected
before the setup pair workflow, managed manifest and native wizard exist. Do
not invent a deep-link scheme or label retry/profile forget as wizard repair.

Read-only integration review found a separate compatibility gap: Add-in
`readRangePage` calls `RelayClient.limits()` on owner-only `/v1/cursors`, even
for an ordinary small `get_range`. The scoped authority must not be allowed on
the old owner endpoint. The user explicitly approved a **separate session-bound
Add-in cursor transport** with owner cursor/control/admin authority preserved.
This approval permits its code/fixtures only, not real Excel/client/trust
changes or the unrelated full-production test/endpoint-transition fixes.

Latest quota observation was 11% weekly and 96% five-hour remaining (the
five-hour window reset naturally). No reset credits were used; stop at 5%
remaining in either window remains active.

### Scoped cursor compatibility correction completed — 2026-10-02

The user explicitly approved the separate scoped cursor correction. Native
`/v1/addin/cursors` now checks active enrolled authority, immutable session
ownership and current connection before admission and each store action. The
Add-in uses that route only after confirmed registration/resume. Old owner
cursor/control/admin paths are not widened. Bound cursors are memory-only,
session-isolated, one-shot, kind-bound and finite (32/book, 256 overall); TTL or
restart expires them, never replays workbook work.

Full final default Go regression, affected race, final scoped-cursor race x3,
targeted production, vet, Add-in 524/524, lint/typecheck/default build, strict
OpenSpec and four current-asset production cross-builds pass. Detailed evidence
and local artifact hashes are in `docs/mac-setup-verification.md`. No commit or
real book/WEF/trust/client/service change was made.

Status stays **24/48**: 5.1/5.2 complete; 5.3 remains partial until its actual
wizard re-pair action is wired. The existing Add-in transport scope covers the
new pagination exchange; this is an approved compatibility correction, not a
new public MCP capability or permission on the old owner cursor endpoint.
The known full-production asset-test mismatch and endpoint-transition decision
remain separately unresolved; 9.1/live installer acceptance are not checked.

Next proposed programming scope is **2.6**: effect journal, bounded private
backups and intent/commit reconciliation with failure/retry/changed-target
fixtures. This precedes safe personalised manifest apply (5.4). Approval was
requested separately under AGENTS.md; do not start it or touch real resources
without that approval. Latest observed remaining quota was 8% weekly/73%
five-hour, not a quota stop; the 5% rule remains active and no reset credit was
used.

### Approved 2.6 trust-journal software continuation — 2026-10-03

The user's latest continuation approved the proposed 2.6 isolated software
block above. Added a separate typed SSL trust collection to the existing private
bounded journal. It binds installation/runtime, the exact protected CA inode/
content and DER fingerprint, user domain, SSL hostname purpose, validity and
explicit target-matching consent. Dedicated no-follow reads validate the fixed
public CA only; no private key or real Keychain is opened.

The internal effect boundary records durable intent before a target-bound
compare-and-write adapter. It revalidates protected state after the unlocked
checkpoint, preserves existing broad/foreign settings, and commits only a
verified narrow SSL receipt. Native errors are redacted. Fake adapters and
native-file child-process crash fixtures do not constitute a production macOS
trust adapter or real trust change.

Recovery classifies only: exact recorded receipt = committed; later native edits
= conflict; lost receipt or partial import = unknown. Even not-applied is not
proof that native dispatch never happened, so it grants no automatic retry.
Fresh approved retries use new IDs; pending/obsolete intents cannot be bypassed
or repurposed. Shared capacity is checked before native mutation; all publishers
preserve client/service/trust histories. Client recovery preserves later config
bytes instead of restoring a whole-file backup. Auth/recovery fixture bytes are
unchanged after real process exits at each durable boundary.

Progress remains **24/48**. Task 2.6 is still partial, not a finished installer:
actual narrow trust receipt mapping/OS adapter is 3.2, and workflow ownership and
explicit unknown-outcome recovery still need 7.2/7.5. No real Excel, WEF, trust,
client configuration or LaunchAgent change, and no new commit/staging occurred.
The unapproved endpoint-transition decision and old full-production asset-test
mismatch remain untouched. Verification evidence is appended to
`docs/mac-setup-verification.md`.

Next proposed **separate software block: 3.1**, installation-specific CA and
30-day leaf generation/validation/private storage, with isolated unit/failure
fixtures only. It must be agreed under AGENTS.md before implementation; it does
not authorise actual Keychain trust, CA replacement, application configuration
or workbook changes. The 5% stop rule still covers both quota windows; no reset
credit was consumed.

### Approved 3.1 completed — 2026-10-03

The user answered "пиши" to the separate 3.1 software proposal. Unique
installation CA/server generation, exact 30-day-leaf validation and private
initial publication are implemented. The secure key source is not replaced by
test serial entropy. Opaque formatting/JSON redacts key bytes. Validation binds
the installation, CA/leaf profile and keys; read-only loading and healthy reuse
never regenerate missing/corrupt/expired recorded material.

The bounded durable receipt and one private staging directory preserve native
directory/file proofs. Atomic no-replace publication protects foreign targets;
only an exact fully prepared or already published bundle can be explicitly
recovered. Partial/unknown stages remain blocked without deletion, adoption or
new keys. Fault/lost-reply/concurrency fixtures and real child-process exits
verify these boundaries with unchanged auth/recovery fixture bytes.

Default full Go, affected race, targeted production TLS, vet, decoder fuzz and
four production cross-builds pass; details/hashes are in
`docs/mac-setup-verification.md`. Task 3.1 is checked: **25/48**. No real trust,
Excel, manifest, client or service change and no commit/staging occurred. Task
2.6 is still partial; 9.1/live gates remain open. The known full-production CLI
asset-test mismatch and endpoint-transition decision remain untouched.

Next proposed separate programming slice: **3.2**, the narrow macOS trust
adapter and isolated fake/native-boundary tests, without invoking a real
Keychain import/trust mutation. Obtain agreement under AGENTS.md before writing
that logic. Actual changes to a trust store still require separate exact
fingerprint/user-domain/SSL-hostname consent and OS authorisation; the completed
3.1 approval does not cover them. Renewal (3.3) and setup workflow/ownership
(7.2/7.5) are also not implicitly authorised.

Latest observed remaining quota: **94% weekly / 74% five-hour**. No reset credit
was consumed; the 5% stop rule covers both windows. This checkpoint is a scoped
approval boundary, not a quota stop.

### Approved 3.2 completed — 2026-10-03

The user approved two read-only/documentation Luna slices in parallel with the
main 3.2 source/fixture implementation. They separately accepted precise native
before/after checks and the no-concurrent-edit restriction through OS
authorisation because Apple's setter has no atomic CAS across the prompt.
That decision is now recorded in design/spec and the future user instructions.
It does not authorise a real certificate import/trust change in developer tests.

The Go adapter binds fingerprint/user-domain/SSL-hostname/consent, independently
reobserves native proof and integrates with the durable trust journal without
replay/adoption. The fixed bundled Swift boundary reads public DER only and
uses native persistent certificate identity/settings hashes and system SSL
evaluation. Native writes are exactly installation-CA import if absent and one
SSL rule via OS authorisation; no password collection, broad trust, unrelated
certificate write, trust deletion or domain restore was implemented.

Task 3.2 is checked: **26/48**, 22 remaining. Source compiles for Mac arm64/amd64;
pure native capability/policy/JSON/path tests and Go setup/race/production
subsets pass. Four Go cross-builds pass. Full Add-in tests pass 524/524. No real
Keychain, book, WEF, selected client profile or service changed. Native runtime
authorisation/clean-user trust acceptance and workflow packaging are still open.
The SDK's legacy-keychain API warnings are recorded, not suppressed.

Luna's coverage audit and future user guide are in
`docs/mac-setup-addin-coverage.md` and `docs/mac-user-setup-draft.md`; 5.5/9.6
remain open. Focused log-channel capture and executable no-workbook-settings
credential assertions are coverage gaps, not observed leaks. All four build
flags already have collective checks; the audit's initial claim was corrected.

The final full Go run found an **unrelated intermittent recovery test**:
`TestBaselineAttestationRoundTripAndTamperDetection` sometimes replaces a final
`A` with `A`, leaving the token unchanged. Isolated repeats failed 5/100. No
production recovery code was changed and no opaque token was printed. Separate
approval was requested to fix only this test and repeat 100/full Go checks;
until the answer arrives the test is untouched. The existing full-production
CLI embedded-assets test mismatch also remains separately unapproved/unfixed.
Task 9.1 stays open. See `docs/mac-setup-verification.md` for exact results/hashes.

Renewal (3.3), endpoint/workflow generation transitions (2.4/7.2), manifest (5.4)
and live mutations are not implicitly authorised by this source block.
Latest remaining quota: **88% weekly / 37% five-hour**, no reset used. The 5%
rule still covers both windows; this scoped pause is not caused by quota.

### Approved recovery test-only corrections completed — 2026-10-03

The user approved the baseline-attestation fixture correction and separately
answered "Да, исправь второй тест" for
`TestSetRangeTokenRejectsTamperingAndUnavailableKey`. The second old fixture
failed 7/100 repeats for the same reason: replacing a final `A` with `A` did not
tamper with the signed input. Both tests now guarantee a different canonical
signature suffix and explicitly check that the fixture changed. No production
recovery/authentication/CLI logic or opaque-value logging was added.

Both tests pass 100 repeats each, including 100 race repeats each. The full
recovery race suite, recovery vet, formatting, strict OpenSpec validation and
tracked whitespace checks pass. The final default full Go suite after both
fixes passes, including setup (67.126 s). Exact results are appended to
`docs/mac-setup-verification.md`. Progress remains **26/48**, 22 remaining;
test-fixture repairs do not complete a new installer task.

The old production-tag CLI asset-test mismatch was reproduced with only its
isolated fake-server test (no real server or user state mutation). It remains
unfixed: the test always expects missing development assets, while a production
build correctly embeds assets and reaches the fake server factory. A separate
development/production test split, preserving both asset-contract assertions
without skipping the production case or changing CLI logic, needs agreement
under AGENTS.md. Task 9.1, renewal/workflow/manifest and live acceptance remain
open. No real Keychain, workbook, WEF, client or service changes, staging or
commit occurred. Last observed remaining quota: **87% weekly / 28% five-hour**;
the 5% stop rule still covers both windows, with no reset credit consumed.

### Approved CLI test split completed; 3.3 approved — 2026-10-03

The user answered "продолжай" to the separate test-only proposal. The original
missing-assets refusal contract is now explicitly development-only; a production
counterpart checks actual nonempty embedded assets and fake-server start/wait
success without `--assets-dir`. The existing explicit-directory contract is
unchanged. No production CLI/embedding/host code was edited and no real server
was started by the new tests.

Each build-specific test passes 100 repeats and 100 race repeats. Full default
and production-tag Go suites now pass, as do both full CLI race variants, both
CLI vet variants and strict OpenSpec validation. Exact observations are in
`docs/mac-setup-verification.md`. The old production expectation mismatch is
resolved; earlier failures remain chronological evidence. Progress stays
**26/48** and task 9.1 stays open for unfinished installer integration. No real
Keychain, books, WEF, client configs or service changes, staging or commit.

The user separately answered "Да, реализуй 3.3 и изолированные тесты" to leaf
renewal five days before expiry/after offline startup, atomic publication and
live TLS reload while retaining CA and all pairing/recovery keys. Implementation
may proceed within that software/fixture boundary; it does not authorise live
installation or trust-store changes, endpoint-transition decisions or other
workflow blocks. Observed quota at this checkpoint: **86% weekly / 23% five-hour**;
the 5% stop rule still applies to both windows and no reset was used.

### Task 3.3 partial implementation and boundary decisions — 2026-10-03

The diagnostic descriptions below are historical, before the approved A/B/C
implementation. The subsequent completion entry is the current status.

**Follow-up agreement:** the user's subsequent «продолжай» approves the three
explicitly described corrections A/B/C below. Their scope is software and
isolated fixtures only. The read-only exception concerns installation metadata,
not authentication authority: existing durable enrollment CAS/revoke checks
remain unchanged. Planning artifacts now include this narrow continuation;
task 3.3 stays unchecked until implementation and regression QA finish.

The user separately approved immutable leaf-generation directories and an
exact journalled runtime switch. Implemented within that software/fixture scope:
pure five-day/offline renewal under the unchanged CA/key; native private
two-file generation publication/proofs; bounded strict receipts; exact explicit
recovery across leaf and private-pair checkpoints; optional runtime selector;
managed startup/hourly certificate controller; atomic in-memory TLS reload;
normal-path enrollment/identity continuity and worker shutdown coordination.
Unknown/stale/foreign data is retained/refused, never blindly replayed or
deleted. Legacy static explicit CLI remains unchanged.

The normal-path isolated HTTPS fixture confirms: a newly opened IP/no-SNI
connection sees the new leaf, scoped SSE stays open, an already-dispatched
mutation is unchanged through reload and completes by its original result,
and CA/bundle/owner/enrollment/recovery/session bytes are preserved. No real
Excel/Keychain/WEF/client profile/service mutation, staging or commit occurred.

**Open decision A — TLS-only pending publication and scoped continuity.**
A one-off fault at `pair:runtime.json:after` confirms that auth/key bytes stay
unchanged but the ordinary fail-closed enrollment view cancels its active lease
and disconnects one bound test session. The proposed exception is a read-only,
exact-proof stable installation/auth view **only** for that TLS-only pending
publication, without completing/replaying it. Ordinary runtime/status must
stay unavailable until explicit recovery; edited/foreign/missing auth and
other pending changes still fail closed. This is a distinct security/continuity
decision, not implied by a generic overnight continuation. An async agreement
request is outstanding; the exception has **not** been implemented.

**Open decision B — resumed-handshake expiry.**
Go's TLS 1.3 PSK path skips `GetCertificate`. A verified-CA HTTPS probe starts a
connection one minute before leaf expiry, advances the server/provider clock
to one minute after expiry and leaves the client's verification clock two
minutes behind. The provider rejects its expired leaf directly, but the next
connection succeeds with `DidResume=true`. No TLS verification bypass is used.
Proposed fix: per-handshake `VerifyConnection` validation of current leaf/CA
time bounds, preserving session resumption, live requests, fixed diagnostics
and legacy CLI. A separate async agreement request is outstanding; that logic
and its permanent regression tests have **not** been implemented.

**Additional helper correction C — default UTC clock.**
The generic `NewTLSCertificateProvider(material, nil)` chooses `time.Now`, whose
location is `time.Local`, while the strict timestamp contract requires the UTC
location. A separate fresh-material probe confirms constructor refusal even
with a currently valid pair. The managed controller already wraps its clock in
`.UTC()` and is not affected. Proposed correction: normalize the provider's
default clock to UTC and test constructor/full selection/reload without an
injected clock; no CA/auth/TLS bypass or date-policy relaxation. This tiny
software correction has not been implemented and still needs scoped agreement
under AGENTS.md. Record it with A/B before the next implementation block.

The two boundary observations were reproduced in a temporary test overlay, not added as
green regression coverage for the desired behavior. Diagnostic sources and
overlay are in `/private/tmp/excel-mcp-3-3-diagnostic.K0jpG9`; the command used
`go test -overlay <overlay.json> -count=1 -v ./internal/setup -run '^TestDiagnosticTLS'`.
It passed because it reports the current behavior, **not** because the findings
were fixed. Preserve that distinction in the next review.

Current regular default/production Go suites and affected-module race pass;
normal managed integration has 10 production race repeats, strict receipt
codec/selector tests pass, bounded receipt fuzzing and four CGO-free production
cross-builds pass. Exact timings/hashes are in `docs/mac-setup-verification.md`.
Task 3.3 remains unchecked and overall progress is **26/48**, 22 remaining.
Do not begin another logic block or check off 3.3 before decisions A/B/C and
their required regression/QA work. The 5% stop rule still applies to either
window; no reset credit was used. Latest observed remaining quota at this
checkpoint: **79% weekly / 64% five-hour**. A pause for these decisions is an
authority boundary, not exhaustion of quota.

### Task 3.3 completion and new fixture-only agreement request — 2026-10-03

The subsequent «продолжай» approved the previously described A/B/C corrections.
They are implemented and regression-verified: exact-proof read-only TLS-only
pending installation view for enrollment with fresh durable auth CAS/revoke;
full/resumed TLS expiry guard without disabling resumption; UTC default clock.
Ordinary runtime/identity remain blocked pending explicit recovery. Twenty
first/later renewal checkpoints preserve leases/bindings without replay, while
independent durable revoke still closes them; eleven tampering cases refuse.
Task 3.3 is checked: **27/48 complete, 21 remaining**.

Default/production Go suites, three focused TLS/auth race repeats, ten production
host/CLI race repeats, vet and four CGO-free production builds pass. Full affected
race failed only in the existing trust-helper subprocess fixture at its 3 s
deadline. Ten isolated repeats reproduced two deadline failures. A temporary
diagnostic obtained correct public replies in all sixteen executions, but two
took 4.136/4.139 s; the specific macOS startup-delay source is not established.
The complete setup race with only that exact test skipped passed. Full race is
therefore **not** claimed green; 9.1 stays open. Evidence, commands, timings,
probe location and build hashes are in `docs/mac-setup-verification.md`.

Requested separate agreement: test-only deadline 8 s (matching the existing
production observe budget), elapsed bound deadline + 1 s, keeping the 200 ms
hang case, followed by ten repeats and full race. Do not edit native trust
logic, real Keychain or test budgets before the user's answer. The next 5.4
owned-manifest code/fixture block has also been proposed separately and is not
yet authorized. No real Excel/trust/service/client resource, staging or commit
was changed. The 5% rule remains active for both windows; latest observed
remaining quota is **76% weekly / 45% five-hour**, with no reset credit used.

### Timing fixture approved; native manifest 5.4 completed — 2026-10-03

The subsequent «продолжай» explicitly answered the prior two-scope proposal:
test-only 8 s fixture deadline/deadline+1 s elapsed bound, keeping the 200 ms
hang case; AND native personalised manifest generation/install/update with
isolated fixtures. Neither scope authorized real Excel WEF, Keychain, workbook,
client or service changes. No subagents, staging or commit were used this turn.

The timing fixture passed ten race repeats (56.683 s), then full affected race
passed without exclusions. Native manifest 5.4 now has exact installation-owned
path/UUID, canonical escaped XML, runtime origin and temporary invite fragment,
`0600` anchored no-follow publication, private ownership collision refusal,
unchanged reinstall, explicitly issued fresh-invite revision update and no
credential/recovery/pairing rotation. Its typed capability uses the existing
bounded journal with durable prepared native proof; XML/secrets are not journal
fields. A same-lock native enrollment reader rejects unresolved authority.
Directory creation is final `wef` only under an existing safe Office parent;
other manifests/directories are preserved, not adopted or broadly cleaned.

Thirteen top-level manifest tests/negative fixtures, final ten focused race
repeats, full default/production Go suites, final full affected race without
exclusions, vet, decoder fuzz, Add-in 524/524, lint/typecheck/default build, four
production cross-builds and strict OpenSpec validation PASS. Commands, exact
timings, limitations and hashes are in `docs/mac-setup-verification.md`.
Task 5.4 is checked: **28/48 complete, 20 remaining**.

This closes the native manifest capability, not 7.* orchestration, wizard re-pair
5.3, security/integration 5.5, native GUI/packaging 8.* or new live acceptance.
The later approved workflow must separately publish the returned exact resource
stamp in the private installation pair before reporting setup completion.
Unknown receipt does not authorize adoption or replay. Missing Excel-container
parents remain a prerequisite/manual-review result, not recursive creation.

Proposed next scoped block: **5.5 regression/security tests and default-build
checks for existing managed bootstrap/taskpane and temporary-invite manifest**,
without production-logic changes or real resource mutations. A newly found
production bug would require its own agreement before a fix. Do not start new
logic from the overnight instruction alone; await this scoped answer under
AGENTS.md. The endpoint-transition decision 2.4/7.2 remains outstanding.
Both 5% rules remain active; final observed remaining quota **73% weekly / 81%
five-hour**, no reset credit used. Stopping here is for the next scope's required
agreement, not because the quota threshold has been reached.

### Approved test-only security block 5.5 completed — 2026-10-04

The subsequent «продолжай» approved the prior proposed 5.5 regression/security
scope WITHOUT production-logic or real-resource changes. No subagents, staging
or commit were used. The new taskpane tests execute actual early HTML bootstrap,
actual main entry and actual metadata identity in synthetic fixtures. Thirteen
lifecycle scenarios capture console/UI and observe both document/workbook
settings APIs, direct writes and replacements, with positive controls. They
cover successful/reused/pending/lost-response paths, expiry/revoke, hostile
errors, denied storage/crypto/history, explicit manual owner submission, forget
and shutdown. No credentials enter workbook settings, rendered/logged values
or request URL/referrer; browser-profile storage and protected POST/header are
the intended credential boundaries, not falsely claimed secret-free.

Generic manifest and compiled assets reject credential-shaped literals. The
clean-build test injects/restores synthetic actual `VITE_*` environment canaries
and jointly disables all four diagnostic/integration flags. Generated managed
XML has only the intentional temporary invitation in its exact SourceLocation
fragment; permanent owner/Add-in input is rejected and real logger formatting
is redacted. Prior 5.4 native ownership/0600 fixtures remain unchanged.

Final subset 64/64, full Add-in 540/540 (zero skips), lint/typecheck/default
build, full default/production Go suites, ten focused manifest race repeats,
both vets and four production cross-builds PASS. Binary SHA-256 values match
the preceding final 5.4 artifacts exactly. The initial typo in a newly added
phase assertion was corrected only in that test; production code was untouched.
Commands/provenance/limitations are in `docs/mac-setup-verification.md`.
Task 5.5 is checked: **29/48 complete, 19 remaining**. No new live Excel/WEF,
Keychain, service, client, native trust or GUI acceptance was run or claimed.
Full affected race is not newly rerun; the prior unexcluded 5.4 evidence is
retained. Task 5.3 and 7.*/8.*/9.* are not closed by this regression block.

Next candidate: resolve the already recorded **2.4/7.2 first-install bind-race
transition** before implementing its missing workflow. Choosing a new port
after private runtime publication requires an explicitly reviewed durable
transition/own-inactive-job proof; immutable installed origins and existing
positive TLS/PID ownership checks must not be weakened. No such logic is
approved by this test-only answer. Seek scoped agreement before implementing
the next logic block, per AGENTS.md. Both 5% rules remain active; latest observed
remaining quota **70% weekly / 100% five-hour**, natural window reset, no reset
credit used. Stopping for required scope/design agreement, not quota exhaustion.

### Remaining planned programming approved; task 2.4 completed — 2026-10-04

The user explicitly said «делай, пункты до конца согласованы». Remaining planned
programming blocks are approved, without blanket authority to mutate real
Excel/WEF/Keychain/client/service resources or sign/publish releases. New
material scope outside that plan still requires agreement. No subagents were
authorized or used this turn; no staging/commit was requested or performed.

Task 2.4 is checked: **30/48 complete, 18 remaining**. The old post-publication
endpoint-transition question is avoided, not answered by weakened ownership:
reserve the actual TCP4 socket BEFORE private runtime publication, rederive the
whole unpublished preview on address-in-use, then transfer one retained fd to
managed serve through an owner-only, exact-native-identity Unix socket. A
30-second private intent binds the exact runtime hash; durable consume precedes
ACK, so a lost reply cannot issue the fd again. Ordinary restarts bind the
immutable origin; interrupted/expired/corrupt intent fails closed for explicit
workflow reconciliation. No unverified/inactive foreign job is stopped.

Claims occur before TLS startup maintenance. Existing owner-authenticated
TLS/PID readiness remains mandatory; receipt/FD possession does not prove it.
Software unit/negative/subprocess/race, full default/production suites, affected
vets, four portable builds and strict OpenSpec pass. Exact timings/hashes and
remaining host limitations are in `docs/mac-setup-verification.md`. Task 7.2
remains open for end-to-end orchestration; new live acceptance is not claimed.
Continue task 2.6 and the remaining approved programming without a new approval
pause. Both 5% stop thresholds remain active; last observed remaining quota at
this checkpoint: 66% weekly / 75% five-hour, no reset credit used.

### Approved software task 2.6 completed — 2026-10-04

Task 2.6 is checked: **31/48 complete, 17 remaining**. Exact committed effect
receipts plus fresh native proof now publish private ownership for clients,
manifest, plist and narrow SSL trust. Unknown/import/hash-only/unowned-no-op
facts do not adopt resources. Nine injected private-pair failures preserve
external targets and resume only recorded metadata, without replay or key
rotation. Healthy repeats write nothing; superseded/changed receipts refuse.

Cross-resource generation continuity is implemented within this journal block:
historical service/trust hashes use protected committed pair history, not a
newer leaf reconstructed at the old generation. Observation-only classification
updates the head generation, not original dispatch proof. Uncommitted service
dispatch across a generation change remains forbidden; the original stale-TLS
regression is retained unchanged. Native manifest lost commit may be classified
only by its exact prepared inode. Private ownership is not live readiness.

Full default/production Go suites, full affected race without exclusions,
final three resource race repeats, affected vets, four portable builds and
strict OpenSpec pass. Exact results, test ordering and hashes are in
`docs/mac-setup-verification.md`. No Add-in code/assets, real Excel/WEF, Keychain,
client, service, signing/publication, subagent, staging or commit changed in
this block. Remaining planned workflow/CLI/GUI blocks are already approved;
continue without a new authority pause unless materially new scope is needed.
Both 5% stop rules remain active; latest observed remaining quota here:
64% weekly / 62% five-hour, no reset credit used.

## Approved block 6.6 completed — 2026-10-04

The additive selected-client backend is complete as software: all 64 existing/
later selections preserve deselected client entries; healthy reselection writes
nothing. Locally derived opaque approval, all-source/policy rechecks, exact
journalled missing-component mkdir receipts and resource publication preserve
TLS/pairing/recovery and unrelated prerequisite resources. Shared profile
directories are never adopted as uninstall-owned data. Unknown directory
outcomes require explicit observation-only classification, not automatic replay.

Progress is 32/48. CLI/complete workflow/GUI integration remains 7.1/7.2/8.x;
opaque approval is only a foundation, not authority reconstructed from JSON.
The listener's native temporary root no longer depends on GUI/launchd TMPDIR;
separate-process fixture verification passes with distinct temporary roots and
the same strict owner/identity/endpoint checks. This is not a real launchd test.

Full affected race, focused final 64-transition selection, both affected vets,
four portable production builds and strict OpenSpec pass. Earlier full default/
production setup suites and their ordering relative to final test additions are
recorded explicitly in `docs/mac-setup-verification.md`. No real host resources,
subagent, signing/release, staging or commit changed. Continue all already
approved planned programming blocks. Latest remaining quota: 61% weekly /
38% five-hour; both 5% stop rules stay active, reset credits unused.

## Approved owner workflow foundations and trust correction — 2026-10-04

All remaining planned programming points are approved; continue without another
scope pause between them. Additional actual Keychain/WEF/service/client changes,
clean-user/VM and signing/publication acceptance still need the required exact
resource/environment authority. Progress remains 32/48: 5.3/7.1/7.2/8.1 are
partial, not checked by their new foundations.

Implemented additive two-phase `setup apply`, invitation-only two-phase
`setup pair`, and first-install private/TLS/fresh-auth preparation. Native
capabilities are held by the owner child, not reconstructed from public JSON
plans or booleans. Real separate-process fixtures retain protected keys and
refuse invalid/stale/changed targets, cancellation, third frames and sensitive
payload echo. Re-pair changes only pending invitation/owned manifest, retains
active credentials and never silently initializes a missing enrollment ledger.
Crash/expiry inside publication retains truthful receipts without replay.

A new read-only fixture confirmed that native trust ownership observation tried
to reacquire the caller-held installation lock. The user explicitly approved
fixing this boundary. Implemented a private local-native held-state observer
with fresh before/after snapshot, CA/public-chain and helper identity checks;
it cannot write trust. Positive journalled ownership and negative substitution,
closed-state/nil-state/write-attempt fixtures pass, including race ×3. No real
Keychain/helper operation was performed. The original generic reentrant observer
still fails closed, rather than receiving an unsafe lock bypass.

Partial Swift wire parsing compiles for both Mac deployment-target architectures
and passes in-memory fixtures. It is not the promised native launcher/process
bridge, so 8.1 remains open. Full combined verification is recorded in
`docs/mac-setup-verification.md`; no stage/commit or subagent was used. The 5h
window reset automatically, not through a reset credit; latest remaining quota
at this checkpoint is 95% five-hour / 55% weekly. Both 5% rules stay active.

## Approved first workflow trust/service foundations — 2026-10-04

Implemented the native first-install continuation after private preparation:
separate exact SSL consent/evidence/ownership; journalled final LaunchAgents
directory and owned plist; one-shot retained TCP descriptor startup with fresh
trust/protected-prerequisite checks and launchd + owner TLS + durable consumer
PID correlation. The original approved preview bounds every phase; no live
Keychain/service authorization is inferred from the programming approval.

Lost bootstrap replies retain known descriptor consumption and unknown service
intent, without stopping a possibly running relay, replay or credential rotation.
Faults/cancellation/expiry/native substitutions and cross-process transfer with
different TMPDIR pass fixture/race/production tests. Complete CLI first-install,
enrollment/manifest/client continuation and native launcher still remain; task
7.2 and the total 32/48 count are unchanged. Detailed test ordering is recorded
in `docs/mac-setup-verification.md`. No new question is blocking these approved
programming stages. Latest remaining quota: 77% five-hour / 53% weekly.

## Add-client approval-expiry issue — repair approved and implemented

A temporary isolated audit fixture confirmed that `ApplyApprovedAdditionalClients`
does not recheck the original consent after effect-ID entropy: if the injected
reader advances the clock to preview expiry, it writes the selected client's
config and only then returns the later approval rejection. Audit command:
`go test ./internal/setup -run '^TestClientExpiryBoundaryAudit$' -count=1 -v`;
PASS as a diagnostic reproducer, 0.977 s, not an acceptance test. The temporary
test accepting the reproduced bad behavior was removed after recording evidence.
Only temporary native profile/private metadata were used; no real client changed.

Separate approval under AGENTS.md was received to guard consent/cancellation
after entropy and at durable file checkpoints, including before target
publication, and add permanent negative regression tests. The implementation
now checks the original bounded approval after ID generation, around durable
intent/backup/prepared/commit checkpoints and immediately before native config
publication. Clock rewind cannot renew consent. Known completed file writes
remain visible if a later guard fails; no rollback or replay occurs.

Default focused additions pass (38.900 s); the new entropy/checkpoint regressions
pass (6.462 s). Production add-client/setup boundary coverage passes (setup
57.086 s; CLI 6.074 s). Expanded add-client/setup apply/client uninstall race
verification passes three repeats (248.543 s). This closes the recorded defect, not the full first-install
client continuation or tasks 7.1/7.2. No real client settings were changed.

## Approved native launcher/packaging checkpoints — 2026-10-04

Software tasks 8.1 and 8.5 are now complete, total **34/48**. The thin AppKit
launcher uses only the native fixed child, bounded nonblocking pipes, one
correlated approval + EOF, delayed truthful outcome, fixed/redacted UI copy and
owned-child cancellation. Fixtures do not run the real setup/trust helper or
show the test window. Both complete Mac deployment-target launchers link.

Both self-contained local-test app bundles/zip archives have reproducible bytes,
complete checksum manifests, actual CPU/minimum-OS metadata and notices. Existing
Go crossbuild passes after using the already cached pinned Go module instead of
the failed remote fetch. No artifact was installed, trusted, signed or published.
Task 8.6 has a mock-verified opt-in candidate signing/notary/stapling/assessment
pipeline and an actual read-only packaged-source plan, but remains open without
credentialed artifact verification. Full first-install/repair/uninstall and
detailed native UI/live acceptance remain open; do not infer those from 8.1/8.5.

Full default/production/affected race, both vets, Add-in checks/540 tests,
crossbuild and strict OpenSpec/whitespace pass at the documented intermediate
checkpoint. No stage/commit, subagent or real host resource mutation occurred.
The 5h window reset automatically; reset credits were not used. Latest remaining
quota: 93% five-hour / 46% weekly. Both 5% stop rules stay active.

## Approved client-only uninstall/repair foundations — 2026-10-04

Task 7.5 remains partial, total **35/48**. Implemented read-only client entry
provenance from exact installation receipts/private before-images, bounded
one-shot client-only removal and a separate metadata-only repair after a proven
committed removal. No whole-file restore, missing-target adoption, extra client
configuration write, directory cleanup, service/trust operation or recovery
erase is provided by these phases. Unknown external effects require explicit
classification before repair; private publication retains exact recorded
generation recovery without replaying a config write. Real host authority and
full uninstall/repair ordering remain separate planned work.

The user requested subagents; simple Luna tasks supplied basic fixture tests and
a short coverage note. Parent review corrected assumed fixture resources and
an inaccurate documentation command flag; no production defect was inferred
from those mistakes. Parent handled the guard/receipt logic and adversarial
tests. Results are in `docs/mac-setup-uninstall-coverage.md` and
`docs/mac-setup-verification.md`; no task checkbox was closed prematurely.
The add-client consent-expiry issue awaited separate approval at this historical
checkpoint; its subsequently approved repair is recorded above. No actual
client/WEF/Keychain/service mutation, signing/publication or
stage/commit occurred. Latest remaining quota: 58% five-hour / 41% weekly;
reset credits unused, both 5% rules active.

## Approved exact SSL removal review/consent foundation — 2026-10-05

Read-only review derives an unchanged narrow SSL record from the latest committed
trust receipt, exact resource stamp, protected CA inode/content/DER fingerprint
and fresh native observations. Edited/broad/foreign/missing records remain
manual-review metadata; they are not removed, adopted or forgotten. Historical
anchor expiry is not current TLS readiness and does not allow new trust.

A separate native owner session now previews the exact fingerprint/record digest,
user-domain SSL server scope and original 15-minute lifetime. Correlated approval
requires acknowledgement of the already-approved no-concurrent-edits limitation
for the exact certificate during future OS authorisation; no global Keychain CAS
or lock is promised. Decline, expired/changed proof, copied-session races and JSON
scope/correlation tampering cannot grant approval. JSON cannot create its native
capability. This phase dispatches no write or OS authorisation. A future writer
still needs a durable removal intent, fresh approval/proof checks and explicit
unknown-outcome reconciliation, not install-receipt reuse or automatic replay.

Parent corrected its own fixture's plain initialization to journalled state, not
the production ownership check. Simple Luna projection/choice tests and coverage
note were reviewed. Final SSL contract race checks pass three repeats (82.955 s);
production SSL/add-client/apply selection passes (setup 80.553 s; CLI 9.040 s).
No task checkbox was closed; progress remains 35/48.

## Approved first-client and ordered Go workflow continuation — 2026-10-05

The original native first-install consent now continues through selected
client files after successful trust, owned service/start and manifest phases.
Native source snapshots and client selection are retained; consent expiry is
not rebased. Fresh protected keys/TLS, exact trust, service plist/PID, owned XML
and committed enrollment guard client-file publication. An already-redeemed
enrollment is valid and is not reissued. Owner HTTPS checks run without the
installation lock; the local-native read-only helper path retains exact fresh
checks under the held lock.

The Go orchestration now connects these phases through a separate owner SSL
decision callback showing the exact certificate, original expiry and native
no-atomic-CAS limitation. Refusal or a failed phase blocks dependencies and
keeps its own honest progress, without automated retry/rollback/rekey. The
result reports configuration waiting for activation, not an open workbook or
an AI-client connection. The existing two-frame CLI/Swift protocol is unchanged;
full first-install IPC/GUI and explicit interrupted-install continuation remain
planned. Do not treat a generic effects choice as certificate consent.

The scoped first-client selection passes (108.943 s), initial first-client race
selection passes three repeats (477.115 s), and additional native/enrollment/
prepared-prerequisite cases pass (8.341 s). Ordered workflow/public-input tests
pass (6.304 s), and workflow plus additional cases pass three race repeats
(127.239 s). Full vets, strict OpenSpec/whitespace and three-target crossbuild
pass. Collected full default Go passes (setup 532.798 s; CLI 19.106 s; host
25.738 s), and full production passes (setup 532.771 s; CLI 25.850 s; host
28.021 s). CLI/host/auth/relay race passes (CLI 36.756 s; host 30.164 s;
auth/relay cached). Add-in lint and all 540 unit tests pass. This is
intermediate software evidence, not closure of final 9.1 or a live gate.

Only simple Luna public-input tests/coverage were delegated; parent wrote the
production logic and adversarial fixtures. Parent corrected two test-fixture
assumptions, without weakening production checks. No real Keychain, workbook,
WEF, selected client profile, service, signing/publication or commit changed.
Tasks 7.1/7.2 stay open and progress remains 35/48.

## First-install IPC checkpoint and diagnostic approval — 2026-10-05

The CLI child and Swift wizard now connect the approved first-install native
workflow through separate effects and exact-certificate SSL decisions. Only
the second decision authorizes SSL trust; it preserves the original deadline
and requires acknowledgement of the no-concurrent-trust-edits restriction.
Endpoint reservation, one-shot authority, bounded frames, redacted metadata
and honest partial progress are fixture-tested. A successful frame means
configuration waiting for activation, not a live workbook/client connection.
The detailed evidence and remaining integration limits are recorded in
`docs/mac-setup-first-ipc-coverage.md` and `docs/mac-setup-verification.md`.

Latest full Go suites are not green. Default failed during the service-start
fixture for `TestFirstManifestInterruptedStagesKeepDurableProgressWithoutReplay`
(`manifest-prepared`, `ErrServiceOutcome`, 506.982 s); production failed during
the service-start fixture for
`TestFirstClientsLocalNativeTrustUsesHeldLockWithoutApplyOrPrivateKeys`
(`ErrServiceOutcome`, 486.362 s). Twenty default repeats of both scenarios
passed (206.912 s), but fifty production repeats of the native-trust/client
scenario failed (83.535 s), this time inside the client phase with
`ErrClientFileOutcome`. The cause remains unknown. These are intermittent
failures, not grounds for accepting full-suite stability or weakening guards.

Pending separate approval: a bounded test-only diagnostic block reporting
phase/checkpoint names and known committed/pending receipt flags, without
keys, invitations, client contents or raw native payloads. Production logic,
timeouts, retry policy and real host settings would remain unchanged. Use
that evidence to identify the precise failing boundary; propose any resulting
logic fix separately. Do not infer that the new IPC path caused the failures.

No task checkbox closed; progress remains **35/48**. Planned repair/uninstall,
interrupted-install continuation and detailed profile UI are still open.
No real Keychain, workbook, WEF, client settings or service changed; no
staging/commit occurred. Latest quota: 71% five-hour / 28% weekly remaining;
both 5% stop rules remain active and reset credits are unused.
