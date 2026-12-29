## Why

The 3 November 2026 audit reproduced five reliability defects across Excel mutation targeting, Add-in transport lifecycle, result delivery, and MCP client diagnostics. These defects can misdirect a write, allow concurrent mutation handlers, indefinitely stall the panel transport, lose a completed result, or report an active client as disconnected.

## What Changes

- Bind recovery snapshot, mutation, and baseline capture to the same stable worksheet target so a rename or name reuse cannot redirect a write.
- Keep one mutation executor for the task pane/workbook lifetime and drain an old connection generation without discarding already-started mutation results.
- Apply bounded, cancellable deadlines to short relay HTTP requests independently from the long-lived SSE stream, without automatically replaying mutations.
- Retry delivery of an already-computed result with bounded backoff while SSE remains healthy, without dispatching the command again.
- Separate live connection state from last confirmed MCP client activity and refresh diagnostic evidence on real requests, including after relay restart.
- Add focused regression tests for AUD-01 through AUD-05 while leaving installer, service, Keychain, client configuration, and real workbooks untouched.

## Capabilities

### New Capabilities

- `runtime-operation-reliability`: Stable worksheet targeting, serialized Add-in execution, bounded relay requests, and at-most-once command execution with reliable result delivery.
- `mcp-client-observability`: Accurate diagnostic state based on current connection and last confirmed client activity.

### Modified Capabilities

None. The repository has no archived main specs yet; the related behavior currently lives in other active changes, so this focused audit change records additive requirements without editing those unrelated planning artifacts.

## Impact

Primary code areas are the Add-in Excel handlers/adapters/recovery coordinator, task-pane transport lifecycle, relay client HTTP calls, transport result outbox, MCP relay client, and relay client-observation diagnostics. Protocol compatibility should be preserved unless implementation proves a small internal status field is required; no installation or credential flows are in scope. Tests will be isolated and in-memory where possible.
