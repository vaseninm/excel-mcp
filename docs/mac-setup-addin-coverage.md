# Managed Add-in coverage — 2026-10-04

Task 5.5 is now complete after the user's separate approval for test-only
changes. The earlier read-only Luna audit (2026-10-03) identified the focused
settings/logging gaps; that audit alone did not authorize implementation.
The original subset/full results were 48/48 and 524/524. Current results are
64/64 and 540/540, zero skips, plus focused Go manifest/security race repeats.
These are fixture results, not live Excel evidence or completion of 9.6.

| Area | Current executable evidence | Remaining integration boundary |
| --- | --- | --- |
| Early invitation removal and scoped storage | `managed-pairing.test.mjs`: malformed/aliased fragments, failed history cleanup, denied/silently blocked writes, exact read-back and redacted values. `managed-taskpane.test.mjs` now runs the actual HTML script followed by actual entry, checking cleanup/handoff consumption before fetch. | Assembled wizard/profile/host acceptance (7.2/9.2/9.4). Native manifest capability 5.4 is complete. |
| Enrollment and reconnect | `bootstrap-client.test.mjs`: bounded POST/status, lost success, pending-before-request, saved key over stale invitation, expiry/revoke and network recovery without workbook replay. | Integrated real wizard/profile acceptance. |
| Taskpane and workbook settings | Thirteen lifecycle scenarios observe BOTH `Office.context.document.settings` and `context.workbook.settings`, including direct writes/replacements. Positive controls verify detection. Successful transport fixtures invoke the actual metadata identity function; no settings API is touched and unrelated values survive. | Real Office.js runtime/profile acceptance; the transport is mocked and no workbook command is dispatched. |
| Logs and exceptions | Console capture spans success, retry, lost reply, expiry/revoke, storage/crypto/history failures, hostile HTTP/native-error text, manual owner submission, forget and shutdown. Positive control verifies capture of nested values and Error text. Generated-manifest Go test exercises actual logger formatting redaction. | This is bounded fixture coverage, not an exhaustive proof for future code or OS/browser telemetry. |
| Source and default assets | `scaffold.test.mjs` scans owner/Add-in/invitation-shaped literals in the generic manifest, listed sources and all built artifacts. Synthetic real `VITE_*` environment canaries are restored after each test and must not enter artifacts. | Keep these regressions when adding build paths; signed public release is not verified. |
| Generated managed manifest | `TestManifestSecurityInvitationOnlyInTemporarySourceFragment` verifies exact local HTTPS origin/path, no query/userinfo, one invitation occurrence ONLY in SourceLocation, three revisions, logger redaction and permanent-credential rejection. Earlier 5.4 native fixtures retain ownership/0600/collision checks. | Workflow publication and actual Excel-host activation acceptance. The temporary invitation is an intentional exception, not a permanent key. |
| Integration-only flags | Existing default exclusion/individual opt-in tests remain; the added clean-build test jointly disables all four flags and scans each emitted artifact for their signatures. | Preserve all four checks in future build configuration changes; no diagnostic build is a production artifact. |

The default on-disk build was also rerun with all four variables unset:
`VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE`,
`VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS`,
`VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS_SYNC_PROBE`, and
`VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE`.
The resulting assets are local build outputs, not signed public artifacts.

No production logic or real resources changed in this test-only block.
Task 5.3 remains open for wizard re-pair wiring; 9.1/9.2–9.6 remain independent
assembled implementation/live/release gates. Full commands and provenance are
recorded in `mac-setup-verification.md`.
