# Mac setup verification checkpoints

## Guided service update and Excel activation — 2026-11-03 Moscow

Approved software block 19 fixes the observed stale service: its taskpane was
HTTP 200 with the old light layout, while both icon paths returned 404 even
though the owned manifest already referenced them. A current on-disk app alone
does not update a running process.

The wizard now compares taskpane HTML and local bundled assets through bounded,
CA-verified GETs against its current embedded build. Missing/different resources
produce `ASSETS_OUTDATED`; an unavailable observation is not evidence of an old
build. `addin-assets` evidence is required for connected readiness. Update uses
an independent `service-restart` decision bound to a fresh same-installation
preview. Existing owner HTTPS/PID, owned plist, private snapshot, journal/CAS,
capacity/ID, stop/start and unknown-outcome checks remain in force. No SSL,
client entry, invitation or recovery regeneration is part of this scope.

The native flow distinguishes update, saving/closing the old Excel process,
opening Excel, and selecting Home → Add-ins → Excel MCP in the intended book.
It never closes Excel itself. Process exit/replacement discards old workbook
readiness; application launch cannot claim connection. Polling preserves
cancellation/review states. First Add-in activation remains an explicit Excel
action, as required by the existing Mac sideload design.

Validation on the final Go source:

- New bounded asset/HTTP and typed restart tests PASS; current HTML, missing icon,
  changed script, failed observation, redirect, oversized body, cancellation,
  expired approval, changed PID, lost stop response and repeated choice covered.
- Affected production setup diagnostics/service/response tests PASS (15.952s).
- New focused production race tests ×3 PASS (28.444s); final broader affected
  production race selection PASS (47.976s).
- Typed preview/result writer validation PASS (4.009s), production vet and Windows
  production compile PASS. Embedded assets/typecheck/build and all 17
  workspace/package/signing mock tests PASS. Strict OpenSpec and whitespace PASS.
- Native presentation/setup UI, operations/continuation, subprocess bridge and
  the new service-update fixture PASS. The new fixture covers distinct restart
  approval, old/missing asset evidence, close/reopen and fresh workbook evidence,
  plus preservation of cancellation review.
- Five AppKit fixture states rendered and inspected; selected images:
  [update](../.cache/guided-release-activation-update.png),
  [close Excel](../.cache/guided-release-activation-restart.png),
  [waiting](../.cache/guided-release-activation-waiting.png).

On the actual developer installation, the new Go binary read status and reported
owner relay verified, manifest configured, workbook waiting and
`addin-assets / ASSETS_OUTDATED`. A real native `restart-service` preview was
obtained and explicitly cancelled: `resource-preview` → `cancelled`, exit 0.
No restart was approved. The tested Go payload matches the final package payload
for each architecture. This is not live execution of the new restart flow or
clean-user/two-book/client acceptance.

Early attempts retained in the session logs: sandbox EPERM on test listeners,
then a permitted rerun; native assertions expecting the old waiting caption were
updated to exercise close/reopen; a test exposed delayed UI rendering after
configuration, corrected by immediate rendering. A cancellation review guard was
also added before final packaging. No failed attempt is counted as PASS. The
complete multi-thousand-test Go suite was not rerun for this focused block.

Final local-test packages (both ZIP integrity checks PASS):

| Architecture | Archive | SHA-256 |
| --- | --- | --- |
| Apple Silicon | [arm64](../.build/mac-guided-activation-final/Excel-MCP-local-test-arm64.zip) | 38d6bc5063401d30ec6ce49454a8148ebb3565a56f7db1392847ad705a8c3d7c |
| Intel | [amd64](../.build/mac-guided-activation-final/Excel-MCP-local-test-amd64.zip) | ea5fc0dba424958a5a7766619623cbf7070354746523a14d41f06d5caa82de18 |

The final package folder is `.build/mac-guided-activation-final`; intermediate
`mac-guided-activation-v1`…`v4` archives are superseded. The app/own service were
not replaced on the actual Mac. Existing Keychain, WEF, client settings and books
were not changed. **78/83 complete; 8.6 and 9.2–9.5 remain open.** AUD-01…05 are
tracked separately and are not claimed fixed by this setup block.

## Add-in layout follow-up audit — 2026-11-03 Moscow

The four native iterations below covered the wizard only. After the owner asked
about the Add-in, its current production HTML/CSS and production pure
`connectionPresentation` copy were rendered separately in WebKit. All external
scripts (including Office.js and the application entry) were removed, PNGs were
embedded, data storage was nonpersistent and only synthetic state/book names were
used. Fixture-only CSS disables motion for final-state layout snapshots; this
does not test animation timing, enrollment or transport.

**18/18 layout checks PASS**: waiting/connecting/connected/attention at widths
280, 320, 400 and 512, plus expanded advanced settings at 280/320. A long
unbroken workbook name wraps; document width and visible descendant bounds stay
inside the pane at every tested width. Long names and expanded details need
ordinary vertical scrolling. Final static waiting/connected and narrow expanded
views were inspected. Evidence: `.cache/taskpane-layout-results.json`,
`.cache/taskpane-webkit-layout.log`, fixture sources
`.cache/check-taskpane-layout.mjs` / `.cache/taskpane-webkit-layout.swift` and
`taskpane-{state}-{width}[-expanded].png` in `.cache/`.

This audit also confirms remaining differences from the approved prototype:
the header lacks “Надстройка Excel”, the retry action lacks its arrow, and profile
settings and connection details are separate visible disclosures. The workbook
symbol is a text glyph instead of the prototype's document icon. No production
correction or new archive was made in this audit. The existing Excel window was
inspected read-only and had no Add-in pane; a live check inside Excel is therefore
not established. **74/79** and the five live/public gates are unchanged.

## Iterative native visual fidelity — 2026-11-03 Moscow

Task 18 complete: **74/79**; the original five live/public gates stay open.
The owner requested repeated comparison with the approved
`excel-mcp-quiet-connect.html`. That prototype was left unchanged. The work
changes native presentation and fixture rendering only; no real installation,
service restart, WEF/trust/client setting or workbook was changed.

Four iterations used the production AppKit view with bounded synthetic reports:

1. Rebuilt header/sidebar/main surfaces, restored the eyebrow and two-line hero,
   reference spacing, 64-point endpoints and a full-column cream action.
2. Centered the action title and arrow together, gave the status/details their
   reference heights and collapsed a hidden maintenance group leaving a gap.
3. Moved step backgrounds out of NSTextField alignment insets into true
   17×17-point circles; checked waiting, connected and missing states.
4. Matched endpoint gradient/border, added the thin action border and replaced
   the connection check with the prototype's link symbol. All three final images
   were inspected. No clipping or constraint warnings were observed in these
   images or the final native test logs.

Measured final geometry (points, 666×720 content area):

| Element | Prototype target | Native render |
| --- | --- | --- |
| Header / sidebar | 50 high / 137 wide | 50 / 137 |
| Main origin / top padding below header | x167 / 42 | x167 / 42 |
| Heading / description reserved height | 83 / 65 | 83 / 65 |
| Connection / gap before status | 89 / 20 | 89 / 20 |
| Status / gap before primary | 21 / 26 | 21 / 26 |
| Primary action | column width / 43 high | 469 / 43, column 468.5 (pixel rounding) |
| Step marker | 17×17 circle | 17×17 circle |
| Details summary / gap before footer | 28 / 26 | 28 / 26 |

Final fixture renders:
[waiting](../.cache/fidelity-i4-waiting.png),
[connected](../.cache/fidelity-i4-connected.png),
[missing Add-in](../.cache/fidelity-i4-missing.png).
Images and matching JSON measurements for each pass are retained as
`.cache/fidelity-i{1,2,3,4}-{waiting,connected,missing}.{png,json}`.
The fixture creates and removes only its private fake bundle and does not run
setup or open Excel. Native window controls remain supplied by macOS; the
images capture the content view, excluding those window controls. The visible
save-before-restart instruction is retained. Native font rasterization and
symbols are platform-specific; this is source-metric/visual comparison, not a
browser pixel-diff or live Excel acceptance claim.

Final-source verification:

- Native presentation, setup UI (32 selections, resizing, scrolling, keyboard,
  focus, separate permission/cancel), operation UI and unified continuation
  (normal, wrong installation, conflict) PASS. Existing factual connection
  evidence/consent rules are unchanged. Logs:
  `.cache/fidelity-native-{presentation,ui-final,operations-final}.log`.
- Packaging/signing mocks **14/14 PASS**; production Add-in typecheck/build,
  embedded-assets tests and arm64/amd64 native architecture/deployment/UUID
  checks PASS. Existing Keychain API deprecation warnings remain in the build.
- ZIP integrity and SHA-256 plus the read-only signing-source plan PASS.
  `.cache/fidelity-package.log`, `fidelity-package-tests.log` and
  `fidelity-signing-plan.log`. No signing, notarization or publication occurred.

Local-test v3 archives:

| Architecture | Archive | SHA-256 |
| --- | --- | --- |
| Apple Silicon | [arm64 ZIP](../.build/mac-visual-fidelity-v3/Excel-MCP-local-test-arm64.zip) | `ad35e1cec51b5929812b540596cf9fe2b7ce53849eb62a71a2dee89d12a96d68` |
| Intel | [amd64 ZIP](../.build/mac-visual-fidelity-v3/Excel-MCP-local-test-amd64.zip) | `24c8b061337d842b723367af3e1d2b7f1948294515090475caeacc37a2890416` |

## Missing Add-in continuation and native fidelity — 2026-11-03 Moscow

Task 17 complete: **71/76**, original five live/public gates remain open. The
owner approved software-only missing-file continuation and visual corrections,
then separately approved correcting the stale SSL status test. Real manifest
restoration and service restart were explicitly excluded.

Read-only diagnosis now distinguishes exact absent owned WEF targets through
`MANIFEST_MISSING`, and an intact owned manifest of an earlier format through
`MANIFEST_OUTDATED` (still `configured`; the wizard refreshes it once per launch
through the ordinary `pair` action); edited files, unsafe/dangling links and cancelled reads retain
their previous refusal. The fixed code has a narrow manifest/repair-required/
no-evidence/repair shape in Go and native projections. The wizard's explicit
`Продолжить настройку` consent matches only one fresh missing-manifest effects
preview of the same installation. It never approves trust/service/removal or
another installation, and cancellation clears the consent. A confirmed completed
resource step triggers status again; it does not claim an authenticated workbook.

The native heading/default window are smaller, text has a bounded readable
column, primary actions have explicit cream fills, empty control groups collapse
and the missing-file screen shows both connection endpoints. Actual AppKit view
images were generated and inspected in isolated fixtures, including the approved
app icon and installed Excel icon. These are fixture renders, not live acceptance:
`.cache/continuation-missing.png` and `.cache/continuation-waiting.png`.

Verification:

- New local diagnostic/model/cancellation regressions PASS. Positive missing
  detection, preservation of edited files, unsafe link refusal and no recreation
  during status are checked.
- Native presentation, setup UI (all 32 selections, resize, scroll, keyboard,
  focus, separate trust/cancel), maintenance and unified continuation fixtures
  PASS. Continuation covers normal completion/recheck, wrong installation and
  conflict; fixture markers prove no effect occurs during startup/status.
- Go vet setup/CLI PASS. Production Add-in build/embedded assets and both native
  architecture/deployment/UUID packages PASS. Final read-only signing-source
  plan and ZIP integrity/hash verification PASS; no signing or upload performed.
- Initial affected production-race selection failed only the old
  `TestSetupStatusSharesStructuredDoctorWithoutRunningClientOrMutatingState`
  expectation of CHECK_UNAVAILABLE. The previously enabled Darwin observer
  correctly returns CHECK_FAILED in its fake trust fixture. After owner approval,
  the test now requires repair-required/no evidence/no observation time alongside
  independently authenticated workbook evidence. Exact default rerun PASS
  (0.717s); final affected production-race setup PASS (38.010s), CLI PASS (1.631s).
  Original failed log `.cache/continuation-go-race.log` is retained; successful
  logs are `continuation-approved-test-default.log`, `continuation-go-race-final.log`
  under `.cache/`. This is an affected selection, not a new full Go acceptance run.

Other ignored evidence: `.cache/continuation-go-targeted.log`,
`continuation-native-presentation.log`, `continuation-native-ui.log`,
`continuation-native-operations-final.log`, `continuation-vet.log`,
`continuation-package.log` and `continuation-signing-plan-final.log` under `.cache/`.

The archives were built 2026-11-02 and finalized by verification 2026-11-03.
Only `_test.go` changed after packaging, so their production bytes are unchanged:

| CPU | Archive | SHA-256 |
| --- | --- | --- |
| Apple Silicon | `.build/mac-setup-continuation-v2/Excel-MCP-local-test-arm64.zip` | `22547391a396f5142ccf9380dde7522f779d443ffb448c734ec0df205b35d07c` |
| Intel | `.build/mac-setup-continuation-v2/Excel-MCP-local-test-amd64.zip` | `3ab5771bb5b3be2bbf95360d97d44e00d00cdb1473533f77dc0f4fbbaebe8b84` |

No installed app, WEF, SSL trust, service, credential/client profile or workbook
was changed. The existing service can still serve its older pane until an
explicit controlled restart. This software checkpoint does not close the five
remaining signing/clean-user/actual-client/login/maintenance live gates.

## Warm graphite connection design — 2026-11-02 Moscow

Approved by the owner after interactive design refinements and «реализуй».
Tasks 16.1–16.3 complete: **68/73**, original 8.6 and 9.2–9.5 unchanged.

Implemented the warm graphite/champagne design in native AppKit and taskpane.
The wizard renders real connection endpoints and completed/current/future step
markers. It retains separate trust permission and hidden maintenance controls.
Read-only status polling continues every ten seconds after verified connection,
so a later unverified workbook returns to activation. Polling never repeats
setup effects. The panel displays only its existing workbook identity metadata
using textContent, clears the book label on disconnect, and marks success only
after transport ready. Profile pairing alone remains insufficient. Connection
animation runs during actual checking/connection and respects reduced motion;
there is no shared frame clock or demo timer in production.

Software verification:

- Add-in lint/typecheck/production build PASS; final JS `taskpane-BWkN3ikB.js`,
  CSS `taskpane-CTqIXZTA.css`.
- Targeted taskpane/scaffold 30/30 and full Add-in **542/542 PASS**. Added stream
  registering/ready/reconnecting/forget display coverage with preserved retained
  result text. Existing credential-redaction and workbook-settings isolation
  scenarios pass. Initial fake-DOM failure was resolved by supplying the new
  display nodes; it was not a real enrollment failure.
- Native presentation PASS, including loss of authenticated workbook on a later
  background report. Native setup UI PASS for both sizes, keyboard/focus,
  scrolling, all 32 client choices, explicit start, separate allow/deny,
  cancellation and diagnostics. Native operations UI/bridge PASS for repair,
  removal, retained/erased recovery, partial outcomes and invalid progress.
- Fourteen package/signing mock tests PASS; packaging production embed checks,
  both CPU/deployment/UUID checks and final read-only signing-source plan PASS.
  The first plan invocation with a relative path was correctly refused; the
  absolute-path plan passed. No Apple request/signing occurred.
- Strict OpenSpec and whitespace validation are performed at the final checkpoint.

Evidence logs are ignored developer files: `.cache/noir-addin-targeted.log`,
`noir-addin-full.log`, `noir-native-presentation.log`, `noir-native-ui.log`,
`noir-native-operations.log`, `noir-package.log`, `noir-package-mocks.log`, and
`noir-signing-plan.log` under `.cache/`.

Current local-test packages:

| CPU | Archive | SHA-256 |
| --- | --- | --- |
| Apple Silicon | `.build/mac-warm-graphite-v1/Excel-MCP-local-test-arm64.zip` | `0c0339ca3f700486029ec398f4470d030af9e53602d01f29a4a9d54af3b7de15` |
| Intel | `.build/mac-warm-graphite-v1/Excel-MCP-local-test-amd64.zip` | `aacb398cc8d01d631b794bb5472b794d12f9e5c460b82987f8bfa3612a89641c` |

The existing selected app icon is unchanged. The web Excel endpoint asset is
`addin/public/assets/icons/microsoft-excel-128.png`, mechanically converted from
the locally installed Microsoft Excel `Excel_macOS.icns`; SHA-256
`6702149a50247f723f467b3c964bfd9fe87df82b723d937aa8ea2ed9d7536416`.
Native endpoints load the locally installed Excel icon, with a system-symbol
fallback. No public icon redistribution permission or legal gate is inferred.

The new UI has not undergone a live visual smoke in Excel or replaced the
installed app/service. No client/Keychain/WEF/profile/workbook changes were
performed. Loading the new taskpane requires updating the application and
controlled restart of its own service; preserve user work before Excel restart.
These fixture/build results do not close clean-user, actual-client, login,
repair/uninstall or public-release gates.

## Historical checkpoints

Historical 2026-10-08 software checkpoint: **43/48 complete, five remaining; automatic
acceptance 9.1, user/release documentation 9.6, 8.1–8.5 and tasks
7.1/7.2/7.5 with all five permanent R1–R5 blocks complete**. The approved native
GUI progress/status/maintenance checks are recorded in their dated section below. Separately
approved 7.1-BUG1 is fixed and repeated maintenance-boundary verification is
complete. Older bootstrap/security, recovery fixture and CLI asset-contract
sections retain their own dates, source checkpoints and results; they are not
evidence that the current full GUI or installer is complete. No new live
Excel/Keychain acceptance is claimed.

## Excel MCP Add-in name and icon — 2026-11-02 Moscow

The owner approved **Excel MCP** for the Add-in list/panel and the selected
light green-sheet/chain app icon. Task **15.1 complete; 65/70 overall**; the same
original five live/public gates remain open. The generic and managed manifests,
HTML title/heading/description now use Excel MCP. Provider attribution, internal
IDs/paths, storage keys, origin and credentials are unchanged.

