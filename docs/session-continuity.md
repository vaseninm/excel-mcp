# Workbook session continuity

Each Add-in runtime registers a new workbook through the durable session continuity store. The relay returns two values:

- a random session id used for all routing and operation bindings;
- an opaque resume credential retained only in memory by that Add-in runtime.

The session id contains 128 bits of randomness. The credential adds an independent 256-bit secret. The owner-only `sessions.json` registry stores the session id, creation time and SHA-256 digest of the secret; it never stores the raw credential or workbook display name. Credential verification uses a constant-time digest comparison.

When only the relay restarts, the still-running Add-in presents its in-memory credential with a new connection id. The relay reopens `sessions.json`, verifies the credential and restores exactly the session id encoded by that proof. Workbook name and active sheet are accepted only as current display metadata. Two books named `Same Name.xlsx` therefore remain unrelated sessions even if they reconnect in the opposite order.

If the Add-in itself restarts, the workbook is closed and reopened, or its in-memory credential is otherwise lost, the client registers a new session. The relay does not search old records by workbook name, filename, active sheet or connection order. Existing operation and recovery records remain bound to the old session; automatic recovery must stay limited until the user follows the documented manual recovery path.

Production registries configured with durable continuity reject the lower-level ephemeral `Register` and unproved `Reconnect` methods. Future HTTP endpoints must use `RegisterNew` for a runtime without a credential and `Resume` for a runtime that presents one. Pairing authentication remains a separate boundary: ordinary relay restart must reuse pairing state, but pairing implementation and rotation belong to tasks 4.3 and 4.8.
