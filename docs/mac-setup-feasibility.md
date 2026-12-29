# Mac setup feasibility evidence

Change: `simplify-mac-user-setup`. This report is distinct from MVP, chart,
Windows, legal, and public-distribution acceptance.

Current checkpoint (2026-10-02): gates **1.2 and 1.4 pass**, including their
scoped cleanup. The entries below are chronological and retain earlier failed
or blocked attempts. Production certificate generation/renewal and native trust
adapter tasks 3.1–3.3 are not implemented by this diagnostic result.

## 2026-09-30 — diagnostic preparation

Environment: macOS 26.5.2 (25F84), Excel 16.113.2, local Go 1.26.6,
Node 26.8.1. Version reads do not imply live acceptance.

Task 1.1 is implemented. The isolated Add-in setup probe has 11 passing tests,
including two simulated panes sharing storage, URL cleanup before storage,
blocked cleanup/storage, silent write failure, preservation of unexpected
values, narrow cleanup, and exclusion from the default production bundle.
Targeted Biome, typecheck, default build, and explicit diagnostic build pass.
No real invitation or credential is used.

Task 1.3 is prepared. Certificate fixture tests pass, including `go test -race
./tests/setup/...`. The Swift Security.framework probe compiles. A fresh private
diagnostic bundle was generated without any Keychain/trust changes:

- Root CN: `Excel MCP Setup Probe 297d2615f8c81846de0a76f294bca10b`.
- Root SHA-256: `d56cd027e5e09bebc3d14500f4caa20ebf70f525b6416e0ac26bb48d2ea50e47`.
- Validity: 2026-09-30 18:07:50 UTC through 2026-10-30 18:07:50 UTC.
- Local private fixture directory: `.cache/setup-cert-probe-2026-09-30` (ignored).

Read-only `explicit-anchor` evaluation on macOS passes all seven expectations:

| Case | Accepted | Numeric error when rejected |
| --- | --- | --- |
| Loopback serverAuth leaf | Yes | — |
| Replacement loopback leaf | Yes | — |
| External IP 203.0.113.10 | No | -67689 |
| External DNS outside.invalid | No | -67689 |
| clientAuth-only leaf | No | -67609 |
| Leaf via forbidden subordinate CA | No | -67611 |
| Code-signing purpose | No | -67609 |

The sandboxed first run returned -26276 for every case, including valid
loopback leaves. The same read-only executable with access to system trustd
returned the results above. The sandbox result is not a constraints failure.
Explicit anchors are confined to the evaluated trust objects: system SSL-only
trust and Excel WebView acceptance **remain unverified (task 1.4 open)**. The
new diagnostic root has not been imported or trusted.

## Task 1.2 — 2026-09-30 preparation and restart pause

The user approved a separate `excel-live-mcp-setup-probe.xml`, a test relay on
127.0.0.1:33017 using the previously approved month-long certificate, and two
new unsaved disposable books. The original `excel-live-mcp-g1.xml` is untouched:
SHA-256 `8ebff58b48fc4e5e0bde36b1b25e6d893823f53f24a5718c303183c53ce03693`.

The separate mode-0600 manifest has ID
`5b5c0f7b-e17a-4f4b-96a3-3b6799e73252`, display name `Excel MCP Setup Probe`,
and marker A in SourceLocation. A new blank `Книга9` was created. No existing
workbook was changed or closed.

