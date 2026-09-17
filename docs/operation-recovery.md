# Durable operation recovery

Workbook mutations use two independent identities:

- `operation_id` is the durable, client-supplied deduplication key;
- request, nonce and delivery identifiers correlate one transport attempt.

Before a mutation enters the delivery queue, the relay stores its operation id, target session and a SHA-256 fingerprint of the normalized tool arguments. The arguments themselves are not written to the ledger. Immediately before a delivery is returned to the transport, the relay durably changes the operation to `possibly_dispatched`. If either write fails, the mutation is not delivered.

The durable state directory and its `results` subdirectory must be accessible only to the current operating-system user. `operations.json` is the indefinite, payload-free deduplication ledger. Full terminal result or error bodies are stored as separate owner-only files. By default, bodies expire 24 hours after the first terminal result and the active cache is limited to 256 MiB. Both limits are configurable.

Status reads and duplicate completion delivery never move the terminal timestamp. Cleanup runs synchronously on journal startup, can run periodically through the caller-owned `RunCleanup` lifecycle, and is also enforced lazily before result lookup. TTL expiry is evaluated before quota; quota eviction removes the oldest terminal bodies first. The ledger is committed without the body reference before the corresponding file is removed, so a crash cannot publish a reference to a body deleted by cleanup.

After cleanup, the operation remains terminal and deduplicated with its result digest, outcome and recovery metadata, but status returns `result_available: false` and `result_expired: true`. Cleanup never removes workbook snapshots. Files orphaned by a crash between body persistence and terminal ledger commit remain available for an immediate matching late-result retry, but startup/periodic cleanup removes them after the configured TTL measured from their file timestamp. Cache deletion is logical deletion from active local storage; it does not promise erasure from operating-system backups or forensic recovery.

## Restart behavior

- A reserved operation that never reached dispatch remains `not_started`. It is not automatically queued after restart.
- A `possibly_dispatched` operation without a durable terminal result opens as `unknown`. It is never replayed, including when no delivery ACK was received.
- A durable terminal result remains `succeeded` or `failed` and is returned by status without Excel execution.
- A late result can settle an `unknown` operation when its saved operation/session/request/nonce/delivery correlation and body digest match.
- Reusing an operation id with another session, tool or normalized argument payload is an `OPERATION_ID_CONFLICT` and cannot create a delivery.

## Manual verification when the result is permanently lost

If both relay and Add-in lost the terminal result, `unknown` is permanent evidence that the mutation might have reached Excel. Time passing, restarting the relay or reconnecting the workbook does not make the operation safe to repeat.

1. Stop automated mutations for the affected workbook/session.
2. Read or visually inspect the exact affected workbook scope described by the original request and any available recovery metadata.
3. Decide outside the relay whether the intended change was applied, partially applied or absent.
4. Do not resubmit the same action automatically and do not generate a fresh operation id merely to bypass the unknown record.
5. If a corrective or compensating mutation is required, make it an explicit new user-approved action with its own operation id and retain the original unknown record for audit/deduplication.

`OPERATION_NOT_FOUND` is not evidence that Excel was unchanged: local state may be missing or belong to another relay installation. It must not be converted into an automatic retry decision.

## Workbook snapshot retention and manual cleanup

Recovery snapshots live inside the workbook on the namespaced very-hidden worksheet `_xlmcp_recovery_v1`. New snapshot and baseline chunks carry an ISO-8601 UTC creation timestamp. Rows written by older compatible versions have no timestamp and remain readable; their age is reported as unknown rather than guessed.

Workbook snapshots do not inherit the result-cache TTL. Expiring or evicting a result body, restarting the relay, rotating the pairing secret, or merely observing an old timestamp never deletes snapshot rows. A snapshot-only entry may represent a pending or blocked operation rather than abandoned data. An incomplete or malformed entry is retained for inspection for the same reason. Read-only inventory can classify snapshot and baseline parts as `complete`, `missing`, or `incomplete` and count corrupt rows, but it performs no cleanup.

The normal cleanup path is deliberately narrow:

1. `restore_operation` verifies the signed token and baseline, checks for conflicts, applies only the recorded footprint, and reads the workbook state back.
2. The Add-in records `restored` durably with the relay.
3. Only then are that snapshot id's rows cleared. If the durable commit fails, the rows remain. If clearing fails after the commit, the restore result reports pending cleanup rather than claiming the workbook restore failed.

For orphaned, legacy, blocked, key-unavailable, or session-detached recovery data, do not delete rows solely because they are old or because the terminal result expired. First make a backup copy of the workbook, stop automated mutations, inspect `get_operation_status` and the affected workbook scope, and decide explicitly whether to restore manually, retain the evidence, or abandon recovery. The current MVP intentionally exposes no bulk snapshot cleanup command. As a last-resort manual cleanup, remove the entire `_xlmcp_recovery_v1` worksheet with Excel developer tooling only after every listed snapshot has been resolved or explicitly abandoned; deleting it irreversibly discards recovery for all listed ids. Never edit or delete individual encoded chunks.
