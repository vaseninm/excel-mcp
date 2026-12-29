# Restricted Office.js interpreter

`execute_officejs` is a compatibility escape hatch for operations that do not yet
have a structured tool. It is not a general JavaScript runtime. The Mac
integration gate in OpenSpec task 12.11 passed on 2026-09-26, but the handler
remains unpublished in the production MCP tool list pending an explicit owner
decision and the remaining release gates.

## Execution boundary

- Source is parsed as a fixed JavaScript subset before `Excel.run` starts. Native
  evaluation (`eval`, `Function`, script elements, workers) is never used.
- The language supports lexical `const`/`let`, primitive values, local arrays and
  records, bounded expressions, `if`, `return`, and `for...of` over a local array.
  Functions, classes, constructors, ordinary loops, regex, templates, spread,
  destructuring, callbacks, and access to browser, network, storage, Node, Office,
  or global objects are rejected.
- Office objects are opaque handles. Every property read/write and method call is
  checked against a closed current-workbook allowlist. `constructor`, `prototype`,
  and `__proto__` are rejected even when their names are computed at runtime.
- `range.values` treats formula-like strings as text. Formula writes,
  recalculation, external-data operations, and opening or importing workbooks must
  use structured tools instead.

## Confirmation and recovery

Every valid script first returns a workbook-scoped preview with unknown effects.
Execution requires `force: true`, a caller-selected `operation_id`, and a relay
confirmation token bound to the client connection, workbook session, exact UTF-8
source hash, and operation. Script execution never promises rollback and reports
`restore_supported: false`.

## Resource limits

One execution shares a fail-closed budget across parsing, interpretation, host
calls, explicit synchronization, and the final synchronization:

- 64 KiB UTF-8 source, 10,000 AST nodes, and AST depth 64;
- 100,000 interpreter steps and 1,000 cumulative loop iterations;
- 1,000 host-boundary calls and 10,000 explicitly addressed or matrix cells;
- 4 MiB of interpreter-owned local data and a 1 MiB JSON result;
- a 10-second monotonic deadline, with an event-loop yield at least every 1,000
  steps.

Command arguments cannot raise or disable these limits. Once a budget expires,
the run is invalidated and a late continuation cannot make another host call.

## Synchronization and outcomes

The script runs inside one `Excel.run` batch. Only an explicit
`await context.sync()` can synchronize during interpretation. After successful
interpretation, the executor performs one final `context.sync()` before result
serialization.

If interpretation stops, the executor does not issue a hidden final sync, even
when the batch contains pending commands. An Office.js sync that has already
started cannot be cancelled: the executor waits for it to settle, the workbook
dispatcher keeps the queue locked for that whole interval, and a deadline reached
during the sync is reported as `SCRIPT_BUDGET_EXCEEDED` with an unknown mutation
outcome. The caller must use the operation journal/status path rather than retrying
the mutation blindly.

## Publication gate

Unit and adversarial tests cover syntax, host isolation, budgets, stop-before-sync,
deadline-during-sync, and queue retention. The opt-in Mac scenarios have also
passed in separate disposable workbooks: pending commands were not synchronized
after interpreter failure; a test-only delayed final sync crossed its deadline,
returned an unknown mutation outcome while the native write was visible; and a
second, independent MCP client waited for the first command to settle. The
test-only delay and shortened deadline are not present in production builds.
Passing this gate does not authorize publication of the handler.
