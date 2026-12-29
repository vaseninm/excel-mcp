## Purpose

Defines the reliability guarantees that keep Excel mutations bound to their intended workbook target, serialized across connection generations, and reported without re-executing completed work.

## ADDED Requirements

### Requirement: Recovery-protected writes use one stable worksheet target
After preparing a recovery snapshot, the system SHALL address the mutation and its post-write baseline by the same stable worksheet identity captured in that snapshot, not by resolving the original worksheet name again.

#### Scenario: Original worksheet is renamed before the write
- **WHEN** a recovery snapshot is prepared and the captured worksheet is renamed before the mutation runs
- **THEN** the mutation and baseline SHALL apply to that same worksheet identity under its new name

#### Scenario: Another worksheet reuses the original name
- **WHEN** another worksheet acquires the name supplied by the caller after snapshot preparation
- **THEN** the system SHALL NOT write to that other worksheet

#### Scenario: Captured worksheet no longer exists
- **WHEN** the stable worksheet target cannot be resolved before the mutation
- **THEN** the system SHALL fail without writing to a worksheet selected only by name and SHALL NOT report recovery as ready

#### Scenario: Baseline target differs from mutation target
- **WHEN** the system cannot prove that snapshot, mutation, and baseline refer to the same worksheet identity
- **THEN** it SHALL report a blocked or unavailable recovery state rather than a ready recovery state

### Requirement: Workbook commands remain serialized across connection generations
The task pane SHALL use one command execution lane for a workbook for the lifetime of the pane, including manual disconnect, reconnect, and credential replacement.

#### Scenario: Reconnect occurs during a mutation
- **WHEN** a connection generation is stopped while its mutation handler is still running and a new generation receives another command
- **THEN** the new command SHALL wait until the already-started handler finishes

#### Scenario: Started mutation finishes after disconnect
- **WHEN** a mutation has started before its transport generation is stopped
- **THEN** the system SHALL preserve its terminal result and recovery outcome for delivery without reporting the mutation as cancelled

#### Scenario: Old generation reports status after replacement
- **WHEN** an obsolete connection generation emits a late status callback
- **THEN** that callback SHALL NOT overwrite the visible state of the current generation

### Requirement: Short relay requests are bounded and cancellable
Registration, acknowledgement, result submission, and other finite relay HTTP requests used by the Add-in SHALL have an application deadline and cancellation signal independent from the long-lived event stream.

#### Scenario: Registration never responds
- **WHEN** relay registration keeps the HTTP request open beyond its deadline
- **THEN** the transport run loop SHALL leave that attempt, report a retryable failure, and remain stoppable

#### Scenario: Transport is stopped during a finite request
- **WHEN** the active generation is stopped while a finite relay request is pending
- **THEN** the request SHALL be aborted and the generation SHALL finish without waiting indefinitely

#### Scenario: Event stream remains open
- **WHEN** the long-lived server-sent event stream is healthy
- **THEN** the finite-request deadline SHALL NOT terminate that stream merely because it outlives the finite-request deadline

#### Scenario: A finite request has an uncertain outcome
- **WHEN** acknowledgement or result delivery times out after it might have reached the relay
- **THEN** the system SHALL preserve correlation and at-most-once command execution and SHALL NOT automatically execute the Excel command again

#### Scenario: Same credential reconnects after a stopped attempt
- **WHEN** a previous transport attempt using a credential has stopped or become unusable
- **THEN** a new connect request with that credential SHALL be able to start or wake a viable generation

### Requirement: Completed results retry without command replay
After a command produces a terminal result, the system SHALL retry delivery of that retained result independently of SSE reconnection using bounded backoff, while never redispatching the command solely to retry delivery.

#### Scenario: First result post fails while SSE stays healthy
- **WHEN** the first result submission fails transiently and the event stream remains healthy
- **THEN** the system SHALL retry the retained result after backoff without waiting for a new ready event

#### Scenario: Retry succeeds
- **WHEN** a later result submission receives the relay's durable acknowledgement
- **THEN** the retained result SHALL be marked settled and removed from the pending outbox

#### Scenario: Authorization is definitively denied
- **WHEN** result submission receives a definitive authentication or authorization denial
- **THEN** retries for that connection SHALL stop, the connection SHALL surface a terminal access failure, and the command SHALL NOT run again

#### Scenario: Transient retry budget is exhausted
- **WHEN** bounded in-generation result retries are exhausted without a durable acknowledgement
- **THEN** the result SHALL remain retained for a later authenticated connection or explicit lifecycle disposal and SHALL NOT cause command replay

#### Scenario: Read result is undelivered
- **WHEN** a read command has completed but its result has not been durably acknowledged
- **THEN** its retained result SHALL follow the same acknowledgement-based removal rule as a mutation result