Excel's Home → Add-ins developer list did not show the new tile. Opening
More Add-ins → My Add-ins → Refresh and returning to the developer list still
showed only existing tiles. This is **not evidence that fragment/storage fails**:
the diagnostic pane has not loaded. Microsoft documents a full host restart
after copying a WEF manifest in the [Mac sideloading
instructions](https://learn.microsoft.com/en-us/office/dev/add-ins/testing/sideload-an-office-add-in-on-mac).
The user was asked to save their own books and restart Excel; the test does not
force that restart or clear Office caches. After explicit permission to restart,
an ordinary Command-Q was attempted. Excel presented a save-changes dialog for
`Книга8`. Neither Save nor Don't Save was selected; quitting is paused at that
dialog until the user decides how to preserve or discard its changes.

At the end of this preparation, task 1.2 remained open and the temporary
manifest/relay were pending restart. The previously approved certificate was
retained; no new SSL trust was added.

## 2026-10-01 — live fragment delivery, cleanup blocked

After the user closed all books, Excel was restarted normally. The installed
version is now **16.113.3** (macOS remains 26.5.2 / 25F84). The earlier 16.113.2
version applies only to the 2026-09-30 preparation, not this live pane result.

The separate `Excel MCP Setup Probe` tile appeared in Home → Add-ins after
restart. It was activated in a new blank `Книга1`, not a user workbook. The
native accessibility tree of its real Excel WebView showed the expected
SourceLocation fragment and this report:

```json
{
  "probe": "excel-live-mcp-setup-probe-v1",
  "fragment": "marker_a",
  "history": "blocked",
  "storage": "unavailable",
  "previous_marker": "missing",
  "readback": "missing",
  "excel_runtime_available": false
}
```

Fragment delivery is observed. URL cleanup is not successful. The probe gates
its storage test on successful cleanup, so `storage=unavailable` here **does not
establish unavailable profile storage**. Likewise, the early runtime snapshot
does not establish an Office.js initialization failure.

The current HTML loads Office.js before the probe without preserving native
history methods. Microsoft documents that Office.js sets `replaceState` and
`pushState` to null and recommends caching/restoring them around the library
load in [Office.js-specific web API
behavior](https://learn.microsoft.com/en-us/office/dev/add-ins/develop/referencing-the-javascript-api-for-office-library-from-its-cdn#officejs-specific-web-api-behavior).
This is a documented explanation consistent with the observed failure, not a
runtime inspection of the exact thrown exception (which the probe deliberately
redacts). Approval was requested for this bounded loading-order workaround,
regression coverage, and a repeated live check. No logic fix was applied yet.

Cleanup was observed and completed:

- The probe's narrow cleanup button reported `test_marker_cleanup: cleared`;
  this is removal/read-back evidence for its test key, not persistence evidence.
- The pane and only the new blank `Книга1` were closed without saving.
- The test relay was stopped; port 33017 has no listener.
- The exact created manifest was byte-compared to its source and removed from
  WEF by moving it to the recoverable ignored backup
  `.cache/excel-live-mcp-setup-probe-retired-2026-10-01.xml` (mode 0600).
- Default production Add-in build/typecheck succeeded and emitted no diagnostic
  probe chunk. The original manifest hash is still
  `8ebff58b48fc4e5e0bde36b1b25e6d893823f53f24a5718c303183c53ce03693`.
- Existing approved certificate/trust entries were retained; no new trust was
  added. No Office cache/container cleanup was performed.

Task **1.2 stays open**: successful URL cleanup, storage persistence/shared
reuse, pane reopen, and owned-manifest refresh still require the repeated
two-book live check. Dependent bootstrap/GUI work has not started on an assumed
passing gate; task 1.4 also remains unverified.

## 2026-10-01 — approved history workaround and successful repeat

After explicit approval, `taskpane.html` caches native history methods before
the synchronous Office.js script and restores them immediately afterwards,
then deletes the temporary cache. The CDN is unchanged. Four regression tests
verify native function identity/receiver, failed library load, unavailable APIs,
and synchronous order in both emitted builds. All 20 history/setup/scaffold
tests pass, as do typecheck, targeted Biome and both builds.

In Excel 16.113.3 on macOS 26.5.2 (25F84), two new blank books (`Книга1` and
`Книга2`) were open simultaneously; no existing book was accessed. The first
activation was in `Книга2`, followed by pane close/reopen and activation in
`Книга1`. Fixed reports from the native Excel WebView:

| Observation | Fragment | History | Storage | Previous / read-back |
| --- | --- | --- | --- | --- |
| First activation, Книга2 | marker_a | cleared | written | missing / marker_a |
| Pane close/reopen, Книга2 | marker_a | cleared | reused | marker_a / marker_a |
| Separate simultaneous book, Книга1 | marker_a | cleared | reused | marker_a / marker_a |
| Owned manifest update and My Add-ins refresh | marker_a | cleared | reused | marker_a / marker_a |
| Full normal Excel restart, fresh blank book | marker_b | cleared | reused | marker_a / marker_a |

All reports show `excel_runtime_available=true` (an availability snapshot, not
an Excel.run result). The WebView URL retains `_host_Info` and has no fragment
after cleanup. Only the own diagnostic manifest changed: version 0.1.0.0 →
0.1.0.1, fragment A → B, stable Add-in ID. My Add-ins refresh alone did not
reload this developer manifest; the supported full restart did. Both
pre-restart blank books were closed without saving. No Office cache was
cleared. The additional post-restart blank book serves only to observe refreshed
SourceLocation and retained profile data.

Functional evidence for 1.2 is successful, including persistence across host
restart. Cleanup:

- Narrow marker cleanup reported `test_marker_cleanup: cleared`.
- Test relay stopped; port 33017 has no listener.
- Byte-compared marker-B manifest moved out of WEF to recoverable
  `.cache/excel-live-mcp-setup-probe-retired-b-2026-10-01.xml`.
- Default production build restored, without a diagnostic chunk.
- Original manifest SHA-256 remains
  `8ebff58b48fc4e5e0bde36b1b25e6d893823f53f24a5718c303183c53ce03693`.
- Previously approved month-long certificates/trust remain unchanged.
- Final close of post-restart blank `Книга1` reached its save dialog, but the
  Mac locked before the last Don't Save action could be verified. **1.2 stays
  unchecked solely pending cleanup verification**; the UI action is unverified.

Task 1.4 still needs separate exact-certificate trust approval. No new trust
change is made under the overnight continue-without-questions instruction.

### Read-only cleanup recheck — 2026-10-01

The native app inspection could not proceed because the Mac is locked and
automatic unlock was unavailable. No book was opened, closed, saved or discarded.
Absence of UI access does not verify the outstanding final Don't Save action;
task 1.2 remains open pending observed cleanup. Functional probe evidence above
is unchanged. The default production Add-in build was rerun successfully with
486 tests, lint and typecheck, and no diagnostic chunk in the output.

### Cleanup observed after unlock — 2026-10-01

Read-only native inspection is now available. Excel has no pending save dialog,
and its Window menu lists only a non-test workbook: the disposable post-restart
blank book is no longer open. No workbook close/save/discard/reopen action was
performed during this recheck. This establishes current cleanup, not observation
of the historical last Don't Save click. The user's non-test workbook is left
unchanged.

The exact diagnostic manifest is absent from WEF; its recoverable mode-0600
marker-B copy is still in the recorded ignored cache path. Original manifest
SHA-256 is still 8ebff58b48fc4e5e0bde36b1b25e6d893823f53f24a5718c303183c53ce03693.
No listener is observed on diagnostic port 33017. Combined with the previously
observed marker cleanup/default-build restoration and successful two-book
functional results, task **1.2 is complete**. Bootstrap software work may now
proceed. This does not establish gate 1.4 or installer/public-release acceptance.

## 2026-10-01 — exact user-domain SSL trust approved and evaluated

The user separately approved only SSL trust for `127.0.0.1` for diagnostic CA
`Excel MCP Setup Probe 297d2615f8c81846de0a76f294bca10b`, SHA-256
`d56cd027e5e09bebc3d14500f4caa20ebf70f525b6416e0ac26bb48d2ea50e47`,
retained until its expiry at 2026-10-30 18:07:50 UTC. The certificate fingerprint
and validity were rechecked before the effect. Before trust installation, the
system-policy evaluator rejected both valid loopback leaves with -67843.

The effect used the macOS `security add-trusted-cert` interface with explicit
`-r trustRoot -p ssl -s 127.0.0.1`, the user's login Keychain and no `-d` flag.
No password was read, supplied or logged by the agent. The installed certificate
has the exact approved SHA-256. The exported user-domain record contains one
`sslServer` policy with policy string `127.0.0.1`; no basic/code-signing policy,
allowed-error override or broad trust setting was added. A protected before/after
snapshot comparison proves the target record was absent before, present after,
and all other user-domain trust records are unchanged. The private snapshots
remain in ignored mode-0700 `.cache/setup-trust-1-4-bwpXo7`, files mode 0600;
their unrelated record contents are not reproduced here.

System Security.framework evaluation uses no explicit anchor and no network
fetching. All eight expectations pass:

| Case | Accepted | Numeric error when rejected |
| --- | --- | --- |
| Loopback serverAuth leaf | Yes | — |
| Replacement loopback leaf | Yes | — |
| External IP 203.0.113.10 | No | -67689 |
| External DNS outside.invalid | No | -67689 |
| clientAuth-only leaf | No | -67609 |
| Leaf via forbidden subordinate CA | No | -67611 |
| Code-signing purpose | No | -67843 |
| Basic X.509 purpose | No | -67843 |

This is effective narrow system trust evidence, **not Excel WebView evidence**.
Task **1.4 remains open** pending original/replacement-leaf HTTPS in an actual
Excel taskpane and cleanup of its separately approved test resources. Permission
was requested for a distinct `excel-live-mcp-trust-probe.xml`, test relay on
127.0.0.1:33017 and one new unsaved blank book; the user's currently open book
is outside this test. The diagnostic CA/trust is retained as agreed, not removed
after this evaluation. No dependent production trust implementation is started
on an assumed passing gate.

### Approved WebView test — developer-list refresh requires host restart

The user approved the distinct `excel-live-mcp-trust-probe.xml`, test relay on
127.0.0.1:33017 and one new unsaved blank book, explicitly stopping before any
required Excel restart. A new private fixture directory
`.cache/trust-live-1-4-3XRmEt` contains the separate diagnostic assets/binary/state;
the production asset directory was not replaced. The existing isolated setup
probe is reused, with no workbook API calls, transport or real secrets. Its
15 targeted history/setup tests, diagnostic typecheck/build and native Go build
pass. The fixture keyring was explicitly initialized after an initial relay
start correctly reported a missing keyring; no existing auth/recovery state was
copied or regenerated.

The new mode-0600 WEF manifest has ID
`399aafdb-55dd-49ee-96d0-d025bbb29d13`, display name `Excel MCP Trust Probe`, and
marker A at the exact approved loopback origin. Before copying, both an existing
target and a symlink target were checked absent; read-back matches the source.
The original `excel-live-mcp-g1.xml` remains unchanged with the recorded SHA-256.
The isolated relay started with the original leaf; actual listener inspection
and HTTPS leaf read-back confirm SHA-256
`2ec96937b9869362060204dcf9319cc660ce3fba1f48a13229ee4242b8cbcab2`.
HTTP `taskpane.html` returns 200 and `Cache-Control: no-store`. These checks are
not Excel trust evidence. The prepared replacement leaf has SHA-256
`50c52d88cadef79ea0b3f02a6dac5e2bb6eee910487530884f9d705d6c41b619`
and has not yet been served to Excel in this test.

Native UI created exactly one new blank book, `Книга2`. Home → Add-ins showed
the previously cached developer tiles, not the new `Excel MCP Trust Probe`.
One supported My Add-ins → Refresh completed, but the Home list still lacked
the new tile. No other tile was opened as a substitute. This is a manifest
reload limitation, **not evidence of a CA/WebView HTTPS failure**. No taskpane
was launched, hence no diagnostic profile marker was written.

As agreed, the agent did not quit/restart Excel or close/save/discard the user's
non-test book. The new `Книга2` was closed normally without a save dialog; the
non-test window became visible again. The exact test relay was stopped via its
owned terminal session, exited successfully, and port 33017 has no listener.
Production assets still have no diagnostic chunk. The new owned test manifest
is **intentionally retained in WEF pending the user's save/close/restart step**;
otherwise another installation/restart would be required. It will be removed
recoverably after the resumed test. Approved CA/trust/private certificate
fixtures are retained, with no additional trust change. **1.4 remains open**,
progress 17/48. User save-before-restart and explicit resumption are required.

### Resumed after user restart — activation handoff, 2026-10-01

The user reported that Excel was restarted. Native inspection initially showed
the start screen with no workbook active; exactly one new unsaved blank book,
`Книга1`, was created for the approved test. Home → Add-ins now includes the
exact `Excel MCP Trust Probe` developer tile, so the earlier manifest-list
reload blocker is resolved. The test manifest still byte-matches the prepared
source. The original manifest retains its recorded SHA-256, and production
assets contain no diagnostic/integration probe chunk.

The own isolated relay was resumed with the original diagnostic leaf and the
same private fixture state. Actual peer read-back again shows SHA-256
`2ec96937b9869362060204dcf9319cc660ce3fba1f48a13229ee4242b8cbcab2`.
Read-only system trust evaluation again passes all eight positive/negative
expectations, with `trustStoreChanged=false`. No trust setting, certificate,
owner/recovery key, client configuration or existing manifest was changed.

Automated native clicks did not launch the visible test tile. Accessibility
marks all gallery tiles disabled, including the unrelated installed tile; this
alone cannot distinguish an automation limitation from an Excel UI restriction.
The supported Other Add-ins → My Add-ins dialog and Insert ribbon/menu did not
provide an alternate developer-tile activation. No unrelated tile was opened.
There is **no taskpane/WebView report and no certificate rejection observed**;
do not interpret this as an HTTPS trust failure or a passing gate. The replacement
leaf has not yet been served to Excel in this test. No workbook API or cell edit
was executed (only selection/focus changed in the disposable blank book).

Manual activation of the exact visible `Excel MCP Trust Probe` tile is the next
handoff. The sole blank `Книга1`, owned test manifest and isolated relay on
127.0.0.1:33017 are temporarily left available for that action; the relay belongs
to terminal session 6717. After original/replacement-leaf observations, remove
only the diagnostic profile marker, close this unsaved test book, stop this own
relay and retire the byte-compared test manifest recoverably. Approved CA/trust
is retained until the agreed expiry. **1.4 remains unchecked, progress 17/48**;
dependent production trust logic is not started on an assumed result.

### Continued activation attempt — native-control timeout, 2026-10-02

On the user's request to continue, the last readable native state still showed
only the disposable blank `Книга1`, with no taskpane. Rebinding Excel and fresh
accessibility inspection did not restore reliable activation; the proposed
gallery-search route could not be reached, so no search text was entered. A
visual observation showed the Excel window inactive. Attempting to select the
native Dock surface for ordinary focus management returned Computer Use error
`-10005: timeoutReached`. That action has no verified result. No alternate
automation technology, security bypass, cache clearing or host restart was used.

This is a native-control blocker, not an observed Excel WebView certificate
rejection. No original/replacement-leaf taskpane report is available. The own
relay in terminal session 6717 was subsequently stopped with Ctrl+C and exited
with code 0; listener inspection confirms no process on port 33017. The exact
test manifest still byte-matches its source and is retained for resumption,
avoiding a new manifest-install/restart cycle. The original manifest SHA-256
is unchanged. The disposable book's current close/discard and profile-marker
cleanup cannot be verified while native control is unavailable. Approved CA/
trust and private fixtures are retained until the agreed expiry.

Task **1.4 remains unchecked, 17/48**. Resumption requires functioning native
control or user activation of the exact test tile while the isolated relay is
running. The final quota query was unavailable; the last successful query was
87% five-hour and 27% weekly remaining. No additional implementation is started
without current quota evidence and the required scoped logic approval.

### Completed WebView trust and replacement-leaf gate — 2026-10-02

Environment read-back: Excel **16.113.3**, macOS **26.5.2 (25F84)**. The user
reported that Excel was ready and subsequently requested continued work. A
fresh accessibility read restored the native action context. An ordinary click
in the free title-bar area made the test window visibly active. The gallery's
mouse/AX tile click still did not activate it. The supported keyboard route did:
Home → Add-ins → search for the exact `Excel MCP Trust Probe` → Tab to the
developer section, Tab to the exact tile → Return. Its accessibility `disabled`
label therefore did not establish that the diagnostic Add-in was unavailable.
No unrelated Add-in was activated or installed.

Only the already-created disposable blank `Книга1` was used. The exact manifest
byte-matched its source before the test. The original `excel-live-mcp-g1.xml`
SHA-256 remains
`8ebff58b48fc4e5e0bde36b1b25e6d893823f53f24a5718c303183c53ce03693`.
The isolated relay was started with the original leaf; actual TLS peer read-back
confirmed SHA-256
`2ec96937b9869362060204dcf9319cc660ce3fba1f48a13229ee4242b8cbcab2`.
The real Excel taskpane loaded the diagnostic HTML and reported:

```json
{
  "probe": "excel-live-mcp-setup-probe-v1",
  "fragment": "marker_a",
  "history": "cleared",
  "storage": "written",
  "previous_marker": "missing",
  "readback": "marker_a",
  "excel_runtime_available": false
}
```

The early runtime snapshot is recorded as observed, not interpreted as an
Office.js failure. This probe calls no workbook API and establishes taskpane
HTTPS loading, not authenticated enrollment or workbook readiness.

The pane was closed, the own original-leaf relay stopped (exit 0), and port
33017 was verified free. The same isolated binary/assets/state were restarted
with the already-prepared replacement leaf. Actual TLS peer read-back confirmed
SHA-256
`50c52d88cadef79ea0b3f02a6dac5e2bb6eee910487530884f9d705d6c41b619`.
Reopening the exact pane in the same book produced a new report with
`fragment=marker_a`, `history=cleared`, `storage=reused`,
`previous_marker=marker_a`, `readback=marker_a` and
`excel_runtime_available=true`. No new trust/authorisation prompt, security
warning bypass, certificate import or trust-setting change was needed.

Read-only Security.framework **system** evaluation (no explicit anchors or
network fetching) again passed all **8/8** expectations: original and replacement
loopback SSL accepted; external IP, external DNS, clientAuth-only leaf, forbidden
subordinate CA, code-signing and basic-X509 purposes rejected. The report has
`trustStoreChanged=false`. These negative cases are system-policy evidence,
not negative requests sent from Excel to external destinations.

Cleanup is observed and complete:

- The pane's narrow button reported `test_marker_cleanup: cleared`, removing
  and checking only `excel-live-mcp:setup-probe:v1`.
- The pane was closed. Closing the sole test `Книга1` displayed its exact save
  dialog; **Don't Save** was selected and Excel returned to its start screen.
  No user workbook was opened, edited, saved, closed or discarded.
- Both own relay sessions (88478 and 44635) exited with code 0. Port 33017 has
  no listener after the test.
- After byte/symlink/collision checks, only the exact test manifest was moved
  out of WEF to the recoverable private backup
  `.cache/trust-live-1-4-3XRmEt/excel-live-mcp-trust-probe-retired.xml` (0600).
  Its absence in WEF and unchanged backup bytes were verified.
- The original manifest is unchanged. Default production assets contain no
  setup or Office.js integration-probe chunk.
- The exact approved diagnostic CA/SSL-only user trust and private fixtures
  are **retained** until the agreed 2026-10-30 18:07:50 UTC expiry. No broad-trust
  fallback or removal of another certificate was performed.

Task **1.4 is checked; progress 18/48**. This diagnostic feasibility result does
not implement production renewal/trust, close clean-user/real-client acceptance,
or supply signing/notarisation evidence.