32×32 and 64×64 PNGs are mechanical reductions of the existing approved
`native/macos/assets/ExcelMCP.png` (SHA-256
`805066e90ae541be56049ab86e50cc2e0bd6eb149ea55352131af3e69a52a4d6`).
They are included under `assets/icons/` in production and referenced by
IconUrl/HighResolutionIconUrl at the same configured HTTPS origin. The panel
uses the 64px asset at 32px and a decorative empty alt; the favicon is 32px.
Early fragment removal remains before icon/CDN markup. Microsoft requirements:
[IconUrl](https://learn.microsoft.com/en-us/javascript/api/manifest/iconurl?view=common-js-preview)
and [HighResolutionIconUrl](https://learn.microsoft.com/en-us/javascript/api/manifest/highresolutioniconurl?view=common-js-preview).

Compatibility accepts exactly the previous generated XML and the new canonical
format; both require the existing private stamp/native identity checks. A
healthy old manifest remains a read-only no-op even when its invitation expires.
Explicit normal refresh publishes the new branding with the same Add-in ID and
incremented revision; it does not revoke the profile's saved credential. Hybrid,
edited, unowned/replaced XML, foreign icon origins, query/fragment additions and
swapped-size URLs remain rejected.

Collected checks:

- Default manifest/decoder/native tests PASS (`3.513s`). Production manifest
  race selection ×3 PASS (`11.833s`), including legacy no-op/explicit refresh,
  unrelated file preservation and ownership refusals. Vet PASS.
- Bounded decoder fuzz smoke PASS (`7.269s`, six baseline seeds, eight fuzz
  executions observed); this is a short regression smoke, not exhaustive fuzzing.
- Add-in lint/typecheck/default build and final **541/541 tests PASS**. The
  first executed full run passed 540/541: the old in-memory asset test did not
  include Vite's copied public PNGs. It now builds into a fresh temporary folder
  and checks every actual local JS/CSS/PNG reference; no missing-file exception
  was added. Seven final scaffold tests pass; the earlier failure is retained in
  `.cache/addin-branding-tests.log`, final full result in the separate final log.
  The initial automatic permission review timed out without executing tests;
  its single retry was approved. No unsafe-action rejection was bypassed.
- Production embedded-asset tests decode both PNG dimensions successfully.
  Seventeen package/workspace/signing mock tests PASS.
- Two independent arm64/amd64 packages match complete manifests, seven bundle
  files each, all six UUIDs and ZIP bytes. Both ZIP checks and read-only signing
  source checks PASS. Both PNG byte sequences are embedded in each Go binary;
  only that Go payload differs from the preceding origin-fix package. Existing
  Swift compiler deprecation warnings remain unchanged.
- The new packaged CLI was run **only as read-only status**, explicitly selecting
  the existing installed bundle for discovery. It accepts the real old owned
  manifest and reports native SSL/relay/workbook verified, manifest configured.
  All **15 protected files** retain bytes, inode/device identities and modes.
  The installed app/relay, existing XML, profile and books were not modified.

| Architecture | Current local-test archive | SHA-256 |
| --- | --- | --- |
| Apple silicon | [ZIP](../.build/mac-addin-branding-v1/Excel-MCP-local-test-arm64.zip) | `03b389b0ee775c4431b6a91d7c219cff0dd018c1f3ff688bc3a941cb53d36ca2` |
| Intel | [ZIP](../.build/mac-addin-branding-v1/Excel-MCP-local-test-amd64.zip) | `4e90d1212389c10c96732c087eef99808551fd4c1cf64ff15cf1948dab594cea` |

The new visual identity is **not yet applied in the actual Excel UI**. Updating
the application/own relay and explicitly refreshing only the owned manifest
remain operational steps; Excel may need its normal restart to reload manifest
metadata. No migration/reset/re-pair is inferred from a name change. Legacy
`excel-live-mcp-g1.xml` is untouched. No signing, upload, commit, trust change
or completion of original 8.6/9.2–9.5 gates is claimed.

## Approved live restart and corrected bootstrap smoke — 2026-11-02 Moscow

After installing the current package, the owner reported no connection.
Read-only file hashes confirmed the new app, but CA-verified public asset reads
showed the running relay still served old **taskpane-ycKO4mka.js**. The owner
separately approved restarting exactly the existing service with the implemented
ownership/journal checks and rechecking empty **Книга1**.

Production `ObserveLaunchAgent` verified the exact owned plist, private snapshot
and owner-authenticated TLS/PID. A one-shot local driver called the existing
`RestartJournalledLaunchAgent`, with exclusive dispatch receipt, fresh stop/start
IDs and no automatic repeat. Both effects committed; PID changed 45971 → 56113,
and the new service is ready. No force-kill or arbitrary service target was used.
All 15 captured protected files retained bytes, identities and modes immediately
after restart. A full TLS-verified public read now sees **taskpane-BNwCd9VQ.js**
with the corrected cors/no-referrer bootstrap policy.

The pending invitation had expired while waiting. After verifying the only
Excel window was the agreed empty Книга1, quit Excel without saving it, renewed
the invitation through the wizard while Excel was closed, reopened Excel and
created a new blank Книга1. Home > Add-ins > the second/current managed tile
now completes enrollment and reports **«Книга подключена»**. Durable evidence
is one scoped credential, one session binding, consumed invitation and committed
enrollment publication. Installed owner-authenticated status verifies TLS,
native SSL, relay and workbook (`authenticated-workbook`); GUI displays
**«Готово / Excel подключён»**. Installation generation is 12.

The final preservation comparison shows only five expected updates from explicit
invitation renewal/enrollment: runtime, installation, owned manifest, registry
and enrollment publication receipt. The initial comparison omitted that receipt
and flagged it; inspection confirmed its committed publication and the corrected
comparison passes. The other ten files, including owner/TLS/recovery/client
files, remain unchanged. No keys were rotated, no certificates/trust or client
configuration were edited, no cell content/formula/format was read or changed,
and no book was saved. No temporary diagnostic preference was needed. The new
empty book is left connected; the wizard is left on compact Ready.

This is a successful first-pairing smoke of the corrected package on the
existing developer installation. It does not establish clean-user installation,
two-book/profile reuse, real selected-client connections, login/renewal or
repair/uninstall acceptance. Codex/Antigravity are configured but still awaiting
observed connections. Progress remains **64/69**, original 8.6/9.2–9.5 gates open.
No new application logic, signing/upload, commit or reset credit was used.

## Excel WebKit bootstrap Origin correction — 2026-11-02 Moscow

Separately approved task **14.1 complete; 64/69 overall**. After the owner saved
and fully quit Excel, a new disposable blank book and current managed manifest
still failed initial pairing. The current manifest version was visible in
Office Security Details; a stale-version-cache explanation was not established.
With separate permission, native Web Inspector captured the real enrollment
POST with **Origin: null / 403 Forbidden**. The diagnostic preference was restored
to its originally absent state after quitting Excel; the empty test book was
not saved. No user workbook content was read or changed.

The cause is BootstrapClient's explicit same-origin fetch mode together with
no-referrer in Excel WebKit. Both enrollment and credential-status POSTs now
use cors mode. The URL still comes from the numeric HTTPS origin of the page;
the browser supplies Origin, and the server's exact-origin, TLS, authentication,
size, rate/concurrency and durable enrollment checks are unchanged. Referrers
remain suppressed, credentials omitted, caching and redirects refused.
[Fetch Origin algorithm](https://fetch.spec.whatwg.org/#append-a-request-origin-header).

Before correction, safe probes in actual Excel WebKit used only `{}` without
invitations, credentials or workbook APIs: the original policy returned
403 `ORIGIN_DENIED`, while cors/no-referrer passed the Origin gate and returned
the expected 400 `INVALID_REQUEST`. Adding an empty referrer to strict-origin
also returned 403 and was not selected. The separate in-app browser did not
reproduce WebKit's rejection; its behavior is not used as Excel acceptance.
The registry remained at zero enrolled credentials and zero session bindings.

Final-source software/package evidence:

- The enrollment/status request-contract regression requires cors, numeric
  HTTPS destinations, no-referrer/no-store/omit, redirect refusal, browser-set
  Origin and the existing distinct body/bearer rules. All 16 bootstrap/controller
  tests PASS; Add-in lint/typecheck and complete **540/540 tests PASS**.
- The first full Add-in invocation had 12 loopback-test failures because the
  restricted executor refused socket bind with EPERM (528/540 passed). The
  authorized isolated-loopback rerun passed all 540; no logic or test exclusions
  were changed for that retry. Logs remain in the ignored `.cache` directory.
- Production enrollment HTTP security tests with race detection, three repeats,
  PASS (`12.717s`), including null/absent/foreign/dev origins and owner authority
  refusals without registry publication. No Go production logic changed.
- Seventeen workspace/packaging/signing mock tests PASS. Both independent
  packaging runs include default production typecheck/build and embedded-asset
  contracts. No diagnostic/integration flags or keys are included.
- Two independent builds in `.build/mac-bootstrap-origin-v1` and
  `.build/mac-bootstrap-origin-v1-repeat` match their full manifests, seven
  bundle files per architecture, all six nonzero UUIDs and ZIP bytes. Both ZIP
  integrity checks and the read-only signing-source plan PASS. Only
  `Contents/MacOS/excel-live-mcp` differs from the prior v2 package; launcher,
  trust helper, light icon and metadata are unchanged. Existing Swift compiler
  deprecation warnings remain; they did not fail the builds.

| Architecture | Current local-test archive | SHA-256 |
| --- | --- | --- |
| Apple silicon | [ZIP](../.build/mac-bootstrap-origin-v1/Excel-MCP-local-test-arm64.zip) | `e8007ea91ce58957ff70c84508c29edeaa23257f88433f0fc4fa854fa04deb7e` |
| Intel | [ZIP](../.build/mac-bootstrap-origin-v1/Excel-MCP-local-test-amd64.zip) | `9582fd4b7f0f5403b65af14b7e7f4c52ca321697cc4d4a27dfba1d05f5bb7802` |

The installed application and running relay were not replaced or restarted by
this software block. Existing installation, certificates/trust, manifest,
client configurations and keys are preserved. The relay still serves old
embedded assets until a controlled update and owned-service restart. Actual
successful enrollment of the corrected package remains to be verified; the
invalid-body policy probes do not establish it. Original gates 8.6/9.2–9.5 remain
open; no signing, upload, public release, commit or reset credit was used.

## Interrupted read-open correction — 2026-11-02 Moscow

Separately approved task **13.3 complete; 63/68 overall**. This follows the
read-only SSL observer fix and includes the quiet Details row. A later full
GUI status exposed a second, intermittent cause of the generic failure page:
macOS EINTR during descriptor opens was being mapped to an unsafe path.
Before the fix, 4/3000 strict manifest reads failed; raw traces independently
found 31 interrupted file/parent opens in 30000 reads with unchanged target.

Only read-only directory/file opens now retry EINTR, up to eight total attempts.
The same parent descriptor/name, O_RDONLY/O_NOFOLLOW/O_CLOEXEC and directory/file
flags are preserved. Other errors and owner/mode/inode/content/metadata guards
remain. No write, create, publication, remove, close or setup effect is retried.

Final-source evidence:

- Twenty deterministic errno/flag cases pass, including wrapped interruption,
  denial after interruption, missing file, symlink, IO, EAGAIN and exhausted
  budget. Existing client unsafe-parent/link/permission/CAS/no-create tests pass.
- Affected default Go checks PASS: setup `2.195s`, CLI `0.696s`.
  Production race PASS: setup `6.997s`, CLI `4.345s`.
  Native manifest/directory guard race checks PASS `7.430s`; vet, Windows
  production and Linux production-test compilation PASS. These are scoped
  checks, not a fresh full-repository race acceptance claim.
- **3000/3000 strict reads of the actual owned manifest PASS**. Concurrent raw
  read-open traces still record 48 file + 18 parent interruptions in 30000
  calls, confirming the strict reader handles EINTR rather than weakening
  checks. All 26 protected/owned files retain bytes, identities and modes.
- **20/20 complete five-client GUI status requests from the final packaged CLI
  PASS**: exact system SSL and authenticated relay verified, manifest configured,
  workbook waiting. The exact final report passes native decoding/presentation
  and selects **«Подключите Excel»**, without repair or false completion.
- Two independent final arm64/amd64 packages match their manifests, seven
  bundle files, six nonzero UUIDs and ZIP bytes. ZIP integrity and read-only
  signing-source plan PASS. Compiler deprecation warnings remain recorded.

| Architecture | Final local-test archive | SHA-256 |
| --- | --- | --- |
| Apple silicon | [ZIP](../.build/mac-status-ssl-v2/Excel-MCP-local-test-arm64.zip) | `fb58503eee9f6ebb6556a4bb407e4c8f025d7aa73ce9da394cb7312ebcff1bc5` |
| Intel | [ZIP](../.build/mac-status-ssl-v2/Excel-MCP-local-test-amd64.zip) | `4c594bba75ef0cc2960abfbc3e02d71c7db4dc84625b2078fbdcb6d232e37299` |

This supersedes intermediate v1 packages for the diagnosed failure. The installed
app was not replaced; no actual setup, certificate change, service/config/WEF
write, invitation renewal or book mutation was performed. Updating the app is
needed for its GUI to run this code. The valid existing installation should not
be reset. Invitation renewal remains an explicit user action when needed.
No signing, upload, public release, real client/book acceptance or new completion
of the original five 8.6/9.2–9.5 gates is claimed.

## Default native SSL status observation — 2026-11-02 Moscow

The owner approved the read-only SSL observer fix after the successful install
was followed by a generic status failure. They temporarily lifted the 5% usage
stop for this fix. Tasks **13.1–13.2 complete; 62/67 overall**. The original five
live/public gates remain open. No installed bundle, trust, service, client config,
manifest, invitation, key or book was changed by this software block.

When no trust observer is injected on Mac, status now uses the exact protected
snapshot and CA fingerprint to call the existing native observe boundary.
It rechecks the private snapshot and public CA after observation, uses existing
narrow SSL policy validation, and refuses substitution/unknown/native errors.
It reads no private TLS keys, invokes no apply/remove action, adopts no receipt,
and creates no new installation. Explicitly injected test observers are retained.
The package also includes the requested subtle Details row.

Source-order evidence:

- A regression against the original missing-observer path FAILS with
  `CHECK_UNAVAILABLE`, then PASS after wiring. Existing expectations now require
  attempted protected-state validation, never fabricated system trust.
- Seventeen native-observation fixture scenarios cover trusted/absent/unevaluated,
  foreign CA/domain/hostname/policy, constraints, duplicate rules, forged verdict,
  failure, cancellation, wrong runtime/fingerprint, replaced CA/state and expiry.
  Private TLS keys are absent, and normal/refused observations preserve private
  file bytes. The first expiry fixture incorrectly replaced a copied receiver's
  clock; it was corrected to advance its shared test clock before the final PASS.
- Targeted default Go diagnostics/CLI PASS: setup `2.838s`, CLI `0.482s`.
  Production race diagnostics/CLI PASS: setup `7.320s`, CLI `2.076s`.
  Production vet and Windows amd64 production compilation PASS. These are
  affected-area checks, not a new full-repository race acceptance claim.
- A fresh read-only status using the fixed CLI against the existing installation
  exits 0: state and the two selected configs configured; TLS, system SSL and
  authenticated relay verified; owned manifest configured; workbook waiting
  (`NO_WORKBOOK`) and actual external clients waiting (`NO_CLIENT_OBSERVATION`).
  All **26** checked protected/owned files retain bytes, identities and modes.
  A later all-five-client request reproduced the manifest refusal once, while
  immediate two/five repeats succeeded with original bytes/inode/0600 mode.
  Further read-only tracing identified EINTR at file/parent openat: 4/3000
  strict manifest reads fail, and 31/30000 raw traces report interrupted opens.
  The separately approved bounded read-open correction is complete above;
  intermediate v1 does not contain that change. File guards have not been weakened.
- The actual report passes the strict native wire decoder and presentation check:
  **«Подключите Excel»**, activation stage, no repair and no false completion.
- Two independent arm64/amd64 packages match their complete manifests, seven
  bundle files, six nonzero UUIDs and ZIP bytes. ZIP integrity and read-only
  signing-source checks PASS. Compiler deprecation warnings remain recorded.

| Architecture | Current local-test archive | SHA-256 |
| --- | --- | --- |
| Apple silicon | [ZIP](../.build/mac-status-ssl-v1/Excel-MCP-local-test-arm64.zip) | `9ae0f7c6e02adefea3e1161a4cd97f9378c9d087e2ff80580c344ed4f8ab39c5` |
| Intel | [ZIP](../.build/mac-status-ssl-v1/Excel-MCP-local-test-amd64.zip) | `094ff048e12b0c70ac5c57caf73ebb2cec2b6964c3c8b3495de93431b939754b` |

The installed application still contains the previous status code until the
owner updates it. No sign/upload/publication, automatic installation, real book
test or actual selected-client connection is claimed. Invitation renewal remains
an explicit action; observation never extends it. The earlier generation-one
backup is inactive and must not be restored over the current valid installation.

## Quiet details row — 2026-11-02 Moscow

Owner requested replacing the prominent Details button with a subtle clickable
row. The same control/action now has no bezel, smaller secondary text, a
right/down chevron and an accessible collapsed/expanded value. Setup/consent
and expansion behavior are unchanged. Existing native presentation fixture
PASS; both macOS 13 production architectures, payload/ZIP hashes and read-only
signing-source plan PASS. No live setup was applied or installed app replaced.
No new full-suite or live acceptance is claimed for this cosmetic refinement.

- [Apple silicon ZIP](../.build/mac-disclosure-row-v1/Excel-MCP-local-test-arm64.zip),
  SHA-256 `57fd3b517a2c27ff8a758793b21a816ec561dd3bda6add524b30358723a7b58b`.
- [Intel ZIP](../.build/mac-disclosure-row-v1/Excel-MCP-local-test-amd64.zip),
  SHA-256 `f3123cdd983f635c0969d649a1b383e7b00011ee26a502e70ec13418d2d324b9`.

The owner's subsequent successful real setup exposed a separately approved,
not-yet-implemented status SSL observer wiring defect; see current handoff.
This package contains only the visual refinement, not that pending fix.

## Linear user flow and native SSL metadata — 2026-11-01

Approved wording: **«Начать настройку»**, accent **«Разрешить»**, secondary
**«Запретить и прервать настройку»**. Tasks **12.1–12.6 complete; 60/65 overall**. The original five gates 8.6 and 9.2–9.5 remain open.

### Implemented behavior

- Four user stages: applications → setup → Excel connection → ready. A user
  start click grants one matching selected-client effects approval. The Go child
  must still produce its fresh typed, correlated preview; it never grants SSL
  or maintenance approval. All 32 combinations have explicit-start fixtures.
- Separate normal SSL choice has the exact approved buttons and no extra
  acknowledgement checkbox. The visible instruction says not to edit this
  certificate during system authorization. Approval sets the existing typed
  acknowledgement; maintenance retains its own explicit acknowledgements.
  The spinner stops while awaiting a decision. Decline stops dependent phases
  and reports retained preparation without success or rollback claims.
- Technical paths, fingerprints, UTC observations, profiles and maintenance are
  under Details. Missing unselected clients are hidden normally. First status
  and ten-second activation polls are read-only and do not request the managed
  stdio probe; explicit detailed checking may request that bounded probe.
  Polling neither renews invitations nor repairs or replays effects. Opening
  Excel uses a verified native application identity and explicit user click.
- Ready requires configuration evidence for state/TLS/manifest plus current
  authenticated workbook/relay and system SSL-trust checks. It does not prove
  that every chosen external application has connected. Failed refresh clears
  previous completion authority. Expired invitations require an explicit click.
- Native OSLog and the user-requested JSON export contain only timestamp,
  enum action/stage/event/failure and integer exit code. The in-memory ring holds
  at most 128 events; export is bounded to 64 KiB, written atomically with 0600.
  No raw stdout/stderr, credentials, paths, config or workbook data are logged.
- The SSL projector recognizes `kSecTrustSettingsPolicyName = sslServer` only
  with the already required SSL-server/127.0.0.1/trustRoot shape. Other values,
  types, policies or unknown constraints remain rejected. Keychain write code
  and journal ownership/reconciliation rules are unchanged.

### Source-order checks

1. New native positive metadata vector fails against the old projector, then
   passes with the fix. SSL adapter/removal fixtures PASS, including negative
   policy/value/type/constraint vectors and preserved unrelated trust records.
   An initial throwing-autoclosure test compile error was corrected before the
   runtime regression demonstration; it is not counted as that regression.
2. Read-only, fingerprint-pinned Security.framework observation of the exact
   existing CA accepts the actual native `sslServer` dictionary using the fixed
   pure projector. No trust write, import, receipt or ownership change occurs.
3. Final-source native wire, bridge, presentation, setup UI and operations
   fixtures PASS. They include 14 and 41 exact Go-writer envelopes, the earlier
   32 explicit-preview selections plus 32 linear-start selections, separate
   allow/deny, bounded diagnostic export and 19 maintenance/bridge routes.
   Earlier assertions expecting the old status page were updated for the
   approved activation stage; those intermediate FAIL runs are not hidden.
4. Package/workspace/signing mocks PASS **17/17**; production Add-in checks and
   build run through each package. Go production vet PASS. An initial expanded
   selected Go run FAILS in both `trust/id-*` cases of the existing restart
   preflight test: it uses real current journal time with the generic October
   certificate fixture. On November 1 that certificate has expired. A separate
   focused pre-fix run reproduces the same failure. The owner then explicitly
   approved changing only that test certificate's validity to the journal clock.
   An initial expanded race attempt hits its eight-minute package timeout in
   historical-anchor fixtures; that attempt is FAIL, not current race acceptance.
   After the approved two-line fixture correction, default restart regression
   **20 repeats PASS** (`24.632s`). Final expanded production selection PASS:
   `internal/setup 272.331s`, `internal/cli 5.419s`. Affected production race
   **three repeats PASS**: `internal/setup 76.501s`, `internal/cli 16.561s`,
   covering restart preflight, first SSL and setup read/first-start scenarios.
   Final production vet PASS. The full expanded historical-anchor race selection
   was not re-run to completion; its earlier eight-minute timeout remains FAIL.
   No full current-repository race acceptance is claimed by the smaller PASS.
5. Two independent final builds, `mac-linear-setup-v2` and
   `mac-linear-setup-v2-repeat`, PASS both arm64 and amd64. Their full manifests,
   all seven bundle files, six nonzero LC_UUIDs and ZIP bytes match. Both ZIP
   integrity checks, the arm64 bundled CLI help and read-only signing-source plan
   PASS. The selected ivory/green ICNS remains SHA-256
   `63f69cbd46af75ad37a0b457f3d8b050a8dbb955e1e5a0f66f3128a1132c0d0d`.
   Both builds preceded only the final test-source/date correction, which changes
   no packaged source or payload.
6. Actual final arm64 AppKit window opens with the four readable stages and the
   expected build-location guard; no false client-search list or active setup
   controls are shown. Details reveals diagnostic export. Normal Quit ends only
   that exact test app; a process check finds no remaining test child. No installed
   app replacement, setup apply, Keychain, WEF, service, client or book change.

### Current local-test artifacts

| Architecture | Archive | SHA-256 |
| --- | --- | --- |
| Apple silicon | [ZIP](../.build/mac-linear-setup-v2/Excel-MCP-local-test-arm64.zip) | `73f7b2b1d582969d0f09dfc2d1d4c0bd8cb46289323ddc5bb9ab293725b0ec51` |
| Intel | [ZIP](../.build/mac-linear-setup-v2/Excel-MCP-local-test-amd64.zip) | `534e234298d021bb9d8e03d4eb24f0ba9aeb6d97674aca7c9830bf6c7f658b3d` |

These replace earlier packages for this flow, remain unsigned local-test, and
have not been installed or publicly released. A build-location smoke is not a
clean install or actual SSL authorization/Excel/client lifecycle acceptance.

The existing developer installation still has one trust intent with no after
receipt. Its SSL record evaluates successfully, but the new projector cannot
invent a receipt or adopt ownership. It remains review-required until a separate
recovery plan is approved. Re-running or replaying the trust write is not the
documented next step. Existing keys and all known preparation remain untouched.

## Desktop discovery, layout and selected icon — 2026-11-01

The owner approved the four proposed discovery/layout fixes with «Давай пока
возьмем 3 иконку и собирай», then clarified the actual icon with an image:
**Лист и мост**, the ivory tile with a green sheet and interlocking connection,
source `02-sheet-bridge.png`. That explicit image supersedes numbered-list or
generation-completion order. Tasks **11.1–11.6 complete; 54/59 overall**, with
the original five gates 8.6 and 9.2–9.5 still open.

### Implementation and verification

- ChatGPT.app (`com.openai.codex`) and Gemini.app (`com.google.GeminiMacOS`)
  are recognized as the existing Codex/Antigravity logical clients. New aliases
  require bounded XML bundle metadata, exact expected identity and unchanged
  file proof; malformed/foreign/ambiguous metadata is rejected. Unsupported
  plist formats require review. Profile paths/internal IDs are unchanged.
- Claude Code's native `.local/bin/claude` link is accepted only for the owner's
  native version directory with bounded version names, safe parents, target
  owner/permissions and fresh link/target proof. Absolute/relative native links
  pass; dangling, foreign/non-version, non-executable, writable, directory-link
  and changing-link cases fail. No Claude command is executed, and config
  destinations retain their symlink restrictions.
- Read-only **actual host discovery PASS** using the same final production Go
  payload: ChatGPT/Codex, Claude Desktop, Claude Code and Gemini Desktop /
  Antigravity are all present without client/profile issues; `ready_to_plan`
  is true. The request explicitly references the existing installed bundle for
  discovery, with no apply or managed stdio probe. This is presence/profile
  evidence, not real MCP connection evidence.
- GUI names are `ChatGPT / Codex` and `Gemini Desktop / Antigravity`; Gemini CLI
  remains independent. The flipped padded scroll document uses top gravity and
  natural content height. Status descriptions align with checkbox titles and
  focus has clearance. Swift fixtures verify small/large windows, top/focus
  clearance, natural row heights and scrolling to the content end, in addition
  to all **14 setup envelopes / 32 selections** and **41 operation envelopes /
  19 AppKit routes**. Final actual arm64 window AX/screenshot inspection PASS:
  top alignment and consistent rows, with the expected build-directory guard
  and disabled configuration controls. The test app was ended with normal Quit.
- New discovery/default selection PASS **0.817 s**. Affected production setup
  integration, including 32 initial/add-client choices and five-client repair,
  PASS **103.966 s**; production/race discovery/Google/32-preview selection
  PASS **×3, 25.287 s**. Affected production Go vet PASS. Native presentation,
  final setup UI and final operations fixtures PASS.
- Selected original PNG matches `native/macos/assets/ExcelMCP.png` byte for
  byte. macOS resizing/ICNS packaging preserves the chosen artwork and alpha.
  Both architectures contain `ExcelMCP.icns`, `CFBundleIconFile`, seven-file
  inventory and six validated executable UUIDs. **17/17 workspace/package/
  signing mocks PASS** after the clarified light icon. Production Add-in
  typecheck/build/embed checks, both ZIP integrity checks, actual read-only
  signing-source/plan validation and native arm64 Go startup PASS.

### Final archives

Independent `.build/mac-sheet-icon-v1` and `.build/mac-sheet-icon-v1-repeat`
builds have matching complete manifests, every bundled file and ZIP bytes.
Native payloads also match the already observed final-layout build; only the
icon resource changed after the owner's visual clarification. No test/build
process remains running.

| Architecture | Archive under `.build/mac-sheet-icon-v1/` | SHA-256 |
| --- | --- | --- |
| arm64 | `Excel-MCP-local-test-arm64.zip` | `6fbbc741623169ab9bbf69090160d35f25ece208b006c0c84f284ca8de5f9fc7` |
| amd64 | `Excel-MCP-local-test-amd64.zip` | `0b49c3efe8d0e04a330d835afe07296f506cfc116eba8273db1445f02c8f3aa4` |

ICNS SHA-256: `63f69cbd46af75ad37a0b457f3d8b050a8dbb955e1e5a0f66f3128a1132c0d0d`.
The installed app, real client settings, trust, service, WEF and workbooks were
not changed by this block. No signing, upload, publication or commit. Stable-path
integrated setup, real client connections, Intel runtime and other live/public
gates are not established by these checks.

Source-order failures retained: the initial writable-metadata test had its mode
masked by umask and was corrected to set explicit fixture permissions; a race
run without loopback permission failed in fixture binding, followed by the
permitted passing repeat. Sandboxed iconutil reported Invalid Iconset even
though all PNG sizes/formats passed inspection; the identical input passed the
permitted native converter. Actual intermediate v1 GUI inspection exposed a
stretched first row missed by old width checks; natural-height priorities and
regressions fixed it before final v2 layout observation. Dark-icon intermediates
`mac-desktop-icon-v1`/`v1-repeat`/`v2`/`v2-repeat` are retained and superseded by
the light-icon archives above; they are not the delivery artifacts.

## Approved Applications policy and Google clients — 2026-11-01

Owner answered «давай» to fixing the package preflight and adding Gemini CLI /
Antigravity as independent targets, with an OpenSpec update before code. The
five extension tasks are 10.1–10.5, not a relabelling of the historical five
live/public gates. **48/53 complete; 10.1–10.5 finished, including actual
first-window observation after manual Mac unlock.** No real
client configuration, Keychain trust, service, WEF manifest, workbook or installed
app was changed. No signing, upload, publication or commit was performed.

### Implementation and software evidence

- The installed bundle matched every checksum of `mac-local-qhlnbP`.
  `/Applications` was root:admin `0775`; the old launcher rejected its group-write
  bit before launching Go. The new exception is limited to that exact non-symlink
  root-owned directory, built-in admin GID 80 and mode `0775`. Bundle/Contents/
  file and fresh inode/identity checks remain. Negative tests cover other paths,
  groups/owners, file/symlink kinds, special bits and world-write, including
  sticky modes for `/Applications`. Read-only native preflight on the actual
  installed bundle PASS, without chmod, app replacement or setup execution.
- Gemini CLI uses user `.gemini/settings.json`. `GEMINI_CLI_HOME` denotes a home
  containing `.gemini`, not that directory itself; an observed override requires
  explicit profile confirmation. System/default policy paths are read-only and
  bound to preview/rechecks. MCP allow/exclude/global-command restrictions and
  same-name system overrides fail closed. A bounded final executable symlink
  chain supports npm/Homebrew presence checks without executing Google code;
  config destinations still reject symlinks.
- Antigravity supports current `.gemini/config/mcp_config.json` and known legacy
  `.gemini/antigravity/mcp_config.json`. Ambiguity requires a supported confirmed
  file, without migration or double writing. Other-profile appearance invalidates
  an earlier unconfirmed choice; publishing the selected own file does not
  incorrectly invalidate its own presence proof.
- JSONC editing retains source outside the owned entry, unknown values, large
  numeric literals and comments. Duplicate/escaped-alias keys, invalid Unicode,
  malformed syntax and size/depth violations are rejected. Final grammar is
  JSON with comments, **not trailing commas**: Gemini's actual
  [settings loader](https://github.com/google-gemini/gemini-cli/blob/main/packages/cli/src/config/settings.ts)
  uses `JSON.parse(stripJsonComments(...))`. Initial superset-only vectors were
  corrected and trailing-comma refusal added before the final packages.
- Both clients use existing direct managed stdio commands, separate informational
  labels, CAS/private backups/journals, additive setup, diagnostics and
  repair/uninstall. Repair native profile proofs include fresh Google policy /
  profile checks. Bounds are five selected clients and ten planned effects;
  unknown/duplicate clients remain invalid. Production workbook tools remain ten.
- Pure Google JSONC/profile/refusal tests and all **32 read-only previews** PASS.
  All **32 additive setup/rerun choices** PASS (16.548 s early checkpoint),
  preserving unrelated resources/keys and deselected entries. Isolated first
  setup **32 choices**, shared Google directory creation and five-client missing
  entry repair PASS (**90.693 s**) with permitted loopback fixtures.
- Final Swift source: **14 exact five-client Go-writer envelopes**, all **32 GUI
  selections**, explicit Google profile/system-policy snapshots, unselected
  isolation, malformed override refusal, empty environment overrides treated as
  unset, separate consent/cancel/layout fixtures
  PASS. These use in-process AppKit / copied fixture children, not real clients.
- Broad affected setup selection
  `TestGoogle|TestFiveClient|Test.*Client|TestDiscovery|TestRecordedFileOwnership|TestManagedStdio|TestSetupRead`
  default PASS **287.435 s**, production PASS **282.065 s** before final grammar
  tightening. Final-grammar Google/profile/preview selection default PASS
  **1.007 s**, production PASS **1.666 s**, production/race PASS **×3, 3.601 s**.
  Broad production/race PASS **613.890 s**; that command began before the grammar
  correction. A separate final-source integration repeat covering Google/profile,
  all 32 initial/add-client selections, missing-entry repair, private backups,
  publication and removal PASS: default **99.783 s**, production/race
  **263.723 s**. All processes finished; earlier passes are not silently
  relabelled as a later source run.
- Final repeated full production relay/CLI/host/MCP/protocol PASS
  **0.464/21.056/20.383/2.001/2.002 s**. Full production/race relay/CLI/host/MCP
  PASS **1.417/37.524/19.822/5.332 s**. New client labels are tested through actual
  fixture MCP subprocess registration, without granting authentication or initial
  workbook selection authority.
- Add-in **540/540 PASS, 2669.37375 ms** with permitted fixture listeners;
  lint/typecheck, **16/16 workspace/package/signing mocks**, both strict OpenSpec
  validations and tracked whitespace PASS. Final affected default/production Go vets
  PASS. Final CGO-free Windows amd64 build PASS
  (`.build/google-clients-crossbuild.RMYtd9`); no Windows runtime claim.

### Final local artifacts and limits

Independent final-source package runs at `.build/mac-local-mYSJ7o` and
`.build/mac-local-8dR01s` PASS for both native architectures with production
assets/typechecks/embed checks. Complete manifests, six nonzero UUIDs, file
inventories and ZIP bytes match. Both ZIP integrity checks, read-only signing
plan and native arm64 Go `--help` PASS. Toolchains: Go 1.26.6, Swift 6.2.3
(`swiftlang-6.2.3.3.21`), SDK 26.2, Node v26.8.1.

| Architecture | Archive under `.build/mac-local-mYSJ7o/` | SHA-256 |
| --- | --- | --- |
| arm64 | `Excel-MCP-local-test-arm64.zip` | `7c780c87e87b32b8dbee309feb382bbcb9cfe748467673d1ea03b21d7ef5b4d9` |
| amd64 | `Excel-MCP-local-test-amd64.zip` | `094fbfd013962235aecd5c8787abcf8127d19dbe264820583bbf3f146b442514` |

Final production-window inspection **PASS after the owner manually unlocked
the Mac and answered «готово»**. CUA launched the exact arm64 bundle at
`.build/mac-local-mYSJ7o/arm64/Excel MCP.app`; read-only process inspection
confirmed that executable path separately from the already running installed
app. The actual AX tree and screenshot show the first window and all five
client rows, including Gemini CLI and Antigravity. The build-directory launch
correctly displays «Переместите Excel MCP в Applications» with all client and
continuation controls disabled. No setup was applied. After the window-close
action left the process present, the app's normal Quit shortcut ended the exact
test process; read-only inspection confirmed only the pre-existing installed
app remained. No forced termination, bypass or automatic install was used.

This closes the read-only startup scope of 10.5, not stable-path setup, actual
Google-client connections or 9.2–9.5. The installed app is not overwritten;
these archives remain local-test, not Developer-ID signed/notarized releases.

Source-order failures retained: wrong npm script name / default-cache permissions
before using local caches; new fixture maps/types/counts initially still handling
only three clients; a Swift picker line inserted in the wrong function
(compilation failed, and the following stale-fixture run is not evidence for
that source); sandbox loopback EPERM before permitted Go/Add-in repeats. An
initial failed Swift package was retained, not adopted. None is counted as PASS
or hidden by a later command's exit status.

## Approved 8.5-BUG1 build UUID correction — 2026-11-01

The owner supplied an actual launch crash on macOS **26.5.2 (25F84)**:
`DYLD: missing LC_UUID load command`. The installed launcher, Go executable and
trust helper matched the old `mac-local-inf2g6` payload checksums, but all lacked
`LC_UUID`. The package command explicitly suppressed Swift linker UUIDs and
cleared the Go build ID from which Go derives its UUID. Checksums and compilation
alone had not established startup compatibility. The old archive is not a
working installer on this host and must not be recommended for further tests.

Owner approval: «да» to correcting Swift/Go packaging flags, requiring UUIDs for
all three payloads, regression tests, new archives and first-window-only smoke
without installation or user configuration changes. Scope: `package-macos.mjs`
and its package/signing fixtures; no setup/auth/trust application logic changes.

- Removed Swift `-no_uuid` and Go `-ldflags=-buildid=` from Mac packaging. Default
  content-derived linker UUIDs are retained rather than generated or patched
  after linking. Every payload in both architectures must have exactly one
  24-byte, nonzero `LC_UUID`; duplicate, missing, zero or malformed commands are
  rejected before packaging. The verified UUID is included in payload metadata.
- New tests first failed against the old verifier (three expected failures),
  then **16/16 workspace/package/signing tests PASS**. UUID refusal covers both
  architectures and all six signing-input positions even when their checksums
  match; no output directory, signing command or Apple upload occurs on refusal.
- Two independent `npm run mac:package` runs **PASS** with Go **1.26.6**, Swift
  **6.2.3 / swiftlang-6.2.3.3.21**, SDK **26.2**, Node **v26.8.1**. Exact toolchain
  strings are retained in each manifest. Existing Security API deprecation
  warnings remain; no new trust-API work is included in this correction.
- Complete manifests, bundle inventories, all six verified UUIDs and ZIP bytes
  **MATCH** across `.build/mac-local-qhlnbP` and `.build/mac-local-OgWBMC`.
  Both ZIP integrity checks **PASS**. Actual read-only signing plan **PASS** for
  the new source; this neither accesses credentials nor signs/uploads anything.
- Native arm64 Go executable `--help` **PASS**. The trust helper with immediate
  stdin EOF returns fixed `{"version":1,"status":"unavailable"}` before decoding
  a request or reaching Keychain APIs. It was not given a certificate or action.
- Actual production arm64 `Excel MCP.app` from `mac-local-qhlnbP` displayed
  **«Excel MCP — настройка»** and **«Переместите Excel MCP в Applications»**.
  AX and screenshot confirmed the expected unstable-location guard and disabled
  setup controls. No stable-path override, test-only launcher, apply, trust,
  client probe or workbook action was used. The test window was closed and the
  running-app inventory no longer contained that local-test instance.

New local-test archives (not Developer-ID signed or notarized):

| Architecture | Archive under `.build/mac-local-qhlnbP/` | SHA-256 |
| --- | --- | --- |
| arm64 | `Excel-MCP-local-test-arm64.zip` | `1e972c182f3cbc90a61301faabeaf8ae663c272f1956ee45a363c4d33d262772` |
| amd64 | `Excel-MCP-local-test-amd64.zip` | `4a635afd0972a9cb39aaa422cd756f685a619b216d440b18657568c989580c93` |

This is startup evidence for the actual local arm64 bundle, not a clean install,
Intel/macOS 13 runtime, managed Go IPC from Applications, Excel connection or
full lifecycle acceptance. **43/48 remains unchanged; 8.6 and 9.2–9.5 stay open.**
The existing `/Applications/Excel MCP.app` was not replaced. No Keychain trust,
LaunchAgent, WEF, client configuration or workbook mutation was requested.

Separate finding **8.5-BUG2 (not approved or changed here):** the legacy
`scripts/workspace.mjs` `crossbuild` command still clears Go build IDs and can
produce standalone macOS CLI artifacts without `LC_UUID`. It is not called by
`mac:package`; the new ZIPs use the corrected direct Go build. Correcting that
separate release entry point requires the owner's agreement. No full Go/race or
Excel integration suite is newly claimed for this packaging-only change.

## Approved 9.1 fixture corrections — 2026-10-08

Owner approval: «исправляй» in direct response to the two proposed test-only
fixes. Only `internal/host/scoped_transport_test.go` and
`internal/setup/expired_anchor_selection_unix_test.go` contain logic changes;
production transport/auth/endpoint/CA/SSL code is unchanged. Real Keychain,
services, manifests, client settings and workbooks are untouched.

- **9.1-BUG1 fixed and verified:** the failed-binding fixture
  closes the old idle pool and uses a cloned TLS transport with no reused
  keep-alives after restart. An atomic failure-hook counter must be exactly one
  before inspecting the disconnected session and rejected credential. An
  arbitrary pre-dispatch HTTP error can no longer count as failure-path coverage;
  all no-acknowledgement/no-secret/no-live-authority assertions remain.
- **9.1-BUG2 fixed and verified:** the selection fixture family
  opts into its existing OS-selected ephemeral endpoint before initial private
  publication. Other first-install/preferred-port fixtures are unchanged. Exact
  continuation must prove its injected checkpoint ran and returned
  `ErrStateDurability`; crash/late-change hit checks remain. The occupied-port
  subcase still binds that recorded endpoint and now requires `ErrEndpointRepair`.
- Full default and production `go vet`, gofmt and diff whitespace PASS.
- Failed-binding **100 default repeats PASS (37.022 s)**, **100 production
  repeats PASS (58.205 s)** and **100 production/race repeats PASS (42.554 s)**.
  Full default/production host packages also PASS (**38.278/36.029 s**).
- Add-in lint (76 files, no fixes), typecheck/default production build,
  **540/540 tests (3973.0305 ms)**, workspace/package/signing mock tests
  **14/14 (3900.319792 ms)**, three-platform crossbuild and both strict OpenSpec
  validations PASS. Local documentation check PASS (54 targets and new heading).
- Five affected production selection groups **PASS ×3 (459.879 s)**, including
  exact continuation, actual process exits, late-native changes, positive
  preservation and the refusal family with the occupied-port subcase. They ran
  alongside the full suites. Full internal production race host **PASS (30.944 s)**.
- Concurrent full default `go test -count=1 -timeout=120m ./...` **PASS**, exit 0:
  setup **2286.763 s**, host **38.278 s**, CLI **53.676 s**, certfixtures
  **6.607 s**; all remaining packages PASS/no-test as reported.
- Concurrent full production `go test -tags production -count=1 -timeout=120m ./...`
  **PASS**, exit 0: setup **2286.729 s**, host **36.029 s**, CLI **53.957 s**,
  certfixtures **6.799 s**; all remaining packages PASS/no-test as reported.
  Both complete suites ran together without exclusions, fixture retries or
  source changes; this is the integrated two-suite repeat after port isolation.
- Full internal production race `go test -race -tags production -count=1 -timeout=120m ./internal/...`
  **PASS**, exit 0: setup **4391.618 s**, host **30.944 s**, CLI **50.143 s**;
  every other internal package PASS, no race detector findings. No exclusions,
  fixture retries or source changes during this run.

Task **9.1 complete; 43/48 complete, five remaining**: 8.6 and 9.2–9.5.
All test/build processes started for this correction checkpoint have finished.
Final documentation check PASS (73 local targets and correction heading);
final gofmt, tracked/untracked whitespace and both strict OpenSpec checks PASS.
The earlier failed checkpoint below is retained in source order, not erased or
relabelled by the fixes. Only automatic software acceptance is closed; no new
live or public-release acceptance, signing, publication, commit or archive.

## Integrated automatic acceptance — 2026-10-08

Owner request: «сделай все что ты можешь сам». Scope: automatic 9.1 checks,
9.6 documentation, review/mock verification of the existing 8.6 pipeline and
local artifacts. No new real Keychain/launchd/WEF/client/book change, Apple
credential use/upload, signing, publication, commit or archive. The native
trust helper is compiled but never run. AGENTS.md still requires separate
approval before fixing a newly found bug.

Final source-ordered results (all listed test/build processes have finished;
failed attempts remain failures):

| Check | Result |
| --- | --- |
| Default full `go test -count=1 -timeout=90m ./...` | **FAIL**, exit 1; host **22.383 s**, setup **2176.949 s**; all other tested packages PASS/no-test as reported |
| Production full `go test -tags production -count=1 -timeout=90m ./...` | **FAIL**, exit 1; setup **2162.790 s**, host PASS **24.119 s**; all other tested packages PASS/no-test as reported |
| Production full internal race `go test -race -tags production -count=1 -timeout=120m ./internal/...` | **FAIL**, exit 1; host **29.111 s** (BUG1), setup PASS **4337.202 s**; all other internal packages PASS; no race detector finding reported |
| Default and production `go vet ./...` | PASS |
| Add-in lint | PASS, 76 files checked without fixes |
| Add-in typecheck/default production build | PASS, generated protocol check and TypeScript check included; all integration flags absent/default-off |
| First Add-in suite in sandbox | FAIL, loopback `listen EPERM`; an environment restriction, not a successful suite or product result |
| Add-in suite with ordinary loopback permission | PASS, **540/540**, 4151.982375 ms |
| Workspace/packaging/signing mock tests | PASS, **14/14**; no real signing/Apple request |
| Workspace crossbuild | PASS, darwin/arm64, darwin/amd64, windows/amd64; local `.build/release` only |
| Mac packaging | PASS, both native bundles, Info.plist and deployment checks; `.build/mac-local-W1gkYh`; expected deprecated Security API warnings visible |
| Second native packaging / reproducibility | PASS, `.build/mac-local-inf2g6`; complete manifests, payload files and both archive SHA-256 values match the first run exactly |
| Read-only signing plan on actual new bundles | PASS; no credentials, Keychain access, writes or uploads; 8.6 still open |
| Formatting | Initial `gofmt -l` listed only `internal/setup/uninstall_trust_choice_test.go`; gofmt applied to that test file without logic changes |
| Additional Linux/amd64 production CGO-free binary | PASS; crossbuild only, no Linux runtime claim |
| Native wire/bridge/presentation fixtures | PASS, including all 32 bridge modes; existing binaries from unchanged final 8.3/8.4 Swift source |
| Go-writer/native operations and setup UI fixtures | PASS, 41 operation envelopes/29 resource types/19 flows and 14 setup envelopes/all eight client subsets; no real engine effects |
| Native SSL adapter/removal fixture rebuild and execution | PASS; temporary/in-memory native capabilities only, no Keychain calls; deprecation warnings retained |
| Documentation/format/OpenSpec | PASS: 69 local documentation targets, gofmt empty, git diff whitespace clean, both changes strict-valid |

The expanded guide/engine/test-README local link check subsequently passed
**94 targets**; explicit touched-file trailing-whitespace scan found no matches.
Reproducible local ZIP checksums: arm64
`1baeb8a90af926cdd3c04439b0920ed15d2c11c2a42d685bf6bed20f4b2f880f`,
amd64 `471e2cf067fff2a2170fe8a61d2ab0db75852f0f0d12570daa4fd5f5d46a07f3`.
These are local build outputs, not signed public distribution checksums.

Installed `notarytool help submit` confirms the pipeline's fixed profile,
JSON/no-progress, wait and `600s` timeout options. Stapler/codesign/spctl usage
was inspected without any artifact action; their usage exits (64/2/2) are not
verification failures or signed-artifact PASS. No identity/credential search,
Keychain authorization or Apple request was performed.

The existing separately approved diagnostic CA was rechecked before read-only
policy evaluation: SHA-256
`d56cd027e5e09bebc3d14500f4caa20ebf70f525b6416e0ac26bb48d2ea50e47`,
expiry 2026-10-30 18:07:50 UTC. Newly compiled `mac-trust-probe.swift` passed
**7/7 explicit-anchor** and **8/8 system** expectations on the current Mac.
Both original/replacement loopback SSL leaves are accepted; external IP/DNS,
clientAuth-only leaf, forbidden sub-CA and signing are rejected; system mode
also rejects basic-X509. `trustStoreChanged=false`, network fetching off;
system mode has no explicit anchors. No import/write/renewal/Excel request.
This repeats narrow-policy evidence, not clean-user setup 9.2, actual WebView
or lifecycle 9.4 acceptance. A supplementary process-list diagnostic was denied
by the sandbox and yielded no test progress; no success is inferred from it.

### 9.1-BUG1 — Failed-binding fixture after server restart

Default full host run failed (**22.383 s**) and production race host run failed
(**29.111 s**) in `TestScopedTransportFailedBindingNeverAcknowledgesResumeCredential`:
the assertion expected one disconnected session, but observed an empty session
list. The production non-race host package passed (**24.119 s**). Thirty isolated
default repeats passed (**7.157 s**), so a single green rerun is not resolution.
Another **100 production/race isolated repeats PASS (37.976 s)** without a
source change; the earlier two full-package failures remain unresolved.

The fixture reuses the HTTP client after shutting down the first server and
starting another on the same address. Any `client.Do` error is accepted as if
the injected binding-publication failure was reached, without a dispatch hook.
An old connection/restart timing failure can therefore skip that path entirely.
This is a diagnostic explanation, not proof of production authority leakage:
the actual failure showed **zero**, not a connected session. Proposed separate
test-only fix: fresh connection after restart and explicit proof that the
injected publication failure ran; preserve all no-ack/no-live-authority checks.
Approval was requested asynchronously; **no such logic change applied yet**.

### 9.1-BUG2 — Expired-anchor fixture endpoint / checkpoint isolation

The finished full default suite failed
`TestExpiredAnchorSelectionExactContinuationAcrossPrivateCheckpoints/selection:receipt-published`
with `setup state is missing` (parent **37.53 s**, subcase **1.47 s**).
The full production suite additionally failed:

- `TestExpiredAnchorSelectionProcessExitRetainsOnlyRecordedNativeAuthority/pair:runtime.json:prepared`
  (parent **44.25 s**, subcase **1.79 s**): child exited 1 instead of expected
  118, with `installed endpoint requires repair; origin was not changed`.
- Exact-continuation `selection:pair-intent`, `pair:installation.json:prepared`
  and `pair:commit:before` (parent **32.73 s**, subcases **1.77/2.04/1.77 s**):
  `setup state is missing` at the expected receipt read.
- `TestExpiredAnchorSelectionLateNativeChangesCannotFinishOrAcquireGenericAuthority/plist-before-runtime`
  (parent **30.93 s**, subcase **2.07 s**): endpoint-repair refusal before the
  intended late-change checkpoint.

The three full suites ran concurrently on this host. These fixture helpers
default to preferred port **3000** through `firstPreparationAt`, close the
first lease, stage CA work, then reserve that historical endpoint again.
Other simultaneous fixture processes can hold it meanwhile. The actual
selection engine refuses a busy endpoint without changing origin;
the tests do not consistently prove their intended fault hook was reached
before inspecting an expected receipt. The occupied-port errors plus missing
receipt/unchanged-hook symptoms support this fixture-isolation explanation;
it is not yet an applied fix or a completed regression result.

Proposed separate **test-only** correction: use the helper's existing ephemeral
endpoint option for the affected selection family, retain explicit occupied-port
coverage, and assert the exact injected checkpoint was reached. No production
endpoint/auth/CA/SSL guard, unknown outcome or native proof would be relaxed.
Approval requested asynchronously; **no logic change applied**. A three-repeat
production selection group subsequently **PASS (273.710 s)** alongside the
then-active full race, without source edits. The complete production race setup
package also **PASS (4337.202 s)**; its enclosing internal suite still failed
because of host BUG1. Like BUG1's isolated repeats,
this is diagnostic, not resolution of the earlier concurrent full failures.
Negative TLS handshake logs are retained from intentional certificate
tests, not misclassified as a new trust acceptance result.

### Documentation handoff 9.6

The [user guide](mac-user-setup-draft.md) now describes the implemented local-test
install, status/probe, expiry/re-pair, add-client, resource repair and uninstall
routes, partial results and separate SSL/three-ack erase choices. The new
[compatibility/release report](mac-setup-release-status.md) keeps 9.2–9.5 live
gates, 8.6 credentials/public artifact, Intel/macOS-13 runtime and separate
MVP/chart/Windows/legal gates open. README links to the current guide; the older
MVP release report keeps historical versions/results instead of treating them
as current acceptance. **9.6 complete; 42/48 complete, six remaining**.

Read-only host metadata: macOS 26.5.2 (25F84), installed Excel 16.113.3 /
CFBundleVersion 16.113.26092714, SDK 26.2. No new actual Excel test was run.
No agreed clean user/VM and no supplied signing credentials were established
by this request; historical diagnostic permissions are not reused for new
installation/trust/client mutations. Full 9.1 remains open after failed
default/production/race attempts, with BUG1/BUG2 awaiting separate fixture-fix
approval; live 9.2–9.5 and signing 8.6 remain open. All test/build processes
started for this checkpoint have finished. No commit or release was made.

## Approved GUI 8.3-8.4 checkpoint — 2026-10-08

Owner request: «делай 8.3 и 8.4». Software block only: no new real Keychain,
launchd/WEF/client/workbook effect, signing, publication, commit or archive.
Existing Go setup authority is retained. Native resource selectors create new
owner-child sessions; they are not serialized plans or eligibility proofs.
Explicit consent remains separate for effects, SSL, CA selection/service and
recovery loss. No automatic retry/erase/force-close or stale readiness claim.
See [coverage](mac-setup-gui-coverage.md#approved-83-84-software-checkpoint--2026-10-08).

Source-ordered results:

- Added optional `stream_progress` and public phase response writer. First
  production progress tests PASS (setup 4.097 s). Actual Go first CLI including
  opt-in progress → exact SSL decline PASS (1.791 s), preserving prepared keys
  and dispatching no dependent native phases. Existing CLI mode has no added
  progress frames.
- Affected production first boundary/workflow/read/CLI selection PASS:
  setup **25.648 s**, CLI **5.277 s**, including cancellation, failures,
  first/resume and public writer contracts. Temporary loopback access followed
  the normal approval path; native effects use isolated fixtures.
- Initial Swift maintenance compilation failed because one selector-title
  expression exceeded the type checker's complexity limit. It was split into
  equivalent bounded expressions, then all native sources compiled. No trust
  or ownership guard was loosened.
- Initial native operation/Go-writer checks PASS, then expanded with prior
  erasure, no-trust EOF routes, metadata-only repair and initial decline.
  Final **41 exact writer frames + 19 AppKit/owned-test-child flows ×3 PASS**.
  All 29 resource-preview types pass; separate erase/SSL acknowledgements,
  resource review → fresh child, partial nonzero output, expiry preserved across
  status, status-before-EOF withholding and malformed/correlation cases pass.
- Existing **14-frame setup/UI suite ×3 PASS**, including all eight client
  subsets, prerequisite/profile/location conflicts, trust decline and owned
  cancellation/recheck. Wire, bridge and presentation fixtures PASS. Tests use
  unshown AppKit windows and copied test children only; the normal GUI never
  launches this fixture code.
- Initial combined race regexp selected the CLI exact test, but no setup
  tests: CLI ×2 PASS (**7.141 s**); setup's `[no tests to run]` is not evidence.
  Corrected exact progress prefix then ran setup race **×3 PASS (24.596 s)**.
- Final design reconciliation found that GUI diagnostics displayed probe evidence
  but had not called the existing Go managed-command probe. The binding was
  completed inside approved 8.4: GUI sends only `probe_managed_command:true`;
  Go derives the protected runtime, runs eligible selected commands sequentially
  within one eight-second deadline, and rechecks the exact private snapshot.
  No executable/argv/environment is accepted from this boolean. Old CLI status
  remains no-command; plan/apply/pair reject this status-only request.
  Initial compilation used a nonexistent loader name; it was replaced with
  the existing read-only OpenPrivateState/Load/Close boundary. The first
  state-change test failed (**0.924 s**) because its fixture used non-journalled
  initialization before journalled publication. The fixture now initializes
  journalled state; no production proof was weakened.
- Public status with three actual MCP helper children PASS (**1.486 s**): only
  initialize/tools-list, no tool call, unchanged private snapshot and independent
  command/client evidence. Failure/wrong-component/cancel/changed-state and
  missing/private-review prerequisites are covered. Combined final affected
  production race **×2 PASS (setup 44.375 s, CLI 9.674 s)**; final stdio/private-review
  policy race **×2 PASS (3.805 s)**. UI/writer suites were rebuilt/repeated after
  the binding, with stale status rows withheld until a fresh normal exit/EOF.
- Production `go vet` on setup, CLI and wire generator PASS. Four CGO-free
  production Go binaries build for darwin/arm64, darwin/amd64, linux/amd64 and
  windows/amd64. Both complete Swift launchers compile without the fixture macro
  for `arm64-apple-macos13` and `x86_64-apple-macos13`. This is compile/crossbuild,
  not Intel/macOS-13 execution or signed artifact acceptance.
- Packaging's five metadata/path/Mach-O/assets/checksum tests PASS. Native
  source list now includes the display-only maintenance model. Strict OpenSpec,
  formatting and explicit touched-file whitespace checks PASS.

Tasks **8.3/8.4 checked; 41/48 complete, seven remaining**: 8.6 and 9.1–9.6.
Actual keyboard/VoiceOver, native trust prompts and clean-user installation
remain host-dependent integrated checks, not silently accepted exceptions.
Diagnostics display actual Go reports, with command-probe evidence distinct
from actual client connections. GUI status requests Go's fixed protected-runtime
initialize/tools-list probe; CLI without the boolean remains no-command.
The recovery-loss screen
does not claim forensic wipe or removal of workbook backups. General repair's
metadata-only scope remains explicit, with separate fresh resource repair.
No full 9.1 or live 9.2–9.5 acceptance is claimed by these scoped checks.

## Approved GUI 8.2 checkpoint — 2026-10-07

The owner approved implementation after selecting «Список этапов». The existing
OpenSpec requirements remain unchanged. The native five-stage Russian sidebar
now implements 8.2's selection/discovery/stable-location/preview/trust block;
Go retains all setup authority. The selected profile/executable inputs are
bounded explicit JSON, not inherited child environment or a command to execute.
Complete typed discovery/preview metadata is required before the UI can proceed
or approve. Missing unselected clients do not block the others. Existing config
files are not misrepresented as proof of an owned MCP entry.

Source-ordered results:

- Initial Swift wire and complete arm64/x86_64 launcher compile checks — PASS.
- Initial expanded presentation/bridge fixtures — PASS; no actual window,
  real setup child or native trust helper was opened/executed.
- Initial setup UI fixture compilation — FAIL, three throwing expressions in
  `precondition` autoclosures. Corrected only the test expressions to evaluate
  throwing calls before the assertion; subsequent compilation — PASS.
- Exact first 11 Go-writer envelopes and six native UI fixture cases — PASS.
- Targeted production CLI read/apply selection in the ordinary sandbox — FAIL,
  CLI 3.812 s, at first-plan endpoint checking. The exact selection passed after
  the normal approval path allowed temporary loopback sockets: CLI 4.647 s.
  No foreign listener was stopped and no endpoint/production guard changed.
- Expanded minimal-window layout assertions — FAIL twice: a label frame is
  four pixels wider than its AppKit alignment rectangle. The test now measures
  layout alignment width and excludes hidden ancestors, rather than requiring
  the standard drawing outset to fit inside that rectangle. Production layout
  constraints were not weakened. Successful cases clean only their own UUID
  fixtures; crash residue remains ignored repo-local cache data.
- Revised metadata/view checks — PASS; the 13-envelope version then passed
  three complete rounds including no-op/existing-file preview and cancellation.
- Final **14 exact Go-writer envelopes plus native UI**, three complete rounds
  — PASS. Each round covers 11 window modes, all eight client subsets and one
  owned-child cancel/recheck flow. Negative projections/profile-input tests
  also pass; nil Go slices, renewed/replaced TLS paths, no-op and before-stamps
  are accepted only in their known public shapes.
- Final wire runtime, 32 bridge action/mode cases and presentation/unshown
  AppKit runtime — PASS. Correlated separate effects/SSL decisions, EOF/exit,
  malformed/extra output, nonzero exit and retained-effect cancellation remain
  covered. No password field or forced app/workbook close is introduced.
- Final complete production Swift launchers for arm64/x86_64, without the
  fixture macro — PASS. Mach-O CPU and macOS 13.0 deployment metadata checked.
- Developer Go wire-generator build (`go test`, no Go test functions) and vet
  — PASS. It only constructs metadata and invokes production response writers.
- Packaging unit fixtures — PASS, 5/5. This is not a fresh package/release build
  or a public artifact verification.
- Final strict OpenSpec validation, formatting and tracked/explicit touched
  untracked whitespace checks — PASS. OpenSpec reports 39 complete, nine open.

The [GUI coverage matrix](mac-setup-gui-coverage.md) records the agreement,
reproducible commands and limits. Task 8.2 is checked: **39/48, nine remaining**.
Full activation/progress/expiry (8.3), subsequent readiness/maintenance UI (8.4),
public artifact gate (8.6) and full/live acceptance (9.x) remain open. These
software tests neither click a real native picker nor prove Intel/macOS-13
runtime behavior or actual client/Excel/trust readiness. No real Keychain,
service, WEF manifest, client profile or workbook was changed; no staging,
commit, archive, signing or public publication occurred.

## Approved 7.1/7.2 workflow checkpoint — 2026-10-07

The required software workflow coverage has completed; **7.2 is checked**.
7.1 was still open at that checkpoint pending separate approval/fix of BUG1 below. This is separate
from the completed R1–R5 checkpoint and does not close full change acceptance 9.1.

The existing six Go CLI actions retain bounded versioned JSON, local rederived
previews and allowlisted typed decisions. New common negative tests cover all
six actions: unknown/duplicate/aliased fields, unsupported versions/platforms,
serialized executable plans, arbitrary argv, unsolicited approval and oversized
input. The read-only plan/status and per-action stale/cancel tests are retained.

The approved ordered workflow now supports a fresh native continuation from
committed initial private/TLS/auth preparation and proven pre-start trust/plist
prefixes. It reserves the exact published endpoint without fallback; unknown
bootstrap/listener, edited files, partial publication and unsupported records
remain review/reconciliation, not automatic replay. A new effect decision and
separately correlated exact SSL decision are required. Original owner/recovery
file identities/digests are sealed for the fresh session; no initializer or
credential generation is used for existing keys. Committed SSL and owned plist
are observed/reused, not dispatched again; committed SSL ownership can finish
only after the exact recorded native after-proof is observed. A serialized
preview/session cannot construct the native continuation capability.

`resume_prepared` is an optional strict true-only first-workflow wire tag,
included in the preview digest and checked across SSL/final frame correlation.
The thin Swift shell recognizes its bounded generation range and explains
reuse/retained outcomes. Full repair/diagnostics/profile GUI is still 8.x.

Collected results (each refers to its actual source checkpoint):

- New prepared continuation/prefix selection — production PASS, 13.995s.
- Actual fresh-process setup workflow: decline, test-owned process kill after
  preparation, retry, three selected clients, clean no-op rerun and real
  probe/bind race — production PASS, 9.364s. Fake trust/launchd and temporary
  owner-authenticated TLS/FD handoff only, not native Mac host acceptance.
- Common six-action negative CLI matrix — production PASS, 0.641s.
- Integrated workflow/CLI selection — production PASS: setup 60.373s, CLI
  22.596s, before the later additional actual CLI exit/resume test.
- Actual bounded `setup apply` CLI exit/resume: old child choice rejected,
  fresh separate effects/SSL decline/cancel, unchanged protected keys —
  production race ×2 PASS, 4.838s.
- Complete production CLI after the additional exit/resume test — PASS, 12.070s.
- Default and production touched-package Go vets — PASS.
- Current-source affected default selection — PASS: setup 43.676s, CLI 2.277s.
- Final current-source affected production race ×2 selection — PASS: setup
  210.049s, CLI 9.895s, including the corrected high-port CLI fixture and all
  new native trust/plist/pending-handoff negative cases. Every test process
  finished. No final running suite is labelled as a PASS in advance.
- Latest native-proof/key-inode/prefix resume selection — production race ×3
  PASS, 131.188s, including changed SSL, substituted plist and pending handoff
  refusal after the high-port fixture correction.
- Updated Swift strict wire fixture — PASS. Full bridge/presentation runs and
  complete setup/CLI and repeated workflow race results are recorded below.
- Swift bridge fixtures — PASS, including generations 1/2/3 resumed prefixes
  and changed SSL continuation scope rejection; production launcher compilation
  for both arm64 and x86_64 at macOS 13 — PASS.
- Swift presentation/AppKit fixture — PASS without opening a window.
- First combined production race ×2 selection — FAIL (setup 203.126s; CLI
  10.009s PASS). Some freshly published test installations used shared preferred
  port 3000; while the original lease was released another concurrent test
  binary occupied it. The production exact-installed-origin refusal was correct.
  New resume fixtures now obtain a high-port retained lease before any private
  publication; the separate actual preferred-port race case is unchanged. No
  production fallback, timeout or retry policy was weakened. The corrected
  repeated run — PASS: setup 219.985s, CLI 9.987s. Full setup/CLI was launched before the later
  test-only fixture isolation/CLI exit-test changes, so its eventual result
  will retain that source-order qualification.
- That pre-isolation complete production run — FAIL (setup 1542.437s; CLI
  13.692s PASS). Its sole failing test was the old shared-3000 version of
  `TestPreparedFirstResumeReusesCommittedTrustAndPlistWithoutReplay/trust-committed`,
  correctly refused as `ErrEndpointRepair`. It compiled before the documented
  isolation correction and cannot be reported as a current full-suite PASS.
  Corrected scenario repeats above pass without changing any production rule.
  Expected negative TLS handshakes also produced bad-certificate diagnostics;
  they were not test failures. General full change acceptance stays task 9.1.
- Four CGO-free production Go builds — PASS (unsigned/private `.cache`
  artifacts). SHA-256: darwin/arm64
  `d021838df1ed6c238839b952e5fbd11f9f9f277fd152db6868093f598421a2e8`,
  darwin/amd64 `04db6d24ea0599ed0f190f0c5a6aeb7e7b04aac3c8df6420eb7c3fefc1ad7d65`,
  linux/amd64 `382d53a498f175ec59a7adb22e5e379353b45ac71796358a6d6ea36ecd8041c4`,
  windows/amd64 `ce345ab2bf3da5837bc254857d5605ae9404518502ff061c0a938a0605764386`.
  Cross-compilation does not implement Windows setup or constitute release.
- Strict OpenSpec, tracked diff and explicitly checked untracked touched-file
  whitespace, formatting — PASS at this checkpoint.

The [ordered recovery/coverage matrix](mac-setup-workflow-coverage.md) describes
the supported fresh workflow and the exact review/resource-repair boundaries,
without presenting unknown native effects as automatically retryable.

Closure: 7.2's specified ordered-step, journal/dependency/cancel/retry and actual
subprocess criteria pass on current source. Overall **37/48, 11 remaining**.
The older complete-run shared-port FAIL is preserved; it is not recast as a full
current-source PASS or a completed 9.1. Real Keychain, LaunchAgent, WEF, client
profiles and workbooks were not changed. No staging, commit, archive or public
artifact/signing action was performed.

Corrective attempts are not passing evidence: the first new test compile used
two return values for a three-value function; the extended directory fixture
compile used `.Proof` on a `DirectoryProof`. The initial resume test attempted
to read the fixed auth/recovery keys with the intentionally narrower generic
journal reader and failed closed. The correction uses an existing package-private
native read-only proof capability for only those fixed names; the public reader
allowlist was not expanded. The corrected runs are listed above. Two Swift
bridge/presentation compile attempts omitted or mistyped the actual
`WIZARD_BRIDGE_FIXTURE` define; fixture accessors were unavailable. Attempts to
run the missing artifacts returned exit 127, not PASS. Production builds never
enable that fixture define.

### 7.1-BUG1 — maintenance response boundary; separately approved

Read-only inspection found `WriteSetupMaintenanceResponse` accepts short writes,
counts the serialized payload without its final newline and lacks the same
typed envelope validation as apply/pair/read. A separate owner approval was
requested before changing that existing logic, per AGENTS.md. The owner then
approved it with «делай», 2026-10-07. The new checkpoint below records the scoped
correction; it does not reopen 7.5 or authorize real Keychain/service/client changes.

## Approved 7.1-BUG1 maintenance boundary checkpoint — 2026-10-07

Implementation and current-source verification are complete; **7.1 is checked**.
Together with completed 7.2 the change is **38/48, 10 remaining**. See
[maintenance IPC coverage](mac-setup-maintenance-ipc-coverage.md) for exact
projection/phase and fixture boundaries.

The writer validates fixed stage/action/scope, all typed approval/result fields,
correlation, counts, UTC lifetimes, retained resources and complete versus partial
outcomes before writing. Resource details decode as their exact concrete public
preview type; unknown, duplicate, missing/null/type-invalid fields are rejected.
One short write is `io.ErrShortWrite`, with no write retry. The 64-KiB limit
includes the terminating newline; invalid frames write no bytes. Empty public
maintenance items are copied into the originally hashed `[]` without mutating
the caller. Native effect, trust, service and erase logic is unchanged.

Collected results, in source order:

- Writer default regression selection ×3 — PASS, 1.999s, after final production
  retention/recorded-erasure guards.
- Combined production maintenance/resource/sequence/historical selection — PASS:
  setup 55.652s, CLI 6.065s, before additional terminal-stage/field guards.
- Broader six-action/CA-lineage production selection — PASS: setup 146.862s,
  CLI 14.241s. It compiled before the final recorded-erasure retention tightening;
  the final repeated run below uses that guard.
- Current-source default affected selection — PASS: setup 36.396s, CLI 9.330s.
  The additional CLI preview short-write fixture was added afterwards; its
  separate repeated result is recorded below.
- New CLI preview-short-write regression — production race ×10 PASS, 5.382s.
  Repair/uninstall abort before any native effect and preserve installation/auth.
- All new maintenance-writer regressions — production race ×10 PASS, 9.413s,
  including every concrete child shape and native declined classification.
- Complete current-source CLI suites — production PASS 11.886s; default PASS
  13.435s. The full setup/change suite remains a distinct 9.1 gate.
- First broad current-source production race ×2 — FAIL: setup 931.053s;
  CLI PASS 45.418s. One `MaintenanceBUG2.../explicit-erase` iteration returned
  `owned-files`/`MAINTENANCE_REVIEW_REQUIRED` with an unknown quarantine outcome
  before any response writing. Its strengthened writer assertion accepted that
  truthful partial frame; the old lifecycle success assertion failed.
  Read-only `pmset` evidence shows clamshell/sleep-service/maintenance sleep
  during this run (2026-10-07 07:51–08:58 +0300). Active CPU/test time and wall
  elapsed differed by over an hour. Sleep crossing the original 15-minute
  consent is a plausible explanation, not proof of the exact checkpoint.
  The result stays FAIL. Fresh isolated repeats and the remaining identical
  selection are now split for verification; no production or fixture deadline,
  proof, retry policy or system power setting is changed.
- The exact failed explicit-erase lifecycle scenario in fresh isolated fixtures —
  production race ×3 PASS, 211.387s, with no source or deadline change. This
  establishes successful repeated current-source execution, not a retroactive
  PASS of the interrupted combined run or proof of its precise failure cause.
- CA-lineage negative observer scenarios in isolation — production race ×2
  PASS, 95.339s. Native writes remain unreachable on substituted provenance.
- CA-lineage recovery-retention lifecycle in fresh isolated fixtures — production
  race ×2 PASS, 135.313s.
- Remaining identical six-action/maintenance/resource/sequence/historical
  selection — production race ×2 PASS: setup 364.897s, CLI 45.427s, including the
  added short-output CLI test. The split runs cover all original selection groups
  without excluding the failed scenario. Every process has finished.
- Default/production touched-package vets and four CGO-free production builds —
  PASS. Builds target darwin/arm64, darwin/amd64, linux/amd64 and windows/amd64,
  private unsigned `.cache/mac-setup-7-1-boundary-*` artifacts. This neither
  implements Windows setup nor constitutes a distribution artifact.

Corrective attempts are retained as FAIL, not passing evidence:

- Initial production selection: setup PASS 21.501s; CLI FAIL 3.194s. The strict
  digest guard exposed the empty public copy's `null` versus native hashed `[]`.
  The writer now projects the native canonical array, without accepting a wrong
  digest or changing private state.
- Next CLI selection FAIL 3.859s: a later sequence child has its own deadline,
  while the original parent deadline is enforced/reported separately. Validation
  now preserves both, rather than incorrectly requiring identical deadlines.
- A test-helper attempt FAIL (setup 18.582s, CLI PASS 6.314s) used the generic
  private-document decoder for a response containing `json.RawMessage`. The
  assertion now parses the response then revalidates its concrete projection.
  Production decoding/permissions were not broadened.
- A strengthened real-outcome selection FAIL (setup 24.400s, CLI PASS 6.078s)
  exposed the writer's initially omitted, legitimate retained `missing` state.
  The typed state allowlist now distinguishes missing manifest/service and
  file/entry-missing clients. This retains review rather than treating absence
  as a successful native removal.

Reproducible final selections (with the workspace Go build cache):

```sh
go test -tags production -race ./internal/setup ./internal/cli -run '^Test(MaintenanceResponse|ResourceRepairSequence|PublicResource|PublicHistoricalResource|SetupMaintenance|SetupResourceRepair|SetupRepairCLI|MaintenanceHistorical|UninstallHistoricalTrust|SetupAllCommands|SetupRead|SetupApply|SetupPair)' -count=2 -timeout=20m
go test -tags production -race ./internal/setup -run '^TestMaintenanceBUG2SelectedSSLObserverRejectsSubstitutedLineageBeforeNativeCall$' -count=2 -timeout=10m
go test -tags production -race ./internal/setup -run '^TestMaintenanceBUG2UninstallUsesCurrentSelectedRootAfterSecondReplacementAndRenewal$/retain$' -count=2 -timeout=10m
go test -tags production -race ./internal/setup -run '^TestMaintenanceBUG2UninstallUsesCurrentSelectedRootAfterSecondReplacementAndRenewal$/explicit-erase$' -count=3 -timeout=15m
```

Current unsigned Go artifact SHA-256: darwin/arm64
`c744486573a84442f68414cad38be51ac50257bf6e7d3132c0fcf13289352616`,
darwin/amd64 `e09c504fc73125cb2e8aa39b9d44e2b229ac8ad3197015e28164d7b9fafdda0b`,
linux/amd64 `dd0842ba097e913750b6e836b4ec63bca051892197eb96656f2c7876f5d9d359`,
windows/amd64 `83ab82eb558e0423c914c4eca9411afa25308eac62874f4714dc838e643c843d`.
Final formatting/vet/strict OpenSpec and explicit touched-file whitespace checks
pass. The earlier combined FAIL is retained, not rewritten as a success.

No full current-source setup/change suite is claimed by these targeted checks;
9.1 and live/GUI/signing acceptance remain separate. Real Keychain, LaunchAgent,
WEF, client settings and workbooks are unchanged. No commit/archive/publication.

## Final R1–R5 source checkpoint — 2026-10-07

Final-source execution has completed successfully; checkbox 7.5 and all five
permanent R1–R5 blocks are complete. Their IDs and closure criteria are unchanged.
BUG1, BUG2 and BUG3 each have separate owner approval. Quota stop
thresholds are disabled only for this session by the owner; this is not a way
around actual provider limits. No staging, commit or publication is performed.

### Implemented behavior at this checkpoint

- R1: separately consented removal of each exact historical CA from protected
  native lineage, durable one-shot ACK/receipt and fresh classification without
  removal replay. Real fixture child exits cover before native write, returned
  removal without ACK, and durable ACK. Another child classifies the retained
  outcome; native absence cannot manufacture a committed ACK.
- R2: sequential replacement and same-CA renewal preserve the full predecessor
  lineage. Missing and byte-identical copied receipts fail closed with concrete
  preserving next-actions. Uninstall uses the proved active CA (BUG2), while
  missing/pending/unknown old-removal receipts stay visible as historical review
  items (BUG3), including after separately approved recovery erasure. The report
  does not assert whether an old native trust record is present or absent.
- R3: supported original/repair file ownership, typed service/trust/directory
  outcome classification and root0/later-root/renewed-leaf owned cold-start stay
  distinct. Fresh `continue-early-manifest` verifies actual owner HTTPS/PID and
  exact service/TLS/trust/auth/recovery proofs, creates only genuinely absent
  bootstrap/final WEF, issues a fresh limited invite and commits original XML
  ownership. Healthy Add-in identities, keys, endpoint and unrelated XML remain.
  `classify-enrollment` is metadata-only for an exact published prepared inode.
  `continue-enrollment` has separate fresh consent: only positive NotApplied
  permits publishing the same recorded document, using the proved prepared
  inode or, if none was recorded, a newly journalled exact publication. Missing
  staging, unknown files and hash-only authority are review, not reconstruction.
  Absent-target publication is atomically no-replace; existing-target publication
  retains the documented locked before/after native checks. No credential entropy,
  new rotation/revocation decision, directory creation or deadline refresh occurs
  in this scope: it completes the original recorded authority document, not a
  newly chosen ledger update.
- R4: bounded read-only selector/ID discovery and concrete review actions are
  informational, not eligibility or execution authority. Single-resource and
  ordered-sequence CLI frames require independent typed choices per child. Early
  enrollment-to-manifest continuation stops on cancel/partial outcomes. Legacy
  metadata-only repair remains compatible, including pending private publication;
  terminal uninstall is not reopened. `complete: false` remains independent of a
  successful resource step or sequence, never client/Excel readiness.
- R5: final-source full production and focused repeated race regressions below
  cover both the new behavior and retained maintenance/CA/resource foundations.
  Real process exits are tests in temporary trees, not simulated exceptions.

All native operations here use temporary private-state/WEF/client trees, fake
trust/launchd adapters, actual temporary loopback owner HTTPS/PIDs and fixture
child processes. No real Keychain, LaunchAgent, WEF, client config or workbook
is changed. This is software task 7.5, not GUI 8.x, change acceptance 9.1 or
live Mac/AI-client gates 9.2–9.5; full 7.1/7.2 remains separate.

Coverage inventory for the unchanged acceptance matrix (names identify tests,
not independent readiness claims):

| Agreed boundary | Executable coverage |
| --- | --- |
| Preview/cancel/correlated bounded choices | `TestSetupMaintenancePreviewAndCloseAreReadOnly`, `TestSetupMaintenanceRefusesStaleExpiredCancelledOrUncorrelatedApproval`, resource sequence and actual bounded-stdio CLI tests. |
| Missing resources/parents, unrelated configs | `TestMissingResourceDirectoryRestoresOnlyOneExactComponentWithSeparateFileConsent`, `TestMissingManifestDirectoryDoesNotCreateOfficeParent`, all three client adapters and public missing-resource tests. |
| Foreign/edited/substituted resources | Missing-manifest symlink/history tests, exact prepared-promotion conflicts, CA missing/copied receipt review, client whole-backup non-restoration and ownership native-proof guards. |
| Entropy/capacity/ID/deadline preflight | `TestMissingResourceDirectoryPreflightEntropyCapacityAndProvenance`, restart trust/directory ID/capacity tests (BUG1), manifest slow-entropy and anchor original-deadline tests. |
| Actual exits and fresh consent, no blind replay | Historical removal native/ACK exits; enrollment intent/prepared/authority exits; resource-sequence, anchor/private-pair, quarantine and fresh-process uninstall exit tests. |
| Two CA replacements, renewal, separate trust choices | Anchor-lineage and per-edge historical removal tests, public TLS selection/start sequence, selected-root maintenance retention/erase (BUG2/BUG3). |
| Terminal/unknown outcomes and recovery policy | Enrollment closure/erasure refusal, recorded outcomes, `TestRecoveryEraseIncludesExactResultErrorAndUnknownOperationInventory`, terminal-uninstall resource refusal. |
| Preserve Office data/cache and own-service boundary | `TestSetupMaintenanceMissingOwnedTargetRetainsOfficeContainerAndCache`, foreign PID refusal, authenticated own-job drain, unrelated cache/inode assertions across fresh children. |

### Source-order and correction record

| Checkpoint | Result and scope |
| --- | --- |
| BUG3 report-only | PASS setup 16.046s; no matching CLI tests in that expression. |
| BUG3 + common maintenance/BUG2 production | PASS setup 105.442s, CLI 2.026s. |
| Initial early manifest continuation | PASS setup 15.513s. |
| Enrollment/legacy maintenance corrected production | PASS setup 26.310s, CLI 2.436s. |
| Corrected bounded discovery fixture | PASS setup 3.714s. |
| New R3/R4/report/CLI production race ×2, before exact unpublished enrollment continuation | PASS setup 302.347s, CLI 4.740s. |
| Actual missing/copied CA receipt and bounded CLI enrollment metadata, production | PASS setup 14.396s, CLI 3.399s. |
| Full production before exact unpublished enrollment continuation | PASS all packages; setup 1531.693s, CLI 22.204s. This is broad earlier-source execution, not the final continuation source. |
| Initial exact continuation/early scope production | PASS setup 34.371s, CLI 4.902s. |
| Exact continuation after no-replace change, including existing healthy identity | PASS setup 35.984s, CLI 1.456s. Compiled before the later native-promoter fixture correction. |
| Corrected native prepared promotion/conflict fixture ×10 | PASS setup 1.037s. Exact inode retained on success; changed target and staging retained on refusal. |
| Final-source new R1/R3/R4/report and bounded CLI production race ×2 | PASS setup 608.801s, CLI 14.342s; includes `EnrollmentContinuation`, `RecordedEnrollment`, `EarlyManifest`, discovery/damaged CA lineage, historical report, `HistoricalRemovalActualExit`, actual bounded enrollment/resource CLI frames. |
| Final-source combined R1/R2/R4/R5 production race | PASS setup 510.787s: `MaintenanceBUG2` native-factory/substitution, second replacement/renewal retention and explicit erase, actual fresh-process uninstall, removal of each protected old edge, public TLS selection/start and lost reply, missing Office target/cache preservation and independent erase consent. |
| Final-source full production execution after all Go logic/test corrections | PASS `go test -tags production ./... -count=1 -timeout=45m`, all packages; setup 1603.829s, CLI 25.691s, host 23.233s. Includes all new continuation/native-promoter cases and retained CA/maintenance/resource foundations. |
| Final-source touched-package production vet, strict OpenSpec and tracked whitespace | PASS. |
| Final-source CGO-free production builds | PASS darwin arm64/amd64, linux amd64 and windows amd64 in `.cache/r1-r5-final-build.bq5OIv`; this is compilation, not native execution on all platforms. |
| Add-in typecheck and full unit suite | PASS; 540/540 tests, 3507.728958ms. Add-in source did not change in the later Go continuation extension. |

Failures/corrections are not excluded from the evidence: an enrollment digest-only
fixture initially retained an unknown backup inside bootstrap and was correctly
refused; its backup was moved out of the authority inventory before retesting.
Discovery initially inspected a pending private pair too early; the legacy
metadata-first prerequisite was restored. A discovery test initially used an
artificial early-service fixture not admitted by legacy recovery; the corrected
test uses a real maintenance fixture, without weakening production validation.
The preceding race attempt (316.885s) failed only that fixture assertion and is
not a pass. The Add-in attempt hit sandbox loopback EPERM; the normally approved
loopback repeat passed, with no source change.

The new direct-promoter test initially used a temp directory without the required
native private path/mode. Symlink resolution alone still refused its mode. It
now uses the existing canonical 0700 `statePlatform` fixture; production path
validation is unchanged. Two already-started broader runs were interrupted
explicitly (setup 46.375s / 32.080s) and are not counted as acceptance. Final
production and race runs were restarted after that test-only correction.
All restarted acceptance processes and local builds finished successfully.
Only documentation/checkbox edits followed these final executions; no Go or
Add-in logic/test source changed afterwards. Work stops after the requested five
blocks; 7.1/7.2, GUI and full/live change acceptance remain separate open tasks.

Final-source local build SHA-256 (unsigned, unpublished):

| Target | SHA-256 |
| --- | --- |
| darwin/arm64 | `a071bede8ab738689f4d550f6d288f0898a7822ea4aa1d739c6025c4e421507c` |
| darwin/amd64 | `89c493038d4c3a42a3ed9ad7bc2b0ebe874428787a50c226fad52526905932b3` |
| linux/amd64 | `ad8f3d190d4259e1c87a5a492f3b38f62c2df90ddd14d973fed0b40982ea0761` |
| windows/amd64 | `84e6f4998ff1869a02396b93887092cecea47bcebeacf7630287fce940e2696c` |

## Historical 7.5 maintenance/erase verification — 2026-10-06

Overall progress remains **35/48**. The earlier approved 1–5 maintenance backend
foundation is implemented; it is not the later permanent R1–R5 remaining-block
ledger, which stays open. Complete repair of damaged managed resources is not
yet implemented. All tests
below use temporary installation trees, fake native helpers or loopback TLS,
not real Keychain, Excel, LaunchAgent or client settings. They do not close live
acceptance, GUI integration, complete 7.5 repair or 7.1/7.2.

### Subsequent approved missing-resource repair foundation

#### Previous R1–R4 implementation checkpoint (in progress at that source)

The fixed R1–R5 ledger remains open; overall **35/48**, not a completed installer.
The owner approved all five remaining blocks and separately approved BUG1 and
BUG2. The permanent IDs/closure criteria remain in the change's task ledger.
New software uses fixture-only fake trust/launchd and temporary files/loopback.
No real Keychain, service, WEF, client configuration or workbook changed.

- R1 now has independent exact historical SSL removal consent, one-shot intent,
  native ACK retained before the final replacement checks, and fresh classification
  without replay or consent-deadline refresh. Lost reply/absence cannot fabricate
  an ACK. Default removal PASS (87.123s), extra prepared/codec/late-SSL and
  after-expiry classification cases PASS (48.238s). Removal race x2 PASS
  (639.976s) compiled before those extra cases and the subsequent R2 changes;
  it is not final-source R2/R4 acceptance. Existing readonly review regression
  PASS (105.322s) at the earlier R1 source.
- BUG1 default restart PASS (2.429s), race x10 PASS (34.800s). Trust and both
  directory ID namespaces plus both directory capacity cases refuse before
  bootout/bootstrap; exact plist and journal are retained.
- R2 preserves first-replacement legacy receipt names and uses distinct later
  generation receipt/staging names. The second-replacement fixture initially
  FAIL (10.025s): shared staging made the protected predecessor reader refuse
  a legitimate later staging directory. Distinct staging fixed that new path;
  corrected second replacement/consumer/recovery/provenance-refusal PASS
  (19.970s). Native readers bind archived generic trust dispatch through the
  exact protected source lineage, not a reassigned runtime/path. Active uninstall
  review/removal provenance can derive the selected root's independent SSL receipt.
- Existing expired-anchor/selected-service/historical suites PASS (649.531s)
  at the R2 source **before** the later R3 listener/general-service extensions.
  This is not final-source common resource repair execution.
- R3 adds explicit metadata-only service-file ownership before bootstrap exists,
  without initializing bootstrap or keys; exact auth-parent/absence changes refuse.
  Existing recorded ownership PASS (11.578s). Early ownership/restart race x5
  PASS (26.823s); early ownership/restart/new service-classification race x3
  PASS (19.928s). Service-classification preview is simulation-only; approval
  binds the observed proposal and fresh proofs and cannot bootstrap/bootout.
- Later-root and renewed-leaf current-scope service cold-start default PASS
  (47.829s), before added consumed-history/lost-ACK cases. Dispatch initially
  timed out in automatic approval review; it did not run and was not a policy
  rejection. The permitted single retry executed. Expanded default suite PASS
  (67.719s), including actual owner HTTPS/PID, current leaf, consumed handoff
  retained across metadata generation, loaded-job refusal and fresh classification
  of lost bootstrap ACK without another bootstrap. Recovery-name validation was
  added before this expanded run. Broader final-source regressions remain pending.
- R4 allowlisted resource preview/choice/outcome boundary and CLI wiring are
  now implemented with a bounded ordered sequence. Each child retains separate
  typed consent; the parent deadline remains fixed. Unknown/conflict/pending or
  cancel stops dependent steps. Default public resource/sequence and CLI PASS
  (setup 10.859s, CLI 5.674s). The first separate CLI fixture attempt failed
  because the fixture omitted its required Library parent; corrected fixture
  PASS (2.291s), without changing production prerequisites. Public TLS selection
  then separately approved actual owner HTTPS/PID start PASS (19.815s).
  The legacy metadata-only repair remains a distinct compatible scope, and
  global resource responses never claim full client/workbook readiness.
- R1 exact historical-generation selectors now prove the requested edge from
  all protected lineage while checking the currently active replacement's SSL
  and owner HTTPS/PID. Removal of both older roots after a second replacement
  and renewed leaf, distinct retained receipts/recovery names, unknown edge
  refusal and existing public TLS cases PASS (203.888s). Archived removal
  receipts stay bound to their actual dispatch root, not a later rebound scope.
- R3 initial-root owned cold-start now supports an exact absent bootstrap under
  the retained auth parent, with current native trust/TLS/owned plist and owner
  HTTPS. It neither creates bootstrap nor regenerates keys/first approval.
  First combined attempt FAIL only because the root0 fixture omitted its fixed
  helper. Corrected root0 original/renewed-leaf scenarios PASS (2.517s). Existing
  later-root public/service tests passed in that preceding combined run, but
  this is not a final integrated-source run.
- R3 public auxiliary trust/client-directory/WEF-directory classification is
  read-only except for typed outcome metadata. Native presence without saved
  ACK stays unknown; no mkdir/trust writer/adoption is available. Initial
  auxiliary fixtures used non-journalled raw initialization and were rightly
  refused. Corrected directory fixtures passed; the first corrected trust
  dispatch failed at sandbox-denied loopback bind, before classification. Its
  permitted fixture-loopback run PASS (1.041s), all auxiliary cases.
- BUG2: owner explicitly answered «Да, исправь BUG2 и проверь». Common uninstall
  now derives the selected CA target from the exact committed private pair,
  protected selector/source lineage and committed replacement SSL receipt.
  Initial generic journal remains the compatibility path for root0. Separate
  exact removal and recovery-erase approvals are unchanged. The first test
  fixture omitted native service-file history and failed before its SSL phase;
  the corrected full-history retain case passed, while erase then refused the
  fixture's missing serve lock. Adding the fixture's quiescence lock gave both
  retain/explicit-erase PASS (40.326s). Keyring retention/erase, terminal-bootstrap
  refusal and unrelated Office cache preservation were asserted.
- BUG2 negative native-current/predecessor selector/SSL inode substitution and
  stale snapshot coverage initially FAIL (combined 53.359s) solely because the
  test demanded a later receipt error instead of the earlier protected-state
  refusal. No native SSL observer was called. Only the assertion was corrected;
  combined BUG2/root0 legacy consent/erase/auxiliary default PASS (53.857s).
  Production/race x2 PASS (setup 396.012s, CLI 6.089s with no matching CLI
  tests in that expression). This run started **before** the new actual
  process-exit/fresh-process tests and fixed-factory assertion were added;
  those extensions have their own runs below.
- Current production all-package test-binary compilation PASS (`-run '^$'`),
  before the new process-exit test. This is compilation, not full suite execution.
  No task checkbox, staging or commit has been added.

#### BUG2 and R5 continuation verification — 2026-10-07

BUG2's targeted software fix is implemented; full 7.5 remains unchecked and
overall progress stays **35/48**. Separately discovered BUG3 is recorded in the
permanent task ledger and implementation questions; approval for its reporting
fix is pending, and its logic has not been changed.

- Real fixture process exit before common uninstall's selected SSL-removal
  phase, followed by a separately approved fresh-process uninstall PASS
  (23.527s); production/race x2 PASS (134.124s). The fixture includes two CA
  replacements, renewed leaf and original typed service-file history. The
  interrupted child quarantines/completes only proven earlier phases; the next
  child reads the current native lineage and requests a fresh exact SSL choice.
  Retained keyring, endpoint, TLS scope and foreign Office cache are asserted.
  All launchd/trust adapters are test-only; no real Keychain operation occurs.
- Public resource sequence process exit between original service-file
  classification and early ownership PASS (1.503s). Another process with fresh
  consent completes metadata only: exact plist inode/bytes, retained authority,
  absent bootstrap and per-step partial outcome remain distinct. Combined
  sequence and actual bounded-stdio CLI production/race x3 PASS (setup 9.298s,
  CLI 10.050s), including this process-exit case, strict frames, cancel and stale
  approval. Unlike the preceding broader race expression, this CLI expression
  matches `TestSetupRepairCLIResourceFramesAndFreshSequence`.
- Four CGO-free production crossbuilds initially failed only on Windows with
  the new initial-root recovery helper missing its unsupported-platform stub.
  Adding a fail-closed stub within the approved R3 implementation corrected the
  build; darwin arm64/amd64, linux amd64 and windows amd64 PASS in
  `.cache/bug2-build.te4XXE`. This does not implement a Windows setup workflow.
- Added a read-only assertion through the actual fixed production SSL-observer
  factory: selected-root target survives renewal/current private-pair checks,
  and factory creation changes no files or native trust. Separate fixed-factory
  and substituted-lineage production/race x2 PASS (93.940s).
- Current-source combined production BUG2/all setup-maintenance/public auxiliary/
  resource sequence/actual bounded-stdio CLI regression PASS (setup 90.759s,
  CLI 6.789s). Both real process-exit tests are included. This is targeted
  current-source regression, not all setup tests, whole R1–R5 acceptance, task
  9.1 or live Mac acceptance.
- Final current-source production all-package test-binary compilation PASS
  (`-run '^$'`, not full suite execution). Default/production touched-package
  vet, tracked whitespace and strict OpenSpec validation PASS. All verification
  processes completed; no staging, commit, real-system mutation or task
  checkbox change occurred. BUG3 reporting logic awaits separate approval.

Older sections below describe earlier source checkpoints and are historical,
including statements that historical removal or later-root support were absent.

#### Latest approved historical-anchor review checkpoint

The coupled block now adds `ObserveHistoricalAnchorSSLTrust`, a bounded **read-only**
review of the initial root retained by the first replacement. It derives old
ownership from protected source/archived latest committed trust dispatch and
preserves current new-root ownership. Exact current private/helper/owned-plist/
existing-only auth/recovery/open-enrollment/journal proofs bracket native calls.
Only public CA/leaf DER is supplied to the fixed observe helper, with no apply or
removal consent. Replacement crypto, selected leaf, actual system SSL and owner
HTTPS use current time; historical certificate dates are old ownership evidence
only. Installation locks are released before HTTPS and job/PID proofs are checked
again after the last native SSL observation. Missing, changed, reimported and
broad old records are not adopted/removed; unknown prepared files are retained.

This is review/display evidence, not removal authority, a durable removal receipt,
outcome classification, later-root workflow, full public repair/GUI integration,
Excel readiness or task completion. Old-fingerprint removal's separate consent,
one-shot native receipt/classification and other 7.5/7.1/7.2 work remain required.
No real Keychain, service, WEF, client or workbook setting changed; overall 35/48.

Source-order evidence:

- Initial actual-owner-HTTPS positive PASS (13.741s), before the extra final
  job/PID guard. Initial review/default suite PASS (86.417s) and production race
  x2 PASS (505.690s) at that earlier source checkpoint.
- A separate late-final-job-PID negative test then FAIL (4.624s): the job could
  change during the last SSL helper after the previous post-HTTPS comparison.
  The new review now makes a concluding exact job comparison and fresh private
  guard. This was corrected inside the new approved replacement-review boundary;
  older separately gated service-restart defects remain unchanged.
- Corrected default review suite PASS (89.073s), before the added ordinary
  renewal and missing-private-directory cases. Actual current-clock renewed-leaf
  positive PASS (5.771s), retaining the old DER and complete archived dispatch.
- A later default test dispatch did not run because automatic approval review
  timed out; it was not a test failure or security-policy rejection. The permitted
  single retry was accepted. Final full new default PASS (111.350s), including
  renewed-leaf and missing-private-directory cases. Separate missing-directory
  production race x2 PASS (76.417s), without directory creation or native dispatch.
  Final corrected review/renewed-leaf production race x2 PASS (559.029s),
  including the late-final-job-PID refusal. Together these cover all new review
  cases at the final production source; all review/test/build processes finished.
- Current production all-package test-binary compilation PASS (`-run '^$'`,
  not all suite execution). Affected default/production vets and four CGO-free
  production builds PASS: `.cache/historical-anchor-review-build.EQUBm7`.
- The full production setup/CLI/host/auth and cold-start race x2 below are the
  completed preceding source checkpoint, before this new unconnected observer;
  they are not claimed as a full final-source installer acceptance run.
- Final touched formatting, tracked/untracked whitespace and strict OpenSpec
  PASS. No task checkbox, staging, commit, quota reset or real native mutation
  was added by this checkpoint.

#### Previous approved selected-anchor cold-start checkpoint

The already-approved coupled block now adds a **separate first cold-start**
after the first replacement root's private selection has committed. An opaque
one-shot Go session derives a fresh 15-minute plan/digest and exact-fingerprint
start choice. It refreshes native pair/selection/SSL proofs, fixed helper,
canonical owned plist, existing-only owner/keyring/enrollment and archived
effect scope. It refuses loaded jobs (with or without PID), changed resources,
expired/cancelled choices and occupied endpoints without bootout or port fallback.

Journal IDs, capacity and bounded complete intent/commit headroom are preflighted
before native allocation/publication. The actual stable endpoint is held and
transferred once through a distinct `tls-anchor-listener.json` attempt, without
overwriting or weakening the first-install handoff. Fresh native checks run at
the prepared-file/pre-rename boundary and immediately before bootstrap. A durable
service intent precedes the single bootstrap. Relay readiness requires retained
descriptor consumption plus real current-clock TLS, owner authentication and
exact installation/generation/origin/PID evidence; neither a label nor ACK alone
suffices. Setup's OS lock is released before IPC and HTTPS verification.

The managed serve dispatcher consumes this exact repair receipt or preserves
ordinary first-start behavior. Recorded/dead/expired intents and unknown prepared
anchor state cannot silently fall back to bind or reacquire a start token. A
clean returned pre-rename refusal can remove only its own unpublished temporary
file/socket; that is not a durable dispatched attempt. After a real process exit,
unknown prepared files remain unadopted for review. Consumed receipts retain
ordinary same-anchor restarts, metadata generations and exact pending-leaf
recovery. Old listener, TLS/SSL receipts, keys and sessions/operations directories
are retained. Test-only cleanup removes only the just-spawned child's IPC socket
and directory between exact native ID checks, never unknown production data.

**Boundary:** this is the first cold-start of the just-selected first replacement
root, not general start/retry authority. Later-root/renewed-leaf repair,
historical trust removal, early/general pending effects and full public
repair/GUI ordering remain required. A lost reply is partial evidence, never
automatic bootstrap replay. No real Keychain/service/WEF/client/workbook settings
were changed; tasks 7.5/7.1/7.2 remain unchecked, overall 35/48.

Collected source-order evidence:

- Initial compilation found a new validator name error; the first positive
  fixture then rejected an incomplete native snapshot without file stamps.
  Both were corrected in this new boundary. A subsequent fixture exposed a
  repeated mutex acquisition while reading the journal. Only that owned test
  process was terminated with SIGQUIT (111.536s); locked observation now uses
  the existing lock rather than reopening the public store constructor.
- Corrected first retained-FD/actual-owner-HTTPS positive PASS (6.186s).
  Initial refusal/lost-reply suite PASS (81.390s), before the expanded native
  pre-rename, crash and compatibility cases.
- Expanded checkpoint run FAIL (132.097s): returned pre-rename refusals were
  incorrectly expected to leave durable intent, and an unloaded job could
  change at final dispatch. Tests now distinguish a clean returned abort from
  crash, and the implementation freshly refuses loaded jobs before bootstrap.
- First process-exit expansion FAIL (150.575s) only in test-runner inspection of
  an unknown prepared file: the production read allowlist correctly refused
  it. Test-only cleanup now reads that isolated child file between full equal
  native proofs; the production reader/unknown-file policy was not weakened.
- Final new cold-start default suite PASS (151.275s), including four actual
  child-exit boundaries, lost bootstrap reply, capacity/ID preflight, native
  substitutions, consent expiry, old first-listener retention and interrupted
  selected-root leaf recovery after an ordinary generation update.
- Final affected default/production vets, all-package production test-binary
  compilation (not all suite execution), four CGO-free production builds and
  strict OpenSpec PASS. Outputs: `.cache/anchor-service-build.6b4KOo`.
- First full production regression FAIL in setup (973.302s): one new crash child
  refused an occupied installed endpoint before its intended checkpoint. CLI,
  host and auth PASS (14.053s / 19.435s / 2.024s). A subsequent read-only inspection
  observed an unrelated Node listener on port 3000; it was not stopped or changed.
  The new cold-start fixtures now select an independent actual OS-assigned
  endpoint before any installation publication, with the retained socket through
  first preparation. Other fixtures and production installed-port refusal are
  unchanged; this is not retry/fallback of a published installation.
- Repeated full production setup/CLI/host/auth PASS (1019.391s / 17.724s /
  21.531s / 4.490s) after that fixture-only isolation change. Focused production
  cold-start race x2 PASS (1020.034s). Both processes have finished; these are
  software regression results, not live/GUI or complete task-7.5 acceptance.

#### Previous approved native anchor publication/continuation checkpoint

The already-approved coupled block now has a production Go selection API:
an opaque one-shot session, a distinct exact-fingerprint selection choice and
an immutable `tls-anchor-selection.json` receipt, followed by journalled private
runtime/installation publication. Generic pair update/resume remains unable to
perform a pending root switch. This internal API is not yet connected to public
`setup repair` or the GUI.

Before publication and at native checkpoints it refreshes the exact acknowledged
replacement SSL proof/system verdict, fixed helper, canonical privately owned
plist and two unloaded-job observations. It verifies retained owner/keyring and
open enrollment native proofs, full old journal metadata and old/new TLS history.
Keyring format validation is strictly read-only; it uses no constructor capable
of making a disappeared directory. An installed endpoint is bound without port
fallback and the actual socket is held through all private publication steps.
Neither SSL writes/removal nor bootstrap/bootout/kill is available in this scope.

Fresh explicit continuation retains the original selection/SSL clocks and
acknowledgements and can finish only the already recorded exact generation.
Recorded prepared private-pair inodes are promoted without recreating them;
already published inodes are not rewritten. Unrecorded prepared files or native
substitutions require review and are retained, not adopted or removed. Ordinary
runtime/enrollment reads refuse the pending root. Recovery derives its leaf
journal from the protected pair intent even while the old runtime is visible.

**Boundary:** success means selected private configuration / `waiting-restart`,
not a running relay, client connection or Excel readiness. Controlled own-service
start, historical trust removal, later-root lineage, missing/corrupt provenance,
early/general pending-effect continuation and full public repair ordering remain
required. No real Keychain, service, WEF, client settings or workbooks were changed.
Tasks 7.5/7.1/7.2 remain unchecked; overall progress is still 35/48.

Collected checks so far:

- First publisher positive fixture PASS (4.196s), after fixing test call-site
  types and the new endpoint error name at compile time. Initial full new
  publisher/refusal/continuation fixtures PASS (56.422s), then full-metadata /
  prepared-file guard checkpoint PASS (58.645s).
- First real process-exit run FAIL (92.104s combined): three pre-runtime root
  recovery openings incorrectly selected the old leaf journal. That newly
  implemented seam now uses the protected intent's runtime, without weakening
  normal reads. Repeated 11-boundary process-exit tests PASS (37.653s), including
  refusal/retention of unknown prepared files. Earlier successful runs do not
  replace this failure evidence.
- Combined publisher/selector/leaf/pending-enrollment/private-pair default
  regression PASS (175.622s), before the final strictly read-only keyring
  validator/directory-disappearance test.
- Final-source full production setup/CLI/host/auth regression PASS (820.594s /
  23.719s / 25.252s / 4.158s), including that read-only validator and missing
  directory fixture. Production all-package test-binary compilation PASS
  (no suite execution for the other packages).
- Final affected default/production vets, four CGO-free production builds
  (darwin arm64/amd64, Windows amd64, Linux amd64), strict OpenSpec and touched
  formatting/whitespace checks PASS. Build outputs are in
  `.cache/anchor-publisher-build.1oX4G2`.
- Final focused publisher/selector/model production race x2 PASS (839.113s),
  including real child-exit boundaries, late native changes, one-shot consent,
  prepared-inode promotion and read-only directory-loss refusal. All processes
  from this checkpoint have finished. This is not live/GUI or full final-source
  all-package suite acceptance; no task checkbox, staging or commit was added.

#### Previous approved protected anchor consumer checkpoint

The approved coupled block now includes a distinct optional anchor-generation
model and native protected selector reader. Bare runtime JSON, legacy private
publication, generic journalled update and generic root resume cannot select a
root. The selector requires exact native selection/bundle/SSL receipt proofs,
the full source pair's commit lineage, a separate bounded selection preview
digest and the acknowledged replacement SSL receipt. Native original/new bundle
and historical old leaf proofs are rechecked. Consent/history is not rewritten
when later same-CA leaf generations advance.

Serve/MCP/doctor/identity and enrollment consumers use those protected paths.
Renewal uses a separate anchor-scoped leaf journal, leaving the old root's
journal, original bundle, trust dispatch facts and auth/recovery data intact.
Historical trust effects must match the actual archived dispatch, not merely an
old-looking CA path. Recovery permits only receipt-derived anchor/history names;
unrecorded canonical-looking journal names remain unmanaged and are retained.
Cross-CA live scope reload and pending-root enrollment exceptions stay refused;
the same-CA pending-leaf read-only continuity/recovery remains supported.

**Boundary:** committed selection fixtures are constructed only by package-local
test code. There is no production selection writer/resume or controlled service
restart API yet. The pre-activation observer does not prove owned plist/free
endpoint and is not activation consent. Those fresh native checks, a one-shot
selector publisher/explicit crash continuation, later-anchor lineage, separate
historical trust removal and public resource repair integration remain required.
This reader checkpoint does not complete 7.5 or narrow its agreed scope.

Collected intermediate checks:

- Initial focused reader/model tests PASS (14.952s), after correcting the test
  helper's credential-status argument at compile time. Expanded focused default
  PASS (30.111s); combined selector/leaf/pending-enrollment default PASS (85.240s).
- Intermediate expanded TLS/SSL/pre-activation production race x2 PASS
  (363.796s), compiled before the added historical-dispatch guard and distinct
  selection preview checks. Selector-only race x3 PASS (170.595s), compiled
  before the last preview/key-clear additions.
- Final selector/leaf/pending-enrollment default PASS (87.637s); final new
  selector/model production race x3 PASS (167.342s), including the distinct
  preview digest, native history checks, legacy/generic refusal and key clearing.
- Final affected default/production vets and four CGO-free production builds
  PASS (darwin arm64/amd64, Windows amd64, Linux amd64). Build outputs are in
  `.cache/anchor-selector-build.bM9vH1`. Strict OpenSpec and touched-source gofmt,
  tracked whitespace and all 21 touched untracked source/docs checks PASS.
  A whole-folder gofmt inventory also reported a preexisting unrelated
  `uninstall_trust_choice_test.go`; it was preserved and not formatted here.
- Broader production setup/CLI/host/auth regression PASS (863.995s / 19.109s /
  21.534s / 2.725s). It compiled at the first consumer checkpoint, before the
  final archived-dispatch guard/preview/key-clear additions; those additions
  pass the final focused default/race checks above. This is not a final-source
  full installer or live acceptance run.
- Final-source production `go test ./... -run '^$'` PASS: compilation of all
  packages/test binaries only, not execution of their suites. All test/build
  processes from this checkpoint have finished. No real user resources,
  Git staging/commits or reset credits changed. Overall 35/48; 7.5/7.1/7.2 remain
  unchecked.

#### Latest approved replacement SSL / pre-activation checkpoint

The owner approved the coupled root-selection software block on 2026-10-06.
Separate replacement SSL preview/intent/one-shot native write/independent
observation/commit and fresh classification now use a dedicated bounded private
receipt. Previous leaf receipts/native proofs and the full external-effect
journal are retained; the immutable bundle already keeps the full old private
pair. Neither active runtime nor old trust ownership is changed. A read-only
pre-activation check requires matching acknowledged replacement SSL and two
fresh unloaded observations of the exact derived job. Loaded/unknown jobs are
manual-review; no PID stop, historical-time TLS bypass, reload or start occurs.
Full selector/lineage integration and the public repair workflow remain open.

Collected checks, in source order:

- Initial separate SSL default PASS (10.862s), before retained-history/process
  tests. The expanded normal-sandbox run FAIL (11.954s) because the reused
  first-install history fixture could not bind its loopback listener. Proper
  escalation was used for that fixture, never a network/security bypass.
- Expanded history default FAIL (16.215s); repeated exact-history diagnostic
  run FAIL (9.019s, ten repeats) before any SSL native write. The NEW receipt
  embedded an internal Go snapshot without canonical wire tags and was rejected
  by the strict model decoder. Added a dedicated tagged history projection and
  a pre-publication codec/depth/shape check; the general decoder was not relaxed.
- Corrected SSL/history default x2 PASS (30.648s). Six real child-exit boundaries
  PASS (6.859s), before final acknowledgement timestamp/one-shot additions.
  Known old files/keys/history remain unchanged; missing native After proof
  stays unowned even when current desired SSL settings match.
- Initial adversarial receipt run FAIL (5.201s): its oversized fixture tried to
  publish beyond the existing private size limit. The test now checks that early
  refusal with no write; production limits remain unchanged. Corrected codec/
  native checkpoint tests x2 PASS (9.027s).
- Complete SSL production race x3 PASS (129.160s) before the extra codec and
  original-acknowledgement checks. Expanded complete SSL default PASS (31.446s)
  and all anchor phases production race x3 PASS (322.088s), including the new
  acknowledgement deadline/late fresh classification and codec/process cases,
  before the final internal native-dispatch one-shot gate.
- Pre-activation default PASS (10.204s), production race x3 PASS (55.260s):
  unloaded, loaded positive/no PID, unavailable/malformed service, load between
  observations, source/receipt/SSL native-identity substitution, expiry/cancel.
- Combined anchor/original TLS/leaf default PASS (106.868s), before the last
  internal native-dispatch one-shot gate. Four CGO-free production builds and
  default/production affected vets PASS at that source checkpoint.

Final one-shot-inclusive SSL/pre-activation default PASS (49.673s) and production
race x3 PASS (234.724s), including refusal to redispatch the private native
capability after a lost reply. Final four CGO-free production builds (darwin
arm64/amd64, Windows amd64, Linux amd64), default/production affected vets,
strict OpenSpec, gofmt and tracked/untracked whitespace checks PASS.
The broader production setup/CLI/host/auth run PASS (722.336s / 21.703s / 24.020s /
3.668s). It compiled before that last new dispatcher gate, which is covered by
the final focused default/race checks above; it is not a final-source complete
installer/Go-all-packages pass. All processes from this checkpoint have finished.
No live Mac/Excel/Keychain acceptance follows from any fixture result. No actual user
resources, staging/commits or reset credits were changed. Overall **35/48**;
7.5/7.1/7.2 remain unchecked.

#### Earlier missing-resource source checkpoints

The owner approved the full software repair policy. New native scopes preserve
old ownership evidence and recreate only proven missing plist/manifest/client
entries. They do not yet expand the public metadata-only `repair` command. Fresh
ownership-only continuation requires an exact committed prepared inode, performs
no external replay, and preserves keys and other data. Manifest repair uses one
fresh 15-minute invitation while active scoped credentials remain valid. Its
revision advances only along the complete successful native receipt chain.
Client repair preserves current unrelated settings and verifies native proofs
for both the historical provenance backup and the new current-before backup.

Collected checks at these source checkpoints:

- Plist/source/service/file-model production race x3 PASS (54.348s).
- Manifest default PASS (12.384s), then expanded fresh ownership/revision default
  PASS (15.791s). Combined manifest/plist/source/models production race x3 PASS
  (151.304s), before client logic was added.
- Client default PASS (25.844s), then expanded backup-proof PASS (34.036s), then
  fresh ownership/committed-backup-substitution PASS (42.065s).
- Combined missing-resource/source production race x3 PASS (430.262s), before
  the later outcome/retry, truthful late-acknowledgment and directory additions.
- Explicit repair outcome/source/fresh-retry default PASS (13.703s), production
  race x3 PASS (70.872s). Exact not-applied evidence permits only a fresh consent
  and new intent; unknown writes cannot be replayed.
- Truthful client late-acknowledgment interruption default PASS (12.477s).
- Final-WEF-only directory repair default PASS (11.658s); subsequent file repair
  needs separate fresh consent. An unacknowledged mkdir remains unknown, not
  adopted by matching mode. Office parents and cache remain unchanged.
- Single-component LaunchAgents/all-three-client directory default PASS (17.977s),
  then expanded provenance/entropy/capacity native checks PASS (22.110s).
  These scopes plus WEF/existing service-directory production race x3 PASS
  (126.937s). Full pair and backup inode substitution after preview fails closed;
  every nested client directory and subsequent config/plist needs fresh consent.
- Original file classification plus repair/source/retry default PASS (11.614s),
  production race x3 PASS (64.093s), before the later original-ownership scope.
- Original metadata-only file ownership default PASS (6.549s), production race x3
  PASS (30.368s): all three clients, manifest and plist; no file/backup/invitation
  replay, no-op, cancellation, expiry and native substitutions. This capability
  requires an existing open bootstrap; pre-bootstrap continuation is still open.
- Combined latest directory/original ownership/outcome/repair default PASS
  (47.903s). Affected default vet and four-platform production compilation PASS
  at this same source checkpoint. No CA-selection implementation is included.
- In-memory expired-initial-CA candidate default PASS (2.637s), production race
  x5 PASS (30.234s): exact public fingerprint, unchanged filesystem/runtime/keys,
  cancellation, entropy/clock/stamp refusal and clearing transferred memory.
- Immutable-bundle publication/candidate/TLS-model default PASS (24.955s), before
  fresh continuation. Bundle continuation and its refusals subsequently PASS in
  the combined default selection (22.786s). The earlier production race x3 PASS
  (97.461s) compiled before real process-exit/codec checks; the later anchor race
  x3 PASS (112.140s) includes those checks, before the SSL observer addition.
- Combined anchor and original TLS/leaf regression default PASS (45.251s), with
  eight real child-exit boundaries, then PASS (49.089s) including the read-only
  SSL observer and fresh native-create/rename consent hooks. The last two extra
  test-only native-boundary expiry assertions were added after that compilation.
- Read-only candidate SSL observer default PASS (14.704s): no writer interfaces,
  exact public-only helper request, changed helper/source/certificate/receipt,
  cancelled/expired consent and unbound/unknown/oversized replies fail closed.
- Final anchor production race x3 PASS (169.608s), including the corrected
  observer request assertion and native create/rename expiry checks. Final
  combined anchor/original TLS/leaf default PASS (51.917s). Default/production
  affected vet, strict OpenSpec, whitespace and four CGO-free production builds
  (darwin arm64/amd64, Windows amd64, Linux amd64) PASS at this source checkpoint.
  All test/build processes from this checkpoint have finished.
- Longer full setup/CLI default repeat PASS (990.953s / 28.948s); production repeat
  PASS (992.056s / 28.281s). Both compiled with directory/original-file scopes and
  the in-memory CA candidate, **before** immutable CA publication/continuation and
  SSL observer were added. These are not the final new-anchor full-suite results.
- Default and production affected vets, strict OpenSpec and four-platform CGO-free
  production compilation PASS at the missing-resource foundation checkpoint.
- Full default setup/CLI attempt timed out at 600.229s during an existing late
  trust-review fixture fsync; CLI PASS (18.754s). Production attempt timed out at
  601.094s during an existing late client private-pair fixture rename; CLI PASS
  (20.492s). Neither run is green or evidence of a fixed intermittent defect.
  A 25-minute default repeat PASS: setup 847.813s, CLI 23.791s, compiled before
  the later outcome/late-acknowledgment/directory additions. The longer production
  repeat also PASS (setup 722.973s, CLI 21.615s), compiled after outcome/fresh-retry
  but before late-acknowledgment/directory additions. Latest WEF/outcome/client
  interruption production race x3 PASS (91.233s), before the new service/client
  directory scopes. These compilation checkpoints are not interchangeable.

The corrected fixture-only failures are retained in chronology: the initial
repair-source test used the wrong journal generation; manifest tests first used
an embedded environment's promoted fields in a struct literal, then a noncanonical
synthetic credential, then a regular-file-only tree inventory on a symlink.
Only those test assumptions changed. No normal ownership/install guard was relaxed.
Later fixture-only failures are also retained: the directory test first passed
a locked client journal where a releasing service journal was required, then
incorrectly expected a valid identical pair replacement *before* preview to be
rejected. The after-preview replacement is tested separately and refused by exact
stamp. Original ownership fixtures first attempted to reinitialize an existing
manifest bootstrap and omitted the required auth parent for a service fixture;
they now prepare only their isolated prerequisites, not production fallback.
The new anchor block initially refused its own receipt because its exact private
filename had not been admitted; only that literal journal filename is now admitted,
not arbitrary CA paths or recovery directories. A new closed-state guard initially
panicked by continuing after `state.load` failed; it now returns before any native
read. Tests cover that refusal. Anchor test-only failures (an undefined enrollment
fixture publisher, symlink inventory, three-result presence signature, and using
the generic Go-array decoder for native base64 DER requests) were corrected in
fixtures. The pre-correction SSL-observer race run FAILED (161.075s); its test
request assertion used that wrong decoder. Production codecs were not relaxed.
The explicit outcome classification test initially exposed that the new missing
client factory did not skip terminal not-applied receipts for a fresh approved
attempt; the new repair factory now preserves those records and derives the
previous committed source. This does not reuse the original consent or replay
an unknown effect. The focused default and production race checks above verify
that path; they are not a full installer acceptance claim.

These scopes remain internal. At that earlier observer checkpoint, immutable
initial-anchor staging/continuation and public-only SSL observation did not
perform runtime selection/trust apply. The latest separate SSL/history subphase
is recorded above; neither checkpoint completes CA repair. Missing/corrupt old provenance and later anchor lineage
are not silently accepted. Full CA replacement, early pending-install/general
service continuation and public repair integration remain required;
7.5/7.1/7.2 stay unchecked, **35/48**. No real Keychain/WEF/service/client/workbook
mutation or live acceptance, staging or commit is claimed.

Collected checks, in source order:

- Committed-quarantine/no-pair ownership default tests PASS (17.890s).
  New plus existing recorded-recovery production race tests PASS, three repeats
  (367.830s), before the later maintenance/outcome/erase changes.
- Fresh-process SSL ownership factory initially FAILED in the ordinary sandbox
  because its fixture loopback bind was denied (4.497s). Repeated through normal
  escalation review, PASS (0.824s). This is a test-environment boundary, not a
  production trust change or permission bypass.
- Explicit native outcome default selection PASS (9.217s); combined outcome/
  maintenance selection PASS (14.015s). Separate SSL removal/old-removal selection
  PASS (19.783s).
- Recovery erase tests PASS (10.003s); combined maintenance/erase/outcome PASS
  (23.689s), before later receipt/fresh-process cases. Fresh committed-quarantine
  maintenance and separate erase-policy choice tests PASS (4.084s).
- Initial CLI fixture selection FAILED (1.414s): its generation-1 setup tree
  correctly hit the stricter initial-publication recovery gate. Only the fixture
  now publishes a legitimate installed generation with before/history. Corrected
  selection PASS (1.905s); production recovery guards were not relaxed.
- Combined maintenance/erase/outcome and CLI production tests PASS (27.103s /
  3.116s), before the last common public-model move and loaded-service fixture
  correction. Fresh erasure-receipt recognition PASS (1.510s).
- The loaded-service fixture first lacked its auth parent (FAIL 1.272s), then
  gave stop and quarantine identical synthetic timestamps (FAIL 2.754s; narrowed
  diagnostics FAIL 1.288s / 2.291s). Only fixture setup/stage time changed. Latest
  focused loaded-service/model/fresh-not-applied-SSL checks PASS (2.469s).
- A broad production run FAILED: setup 496.901s, old
  `TestOwnedFileQuarantineModelStrictCodecAndBoundedHistory` still expected the
  newly valid not-applied phase to be rejected. Its invalid-phase case was changed
  to an unsupported phase; no production guard was weakened. CLI/auth/operations/
  sessions passed (21.102s / 2.393s / 5.205s / 13.044s) in that invocation.
  Other passes do not make the broad run green.
- The following broad repeat did NOT EXECUTE: automatic approval review failed
  on the account usage limit. After the owner continued and ordinary account
  usage became available, the same fixture-only broad repeat passed normal
  escalation review and completed: production setup/CLI/auth/operations/sessions
  PASS (499.500s / 27.075s / 3.105s / 9.264s / 17.233s). This binary was compiled
  before the subsequently added nonempty-inventory and Office-container tests;
  those test-only additions have their own focused and race evidence below.
- Latest nonempty operation erase inventory (real fixture result/error bodies and
  unknown dispatch, past default result TTL), changed/unbound/duplicate/missing/
  hard-linked body refusal, and terminal immutable not-applied codec checks PASS
  (7.940s). Read-only preview performs no migration, inflight recovery or cleanup.
- Missing-owned-manifest maintenance with unrelated Office cache, manifest and
  workbook fixture preservation PASS (1.485s). It reports partial uninstall and
  retains ownership of manually absent resources instead of inventing a receipt.
- Latest affected default and production `go vet` PASS. CGO-free production builds
  for darwin/arm64, darwin/amd64, windows/amd64 and linux/amd64 PASS after common
  maintenance public models moved out of Unix-only code. Strict OpenSpec and
  tracked whitespace checks PASS. Linux/Windows are compilation evidence only.

The new-block production race selection (maintenance, erase, outcome, fresh SSL
observer, not-applied codec and CLI), three repeats, PASS (setup 213.249s; CLI
7.018s). It includes the new nonempty operation inventory and Office-container
test. A final test-only assertion separately verifies that even a shaped native
dispatch cannot enable removal in the fresh observation factory; three production
race repeats PASS (6.089s). No global race result is inferred from these selections.
Earlier intermittent durability/service/client failures have not been explained
or accepted as fixed.

Additional maintenance CLI invalid-frame cases reject unsupported versions,
case-aliased fields, over-budget requests, malformed UTF-8 and unterminated
frames before even constructing the discovery environment. Three production
race repeats PASS (2.652s); repeated affected default/production vets, formatting,
strict OpenSpec and tracked whitespace checks PASS at this final test source.

The following continuation adds only existing maintenance-boundary tests and
the [remaining resource-repair audit](mac-setup-resource-repair-plan.md), not new
production repair logic. Fifteen native cases check preview/close read-only
behavior using exact fixture directory membership/inodes/modes/contents, invalid
contexts/platform/action/version/policy/clock refusal, and public preview-copy
tampering. Modified public action/scope/target/recovery policy or extended expiry
cannot expand native authority. A missing manifest stays absent under the
explicit metadata-only repair scope; it is not a resource-health verdict.
Initial focused default PASS (3.232s), first two tests production race x3 PASS
(12.466s), final three tests/15 cases production race x3 PASS (14.063s).
Final three-test default repeat PASS (3.764s). Affected default/production vet,
formatting, tracked and changed-untracked whitespace, and strict OpenSpec PASS.
No new full-suite, full-repair
or live-acceptance claim is inferred. The policy was awaiting agreement at this
historical checkpoint; the subsequent agreement and native foundations are
recorded above.

Native arm64 macOS-13-targeted SSL install/removal fixtures and bounded wizard
wire fixtures compile and PASS; none constructs the real Keychain adapter.
Legacy Security.framework deprecation warnings remain visible. Eleven mock
packaging/signing checks PASS (227.096ms); no signing identity, Apple account,
submission or public artifact is used. The full default affected-package run
PASS: setup 526.574s, CLI 22.127s, auth 1.512s, operations 2.304s, sessions 11.071s.
It includes the new nonempty operation inventory and Office-container cases;
the last test-only SSL-removal-capability and extra CLI-frame assertions were
added after compilation and have the separate three-repeat race passes above.
Production implementation did not change between these compilation checkpoints.
All test/build processes started for this continuation have completed.

Production build SHA-256 at this code checkpoint:

| Target | SHA-256 |
| --- | --- |
| darwin/arm64 | `de8bcc2bc9085955722a50def089a0c01b37fabf0efa68117f7cc65e4b6a51a2` |
| darwin/amd64 | `557ad29151fded832970f5216f52213ab9eb5c63471e94836143a521a00463c9` |
| windows/amd64 | `fde8ab3c734607f5df943fd0f1b9eda92187bced596d63ab4420f4a874d03b26` |
| linux/amd64 | `4cc314087b6ddc17d85474a451dedd61e28e467253b05038c22e7ea31928a1da` |

Artifacts are ignored developer binaries in `.cache/quarantine-build.OKtbs8`,
not signed app bundles or live host acceptance.

No task checkbox, staging, commit, signing/publication, real host resource or
reset credit changed. The 5% stop thresholds are explicitly disabled for this
run by the owner; historical quota statements below retain their original scope.

Task 3.3 subsequently gained a partial renewal/controller implementation and
isolated verification, recorded at the end of this report. The late-publication scoped-session view,
resumed-handshake expiry guard and UTC-default clock have subsequently been
approved, implemented and fixture-verified. Updated regression evidence is recorded below;
software checks do not imply live acceptance.

The subsequent continuation approved the trust timing fixture correction and
the isolated 5.4 manifest block. Full affected race now passes WITHOUT skipped
tests. Final manifest, regression and local build evidence is recorded in the
last section; the historical timing failures below are retained, not current.

The following is an earlier foundation snapshot, not the current task count,
a completed installer or a public release.
[OpenSpec tasks](../openspec/changes/simplify-mac-user-setup/tasks.md) report
**18/48 complete, 30 remaining**. Gate 1.4 is newly complete; task 9.1 remains
open because implementation is incomplete and the full production-tag suite
has the failure recorded below.

Later checkpoint on the same date: task **4.2** is now implemented and verified,
bringing progress to **19/48**. The earlier live/QA results and build hashes
below remain a historical snapshot; post-4.2 verification and artifacts are
recorded in a dedicated section below.

Task **4.3** has subsequently completed software verification, bringing current
progress to **20/48**, 28 remaining. Its separate post-4.3 results below do not
replace or extend the earlier live Excel evidence.

Tasks **4.4–4.5** have now completed software verification: current progress is
**22/48**, 26 remaining. Scoped transport/active-session cutoff is tested in
isolated HTTPS fixtures, not represented as new live Excel/setup acceptance.

## Environment and scope

macOS 26.5.2 (25F84), Excel 16.113.3 for the live probe, Go 1.26.6 darwin/arm64,
Node.js 26.8.1 and npm 11.19.0. This does not verify the minimum supported Node
or macOS deployment target. Tests used the existing dependency cache, a project
Go build cache and read-only module resolution; no dependencies were upgraded.

Only the separately approved diagnostic manifest, isolated relay and disposable
blank book were used for live testing. No new production logic or real client
configuration was changed. Existing unrelated worktree changes were preserved;
no commit, publication, signing or notarisation was performed.

## Completed checks

| Check | Observed result |
| --- | --- |
| `go test -count=1 ./...` | Pass across all packages. |
| Affected-module `go test -race -count=1` | Pass for setup, auth, CLI, host, relay, sessions, MCP server and diagnostic certificate fixtures. |
| `go vet ./...`; `gofmt -l cmd internal addin tests/setup` | Pass; no formatting differences. |
| Add-in tests | 486/486 pass, no skipped tests. |
| Add-in lint/typecheck/generated protocol check | Pass; lint made no fixes. |
| Default production Add-in build | Pass with all four integration flags unset; diagnostic probe signatures absent from `addin/dist`. |
| `node --test scripts/workspace.test.mjs` | 3/3 pass in isolated fixtures; actual workspace cleanup was not run. |
| Targeted production CLI tests | `TestProduction`, `TestManaged` and `TestSetupReadCLI` pass. Not a substitute for the full suite. |
| Production Go cross-builds | Darwin arm64/amd64, Linux arm64 and Windows amd64 pass. |
| Repeated Darwin arm64 production build | Identical SHA-256 and byte comparison. |
| Strict OpenSpec validation and `git diff --check` | Pass after the gate/documentation updates. |

The affected-module race command was:

```sh
go test -race -count=1 ./internal/setup ./internal/auth ./internal/cli \
  ./internal/host ./internal/relay ./internal/sessions ./internal/mcpserver \
  ./tests/setup/...
```

Seven existing fuzz targets completed bounded runs with no failure. Each used
`-run '^$'`, an exact fuzz-target name, `-fuzztime=20s` and `-parallel=2`:

| Target | Reported executions |
| --- | ---: |
| `FuzzReadEnrollmentDocument` | 251,667 |
| `FuzzSetupReadRequest` | 193,280 |
| `FuzzFileEffectJournalDecode` | 178,370 |
| `FuzzServiceEffectJournalDecode` | 5,765 |
| `FuzzCodexRegionPreservation` | 62,183 |
| `FuzzClaudeDesktopJSON` | 164,380 |
| `FuzzLaunchdMetadata` | 41,379 |

These counts are test observations, not estimates of failure probability or
proof of exhaustive coverage. Configuration fuzzing edits in-memory fixtures,
not the user's actual Codex/Claude settings. Metadata fuzzing does not run
launchctl or register a job.

## Historical full production-tag suite failure

`go test -tags production -count=1 ./...` reproduced the previously recorded
failure in `TestServeCommandRequiresEmbeddedOrExplicitDevelopmentAssets`
(`internal/cli/run_test.go`). The test expects development assets to be absent;
with `production`, assets are correctly embedded, so the fake `newServe`
boundary is reached once instead of zero times. All other package results pass.

The test was not skipped, weakened or changed. A scoped development/production
test split needs approval under AGENTS.md. Targeted production successes above
do not turn this full-suite result green.

## Live gate and cleanup

The real Excel WebView loaded both the original and replacement diagnostic
leaf without a second trust prompt. System evaluation without explicit anchors
passed both SSL positives and all six negative IP/DNS/purpose/sub-CA cases.
Negative cases are system-policy tests, not requests from Excel to external
destinations. Exact fingerprints, native observations and reports are in
[Mac setup feasibility](mac-setup-feasibility.md).

The own profile marker was removed with read-back verification. The disposable
book was visibly discarded without saving. Both own relays exited; port 33017
has no listener. The exact test manifest was retired recoverably; the original
`excel-live-mcp-g1.xml` retains SHA-256
`8ebff58b48fc4e5e0bde36b1b25e6d893823f53f24a5718c303183c53ce03693`.
The approved diagnostic CA/SSL-only user trust is retained through the agreed
2026-10-30 18:07:50 UTC expiry. No other trust entry was changed or removed.

This does not implement production CA generation, narrow trust installation,
automatic leaf renewal, invitation redemption or a GUI wizard. Clean-user
installation, subsequent-login behavior, real-client acceptance and public
signing remain separate open gates.

## Local build provenance

Artifacts are in ignored `.build/qa-2026-10-02-xi0sOz`, with the repeated native
build in `.build/qa-rebuild-2026-10-02-T0ngiU`. Builds used `CGO_ENABLED=0`,
`-tags production -trimpath -buildvcs=false -ldflags=-buildid=` and the platform
pair named below. They are unsigned local executables, not app bundles,
installers or Windows host-acceptance results.

| Executable | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `6dbc442a11bcbce60308ddf06158f696f3faac2dc2c33345a835185b8c2f48aa` |
| `excel-live-mcp-darwin-amd64` | `e579907afa882db35e185c2f7a3536617e3e2b64d0fb98ce603350161e0f2b38` |
| `excel-live-mcp-linux-arm64` | `3785e80a350c52be21b4bf6b9ff8fae1745e562449980e241118b3df4371fdc2` |
| `excel-live-mcp-windows-amd64.exe` | `2bf210788b9fc4864807607858c9a91e297402cead49abee41384cc8222d1cbc` |

## Post-4.2 software verification — 2026-10-02

Implemented only the scoped internal atomic redemption/authenticated status
boundary. Public HTTP/SSE validators, GUI and real resource effects remain
unconnected; no public MCP tool was added. Full default `go test -count=1 ./...`,
the affected-module race command above, vet/format checks and production-tag
enrollment tests pass. `FuzzEnrollmentRedemption` completed 446,014 executions
with `-fuzztime=20s -parallel=2` and no failure. Tests include actual child exits
and private-file failure injection, not real Excel/client/trust writes.

The known full-production CLI test mismatch remains unmodified and unresolved;
targeted production-tag enrollment tests do not close that full-suite failure.
Task 9.1 remains open. Add-in sources/assets were not changed by this block;
the earlier Add-in checks above are not described as a new post-4.2 run.

All four production cross-builds pass with the same build flags. Fresh unsigned
local artifacts are in ignored `.build/enrollment-4-2-ZsKa4n`:

| Executable | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `0ccf0bc3f83fd18f45da3f11d72413cfa420986458982e8e3a0e1de14b1a832d` |
| `excel-live-mcp-darwin-amd64` | `f0f5530e32ae49d631f9cfa31deff381e6c1360990073a266c50d3998948a08d` |
| `excel-live-mcp-linux-arm64` | `ba53cdf950b6aed79c6aa74b6333fc8f6a3afc44f454d3108611494f38215edf` |
| `excel-live-mcp-windows-amd64.exe` | `02bb88f64688c7dd0342dc28b1062a88e967e1445c402daec2a5cd92bf2ed755` |

## Post-4.3 software verification — 2026-10-02

Managed serve now exposes the owner-authenticated invitation/cancel/revoke/
redacted-status routes and exact-Origin bounded POST enrollment/status routes.
Legacy/manual serve and Add-in transport validators are unchanged; active SSE
revocation and the taskpane/wizard workflow are not claimed complete.

| Check | Observed result |
| --- | --- |
| Full default `go test -count=1 ./...` | Pass across all packages. |
| Affected-module race command above | Pass, including new native HTTP publication-failure fixtures. |
| Final focused enrollment HTTP race run | Pass after additional max-history/revoke negative tests. |
| `go vet ./...`, formatting and `git diff --check` | Pass. |
| Targeted production setup/relay/host/CLI checks | `Enrollment`, `Bootstrap`, `TestProduction`, `TestManaged`, `TestSetupReadCLI` pass; the known full-production suite mismatch remains unresolved. |
| `FuzzEnrollmentHTTPStatusBoundary` | 193,192 executions, 20-second bounded run, two workers; pass. |
| Native HTTPS transport tests | Restart/persisted status, owner admin separation, absent/dev Origin rejection, real slow-body/early-denial drain, legacy route absence; pass. |
| Concurrent native HTTPS claims | Twelve claimants establish exactly one identity; other requests are denied or bounded by admission. |
| Native HTTP publication failures | Both invitation and redemption responses withhold success at all eight injected boundaries; unresolved authority remains unavailable cross-instance. |
| Production Go cross-builds | Darwin arm64/amd64, Linux arm64, Windows amd64 pass with read-only module resolution. |

Initial sandbox runs could not open test sockets; the passing network suites ran
with explicitly permitted isolated loopback sockets. Fixtures used temporary
protected state and test-only TLS certificates; no system trust, real client
configuration, Excel book, Office container or service was changed. Existing
unrelated worktree edits are preserved; no commit/publication/signing occurred.
Add-in sources/assets were not changed by 4.3, so earlier Add-in QA is not
represented as a new run. These are local software tests, not live acceptance.

Fresh unsigned local-test artifacts are in ignored
`.build/enrollment-4-3-6xWukg`:

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `e8f277f71a19565e06078fa5ca1ba717faccfa54550f481b947a5b9204de5a0e` |
| `excel-live-mcp-darwin-amd64` | `5bc83263189efd65a7cfd9464ddee2f7e65ff43742076bbca3689f83a96d2831` |
| `excel-live-mcp-linux-arm64` | `094a53999397ca69dede22b254a37bf5edaf738dbb4825db05222ae06af9ef2b` |
| `excel-live-mcp-windows-amd64.exe` | `24f15e90e853ddb18be9fe2f1ecf8939369a15d638202938196018015988e37b` |

## Post-4.4/4.5 software verification — 2026-10-02

Implemented the explicitly approved scoped transport/recovery validator and
credential/session ownership plus synchronous owner HTTP revoke. The owner
MCP/control/admin/cursor boundary and legacy owner transport remain independent;
no public tool was added. No real Excel workbook, manifest, Keychain, client
profile or LaunchAgent was changed, and no commit/signing/publication occurred.

| Check | Observed result |
| --- | --- |
| Full default `go test -count=1 ./...` | Pass after all new tests were added. |
| Affected-module race command above | Pass; additional final failed-binding HTTPS test passes three race repetitions. |
| Four main scoped HTTPS scenarios, `-race -count=3` | Pass: multi-book revoke/restart, target ownership, idle protected-state loss and durable completion during drain. |
| Targeted production tests | Enrollment/scoped transport/target guards, production tool schemas and managed CLI checks pass; not a full-production-suite claim. |
| Native private binding-publication failures | All eight boundaries withhold success and cut off the unacknowledged session; unresolved intent denies fresh-instance authority. |
| Recovery target guards | Denied targets cannot invoke token signing, token verification, acknowledgement or result backend. |
| `FuzzReadEnrollmentDocument` | New bound-document seed included; 466,197 executions, 20-second run, two workers, no failure. |
| `go vet ./...`, formatting, strict OpenSpec, `git diff --check` | Pass. |
| Add-in tests, lint, typecheck, generated schema check and default build | 486/486 tests pass, zero skipped; other checks pass, no lint fixes. Diagnostic probe signatures absent from `addin/dist`. |
| Workspace script fixtures | 3/3 pass; no actual workspace cleanup run. |
| Four production cross-builds | Darwin arm64/amd64, Linux arm64 and Windows amd64 pass. Repeated Darwin arm64 bytes/hash match. |

Multiple books on the revoked credential disconnect before owner HTTP success;
already-open SSE terminates, and another enrolled credential's book/stream stays
live. Undispatched mutations remain NOT_STARTED/NOT_APPLIED; dispatched mutations
retain UNKNOWN and their signed recovery snapshot after restart. The old key
cannot reconnect or submit late results/recovery; owner operation status still
works. Pairing, recovery keyring and version-1 session continuity fixture bytes
are unchanged by revoke. Fresh-instance resume enforces the exact immutable
credential/session binding; scoped keys cannot adopt a legacy session.

Protected-state validation is fail-closed, including a competing installation
lock. Tests obtain admin identities via the owner HTTP endpoint rather than
independently racing protected store reads against active SSE. The existing
bounded shutdown drain still waits for unresolved UNKNOWN tombstones and may
return its timeout; the restart test asserts journal retention, not a changed
drain policy. The known full-production asset-test mismatch remains unmodified
and unresolved. Task 9.1 and live/bootstrap/installer acceptance remain open.

Fresh unsigned local-test artifacts are in ignored
`.build/enrollment-4-5-v3GheV`. This run used `CGO_ENABLED=0`, read-only module
resolution and `-tags production -trimpath` (the earlier runs' additional
build-id/VCS flags were not used here). These are executables, not signed app
bundles or public installers.

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `62af15e3e345b5227c0938d5f637008bbdfcd26c2b61b1e4d30b3fd918cd02f2` |
| `excel-live-mcp-darwin-amd64` | `16395e3096038b8d3e919977de86496ee9d36b109df937654f276c9ae7999760` |
| `excel-live-mcp-linux-arm64` | `608b316765720943338c73644e22cd165cf8606ea92cb0f42403af9057254b42` |
| `excel-live-mcp-windows-amd64.exe` | `24949b5478e4c767314650d332a60efaf8127f992a6d0ad0a049db7c31216aa6` |

## Post-5.1/5.2 Add-in software verification — 2026-10-02

The user's approval covered early invitation capture, isolated scoped/pending
profile storage, enrollment/status/reconnect and managed taskpane messaging.
The inline script removes the fragment synchronously before Office.js, with a
one-shot opaque handoff and fail-closed history cleanup. Diagnostic builds omit
that script so the separately gated nonsecret marker probe retains its original
behavior; production contains no probe signature or credential-shaped literal.

| Check | Observed result |
| --- | --- |
| Full Add-in regression | 518/518 pass, zero skipped. |
| New early capture/storage tests | 9/9 pass: canonical types, redaction, blocked/silent storage, conflict preservation, pending reuse and verified promotion/clear. |
| New bootstrap client/controller tests | 16/16 pass: bounded POST/response/timeout, denial redaction, lost durable success, same-key retries, revoked/unknown authority, cleared profile and cancellation. |
| New taskpane wiring fixtures | 7/7 pass: no registration before persistence/enrollment proof, stored-key priority, denial, preview isolation, scoped-only forget and explicit legacy mode. These use transport/DOM fixtures, not Excel. |
| Lint, typecheck/schema check, default production build | Pass. No integration/diagnostic flag enabled. |

The managed path never uses an owner secret automatically, never writes workbook
settings, and withholds persistent success when storage writes cannot be read
back. A browser preview does not enroll or register a workbook. Reconnect status
checks preserve the existing no-replay/retained-result transport behavior. Legacy
owner pairing remains an explicit advanced mode; forgetting a profile key is
clearly not owner revocation.

Tasks 5.1/5.2 are checked (24/48 at this checkpoint). Task 5.3 is partial: its
managed view and legacy form are implemented, but the actual wizard re-pair
action depends on the future setup workflow/manifest/wizard and is not claimed
complete. No real workbook, WEF manifest, Keychain, client profile or service
was touched; no live acceptance, packaging or commit is claimed.

Read-only integration review found that even ordinary `get_range` calls the
owner-only `/v1/cursors` limits endpoint. An enrolled key therefore needs a
separate session-bound cursor transport before full command compatibility can
be claimed. The user explicitly approved that separate correction; the old
owner endpoints must stay owner-only. The known full-production Go CLI asset
test mismatch and endpoint-transition decision remain independently open.

## Scoped cursor correction and final 5.1/5.2 checkpoint — 2026-10-02

The user explicitly approved a separate session-bound Add-in cursor transport.
It is now implemented on `/v1/addin/cursors`, retaining owner-only legacy cursor
and control/admin routes. The Add-in uses server-confirmed session/connection
headers, never authority inferred from the stored JSON. Store ownership checks
prevent another book or the owner cursor route from consuming/deleting a bound
token. Capacity/TTL are finite; no continuation survives process restart.

| Check | Observed result |
| --- | --- |
| Final full default Go suite, `go test -count=1 ./...` | Pass across every package after all Go changes/tests. |
| Affected auth/setup/sessions/relay/host/pagination race suites | Pass; final focused four scoped-cursor scenarios pass three repetitions with race detector. |
| Native cursor HTTPS fixtures | Pass: same-key different-book denial, other key/legacy-session denial, owner-route independence, stale connection rejection, resume rebinding, restart expiry, malformed/header/query/body/capacity denial and revoke. |
| Admitted cursor POST versus durable revoke | Pass with instrumented body/deadline fixture: revoke interrupts the admitted body and prevents state publication. This is not an Excel test. |
| Bound store tests | Pass: foreign/legacy isolation, non-destructive kind mismatch, TTL/capacity cleanup and exactly one winner among 32 concurrent consumers. |
| Final Add-in regression | 524/524 pass, zero skipped; six additional scoped-client tests cover limits, range/find state, confirmed resume target, small `get_range`, continuation and unchanged manual path. |
| Final lint, typecheck/schema check and default build | Pass; production excludes diagnostic/integration probes and credential-shaped literals. |
| `go vet ./...`, `git diff --check`, strict OpenSpec | Pass. |
| Targeted production suites | Enrollment/bootstrap/scoped/managed checks pass; final host/pagination cursor checks pass with current embedded assets. The known full-production CLI asset-test mismatch is not fixed or represented as a full-suite pass. |
| Four current-asset production cross-builds | Darwin arm64/amd64, Linux arm64 and Windows amd64 pass, read-only module resolution; repeated Darwin arm64 bytes/hash match. |

No public tool, persisted legacy auth/recovery/session format, real Excel book,
WEF manifest, trust entry, client profile or service was changed. No signing,
publication or commit occurred. Tasks remain 24/48: 5.1/5.2 complete, 5.3 partial
until its actual wizard re-pair action exists; 9.1 and live acceptance remain
open. This correction fits the existing Add-in transport scope and does not
grant access to owner cursors. Task 2.6 (effect journal/backups/reconciliation)
was proposed separately before personalised manifest installation; awaiting
approval is an authority boundary, not a claim that the 5% quota was reached.

Current unsigned local-test executables are in ignored
`.build/managed-pairing-5-1-3PE5j1`, built with `CGO_ENABLED=0`, `-mod=readonly`,
`-tags production -trimpath` and the final default Add-in bundle:

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `672daaed6425f0e395b5ec49377ff2a4fbcdc28c6696ea9e02274acdf7392d35` |
| `excel-live-mcp-darwin-amd64` | `c7348f5eb631fa168df89f8200fde2a2103c7baf2d4c7a0763ecd1f35940ca45` |
| `excel-live-mcp-linux-arm64` | `06a7603e052b5c5e5c4d5476dff0930b790dca147fcec433163d6646998b8d4a` |
| `excel-live-mcp-windows-amd64.exe` | `68f512c1f820db459b505448fde62233df63b6f203e70193464bf24a6de0f900` |

## Approved trust-journal continuation (2.6, partial) — 2026-10-03

Software-only continuation of the approved effect-journal/backups/recovery
block. Added typed trust records and exact private-CA/consent binding, an
internal compare-and-write adapter contract, durable intent/receipt boundaries
and observation-only recovery. No production macOS trust writer/IPC action is
connected. A native-file fixture is **not** Keychain or Excel trust evidence.

| Check | Result |
| --- | --- |
| Final default `go test -count=1 ./...` | PASS, every package; only temporary fixture files and loopback servers. |
| Affected Go race suites | PASS for setup/auth/host/relay/sessions/pagination; final trust/CA/CAS/crash subset repeats three times under `-race`, PASS. |
| Final production-tagged trust subset | PASS; scoped production host regression also passed during this continuation. Not a full-production suite pass: the existing CLI embedded-asset test mismatch remains unapproved/unfixed. |
| Native durable boundaries | Child exits after intent (93), native fixture publication (94), committed journal publication (95); outcomes not-applied/unknown/committed, with no replay and unchanged auth/recovery bytes. |
| Consent and native CAS | Exact anchor/user/domain/SSL hostname binding; invalid snapshot, cancellation, expiry and broad foreign trust are rejected; concurrent native record preserved; pending second master blocked. |
| Reconciliation and preservation | Lost receipt/partial import stay unknown; later settings/native identity conflict; changed/private/redirected CA or protected pair is rejected. Client/service/trust history coexistence and whole-config non-clobber pass. |
| Bounds/private files | Shared 32-effect/64-KiB journal limit, one-boundary CAS and immutable history; original bounded private client backups remain in use. Capacity checked before native dispatch; no silent pruning/whole-config restore. |
| Trust journal decoder fuzz | PASS, 4,455 executions in a requested 15-second run; no corpus failure. |
| Vet/format/OpenSpec | `go vet ./...`, no `gofmt -l internal/setup` output, strict change validation and diff whitespace checks pass. |
| Final production cross-builds | Darwin arm64/amd64, Linux arm64, Windows amd64 PASS; CGO disabled, read-only modules and current embedded assets. |

Add-in source was unchanged in this continuation; the earlier 524/524 JS tests,
lint/typecheck/default build evidence is historical, not a new npm/live run.
No actual workbook, WEF manifest, Keychain entry, selected client configuration
or LaunchAgent was changed. No commit/staging, signing or publication occurred.
OpenSpec remains **24/48**; 2.6 is still partial pending native trust mapping
(3.2) and approved ownership/workflow recovery (7.2/7.5). Integrated gate 9.1 is
not marked complete, and no live installer acceptance is claimed.

Final unsigned local-test executables are in ignored
`.build/trust-journal-2-6-Q2JQIE`, built with `CGO_ENABLED=0 -mod=readonly
-tags production -trimpath`:

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `560b8feb761fb6a1de455ed902fb31ac67eea52d5b390473003ef77703dc420b` |
| `excel-live-mcp-darwin-amd64` | `b7113d75f0d0fe40fbd6f4b147800c39f969afb34032ca9c7a8e71b05a51355b` |
| `excel-live-mcp-linux-arm64` | `4469a9fd080a994fbf1eeec26df557bd68ace7420b672c7a518ab665f6ba3fda` |
| `excel-live-mcp-windows-amd64.exe` | `1f518da063180b3f9aadddde9271fbd6c94021c0edcc0d56abe50c3bd3f72d42` |

Last observed quota remains **96% weekly / 89% five-hour**. Neither reached the
5% stop threshold, and no reset credit was used. The next proposed software
block (3.1 certificate generation/private storage) requires its own agreement
under AGENTS.md; this continuation does not authorise real OS trust changes.

## Approved private TLS material (3.1) — 2026-10-03

The user answered "пиши" to the separate software-only CA/30-day-leaf/private
storage proposal. The implementation generates unique installation material,
validates the exact certificate/key profile, and publishes it under protected
native file identities with a durable initial-publication receipt. This is not
a real Keychain import, SSL trust change, certificate renewal or wizard install.

| Check | Result |
| --- | --- |
| Final default `go test -count=1 ./...` | PASS across every package; setup completed in 86.298 s. |
| Affected race suites | PASS for setup/auth/host/relay/sessions; setup completed in 113.400 s. |
| Production-tagged TLS subset | PASS. The pre-existing full-production CLI embedded-asset test mismatch remains unapproved/unfixed; no full-production suite pass is claimed. |
| Certificate profile and parsing | Exact 30-day leaf, one-year CA, distinct P-256 keys/serials, actual Go TLS key-pair parse, IP/usage/name constraints, expired/future/wrong-purpose/wrong-SAN and mismatched/corrupt-key negatives pass. |
| Redaction and read-only reuse | Pointer/value string/Go formatting and JSON redact keys; missing `Load` creates nothing; healthy reuse consumes no entropy and retains receipt/keys. |
| Publication and recovery | Injected failures/lost replies at durable boundaries, protected-receipt replacement before publish, native no-replace collision and three real child exits after prepared/published/committed states pass. Recovery retains exact file proofs; partial stages are not regenerated or deleted. |
| Preservation and concurrency | Foreign/replaced/linked/unsafe/missing files are rejected, concurrent initializers reuse one CA, a second installation master is blocked, later installation generations retain material, and auth/recovery fixture bytes remain unchanged. |
| Initial-publication decoder fuzz | PASS: 307,999 executions, requested 15-second run (16.584 s observed), no failure. |
| Vet and formatting | `go vet ./...` PASS; `gofmt -l internal/setup` empty. |
| Final OpenSpec and whitespace | `openspec validate simplify-mac-user-setup --strict` and `git diff --check` PASS; apply progress confirms 25 complete / 23 remaining. |
| Production cross-builds | Darwin arm64/amd64, Linux arm64, Windows amd64 PASS; CGO disabled, read-only modules, current embedded assets. These are unsigned local-test executables, not a public release. |

No actual workbook, WEF manifest, Keychain, client profile or LaunchAgent was
changed. Add-in JS was unchanged and npm suites were not rerun; the earlier
524/524 result is historical. No commit/staging, signing or publication occurred.
Task 3.1 is checked: **25/48**, with 2.6 still partial and 3.2/3.3/workflow/live
acceptance open. This checkpoint does not mark integrated task 9.1 complete.

Final unsigned executables are in ignored `.build/private-tls-3-1-UrGdfY`, built
with `CGO_ENABLED=0 -mod=readonly -tags production -trimpath`:

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `1647834e94ee88ac2f21a479e0a2d5944c911eee8d23876274174b086f224b2f` |
| `excel-live-mcp-darwin-amd64` | `440563844e94beff0aa4d947922723680c8ed5b23df7d74ba66808b4b552fd8b` |
| `excel-live-mcp-linux-arm64` | `75afa6d59a8db4a1ac4688f73e05c193c676e656b419062496e77614384b6d62` |
| `excel-live-mcp-windows-amd64.exe` | `4c80218604463176fc524b05712d1e1508423a1110208f2824c9b82679a5ff5e` |

Last observed remaining quota is **94% weekly / 74% five-hour**. Neither reached
5%, and no reset credit was used. The next separately proposed software slice
is 3.2: a narrow native macOS trust adapter with isolated fixtures. It requires
agreement under AGENTS.md; any actual trust-store mutation additionally needs
separate exact-target consent/OS authorisation.

## Approved narrow macOS trust adapter (3.2) — 2026-10-03

The user approved the source/isolated-fixture block and separately accepted
before/after checks with no concurrent edit of this certificate's trust during
OS authorisation. `MacSSLTrustAdapter`, the fixed public-certificate Go/native
bridge and Swift Security.framework writer are implemented. The task's fake
scope/denial/cancellation/import-only/foreign-entry cases pass. The writer was
**not invoked with a valid request against real Keychain**. GUI/workflow,
packaging, positive OS authorisation and clean-user/Excel acceptance stay open.

| Check | Observed result |
| --- | --- |
| Full default Go suites | An earlier run passed (setup 69.481 s). The final repeated run passed setup (86.615 s) and all other packages except `internal/recovery`; its pre-existing intermittent test failed. No final full-suite PASS is claimed. |
| Setup/diagnostic fixture race suites | PASS; final full setup race run 116.692 s. Final focused trust/native-bridge race run after bundle-directory hardening PASS, 6.527 s. |
| Production-tagged setup subset | `TestMac*`, `TestLocalMac*`, `TestJournalledMacSSLTrust*`, `TestTLS*`, `TestPrivateTLS*`, `TestManagedTrust*` PASS, 6.828 s. Not a full production-tag suite. |
| Go native/process boundary | Exact CA/leaf public profile, separate keys, helper/CA inode/content/scope, safe bundle paths, replacement, malformed/redacted replies, cancellation, child stdout/stderr overflow, fixed environment and timeout PASS. Child is test-only; both private keys were absent in a public-read fixture. |
| Swift native fixtures | PASS: pure capability outcomes/no replay, unrelated entry changes, actual in-memory SSL/non-SSL/client policies, strict duplicate/unknown/oversized JSON and ordinary symlink/unsafe path files. No Keychain calls. |
| Native helper compile | arm64 and x86_64 targeting macOS 13 PASS. Legacy default-keychain/path/interaction API deprecation warnings are present, not suppressed. Only arm64 fixtures were executed; minimum-OS runtime and Intel runtime remain unverified. |
| Real helper fail-closed protocol guard | Invalid extra argument yields only `version=1/status=unavailable` before any Keychain API. No valid production request was sent. |
| Native-response decoder fuzz | PASS: 263,659 executions; requested 15 s, observed 16.493 s; no failure. Not an exhaustive security proof. |
| Add-in | Focused managed subset 48/48 PASS; full suite 524/524 PASS, zero skips; lint/typecheck/generated protocol check PASS. Default on-disk build PASS with all four actual integration variables unset. |
| Vet/format/cross-compile | `go vet ./...` PASS; `gofmt -l internal/setup` empty. Four production Go targets PASS, and Linux arm64 setup tests compile, including the new Unix fixtures. |
| Final OpenSpec/whitespace | Strict validation PASS; apply progress confirms 26/48. Tracked diff and new-file no-index checks emit no whitespace diagnostics (no-index exit 1 denotes the new-file difference). |

The fixture filesystem does not retain setuid on an ordinary fixture file;
that one filesystem case is explicitly skipped. The stat predicate separately
tests and rejects setuid, setgid and sticky bits, so rejection is not inferred
from a bit the filesystem cleared. Copied macOS platform utilities also proved
unsuitable execution fixtures; the final tests use a test-only child rather
than weakening production executable checks.

### Unrelated recovery test failure: historical approval boundary

`TestBaselineAttestationRoundTripAndTamperDetection` in
`internal/recovery/token_test.go:138` replaces the final opaque attestation
character with `A`. When it already ends in `A`, the supposed tampering leaves
the input unchanged and verification correctly succeeds. The test failed in
the final full run and **5 of 100** isolated repeats. This is evidence of a
non-deterministic test mutation, not evidence that a changed signature passed
verification. No attestation/credential value was printed.

A separate request proposes fixing only the test to guarantee a changed
signature, then rerunning 100 repeats and the full suite. Under AGENTS.md it
remains unchanged until that approval arrives. The pre-existing production
CLI embedded-asset expectation mismatch remains separately unapproved/unfixed.
Task 9.1 remains open for these regressions and unfinished integration.

### Local build provenance and scope

Unsigned local-test outputs are in ignored `.build/mac-ssl-trust-3-2-l8KXMk`.
Go builds used `CGO_ENABLED=0 -mod=readonly -tags production -trimpath`; native
helpers are developer compile checks, not a distributed app bundle or public
signed/notarised artifact.

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `d189f0c4fab61fd74e1703e0e7e2fd2a61ccd5e900d07a886314cccd6220334f` |
| `excel-live-mcp-darwin-amd64` | `387b996dd240a96aca3e8ab0abcd1fa29b07c64bab58bd7b83cb003fa4e2893b` |
| `excel-live-mcp-linux-arm64` | `f157e34969e450a66db1c2caa8a02a662169ef3f5360b7da8f3aad2c35048267` |
| `excel-live-mcp-windows-amd64.exe` | `6fbec0d44b5fd4a6b7fa1a8375d2169c252b61709995ec232363827373b9cc22` |
| `excel-mcp-trust` (arm64) | `01caef5521e914aacbdb753d7d562233502f52845eeff3fd0495c5bb5877f86b` |
| `excel-mcp-trust-amd64` | `e353ed6d0d3cde883a8e7d5bc26265a8f604789bd95146d276c675811a91a431` |

Luna's [coverage audit](mac-setup-addin-coverage.md) was checked by the main
agent, including correcting the audit's initial flag-coverage gap: all four
flags already have collective checks. Its [user guide draft](mac-user-setup-draft.md)
was reviewed for automatic manifest setup, preservation and release truthfulness.
Tasks 5.5/9.6 are still open; no new manifest/log/workbook-settings logic was
authorised by the read-only audit.

Task 3.2 is checked: **26/48**. No real workbook, WEF, Keychain, client profile
or LaunchAgent changed; no commit/staging/signing/publication occurred. Latest
remaining quota: **88% weekly / 37% five-hour**; neither reached the 5% stop
threshold, and no reset credit was used. Further logic needs scoped agreement;
this is an approval boundary, not a quota stop.

## Approved recovery test fixture fixes — 2026-10-03

The user approved fixing the baseline-attestation test and then explicitly
approved the second test, `TestSetRangeTokenRejectsTamperingAndUnavailableKey`.
Before its fix, the second test reproduced the same unchanged-signature case
in **7/100** repeats. Both tests now choose a different canonical base64url
suffix (`A`, or `E` when the original suffix is `A`) and assert that the fixture
actually changed the input. Existing rejection assertions remain intact.
Only `internal/recovery/token_test.go` was changed in code; production recovery,
authentication and CLI logic were not edited in this block. No opaque token or
attestation was printed.

| Check | Observed result |
| --- | --- |
| Both approved tests, 100 repeats each | PASS, 2.701 s. |
| Both approved tests, 100 race repeats each | PASS, 6.402 s. |
| Entire recovery package with race detector | PASS, 1.639 s. |
| Final default `go test -count=1 ./...` after both fixes | PASS across all packages; setup 67.126 s. |
| Recovery vet and test-file formatting | PASS; `gofmt -l` empty. |
| Strict OpenSpec validation and tracked whitespace | PASS. |
| Targeted production CLI regression | Still FAIL: `TestServeCommandRequiresEmbeddedOrExplicitDevelopmentAssets`, 0.620 s. Embedded production assets correctly reach fake `newServe` once; the old test incorrectly requires zero calls. No actual server was started. |

The targeted production failure is not skipped or presented as a full-suite
PASS. A separately approved development/production test split is still needed;
no production CLI fix is implicitly authorised by these recovery-test approvals.
Task 9.1 stays open for that regression and unfinished installer integration.
OpenSpec progress remains **26/48**; these fixture repairs do not complete a new
installer task. No workbook, Keychain, WEF manifest, client configuration or
service changed, and no staging/commit/publication occurred. Add-in/native
checks were not rerun for this Go test-only block; their earlier results remain
historical. Last observed remaining quota: **87% weekly / 28% five-hour**;
neither reached 5%, and no reset credit was used.

## Approved CLI asset-contract test split — 2026-10-03

The user answered "продолжай" to the separate proposal to correct only this
test. Its development refusal assertion now lives in
`internal/cli/serve_assets_development_test.go` under `!production`; it still
requires failure before the fake server/secret read and an actionable
`--assets-dir` diagnostic. The production counterpart in
`internal/cli/serve_assets_production_test.go` requires a successful fake-server
lifecycle with nonempty embedded taskpane and asset entries, without an explicit
assets directory. The shared explicit-directory test remains unchanged. These
are complementary build contracts, not a skipped production failure.

Only test code was edited in this block. CLI, embedding and host runtime logic
were unchanged; no real server was started by either new asset-contract test.

| Check | Observed result |
| --- | --- |
| Development asset test, 100 repeats | PASS, 0.696 s. |
| Production asset test, 100 repeats | PASS, 1.143 s. |
| Development asset test, 100 race repeats | PASS, 1.546 s. |
| Production asset test, 100 race repeats | PASS, 1.993 s. |
| Full default `go test -count=1 ./...` | PASS across all packages; setup 102.520 s. |
| Full `go test -tags production -count=1 ./...` | PASS across all packages; setup 101.365 s. |
| Full CLI race suites | Default PASS, 10.870 s; production PASS, 10.829 s. |
| CLI vet | PASS in both build variants. |
| Strict OpenSpec validation | PASS. |

This resolves the previously recorded production-tag expectation mismatch; the
earlier failing snapshots remain historical evidence. Task 9.1 remains open
for unfinished installer integration, not this now-fixed regression. Progress
is still **26/48**. Add-in/native builds were not rerun for this test-only edit;
no real Keychain, workbook, WEF, client config or service changed, and no
staging/commit/publication occurred. At this checkpoint the observed quota
remaining was **86% weekly / 23% five-hour**, with no reset used.

The user separately approved programming block 3.3 and isolated fixtures:
30-day leaf renewal before expiry/after offline startup, atomic publication and
live TLS reload without CA, pairing or recovery changes. That approval does
not cover real installation/trust/workbook/client/service mutations.

## Partial task 3.3 software checkpoint — 2026-10-03

The approved immutable-generation/journalled-switch design is implemented in
the software boundary. Pure renewal starts at exactly five days before expiry
and accepts an expired leaf as a renewal source only under its still-valid,
unchanged CA/key. The initial bundle is preserved. New native private leaf
directories, strict proof receipts and explicit recovery cover partial writes,
directory publication and every runtime/installation-pair checkpoint. Unknown
data is neither adopted nor deleted; a pending transaction is not automatically
reissued/replayed. The optional runtime leaf selector requires exact canonical
chain/key paths and a prepared native receipt, not a JSON assertion.

Managed startup renews an offline-expired leaf before constructing the TLS
provider. Hourly maintenance switches the in-memory immutable pair without
restarting the relay. The normal HTTPS/SSE fixture verifies a new IP/no-SNI
handshake sees the new leaf while scoped SSE and a dispatched mutation remain
active; the original result completes once. Original CA/bundle, pairing,
enrollment, recovery keyring and session bytes remain unchanged. Worker failure
preserves still-valid full-handshake certificate selection, reports a fixed
repair error and does not stop HTTP; shutdown joins the worker.

| Check | Observed result |
| --- | --- |
| New durable leaf/private-pair failure, recovery, multiple-generation and pending-conflict cases | PASS; expanded focused run 9.452 s. |
| Managed startup/failed-publication/root refusal/lease tests and selector cases, 5 repeats | PASS, 22.575 s. |
| Normal managed HTTPS/SSE/mutation and certificate-worker tests, 10 repeats | PASS, 15.132 s. |
| Production CLI/normal managed HTTPS/worker tests, 10 race repeats | PASS; CLI 3.013 s, host 10.740 s. |
| Full default `go test -count=1 ./...` | PASS; setup 145.263 s, host 27.028 s. |
| Full production `go test -tags production -count=1 ./...` | PASS; setup 139.717 s, host 30.849 s. |
| Full affected-module race | PASS: setup 154.063 s, auth 5.611 s, CLI 13.301 s, host 32.274 s, relay 2.585 s, sessions 25.781 s, MCP server 4.024 s. |
| New receipt codec/selector tests, 10 repeats | PASS, 2.327 s. |
| Focused leaf/managed TLS race, 3 repeats | PASS, 42.004 s. |
| `FuzzTLSLeafPublicationDecode`, 20 s, two workers | PASS; 598 executions, 2 new interesting inputs; bounded run, not exhaustive coverage. |
| Default/production `go vet ./...` | PASS after moving the new controller mutex behind an opaque state pointer. |
| Strict OpenSpec validation and tracked whitespace | PASS. |
| CGO-free production cross-builds | PASS: Darwin arm64/amd64, Linux arm64, Windows amd64. |

The first expanded runs exposed defects in the **new test fixture**, not a
production command failure: it expected HTTP 200 where the existing result
endpoint returns 204, and required immediate identity success despite the
existing nonblocking installation-lock contract. The fixture now expects 204
and retries only a bounded read-only identity observation on HTTP 503, never a
mutation. The later full/race results above replace those failing runs.

Builds at this checkpoint were written only to
`/private/tmp/excel-mcp-3-3-crossbuild.jcw1Nr`, not over earlier release artifacts:

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `dd31937ed9ea4d01f7eada500f871ae80f8c0b1812864bc4db1a740c4e9be4ca` |
| `excel-live-mcp-darwin-amd64` | `a893cf3b7d45bf3be5d05a936327af11af83fdfd284717eaf6f3e0af092a3ad7` |
| `excel-live-mcp-linux-arm64` | `814a21a7bc19ef90a42db76942987fa55d3c9d576e5c07342c3c8c62afd57fc0` |
| `excel-live-mcp-windows-amd64.exe` | `8457565c7428b81cfaefb4d263d40b77c2335e91be26ded577157f8fcf7ba6be` |

These are historical developer-build hashes at this software checkpoint, not
signed/notarized artifacts or acceptance of unfinished 3.3 behavior.

### Historical diagnostics before the approved corrections

1. At a late TLS-only private-pair failure (`pair:runtime.json:after`), durable
   auth/key bytes remain unchanged, but the ordinary unavailable metadata view
   causes the existing enrollment check to cancel the test lease and disconnect
   one binding. A separately requested read-only stable auth view has not been
   approved/implemented; runtime/status must still fail closed.
2. TLS 1.3 ticket resumption skips `GetCertificate`. With server one minute past
   leaf expiry and client verification clock two minutes behind, the verified-CA
   probe admitted a resumed handshake although direct provider selection refused
   the expired leaf. No TLS bypass was used. The proposed per-handshake
  `VerifyConnection` expiry guard is separately awaiting agreement.

A separate fresh-material diagnostic also confirms that the generic provider's
nil clock picks `time.Now`/`time.Local`, failing the strict UTC timestamp check
(PASS as a behavior-observation probe, 0.663 s). Managed controller clocks are
already UTC-normalized and unaffected. A scoped default-clock correction and
its permanent tests are recorded, not implemented.

One-off probes used an overlay from
`/private/tmp/excel-mcp-3-3-diagnostic.K0jpG9`, reported both current behaviors and
passed in 1.485 s. That diagnostic PASS does **not** mean either desired safety/
continuity property passes. At that historical checkpoint, normal green suites
did not test those unfixed exceptions and task 3.3 stayed open at **26/48**. No new live
Excel/trust/installer acceptance, dependency upgrades, staging, commit or public
artifact occurred. Add-in/native UI builds were not rerun for this Go-only block.

## Task 3.3 completion and separately diagnosed fixture timeout — 2026-10-03

The user approved the three described corrections A/B/C by the subsequent
«продолжай». Design, certificate-maintenance scenarios and task 3.3 were updated
within that consent before implementation. Task 3.3 is now checked: **27/48**.
This is software/fixture completion, not live renewal or installer acceptance.

- TLS-only pending enrollment uses a separate read-only installation view.
  It proves exact before/candidate models and native before/prepared identities,
  original CA/key and the entire recorded leaf lineage. It never resumes or
  writes installation publication. The auth ledger still uses fresh durable
  reads and existing CAS/revoke rules, not a cached approval. Ordinary managed
  runtime/identity remain unavailable until explicit recovery.
- Twenty interruption cases (ten checkpoints for first and later renewal)
  retain transport leases and exact session bindings. An independent registry
  durably revokes during pending publication; the active registry observes it
  and cancels/disconnects the lease. Explicit recovery loads exactly the recorded
  leaf and cannot resurrect that authority. Eleven negative variants cover
  foreign root/prepared/stage files, changed leaf contents/inode, missing runtime,
  missing/corrupt owner, corrupt/pending enrollment and non-TLS pair intent.
- `VerifyConnection` checks current leaf/CA bounds for full and resumed
  handshakes. Verified-CA TLS 1.2 and 1.3 fixtures prove resumption while valid,
  rejection after expiry with a two-minute client clock lag, no handler call
  on refusal, and working resumption after live reload. Resumption and normal
  verification remain enabled. Default UTC construction/selection/reload work;
  explicit invalid clocks and nil/zero providers still refuse handshakes.

| Check | Observed result |
| --- | --- |
| Initial new provider/pending-view regressions | PASS, 12.404 s. |
| Expanded provider/pending-view/managed-controller race, three repeats | PASS, 155.423 s. |
| Full default Go suite | PASS; setup 141.141 s, host 26.088 s. |
| Full production Go suite | PASS; setup 107.580 s, host 27.424 s. |
| Full affected-module race | **FAIL** only at the existing `TestMacTrustNativeProcessBoundaryBudgetEnvironmentAndRedaction/echo` 3 s deadline; setup 128.003 s. Auth, CLI, host, relay, sessions and MCP race all PASS. |
| Existing trust-helper process fixture, ten isolated race repeats | **FAIL**, two `environment` 3 s deadlines; 48.809 s. No trust-code/test change made. |
| Read-only timing diagnostic, sixteen own-helper subprocesses | All correct replies; 30.218 s total test. Two executions took 4.136/4.139 s, the others 1.13–1.91 s. This explains why the fixed 3 s test deadline can reject a correct fixture reply, but does not identify the underlying macOS startup-delay source. |
| Full setup race with only that named process fixture explicitly skipped | PASS, 117.698 s; all TLS/auth/leaf/private-state scenarios remain included. **Not** a full unexcluded setup race pass. |
| Production host/CLI managed TLS/worker/asset checks, ten race repeats | PASS; host 12.917 s, CLI 5.847 s. |
| Default and production vet, strict OpenSpec, gofmt/whitespace | PASS. New-file no-index exit 1 with empty diagnostics is the addition diff, not a whitespace failure. |
| CGO-free production cross-build | PASS for Darwin arm64/amd64, Linux arm64, Windows amd64. |

The new default-clock fixture first used an invalid installation-ID literal and
the first pending-view fixture referred to a nonexistent test type. Those
test authoring mistakes were corrected before the successful results above;
no production workaround was added for them.

Timing probe/overlay: `/private/tmp/excel-mcp-trust-timing.9zkbwS`. It executes
only the test binary under the known helper fixture name with public input and
the minimal environment; it does not execute Swift, Security.framework,
Keychain or launchd. A separately requested test-only change would align the
normal fixture deadline with production observe's existing 8 s budget and
check elapsed against deadline + 1 s, retaining the 200 ms hang case. That
change is awaiting approval; production trust budgets are unchanged. Gate 9.1
remains open, and the failed full race result is not hidden by the skip.

Final local developer-build directory:
`/private/tmp/excel-mcp-3-3-final-build.5NOmbC`.

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `0bc4b72405c7b290bd38877f5156e84a6472970af06781a586fe501123480d9d` |
| `excel-live-mcp-darwin-amd64` | `275b2c2ffb65136c196182c9405d3934a0745d1e1e8d5960b6161a810ed70ffc` |
| `excel-live-mcp-linux-arm64` | `3d4fcd47a431676128de75f0b4a7641f7ae8d7e6acfee0bc9d81d61e332617c4` |
| `excel-live-mcp-windows-amd64.exe` | `610ca70dc02835749593a0fe4ea86e02d6fe6da1f1ab6eaf8fad5224afb0d972` |

No real workbook, trust, WEF, client configuration or service was changed;
no staging/commit or release publication occurred. Add-in and Swift builds were
not rerun for this Go-only correction block. The separate next 5.4 manifest
software/fixture block also awaits scoped approval under AGENTS.md.

## Approved timing correction and completed task 5.4 — 2026-10-03

The next «продолжай» approved BOTH previously proposed scopes: the test-only
trust-helper deadline correction and native personalised WEF manifest code with
isolated fixtures. It did not approve real WEF/Keychain/workbook/client/service
mutations. Task 5.4 is checked: **28/48 complete, 20 remaining**.

The normal subprocess fixture deadline is now 8 s, matching the already-existing
production observe budget; its elapsed bound is deadline + 1 s. The hang case
remains 200 ms. No production trust helper/budget was changed. Ten isolated race
repeats PASS (56.683 s), followed by an unexcluded full affected race PASS (setup
131.355 s). The earlier failed/skipped runs remain historical evidence above.

Manifest coverage includes stable installation-owned UUID/path, exact numeric
runtime origin, well-formed canonical XML and attribute escaping, temporary
invitation-only fragment, opaque/redacted material, `0600` native publication,
intent/prepared/commit ordering, unchanged reinstall, explicitly issued expired
invitation refresh with a new manifest revision, preservation of active
credentials and unrelated manifests, overflow refusal, stale private snapshots,
unowned/edited/replaced/deleted targets, symlink/hardlink/permission conflicts,
foreign staging/source interference, deadline/cancellation/authority failures,
lost receipt reconciliation by exact native proof and no blind new intent.

Directory fixtures verify read-only status; creation of ONLY final `wef` under
an existing safe Excel parent; unchanged shared directory/no ownership claim;
missing Office parent, symlink/unsafe directory, mkdir collision, parent
substitution and lost directory receipt. No test reads/writes the real Excel
container. The private journal contains hashes/proofs, not raw invitation/XML.
The resource ownership receipt is separately published in the private pair;
matching published XML alone cannot authorize adoption. Workflow/UI wiring
remains later work, not a narrowed claim that the installer is complete.

Final verification after the strict manifest commit-proof validator:

| Check | Result |
| --- | --- |
| Manifest tests, thirteen top-level tests plus negative tables | PASS; final focused race ten repeats 30.141 s. |
| Full default Go suite, `go test -count=1 ./...` | PASS, setup 91.677 s. |
| Full production Go suite, `go test -tags production -count=1 ./...` | PASS, setup 137.547 s. |
| Full affected race, no exclusions | PASS: setup 176.739 s, auth 7.115 s, CLI 18.544 s, host 33.502 s, relay 7.616 s, sessions 30.677 s, MCP server 9.186 s. |
| `go vet ./...` and production-tag vet | PASS. |
| Canonical manifest decoder fuzz | PASS, 2,175 executions, requested 15 s (16.528 s observed), no failure. |
| Existing full Add-in regression | PASS, 524/524, zero skips. Initial sandboxed invocation failed with loopback `listen EPERM`; unchanged suite passed when permitted temporary local listeners. |
| Add-in lint/typecheck/generated protocol/default build | PASS. All four actual integration variables unset; no `.env*` files present. No JS source changes in this block. |
| Four CGO-free production cross-builds | PASS; rebuilt after final default assets, checksums identical to the preceding final-code builds. |
| Strict OpenSpec validation and whitespace check | PASS. |

Affected race command:
`go test -race -count=1 ./internal/setup ./internal/auth ./internal/cli ./internal/host ./internal/relay ./internal/sessions ./internal/mcpserver`.
Go commands use the workspace `.cache/go-build`. Tests requiring temporary
loopback listeners were executed with appropriate sandbox permissions, not by
changing production bind/security logic. Default build explicitly unsets
`VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE`,
`VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS`,
`VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS_SYNC_PROBE` and
`VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE`.

Final local developer-build directory:
`/private/tmp/excel-mcp-5-4-build.AOIf5A`.
Builds use `CGO_ENABLED=0`, `-tags production`, `-trimpath`,
`-buildvcs=false`, `-ldflags=-buildid=`.

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `bf3576f74efdb1aac67e30bbdfcd266f850b4592f2b7119fb1c37ef9e0215cf7` |
| `excel-live-mcp-darwin-amd64` | `4422fe9870b624b3ee3658a05419cfa451751394b5f74b943993a6e9bf0f793e` |
| `excel-live-mcp-linux-arm64` | `640fb3f7e712d2b98edfbca046a917b4d5a67d62f1a2f13ad023c8cff3987053` |
| `excel-live-mcp-windows-amd64.exe` | `9dba1b4aa5bd678a77f0e1df9fe1a6700656331919232dab667b5060d76a90c7` |

These are unsigned, unnotarized developer artifacts, not a public release.
No real WEF, workbook, Keychain, client configuration or LaunchAgent was changed;
no staging/commit, public tool-registry change, signing or publication occurred.
No new Swift/native trust or Excel live gate was executed. Tasks 5.3/5.5 and
workflow/UI remain open; current regression does not close the final assembled
implementation gate 9.1 or live/release gates. Next logic/test block still needs
scoped agreement under AGENTS.md. The 5% threshold remains active in BOTH windows;
last observed remaining quota is **73% weekly / 81% five-hour**, no reset used.

## Approved bootstrap security regression, task 5.5 — 2026-10-04

The next «продолжай» approved the previously proposed **test-only** 5.5 scope,
not production fixes or real-resource changes. Task 5.5 is checked:
**29/48 complete, 19 remaining**. No production bug requiring a fix was found
by these added tests. An initial new assertion used the wrong fixed phase name
(`waiting-relay` instead of `waiting-for-relay`); only that new test expectation
was corrected. Existing controller/status logic was unchanged.

`managed-taskpane.test.mjs` now runs the actual early inline HTML bootstrap and
bundled main entry against synthetic browser/Office fixtures. Thirteen lifecycle
scenarios cover first enrollment/forget, saved retry, pending reopen, recovery
after a lost reply, expiry, revoke, denied/read-back storage, crypto/history
failures, unexpected relay bodies, native network errors and explicit owner
submission. Synthetic invitation/Add-in/owner bytes are deliberately injected
into error text. Captured console channels and rendered UI must not expose
them; the observer's positive control proves Error/nested text capture.

Both `Office.context.document.settings` and `context.workbook.settings` have
observable API/property/replacement boundaries and positive controls. No
settings access or credential write occurs; unrelated entries are unchanged.
Successful mocked transports invoke the **actual** metadata identity function,
so the workbook boundary is exercised, not merely omitted. No command execution,
real workbook, Office.js host or SSE connection is represented by this fixture.
Fragment cleanup and one-shot handoff consumption are checked before fetch;
POSTs retain no-referrer/no-store/omit policy and no query/fragment credentials.

The scaffold adds generic-manifest URL/secret assertions and a joint four-flag
clean-build check. Synthetic credential-shaped `VITE_PAIRING_SECRET`,
`VITE_ADDIN_CREDENTIAL` and `VITE_BOOTSTRAP_INVITATION` environment values are
temporarily injected/restored, and every emitted asset is scanned for them and
all diagnostic signatures. Existing individual default/opt-in coverage remains.
The on-disk production build uses all four integration variables unset; no
`.env*` file is present. Production JS/CSS names remain unchanged.

The new Go manifest security regression checks three revisions, exact local
HTTPS origin/taskpane, no userinfo/query, exactly one invitation occurrence ONLY
in SourceLocation's temporary fragment, permanent owner/Add-in rejection, and
redaction through real `log.Logger` nested formatting. Prior 5.4 ownership/file
tests are retained. Intentional owner-only temporary invitations are not claimed
absent from personalised XML; permanent credentials are absent.

| Check | Result |
| --- | --- |
| Final five-file bootstrap/security subset | PASS, 64/64, zero skips. |
| Final full Add-in suite | PASS, 540/540, zero skips (2.796 s); 16 checks added over the previous 524. |
| Add-in lint, generated protocol, typecheck, default on-disk build | PASS; lint checked 76 files without fixes. |
| Full default Go suite, `go test ./...` | PASS, setup 99.472 s; some unchanged packages cached. |
| Full production Go suite, `go test -tags production ./...` | PASS, setup 96.190 s. |
| Manifest security/attribute/stable-identity selection, ten repeats | PASS, normal 0.607 s and race 1.823 s. |
| Default and production `go vet ./...` | PASS. |
| Four CGO-free production cross-builds | PASS; all hashes identical to final 5.4 production binaries. |
| Strict OpenSpec validation and whitespace check | PASS; apply progress confirms 29/48 complete. |

Focused race command:
`go test -race ./internal/setup -run 'TestManifest(Security|Attribute|Stable)' -count=10`.
Go commands use `.cache/go-build`. Full affected race is NOT rerun or claimed as
new evidence in this test-only block; the final unexcluded 5.4 run remains the
preceding evidence. Loopback fixtures use appropriate sandbox permissions, not
production TLS/bind bypasses. No live Excel/Swift/native trust check was run.

Local developer-build directory: `/private/tmp/excel-mcp-5-5-build.pp8HGg`.
Flags: `CGO_ENABLED=0`, `-tags production`, `-trimpath`, `-buildvcs=false`,
`-ldflags=-buildid=`.

| Artifact | SHA-256 |
| --- | --- |
| `excel-live-mcp-darwin-arm64` | `bf3576f74efdb1aac67e30bbdfcd266f850b4592f2b7119fb1c37ef9e0215cf7` |
| `excel-live-mcp-darwin-amd64` | `4422fe9870b624b3ee3658a05419cfa451751394b5f74b943993a6e9bf0f793e` |
| `excel-live-mcp-linux-arm64` | `640fb3f7e712d2b98edfbca046a917b4d5a67d62f1a2f13ad023c8cff3987053` |
| `excel-live-mcp-windows-amd64.exe` | `9dba1b4aa5bd678a77f0e1df9fe1a6700656331919232dab667b5060d76a90c7` |

No production logic, real Excel WEF/workbook, Keychain, client configuration,
LaunchAgent, public tool registry, staging/commit, signing or publication was
changed. These are unsigned/unnotarized local outputs. Task 5.3 and workflow/
native UI/live/release gates remain open; baseline regression does not complete
9.1 while implementation remains incomplete. Full coverage/limits are in
`mac-setup-addin-coverage.md`. New logic needs separate scoped agreement under
AGENTS.md; the unresolved first-install endpoint-transition decision (2.4/7.2)
is not inferred from approval of these tests. The stop rule remains 5% in EITHER
window. Last observed remaining quota: **70% weekly / 100% five-hour** (natural
five-hour reset observed; neither available reset credit was used).

## Retained first-install endpoint — 2026-10-04, software task 2.4

The user approved all remaining planned programming blocks. Task 2.4 is checked:
**30/48 complete, 18 remaining**. The released planning probe stays read-only;
the actual pre-publication reservation retains TCP across a one-shot native
first-start handoff. No published origin transition or PID-0 stop exception was
added. No real Excel/WEF, Keychain, client or LaunchAgent was changed.

New fixtures cover occupied/probe-race ports, only-EADDRINUSE fallback,
unpublished three-client rederivation, cross-process descriptor transfer,
continued child bind after parent descriptor cleanup, durable one-shot consume,
absent/consumed ordinary restart, expired/dead/corrupt intent refusal, enrollment
and historical-effect refusal, native path substitution/cancellation, extra or
truncated descriptor cleanup, exact bind/TLS-only relay startup and unstarted
host cleanup. Production CLI tests cover claim-before-TLS ordering, closed
descriptors on TLS/constructor errors and redacted handoff failures. Receipt
and descriptor possession are explicitly not TLS/PID readiness evidence.

| Check | Result |
| --- | --- |
| Focused setup lease/handoff suite | PASS, 2.354 s, including isolated child process. |
| Production managed serve selection | PASS, 1.841 s. |
| New setup/host/relay selection under `-race` | PASS, setup 4.644 s, host 2.450 s, relay 2.842 s. |
| Full default Go suite | PASS, setup 97.982 s. |
| Full production Go suite | PASS, setup 95.880 s. |
| Both affected-module vets | PASS. |
| Four CGO-free production cross-builds | PASS. |
| Strict OpenSpec and whitespace checks | PASS. |

Race selection: `go test -race ./internal/setup ./internal/host ./internal/relay
-run 'Test(FirstEndpoint|InitialListener|HTTPServerRetained|ServeRetained)'
-count=1`. Full affected race and live Mac acceptance are not newly claimed.
Build directory: `/private/tmp/excel-mcp-2-4-build.2Onh27`; same reproducibility
flags as the preceding build. These are unsigned/unnotarized developer outputs.

| Artifact | SHA-256 |
| --- | --- |
| darwin-arm64 | `d3c101a6724cab077723f922c0a0d33717292d14d88c25cf9fbdd772198ef387` |
| darwin-amd64 | `7be381378e7616b275c5d6ed73942455a25476cb07c6332375eff1c30bcddcff` |
| linux-arm64 | `c48eaaf9f4dc2a42bfefa91e27ce3f4f0434668d142b85bdddf92d531f1e1ce1` |
| windows-amd64 | `f8176fa91ffcb573d0374f2357cc60fa3223ad79d9ecf1875a7b77d702570781` |

No subagents, staging, commit, signing or publication was used. Implementation
continues through the approved blocks; task 7.2 owns orchestration and explicit
interrupted-intent reconciliation. Both 5% rules remain active. Last observed
remaining quota at this software checkpoint: 66% weekly / 75% five-hour.

## Private resource receipt publication — 2026-10-04, software task 2.6

Task 2.6 is checked: **31/48 complete, 17 remaining**. Approval remains the
user's explicit agreement for all remaining planned programming. File ownership
requires latest committed prepared-native proof plus fresh complete file proof;
client backups also verify. Trust ownership additionally needs exact locally
loaded CA/target and fresh native narrow-SSL receipt, not import or an unowned
desired no-op. These are internal capabilities, never executable JSON plans.

Ownership closes the external-effect/private-pair gap using the same bounded
journalled pair. Healthy repeats do not write; nine injected pair failures
recover only the recorded ownership generation, without replaying the external
effect or restoring whole config. Superseded receipt, changed inode/content/
mode, missing capabilities/backups/preparation, stale snapshot, cancellation,
native trust conflict and unknown receipt all refuse without target writes.

Service/trust dispatch hashes now bind to exact protected committed runtime
history through leaf renewal. Classification advances the journal head to the
current protected generation but preserves original effect generations/hashes.
Uncommitted service dispatch still refuses reinterpretation after generation
change; the existing stale-TLS regression passes unchanged. Committed service
observation still checks fresh owner TLS/PID and exact native proof. Manifest
lost-commit classification requires prepared identity; same-byte substituted
inode is conflict. Actual revisions preserve enrollment and replace ownership
only from the exact prior stamp. Client/trust conflicts are classification-only.

| Check | Result |
| --- | --- |
| Final resource/stale-service selection | PASS, 11.481 s. |
| Later additional historical-trust classification case | PASS, 5.425 s. |
| Final resource selection, three race repeats | PASS, 34.757 s. |
| Full default Go suite | PASS, setup 142.783 s; later test-only trust case additionally verified above. |
| Full final production Go suite | PASS, setup 98.879 s. |
| Full affected race, setup/auth/host/relay/CLI | PASS without exclusions: setup 182.416 s, host 24.836 s, relay 3.747 s, CLI 13.965 s; later final resource selection additionally verified above. |
| Both affected-module vets | PASS. |
| Four CGO-free production cross-builds | PASS. |
| Strict OpenSpec and whitespace checks | PASS; apply progress 31/48. |

Go cache and reproducibility flags are unchanged. Local developer directory:
`/private/tmp/excel-mcp-2-6-build.LaeFRS`. No live Excel, real manifest/trust/client/
service mutation, signing, publication, subagent, staging or commit occurred.
Existing Add-in code/assets were unchanged in this block. These builds are not
signed/notarized release artifacts; workflow/native acceptance remains open.

| Artifact | SHA-256 |
| --- | --- |
| darwin-arm64 | `3ec129b6f75d2d0aac533520a002b0b99246a50768f0d84fabed9da3453ff35b` |
| darwin-amd64 | `624dd2717eed417a04f633ed4917afa07730a35f7618da82baa18b7e253e13c0` |
| linux-arm64 | `befcb5d31d019d3def9143a9eab44ccd609ad5b060fda83184923b7ac6fedf50` |
| windows-amd64 | `2e46f0c43d175669cf73751cec24e0661d7379d00a3488dd629e8f36fccffac6` |

Continue remaining approved programming blocks. Both 5% stop rules stay active;
latest observed remaining quota at this checkpoint: 64% weekly / 62% five-hour,
no reset credit used. Task 9.1 remains open until implementation and its final
combined verification are complete, not closed by an intermediate full suite.

## Task 6.6 additive backend checkpoint — 2026-10-04

Completed the selected-client addition backend and typed journalled preparation
of explicitly previewed missing profile components. Opaque native approval is
also a partial foundation for 7.1/7.2, not a completed CLI/GUI workflow. Task 6.6
is checked; progress is **32/48**. Default/nested/overlapping profile paths,
read-only anchor identity, all-target policy/source rechecks, consent expiry,
cancel after intent, capacity/entropy failures, exact receipt classification and
all 64 initial/later checkbox transitions run against temporary native profiles.
Existing cert/pairing/recovery/service/manifest resources are not operated by
this backend. Metadata/opaque-key fixtures do not claim live prerequisite health.

The 7.2 integration check now hands off the retained TCP FD through a fixed
native ephemeral root independent of GUI/launchd `TMPDIR`. Both inherited and
different-child temporary roots retain exact owner-only directory/socket proof,
one-shot durable consumer PID and unchanged origin. No actual launchd job runs.

| Check | Result |
| --- | --- |
| Full setup suite after typed directory implementation | PASS, 156.818 s; before the final 64-transition/socket-root test additions, subsequently covered below. |
| Full production setup/CLI/host/relay | PASS, setup 157.009 s, CLI 2.674 s, host 22.870 s, relay 1.330 s; same ordering caveat. |
| Approval/discovery/directory/client/journal focused final | PASS, 9.329 s. |
| Directory/client/approval/discovery/journal race ×3 | PASS, 39.524 s; before the final cancellation/model additions, covered by full race below. |
| Final clients/directories/approval/socket selection including all 64 transitions | PASS, 51.624 s. |
| Native listener subprocess/negative selection ×3 | PASS, 5.559 s, including different child TMPDIR. |
| Full affected race without exclusions | PASS, setup 212.176 s, auth 1.822 s, host 24.043 s, relay 5.492 s, CLI 14.725 s. |
| Default/production affected-module vets | PASS. |
| Four CGO-free production cross-builds | PASS. |
| Strict OpenSpec / whitespace | PASS. |

Local developer build directory: `/private/tmp/excel-mcp-6-6-build.Tl9pG5`.
Flags: `CGO_ENABLED=0`, production tags, trimpath, buildvcs=false, empty build ID;
Go cache remains repository `.cache/go-build`. These are local unsigned test
artifacts, not GUI bundles, notarized binaries or release evidence.

| Artifact | SHA-256 |
| --- | --- |
| darwin-arm64 | `c65605ae23052d4d025f64d21a4a2413bd1f3cdb91fbe8a2c1677316e0e83d95` |
| darwin-amd64 | `570e7d8166cbdd4d6a51222866382e5748c9e8a2e1a595f5948461dc05b12a52` |
| linux-arm64 | `864bfc9a20f3873567cef26b10fee50942fadcf3009f0ac8dd76d806a51f55e6` |
| windows-amd64 | `64ee237325866a52735b3cc0a2916d633699df0f32c571a6be6925cbdc44cffe` |

No real Excel, WEF, Keychain, client settings, service or public release changed;
no subagent, staging or commit was used. Continue approved programming blocks.
Both 5% rules remain active: latest remaining 61% weekly / 38% five-hour.

## Owner IPC / first private phase / approved trust ownership correction — 2026-10-04

Progress remains **32/48**. Existing-install additive `setup apply` and
invitation-only `setup pair` now use one-child two-phase bounded JSON with native
preview and correlated explicit approval/cancel. The first private/TLS/fresh-auth
phase is a backend only, not the completed first-install command. Swift wire
framing/projection is only a partial 8.1 foundation, not an AppKit process bridge.
These partial blocks do not close 5.3/7.1/7.2/8.1 or live/release gates.

Re-pair fixtures use genuine TLS/owner/recovery stores and an existing committed
ledger/owned manifest. They cover active-credential retention, invitation-only
replacement, all consent/cancel/expiry checks, missing/foreign resources, native
before-image changes during entropy, manifest intent/prepared/receipt failure,
ownership failure, redacted outcomes and no one-shot/value-copy replay. Actual
separate child tests cover approval bound to that process, tampering/third frames,
changed targets, no-key-rotation and no arbitrary execution. Fresh-only auth
tests reject existing/concurrent winners while preserving legacy behavior.

The newly diagnosed native trust ownership lock conflict was explicitly
approved for repair. Local-native construction/fake helper output verifies a
fresh held-lock read path, exact private snapshot/public CA/leaf/helper checks,
ownership publication and denial of write/nil/closed/substituted capabilities.
No actual trust helper, Keychain, Excel, real WEF/client profile or launchd job
was used. The initial positive fixture was corrected to use journalled state
and the same native receipt identity; no production validation was weakened.

| Check | Result |
| --- | --- |
| Full affected default before pair/fix | PASS; setup 250.202 s, CLI 12.965 s, auth 1.957 s, host 28.182 s, relay 2.318 s. |
| Full affected production before pair/fix | PASS; setup 241.159 s, CLI 17.291 s, auth 1.554 s, host 28.573 s, relay cached. |
| Fresh/first-private/apply/approval/read race ×3 before pair | PASS; setup 41.046 s, CLI 39.664 s, auth 1.935 s. |
| Full affected default after pair, before trust fix | PASS; setup 319.271 s, CLI 27.518 s, host 29.161 s. |
| Full affected production after pair, before trust fix | PASS; setup 322.030 s, CLI 27.125 s, host 29.480 s. |
| Fresh/first-private/pair/apply/approval/read race ×3 | PASS; setup 174.808 s, CLI 76.752 s, auth 1.477 s; before trust fix. |
| Final trust ownership/local-native/pair receipt race ×3 | PASS, setup 101.190 s. |
| Final production focused owner/first/trust selection | PASS, setup 38.205 s, CLI 16.981 s. |
| Full default `go test ./...` after trust fix | PASS; setup 351.267 s, CLI 16.436 s, all other project packages pass. |
| Full production `go test -tags production ./...` after trust fix | PASS; setup 347.706 s, CLI 33.696 s, all other project packages pass. |
| Full affected race, no exclusions, after trust fix | PASS; setup 387.150 s, CLI 38.920 s, auth 3.021 s, host 32.244 s, relay cached. |
| Default/production affected-module vets | PASS. |
| Add-in lint / protocol/typecheck / default build | PASS; 76 linted files, production assets without diagnostic flags. |
| Add-in full tests | PASS, 540/540, 2.388 s; the first sandbox run denied local TCP bind and was rerun with that test capability. |
| Swift wire arm64 fixture / amd64 module, macOS 13 target | PASS; includes strict lexical integer version, numeric-vs-boolean rejection, duplicate/escaped/nested keys, depth, UTF-8, size/frame count and no readiness overclaim. Not an AppKit bridge/live UI test. |
| Strict OpenSpec / whitespace | PASS at the source checkpoint. |

Four CGO-free production builds before the approved trust correction passed in
`/private/tmp/excel-mcp-owner-ipc-build.FdZ1ua`. They are intermediate local unsigned
binaries, not hashes of the subsequent fix; the subsequent four-target build
passed in `/private/tmp/excel-mcp-trust-ownership-build.FYkwdD`, before the new
first trust/service phases below. Neither directory is a GUI
bundle or signing/notarization/release proof. No subagent, staging or commit was
used. The 5h window reset automatically; latest remaining quota at this
checkpoint: 95% five-hour / 55% weekly, reset credits unchanged. Continue the
approved remaining programming blocks; task 9.1 stays open until the final
combined implementation verification, not an intermediate checkpoint.

## First native trust / owned service files / retained startup checkpoint — 2026-10-04

Progress remains **32/48**; these continue partial task 7.2, not the finished
first-install CLI/GUI. All cases use genuine temporary private CA/leaf/owner/
recovery files and journalled installation metadata. A fake narrow-trust native
adapter and fake launchd registration are used; actual Unix descriptor transfer,
TLS/owner verification and separate child process are exercised. No actual
Security.framework trust helper or system launchd operation is performed.

Separate trust consent is bound to the original opaque native owner preview and
exact current preparation. Partial/denied/import-only/expired/cancelled outcomes
retain evidence without replay; healthy unowned SSL reuse is not adoption.
Owned service files require that same child's successful SSL continuation and
journal the exact final-directory/plist publication. Startup freshly checks
private prerequisites and trust at the dispatch boundary, requires the exact
durable consumer PID plus launchd and owner TLS identity, and keeps partial
consume/start evidence on a lost bootstrap reply. Original capability copies
cannot replay any stage. Different child `TMPDIR` does not change the socket root.

| Check | Result |
| --- | --- |
| First trust / service-file focused tests | PASS, 10.859 s; before service-start phase. |
| Same trust/file race selection ×3 | PASS, 61.562 s; before service-start phase. |
| Production first/owner selection before startup | PASS, setup 43.942 s, CLI 14.388 s. |
| Full default setup/CLI before startup | PASS, setup 284.171 s, CLI 14.893 s. |
| Full production setup/CLI before startup | PASS, setup 280.166 s, CLI 17.192 s. |
| Final first-start normal selection | PASS, 15.460 s; includes preflight, six interruptions, four pre-bootstrap races, lost reply, durable PID disagreement and real separate child. |
| Trust/file/start race ×3 | PASS, 135.721 s. |
| Production first/owner selection with startup | PASS, setup 52.795 s, CLI 13.993 s. |
| Affected default vet / whitespace | PASS at this checkpoint. |

Trust-correction local build SHA-256 (before these first-workflow phases):
darwin-arm64 `de24d8661e593ee56d177a7a48fe982ca1f64db60fc849612d41571a12169b31`,
darwin-amd64 `983f1ec2bf440f040826666a3e61c4438f0a323b0fbe03aa0ed0750f6c024795`,
linux-arm64 `9fe9d81a8dee9f875fb4c6ad480a9d485ba5e9993114480e75a45db97f423423`,
windows-amd64 `ff72a4226f35fb2b8f8d165de97b99d72d119ab72bc9ac0749ae95bc372b0ecb`.
Unsigned local binary checksums do not close packaging/signing/live gates.
Continue approved programming work; both 5% rules remain active. Latest observed
remaining: 77% five-hour / 53% weekly, reset credits unused. No staging/commit,
subagent or actual host-resource change occurred in this block.

## First enrollment/manifest and native launcher checkpoint — 2026-10-04

Progress is **33/48**: task 8.1 has its thin AppKit launcher, bounded fixed-child
bridge and fixture/compile checks. First-install orchestration and tasks 8.2–8.4
remain open. These checks did not run a real setup/trust helper, touch Keychain,
launchd, client profiles, Excel manifests or books, or open the test AppKit window.

The typed WEF-directory namespace shares journal capacity/history/collision and
pending-reconciliation checks with file/service/trust/client-directory effects.
Native creation records only the final `wef` directory under existing Office
parents. Shared directories are not adopted. Observation-only reconciliation
keeps unknown unreceipted directories unknown, rejects changed native proofs and
does not replay, create parents or delete any Office data. The first manifest
continuation requires native completed startup, exact fresh consumer/service/TLS/
trust identity and original consent; ledger initialization/issuance plus directory,
XML and resource ownership faults preserve truthful partial progress.

| Check | Result |
| --- | --- |
| Typed WEF model/native focused | PASS, 0.872 s; race ×5, 4.076 s. |
| Full default setup/CLI after typed journal, before first manifest | PASS, setup 291.418 s, CLI 15.308 s. |
| Full production setup/CLI at the same pre-manifest point | PASS, setup 287.899 s, CLI 18.789 s. |
| First manifest normal / manifest+WEF race ×3 | PASS, 17.531 s / 121.256 s. |
| Production first/owner/WEF selection | PASS, setup 74.397 s, CLI 11.723 s. |
| Full default setup/CLI after first manifest | PASS, setup 204.613 s, CLI 13.092 s. |
| Swift wire runtime, Swift 6/macOS 13 arm64 | PASS, strict bounded parsing/projection/correlation. |
| Swift bridge runtime final selection | PASS, 18 child modes/actions plus executable refusal checks and a subsequent read-only run. Includes normal/chunked approve/decline, extra/duplicate/wrong-action/wrong-ID/UTF-8/incomplete/oversize/stderr overflow/unapproved success/nonzero/empty/cancelled stall. |
| Swift presentation / actual unshown AppKit view | PASS, delayed success until child completion, fixed error/cancel copy, wrong-action refusal and unavailable package view. |
| Complete native launcher arm64 and amd64 link, macOS 13 target | PASS; compile/link does not prove runtime on Intel or macOS 13. |
| Packaging/workspace helper fixtures | PASS, 8/8; before reproducibility acceptance below. |

During new bridge implementation the real pipe fixture showed that Foundation's
`read(upToCount:)` waited for a full chunk during interactive preview; single
nonblocking POSIX reads now pass. Error/overflow reader shutdown marks the owned
stream drained, and success requires an actual correlated choice. The initial
temporary-URL fixture was rejected because Foundation standardized existing
`/private/tmp` into the `/tmp` symlink; the fixture now uses its own native cache
root rather than relaxing production checks. Empty output correctly fails as
an incomplete protocol, not success. These are verified adjustments to the new
8.1 implementation, not changes to host trust or legacy setup.

The separately recorded add-client expiry defect still awaits explicit repair
approval. No first-client/live/readiness completion is claimed while it is open.

## Reproducible Mac local-test packaging — 2026-10-04, task 8.5

Progress is **34/48**. `npm run mac:package` creates a fresh protected build
directory, two complete app bundles and two zip archives. Existing/symlink/unsafe
output paths are refused without overwriting or cleanup. Both native binaries
are Swift 6/macOS 13 builds with deterministic linker metadata; Go is CGO-free,
production-tagged, trimpath, no VCS/build ID. Diagnostic/experimental flags are
forced off and production assets are scanned before embedding. Actual thin
Mach-O CPU and deployment metadata are checked for all three payloads: Go's
minimum is 12.0.0; launcher/trust helper minimum is 13.0.0 for both architectures.
Info.plist matches the native launcher/child binding. Notices and visible
local-test/incomplete-workflow warnings accompany each artifact.

The fresh runs `.build/mac-local-AvvORF` and `.build/mac-local-IiSUed` have identical
complete manifests, file inventories/digests and archive bytes. An earlier
`.build/mac-local-YzE42v` also has identical payload/archive digests, but predates
the toolchain fields added to the report; it is not used for full-manifest proof.

| Archive | SHA-256 |
| --- | --- |
| arm64 | `f881d1db43911392dbb548d79139380a47984d71cfc211552d42729107762335` |
| amd64 | `a48d3917334a5fe7f8aa8930df400af18a3a07568fd59f190d5d3ea86f280d10` |

Toolchain evidence: Go 1.26.6, Apple Swift 6.2.3, macOS SDK 26.2, Node 26.8.1.
Byte reproducibility is observed on this same toolchain/input set, not claimed
across arbitrary compiler/SDK versions. A macOS 13 deployment build is not an
Intel/macOS 13 runtime acceptance. The user bundle contains runtime payloads;
Go/Node/Swift are developer-only prerequisites.

Existing `npm run crossbuild` initially failed fetching pinned go-toml 2.4.3 into
its separate project cache: sandbox DNS failed, then the remote connection reset.
Using the already-present checksum-pinned native Go download cache through
`GOPROXY=file:///Users/m.vasenin/go/pkg/mod/cache/download` completed all existing
darwin-arm64/darwin-amd64/windows-amd64 targets without source/helper changes or
checksum bypass. All new packaging/workspace fixtures pass, 8/8. Full production
Go passed after the first manifest stage (setup 204.797 s, CLI 16.648 s, host
21.990 s). Add-in lint 76 files, protocol/typecheck and tests 540/540 (2.496 s)
pass; full default/race and final vet are separately being collected.

These are local developer artifacts only. No signing identity, Apple upload,
notarization, stapling, Gatekeeper exception, installation or helper execution
occurred; task 8.6/public/legal/live gates remain open. No real trust, LaunchAgent,
client configuration, manifest or workbook changed.

## Opt-in candidate distribution pipeline foundation — 2026-10-04

Task 8.6 remains open and progress remains **34/48**. The new developer-only
pipeline validates original exact local-test bundle input, signs only fresh
copies with an explicit identity/team/existing Keychain profile and confirmation,
checks hardened-runtime/timestamp/Developer ID, submits to Apple with a bounded
wait, then requires ticket validation and Gatekeeper assessment before a candidate
report. Public publication/installation/trust changes and password/key argv are
not part of this command. Lost/unknown submission does not replay automatically;
source/partial artifacts remain, and local-test/legal/live gates remain visible.

All signing/notary/stapler/assessment commands in fixtures are mocked. All 14
packaging/signing/workspace helper cases pass, including duplicate/escaped notary
keys, foreign team/ad-hoc/no timestamp/runtime, tampered source, explicit authority,
unknown submission stop, no second architecture/replay and report redaction.
Read-only `--plan` passed against actual `.build/mac-local-IiSUed` without signing
or Keychain/network access. Native tool help was inspected; no credentialed run
or public-artifact acceptance occurred. Details: `mac-distribution-pipeline.md`.

Latest combined code checkpoint: full default Go passes (host 18.470 s; remaining
packages cached from the earlier passing run), full production passes (setup
204.797 s, CLI 16.648 s, host 21.990 s), full affected race without exclusions
passes (setup 306.508 s, CLI 28.240 s, host 22.588 s, auth/relay cached). Both full
vets, strict OpenSpec validation and whitespace checks pass. Add-in lint/typecheck,
protocol, default build and all 540 tests pass. This intermediate verification
does not close final integrated 9.1 while planned workflow code remains.

## Managed taskpane + native no-copy re-pair — task 5.3, 2026-10-04

Progress is **35/48**. Existing managed taskpane status/error/persistence/legacy
fixtures pass in the full 540-test Add-in suite. The missing native wizard
re-pair action is now a fixed button route through the bounded Go owner child,
with separate preview approval, no key entry/clipboard/display, delayed result
and save/reload/Home → Add-ins/15-minute waiting guidance. Active credentials,
TLS, owner/recovery and client configuration are not replaced by re-pair.
Original `pairing show` behavior and advanced legacy form remain unchanged;
denied storage cannot claim persistent readiness. This closes the software
5.3 requirement, not first-install UI or a new live profile acceptance.

The expanded native presentation/unshown AppKit fixture passes, including the
actual pair selector/target and invitation waiting-vs-connected copy. Fresh
`Test.*(SetupPair|PairingShow)` selection passes (setup 17.808 s, CLI 6.870 s);
earlier full Go/production/race/child cases cover expiry, unknown outcomes,
one-shot correlation, native file/ledger proofs, no rekey and redaction.

## Client-only uninstall and ownership-repair foundations — 2026-10-04

Task 7.5 remains open; overall progress is **35/48**. New read-only provenance,
one-shot client-entry removal and separate metadata-only receipt repair are
covered in [Mac setup uninstall coverage](mac-setup-uninstall-coverage.md).
They preserve unrelated settings, modified own entries, missing/unsafe targets,
keys and non-client metadata. Unknown outcomes require explicit classification;
old approvals cannot replay external writes. Private-pair checkpoints retain
exact generations and honest pending status, without recursive installation
locking. No full CLI/wizard uninstall, service/trust removal or live acceptance
is claimed. The earlier add-client consent-expiry defect was not modified by this
block; its separately approved repair is recorded in the next checkpoint.

The parent verified and corrected two simple Luna contributions (basic fixture
tests and a coverage note); production guard/recovery logic and adversarial
tests were implemented by the parent, without an Astra subagent. Both full vets,
strict OpenSpec validation and whitespace checks pass. Existing three-target
crossbuild passes after the new source, using the pinned local Go download cache;
default protocol/typecheck/production Add-in build passes within that command.
The collected full default Go suite passes (setup 429.820 s; CLI 26.480 s; host
30.544 s; command 1.480 s), and the full production Go suite passes (setup
425.495 s; CLI 25.982 s; host 27.815 s; command 1.281 s). Expanded focused
client-removal/repair race coverage passes three repeats (293.496 s). Two later
classification/reapproval tests pass separately in three default repeats
(3.551 s); the add-client fix below was made after those full-suite runs.

## Approved add-client consent repair — 2026-10-05

The owner approved the separately recorded expiry/cancellation defect. Addition
now rechecks original consent after ID entropy, around journal publication and
after the prepared receipt, before native target publication. Slow work or a
clock rewind cannot refresh consent. Already proven native writes remain in
changed-client/pending-ownership evidence even when the later receipt guard
fails. Durable partial work is retained without rollback/replay.

- Default existing add-client coverage — PASS, 38.900 s.
- Entropy and ten journal/native consent-boundary regressions, existing-file
  preservation for all three clients and clock rewind — PASS, 6.462 s.
- Production add-client/setup boundary selection — PASS, setup 57.086 s,
  CLI 6.074 s.

- Expanded focused add-client/setup apply/client uninstall race suite, three
  repeats — PASS, 248.543 s.

All checks use isolated native fixtures. No real client settings,
Keychain, service or workbook was changed; progress remains 35/48.

## Exact SSL removal review and separate consent — 2026-10-05

Read-only eligibility and native owner consent are now fixture-verified partial
7.5 phases. See [trust-removal coverage](mac-setup-trust-removal-coverage.md) for
commands, limitations and proof/expiry separation. The native writer, removal
journal, operating-system authorisation and complete uninstall remain absent.
The owner acknowledges not editing this exact certificate's trust during future
authorisation; before/after checks are not a global Keychain lock or atomic CAS.

Full default Go passes at the source before that final acknowledgement field
(setup 445.369 s; CLI 23.655 s; host 27.262 s; command 3.391 s), as does full
production (setup 439.193 s; CLI 24.040 s; host 25.356 s; command 0.201 s).
Focused SSL review/consent race coverage passes three repeats (108.233 s).
Both full vets and the three-target embedded-assets crossbuild pass; crossbuild
includes default protocol/typecheck and production Add-in build. Final narrow
acknowledgement retests pass separately: three focused race repeats (82.955 s)
and production SSL/add-client/apply selection (setup 80.553 s; CLI 9.040 s).
Those final-contract passes are not inferred from the older full runs.
This intermediate evidence does not close 9.1 or any live gate.

## First selected-client phase and ordered Go workflow — 2026-10-05

The approved 7.2 software continuation now configures the original selected
profiles after committed trust/service/manifest phases, without manufacturing
an existing-install approval or extending the original expiry. It shares the
journalled client publisher with add-client, including the separately approved
entropy/checkpoint consent fix. Fresh protected state, trust, owned service,
manifest and committed enrollment are checked before client publication; owner
HTTPS observation stays outside the installation lock.

`ApplyApprovedFirstSetup` now orders the native phases with a separate exact
SSL owner callback, no password collection, and retained independent/partial
receipts. A decline, cancellation, expiry, callback failure or clock rewind
stops dependencies. Success means configuration waiting for activation, never
an actual Excel or selected-client connection. First-install CLI/GUI envelopes
and explicit interrupted-install continuation are still open, so total remains
**35/48** and task 7.2 is not closed.

- Eight first-client subsets, unrelated existing settings, missing profile
  directories and zero/JSON authority — PASS, 15.982 s.
- Expanded default first-client/add-client selection — PASS, 108.943 s.
- Initial first-client/consent race selection, three repeats — PASS, 477.115 s.
- Additional local-native held-lock observation through a fake helper,
  already-redeemed enrollment and prepared-write prerequisite changes —
  PASS, 8.341 s.
- Ordered workflow/public-input authority selection — PASS, 6.304 s.
- Workflow plus additional native/enrollment/prepared cases, three race
  repeats — PASS, 127.239 s.
- Full default and production vets, strict OpenSpec and whitespace checks —
  PASS. Three-target embedded-assets crossbuild and its default Add-in
  protocol/typecheck/production build — PASS.

The parent corrected its own clock and post-bootstrap key-collector fixtures;
the earlier failing runs were not accepted as evidence and no production check
was weakened. Simple Luna public-input tests and a coverage note were reviewed.
All native trust/launchd calls were faked; only private temporary profiles and
loopback TLS were used. No actual Keychain, Excel, WEF, client configuration,
LaunchAgent, installation, signing/publication, staging or commit occurred.

The subsequently collected full default Go suite passes (setup 532.798 s;
CLI 19.106 s; host 25.738 s; command 0.438 s), and full production passes
(setup 532.771 s; CLI 25.850 s; host 28.021 s; command 0.477 s). Affected
CLI/host/auth/relay race passes (CLI 36.756 s; host 30.164 s; auth/relay cached).
Add-in lint and all 540 unit tests pass. These actual process results do not
close final integrated 9.1 while planned IPC/UI/repair work remains.

## First-install CLI/Swift IPC and intermittent Go failures — 2026-10-05

The first-install native Go workflow is now connected to the CLI child and
Swift wizard with two distinct owner decisions. Generic effects consent keeps
the bounded input pipe open; only after private preparation does the child
emit exact public SSL metadata and request separately correlated SSL consent.
The original deadline and endpoint lease are retained. The wizard requires
explicit acknowledgement of the no-concurrent-trust-edits limitation, never
collects an OS password, and reports configuration waiting for activation,
not an Excel or selected-client connection. Known partial receipts remain
truthful on refusal or failure. Retry, repair/uninstall integration and detailed
client-profile UI remain incomplete; progress stays **35/48**.

Collected evidence for this source:

- First-boundary/wire selection — PASS, 6.091 s. First CLI subprocess
  selection — PASS, 1.650 s after correcting a test-only keyring filename.
- Initial focused race selection, three repeats — setup PASS, 59.566 s;
  CLI PASS, 70.944 s. This preceded final response guards and writer tests.
- Final production first/apply/pair/SSL contract selection — setup PASS,
  28.009 s; CLI PASS, 12.695 s.
- Swift wire, owned-child bridge and presentation fixtures — PASS. Both
  complete arm64 and x86_64 launchers compile for the macOS 13 target;
  Intel runtime and live setup acceptance were not exercised.
- Full default and production vets, strict OpenSpec, whitespace checks,
  three-target embedded-assets crossbuild and Add-in lint — PASS.
  Add-in tests — 540/540 PASS after rerunning with loopback-listener access.
  The initial sandbox run failed with a permission error and is not counted
  as passing evidence.
- Full default Go suite — FAIL: the manifest interrupted-stage test's
  `manifest-prepared` fixture returned `ErrServiceOutcome` before its
  intended fault injection; setup duration 506.982 s.
- Full production Go suite — FAIL: the first-client local-native-trust
  fixture returned `ErrServiceOutcome` at service startup; setup duration
  486.362 s. Other package passes do not make either full suite green.
- Default diagnostic rerun of both failed scenarios, count 20 — PASS,
  206.912 s. Production native-trust/client rerun, count 50 — FAIL,
  83.535 s, now inside the client phase with `ErrClientFileOutcome`.

The failure cause is not established. Public phase errors intentionally
redact lower-level details, so these results do not prove a timeout, a lock
conflict, a fixture defect or a production defect. No guard was weakened,
automatic retry added, or failing scenario skipped. Additional test-only
stage/receipt diagnostics need separate approval under the project's rule
for newly found bugs before selecting a fix. Historical full-suite passes
above apply only to their earlier source checkpoints.

All new external boundaries used injected trust/launchd fixtures, private
temporary profiles and loopback TLS. No real Keychain, Excel, WEF, client
settings or LaunchAgent changed; no staging, commit or signing/publication
occurred. See [first-install IPC coverage](mac-setup-first-ipc-coverage.md).

## Approved diagnostic and removal backend follow-up — 2026-10-05

The owner approved bounded test-only diagnostics and the 7.5 backend needed for
7.1–7.2. Diagnostic-only production selection passes (14.180 s), the production
native-trust/client case passes 100 repeats (210.786 s), the default manifest
fault case passes 20 repeats (217.466 s), and full production setup passes
(318.409 s) at that intermediate source checkpoint. The older failures remain
unexplained, not fixed by a passing repetition. Diagnostics do not retry calls,
change timeouts or expose private payloads.

The SSL owner phase now has a durable exact removal intent/commit receipt, fixed
native `remove_ssl` action and separate original-deadline consent. It removes
only the SSL trust record, retaining certificates, keys and unrelated records.
Fresh metadata-only approval can finish ownership publication after eight
injected failure checkpoints, including a lost commit acknowledgement, without
replaying native removal. Recovery accepts only receipts bound to protected
runtime history and the latest install-trust effect. Native uncertainty is not
converted into a commit from a later observation of absence.

The bootstrap backend has a terminal durable closure transition that cancels
pending invitations and revokes all scoped credentials without discarding
session/history or rotating owner/recovery keys. It has no new public HTTP
action or reopened-registry fallback. Full ordered CLI/uninstall integration
and explicit recovery erasure still remain open.

Collected checks:

- Ownership/strict-receipt selection — PASS, 10.520 s; explicit metadata
  continuation selection — PASS, 10.970 s.
- SSL removal/ownership/review race selection, three repeats — PASS, 154.144 s.
- Final close/removal/ownership race selection, three repeats — PASS, 179.265 s.
- Swift install and removal fixtures — PASS; all native calls are injected.
- Extended production setup/CLI/host/auth/relay suite — **FAIL**, setup
  487.187 s. The new local-helper SSL metadata fixture failed with
  `ErrStateDurability`. CLI, host, auth and relay passed (18.354 / 25.891 /
  0.895 / 4.768 s). This is not a green broad-suite result.
- Further bounded checkpoint/receipt diagnostics were added to the failing
  fixture; its cause is not yet established. No guard was weakened or scenario
  excluded.

Initial new fixture failures (missing helper parent; treating a valid ordinary
single revoke as an invalid OPEN-ledger transition) were corrected in tests,
not by changing existing production preservation rules. Overall progress stays
**35/48**: none of 7.1, 7.2 or 7.5 is yet fully implemented or marked complete.
No real Keychain, workbook, WEF, client profile, LaunchAgent, signing/publication,
staging or commit was changed. See [SSL coverage](mac-setup-trust-removal-coverage.md).

### Subsequent collected checks at the same approved block

- Full default setup — PASS, 377.284 s; this run predates the final closed-ledger
  initialization guard and closure subprocess crash cases.
- Full production setup after those changes — PASS, 385.524 s.
- Production native-helper/removal diagnostic selection, count 200 — PASS,
  166.207 s. The preceding count-100 run FAILED (61.782 s) during the removal
  phase, before any native removal request; its trace contained only read-only
  native observations. No failure cause is inferred from those flags.
- Diagnostic coverage now includes removal/ownership checkpoints, private
  publication/callback error classes and a clock-rewind flag. It forwards each
  call once, returns the same outcome and never logs payloads or raw errors.
- Closure crash/redaction race selection, three repeats — PASS, 5.013 s. Five
  real temporary-store writer crashes preserve protected keys and never turn an
  uncertain closure into implicit replay/reopened enrollment.
- Both complete Swift trust helpers compile for macOS 13 arm64/x86_64. SDK
  deprecation warnings remain visible; native Keychain behavior is not tested.
- Three-target embedded-assets crossbuild — PASS after the new source; includes
  protocol check, Add-in typecheck/default production build and asset tests.

These later passes do not erase the earlier intermittent failures or prove a
fix. At that earlier checkpoint exact service/manifest removal had a pending
journalled quarantine design decision; no file-removal implementation or real
host effect was inferred from it. Progress remained **35/48**, with 7.1/7.2/7.5
open. The later approved implementation is recorded below.

Further collected results:

- Full default `go test -count=1 ./...` — PASS, setup 425.102 s; all other project
  packages PASS. The subsequent diagnostic-only self-check has separate evidence
  below; no production source changed after this full run compiled.
- Diagnostic forwarding/redaction self-check — PASS, 100 production race repeats
  (2.382 s). It verifies exact input/result/error identity, one underlying call,
  forwarding of the same prepared proof and preservation of nil-callback refusal.
  The new wrapper was corrected to pass nil through, not change the native guard.
- Affected default and production vets — PASS; packaging/signing mock tests —
  PASS, 11/11, no signing or Apple submission. Strict OpenSpec and whitespace PASS.
- Affected production race — **FAIL**, setup 601.322 s at its default 10-minute
  global test-package timeout. The stack shows
  `TestTrustJournalSharedCapacityStopsBeforeNativeMutation` had just started;
  this alone does not establish a stuck operation or a harmless timeout.
  Auth/CLI/host/relay/sessions PASS (6.683 / 37.678 / 30.825 / 6.181 / 24.066 s).
- Entire setup production race suite is being rerun without exclusions, with
  `-timeout=25m` as a test-harness budget only. No production timeout/retry changes.

Collected rerun: complete production setup race **PASS**, 621.891 s, without
skipped/excluded tests, including the latest diagnostic self-check. The other
five affected production race packages passed in the preceding invocation.
The combined affected race coverage is therefore green at this checkpoint;
the prior package-global timeout and intermittent fixture failures remain in
the history and are not silently reclassified as fixed.

## Approved file-quarantine software foundation — 2026-10-05

The owner's subsequent «продолжи» approved the proposed isolated native boundary.
The OpenSpec coherence review required no change to planning artifacts or task
completion criteria. Internal source-derived service/manifest removal now uses
durable typed intent → exact prepared private-directory proof → exclusive native
rename → exact commit receipts. Uncertain/racing data is retained for manual
review with no deletion, overwrite, restoration or automatic replay. A separate
metadata-only private-pair foundation forgets only an exactly proven quarantined
resource; pending/lost metadata publications retain their original before pair.
Neither foundation is a standalone public uninstall action.

Collected evidence, in execution order:

- Focused default native/model/guard selection — PASS, 12.188 s.
- Production quarantine race selection, three repeats — PASS, 56.304 s,
  including six child-process interruptions of temporary fixture writers.
- Metadata-only success/refusal/nine private-pair failure checkpoints — PASS,
  8.835 s; subsequent expanded quarantine race selection, three repeats — PASS,
  85.361 s.
- Restored historical commit and same-source manifest writer refusal selection,
  ten repeats — PASS, 6.155 s.
- Real fixture client/service/manifest writers retain quarantine history —
  PASS, 2.228 s. The manifest case is an explicit isolated reinstall after
  ownership completion, not an automatically resumed removal.
- Final `go test -race -tags production ./internal/setup -run
  '^TestOwnedFileQuarantine' -count=3 -timeout=5m` — PASS, 121.353 s, after
  adding five consent/native/journal-change checks at private-pair preparation.
- Final default complete quarantine selection plus decoder seeds — PASS,
  23.474 s.
- `FuzzOwnedFileQuarantineJournalDecode`, five-second bounded smoke — PASS,
  8.157 s, only eight executions. No extensive fuzz coverage is claimed.
- Explicit non-loopback production legacy file-effect/client/service/manifest
  selection — PASS, 17.751 s.
- Affected default and production vets; latest production binary builds for
  darwin/arm64, darwin/amd64, windows/amd64 and linux/amd64; strict OpenSpec;
  gofmt and whitespace checks — PASS. Linux only checks compilation of its
  exclusive-rename primitive, not support for the Mac setup workflow.

Current full-suite limitations are separate from old intermittent failures:
the broader ordinary-sandbox selection could not bind its TLS socket (FAIL,
13.645 s). A later expanded SSL-related selection cannot pass required loopback
endpoint prechecks (FAIL, 67.949 s). Two escalation requests — an initial journal
selection and the full production Go command — were not executed because the
automatic approval reviewer reported model capacity. This was not an unsafe
action determination; no approval check was bypassed. Pure file tests/vets/
builds ran with repo-local caches in the ordinary sandbox. No current-source
full Go/race-suite pass or live Mac acceptance is claimed.

At that foundation checkpoint the next owner-session file workflow was awaiting
separate approval. The owner's subsequent «продолжай» approved it; see below.
Full CLI/repair/private-pair recovery,
ordered uninstall, separately confirmed recovery erasure and actual acceptance
remain open. No real Keychain/WEF/LaunchAgent/client configuration, workbook,
staging or commit was changed. Overall **35/48**; 7.1/7.2/7.5 remain unchecked.

## Owned-file owner-session checkpoint — 2026-10-05

Owner approved the exact next software phase. A bounded metadata preview/native
one-shot session now encloses quarantine and per-resource ownership completion,
with the original 15-minute lifetime, no JSON path authority, before-effect
allocation/capacity checks and honest partial results. Exact committed closed
bootstrap ledger/publication proofs and a fresh unloaded derived job are checked
at native and private metadata boundaries. No real host changes are authorised.

Collected checks, in order:

- Initial new default fixture selection FAIL (16.499 s): four tests named a
  nonexistent metadata checkpoint. Corrected the test name to the actual
  `pair:runtime.json:after`; no production guard changed for that failure.
- First owner-session production race selection PASS (26.362 s).
- Expanded two-file/entropy default selection PASS (22.269 s).
- Combined native quarantine + owner-session production race, three repeats,
  PASS (300.543 s), before the all-resources private-pair capacity guard.
- Capacity-inclusive complete owner-session default PASS (48.344 s), and
  production race three repeats PASS (182.364 s).
- Additional foreign-path and unrelated-client preservation default three
  repeats PASS (6.808 s).
- Affected default/production vets and strict OpenSpec PASS.
- Full production Go PASS (setup 524.652 s) at the pre-capacity source
  checkpoint. The proper escalation reviewer is available again and authorised
  isolated loopback sockets; earlier capacity/sandbox failures were not bypassed.

Final-source checks also completed:

- Full production setup rerun PASS (395.376 s), after the capacity guard and
  both additional preservation tests. The remaining packages' preceding full
  production pass applies to unchanged source.
- Final foreign-path/unrelated-client production race selection, three repeats,
  PASS (8.709 s).
- Latest darwin/arm64, darwin/amd64, windows/amd64 and linux/amd64 production
  builds; affected vets; formatting/whitespace checks — PASS. Linux is only a
  compilation check, not Mac setup support or native execution evidence.

None of these passes establishes the cause/fix of older intermittent
metadata/service/client fixture failures, or actual Mac acceptance.

The next fresh-approved private-pair metadata continuation was requested under
AGENTS.md and subsequently approved by «поехали»; see the checkpoint below.
Full ordered uninstall/CLI/repair,
unknown-native classification and separately confirmed recovery erasure remain
open. No real Keychain/WEF/LaunchAgent/client configuration, workbook, staging,
commit or reset credit changed; overall **35/48**, no new checkbox closed.

## Recorded owned-file metadata recovery checkpoint — 2026-10-05

Owner approved this exact isolated software block. A fresh native one-shot
session now completes only an already recorded exact quarantine-ownership pair;
an already committed pair receives read-only confirmation. Seven real child
process exits test pending/committed metadata publication; an eighth native-move
interruption must remain unknown and cannot fabricate a commit. No external
file move is replayed. Protected before-history journal proofs and prepared
private-record native inode capture avoid broad pending runtime/auth access or
adopting a same-byte record replacement. Fresh closed-bootstrap, unloaded-job,
retained-file, journal and original metadata-consent checks span publication.

Collected checks, in order:

- Existing owner-file default selection PASS (28.320 s).
- New basic recovery default PASS (22.533 s), then PASS (21.941 s) after exact
  prepared-record proof capture.
- Expanded recovery guards default PASS (52.746 s), before child-process cases.
- Initial child-process selection FAIL (3.435 s): synthetic consent time preceded
  fixture bootstrap closure. Corrected only the test clock to follow closure
  and installation; production clock/approval guards remain unchanged.
- Corrected eight fresh-process cases PASS (9.464 s).
- Final complete recovery default selection PASS (150.122 s), including 48
  midflight fault cases, slow discovery/entropy, copied approvals, JSON redaction,
  unrelated client/key preservation and a second read-only confirmation.
- Affected default/production vets; production builds for darwin/arm64,
  darwin/amd64, windows/amd64, linux/amd64; strict OpenSpec and tracked whitespace
  checks PASS. Linux is compilation evidence only.
- Corrected production recovery race selection, three repeats, FAIL at the
  8-minute package timeout (480.640 s). The stack was in fixture fsync. This
  snapshot does not establish deadlock or justify calling the timeout harmless.
- A stale combined production race binary compiled before the test-clock fix
  reported that defect on all three repetitions and hit its 12-minute timeout
  (724.919 s). The stale full production invocation also reported those fixture
  failures and was deliberately interrupted (setup 805.541 s); unchanged other
  packages passed in that invocation. Neither is a current-source suite pass.

Final-source full production setup PASS (756.699 s). Final sequential production
recovery race PASS (309.396 s), all recovery tests and three repeats, with a
25-minute harness budget only. No production timeout, retry or guard was
weakened. Final tracked/untracked whitespace and formatting PASS; no test/build
process remains from this block. The committed-quarantine/no-pair
case was requested as a separate next block and is not implemented pending the
owner's answer. Unknown-native reconciliation, SSL fresh-process factory, full
ordered CLI uninstall/repair, recovery erasure and actual acceptance remain open.
No real Keychain, LaunchAgent, WEF, client config, book, staging, commit or reset
credit changed. Overall **35/48**, no task checkbox closed.
