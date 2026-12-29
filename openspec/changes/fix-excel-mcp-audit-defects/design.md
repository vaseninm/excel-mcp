## Context

See `proposal.md` for motivation and the two delta specs for behavior. The Add-in currently resolves the recovery snapshot by worksheet ID but executes `set_range` by worksheet name; its command queue belongs to a replaceable `Dispatcher`; finite relay requests share no application cancellation policy; and a failed result post is retried only on SSE `ready`. On the Go side, a `ClientConnection` caches one registered relay client while the relay keeps only a one-hour in-memory registration observation.

The working tree contains substantial unrelated installation and packaging work. Implementation must preserve it and must not modify installed applications, services, Keychain, client configurations, or real workbooks.

## Goals / Non-Goals

**Goals:**

- Make stable worksheet identity an input to the actual mutation, not merely a post-write assertion.
- Preserve one per-pane/workbook execution lane and result outbox across transport generations.
- Give every finite Add-in relay request a common abort/deadline policy while keeping SSE long-lived.
- Retry only serialized terminal results, with bounded scheduling and explicit terminal-denial handling.
- Model MCP connection lease and real request activity as separate diagnostic facts and recover them after relay restart.
- Prove each audit reproduction with deterministic unit/in-memory integration tests.

**Non-Goals:**

- Replacing the operations journal, redesigning the installer/setup subsystem, or broadening the project-wide release gate from ARCH-01 through ARCH-03.
- Changing credentials, authorization boundaries, recovery token semantics, or durable mutation deduplication.
- Persisting the Add-in's in-memory result outbox across task-pane destruction.
- Exercising a real Excel workbook or installed macOS service during regression tests.

## Decisions

### 1. Carry a prepared stable target into the adapter write

Recovery preparation will return a target containing the captured worksheet ID plus the validated local address/footprint. The recovery-protected adapter path will resolve the worksheet with `getItemOrNullObject`/ID semantics and write through that resolved object. Baseline capture already follows the snapshot target and will validate the same identity. The public command still accepts a sheet name and the result still reports the current worksheet name.

This is preferred over comparing `result.sheet_id` after a name-based write: a post-write comparison can detect the mistake but cannot undo a write to the wrong sheet. It is also preferred over holding one Office.js batch open across network snapshot registration because network waits inside a long Excel batch are fragile and unnecessary when worksheet ID is stable.

### 2. Separate the execution lane from transport generations

Introduce a pane-lifetime execution owner (either an injected serial queue used by `Dispatcher` instances or one dispatcher whose handler bindings can be refreshed safely). `connect` creates/replaces only the network generation; `disconnect` stops intake and awaits generation completion while the shared lane and retained result outbox survive. Each generation receives a monotonically increasing token so late status callbacks can be ignored.

An already-started handler is not aborted. Its result is retained and may be posted by the next authorized generation. This is preferred over waiting synchronously in the click handler or allowing each transport to own a fresh dispatcher, both of which either block UI lifecycle or permit concurrent Excel work.

### 3. Use one finite-request helper and a separate SSE signal

`RelayClient` will route finite fetches through a helper that composes the generation cancellation signal with a configurable deadline, clears timers deterministically, and classifies timeout, cancellation, transient HTTP failure, and definitive authorization denial. The SSE `events` request keeps only its generation signal and does not inherit the finite deadline.

Transport stop begins before registration so a stuck registration can be aborted. A same-credential `connect` may no-op only when the existing generation is demonstrably running; otherwise it wakes/restarts it. Finite request timeout never directly triggers command dispatch or mutation replay.

### 4. Give each retained result a single delivery state machine

Each request ID has one immutable computed envelope plus mutable delivery correlation and retry state. At most one post is in flight per retained result. Transient failures schedule bounded exponential backoff with injectable clock/sleep for tests; a successful durable relay acknowledgement settles the entry. Exhausted in-generation retries leave the entry retained for a future connection. A 401/403-equivalent denial stops that generation and reports terminal access failure.

Heartbeat or subsequent command events may wake the delivery scheduler, but they do not redispatch commands. Read and mutation envelopes share the same deletion rule: durable acknowledgement or explicit task-pane disposal. This is preferred over retrying the whole handler, polling by recursively spawning promises, or dropping reads earlier based only on command kind.

### 5. Use renewable client leases plus separate last-request timestamps

The MCP process will maintain a bounded relay client lease while its stdio connection is alive. Authenticated application requests refresh `last_request_at`; lightweight lease renewal refreshes only `lease_expires_at`/connection presence. Client identity and label travel in validated owner-authenticated metadata on subsequent requests so a relay that restarted can recreate the observation on the next renewal or request. If renewal discovers that an identity must be replaced, `ClientConnection` swaps the cached relay client under its existing registration lock without replaying any tool call.

The client-status schema and setup projection will expose/consume current lease state separately from last request activity. This is preferred over extending the existing one-hour registration timestamp, which still conflates process presence with use and still disappears on restart.

## Risks / Trade-offs

- **[Office.js worksheet ID lookup differs across hosts]** → Encapsulate ID resolution in the adapter/store boundary and cover rename, name reuse, deletion, and unsupported-host behavior with the existing in-memory Excel fixtures.
- **[Disconnect draining can leave asynchronous work alive longer than the UI action]** → Make generation shutdown awaitable internally, keep UI callbacks generation-scoped, and never claim cancellation of a started mutation.
- **[Retry timers can leak or post concurrently]** → Centralize scheduling per retained entry, inject timing in tests, and cancel timers on settlement or explicit disposal.
- **[Timeout classification can obscure an uncertain network outcome]** → Preserve correlation/result state and distinguish request timeout from definitive denial; never infer that a mutation did not run from a network timeout.
- **[Lease renewal adds low-rate background traffic]** → Use an interval comfortably below lease expiry with bounded requests and stop it with the MCP connection context.
- **[Status schema changes affect setup tests]** → Update the shared protocol schema and Go/TypeScript generation only if required, preserving fail-closed parsing and version compatibility expectations.

## Migration Plan

No stored-data migration is required. Land the changes behind existing control endpoints and protocol version compatibility, regenerate protocol bindings only if the client-status schema changes, and run focused Add-in and Go tests before the established broader checks. Rollback consists of reverting the code and schema changes; no user data, credentials, service state, or workbook content is migrated by this change.
