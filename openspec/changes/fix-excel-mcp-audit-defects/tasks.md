## 1. AUD-01 — Stable worksheet target

- [x] 1.1 Extend recovery preparation and the workbook adapter contract to carry the captured worksheet ID and validated range into the recovery-protected write path.
- [x] 1.2 Execute `set_range` and baseline capture against that stable worksheet target, with conservative blocked/unavailable recovery reporting when identity continuity cannot be proved.
- [x] 1.3 Add regression tests for rename, original-name reuse by another sheet, target deletion, and snapshot/write/baseline identity agreement.

## 2. AUD-02 — One execution lane across reconnects

- [x] 2.1 Extract or inject a pane-lifetime serialized execution lane so all dispatcher/transport generations for one workbook share the same queue.
- [x] 2.2 Make transport generation shutdown awaitable, preserve results from already-started handlers, and suppress stale generation status callbacks in the task pane.
- [x] 2.3 Add lifecycle tests proving a reconnect cannot overlap handlers, a started mutation drains to a retained result, and late old-generation callbacks do not replace current UI state.

## 3. AUD-03 — Bounded finite relay requests

- [x] 3.1 Add a common finite-request helper to `RelayClient` that composes an application deadline with caller cancellation and classifies timeout, cancellation, transient failure, and definitive access denial.
- [x] 3.2 Route registration, acknowledgement, result submission, and the remaining finite Add-in relay calls through the helper while keeping SSE governed only by its generation signal.
- [x] 3.3 Abort pending registration/finite requests on stop and allow the same credential to restart or wake a non-viable transport generation without automatically replaying a mutation.
- [x] 3.4 Add deterministic tests for hung registration/ACK/result requests, stop completion, healthy long-lived SSE, same-credential restart, and preservation of at-most-once dispatch.

## 4. AUD-04 — Result delivery retry without re-execution

- [x] 4.1 Implement a single-flight retained-result delivery state machine with bounded exponential backoff, durable-ACK settlement, retry-budget exhaustion retention, and terminal access-denial handling.
- [x] 4.2 Integrate the delivery scheduler with healthy SSE operation and connection replacement so only the serialized envelope is retried and read/mutation results share the same acknowledgement-based removal rule.
- [x] 4.3 Add tests for transient first-post failure with uninterrupted SSE, eventual success, bounded exhaustion, 401/403 termination, read-result retention, and zero command redispatches.

## 5. AUD-05 — Truthful MCP client diagnostics

- [x] 5.1 Update the client-status model/schema to represent renewable current-connection lease evidence separately from the last authenticated application-request timestamp, retaining strict validation and registry bounds.
- [x] 5.2 Refresh activity on authenticated MCP relay requests and implement bounded lease renewal/re-establishment so a live client reappears after relay restart without replaying a tool call.
- [x] 5.3 Update the setup diagnostic projection and Go tests for idle connected clients, real activity refresh, stopped-client expiry, restart recovery, invalid evidence, and deterministic eviction.

## 6. Verification and handoff

- [x] 6.1 Regenerate and verify protocol bindings if the shared status schema changes, then run focused TypeScript/Add-in and Go tests covering AUD-01 through AUD-05.
- [x] 6.2 Run the established non-live project checks that fit the remaining budget, record the pre-existing `internal/setup` full-suite timeout separately, and update this checklist only for fully verified tasks.
