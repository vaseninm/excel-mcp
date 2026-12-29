# Configuration readiness and installer ownership

The setup status observer now evaluates the named MCP entry independently of
the installer's full-file ownership stamp. Previously, replacing a config file,
changing comments, or editing another MCP server could turn a working Codex
entry into a generic repair warning. A matching manual entry was also reported
as a collision regardless of its actual command.

Readiness parses the existing TOML/JSON and compares command, argv, enabled state
and stdio transport against the protected runtime. Executable availability is
checked without running the configured command. Existing write planning,
ownership proofs, backups and edit refusal remain unchanged: a configured
entry does not grant permission to overwrite or adopt it.

Configuration-only reports use `not-tested` for client connections. A successful
authenticated relay observation can still produce `verified`; an actual empty
observation produces `waiting-for-connection`. A failed observation produces
`failed`. Unavailable command probes are also `not-tested`, without recommending
client restart or installation. The wizard never treats its own command probe
as a connection from the client application.

The native chooser retains discovery of all supported clients. Its status view
shows selected integrations and existing configured/problematic entries, while
omitting unselected `not-configured` clients and their untested connections.
Missing Claude does not alter the Codex configuration status or Excel readiness.

Fixed diagnostic codes identify command/argument/transport/disabled conflicts,
unavailable executables, invalid configurations, missing or invalid runtime,
busy/changed/inaccessible local state and pending setup effects. The native
allowlist maps these codes to Russian explanations and safe actions. Config
contents, raw exceptions and credential values never become diagnostic text.
Client-status transport/read failures and rejected response formats/timestamps
also have separate codes. Neither is presented as proof that MCP itself failed.

Regression coverage:

- `client_configuration_status_test.go`: semantic TOML variants, independent
  JSON clients, concrete conflicts, missing executable/runtime, malformed
  runtime, repeated status, no file/private-state mutation, no ownership grant,
  and Codex-only discovery without Claude observations.
- `discovery_test.go`: a comment edit still prevents automatic ownership
  adoption, while the unchanged MCP command remains configured.
- `diagnostic_stdio_unix_test.go`: unavailable command checks stay untested.
- `mac-wizard-wire-test.swift`: new states/codes, reasons and severity, omitted
  optional clients, explicit selection and unknown-code rejection.

These changes do not replace the installed application or repair user files.
Fixture success is not live Excel/client acceptance. The precise cause of the
previous local-state warning on the developer profile remains unconfirmed;
the observer now preserves a bounded cause instead of claiming every failure
is a configuration conflict.

## Verification (2026-11-08)

- Targeted readiness/runtime/discovery/diagnostic/command-probe tests: PASS.
- Complete CLI tests and all other Go packages: PASS.
- Workspace script tests and Add-in tests: PASS. Local-server tests require
  permission to listen on temporary loopback ports.
- `npm run lint` and `npm run build`: PASS.
- Native wire (including new diagnostic vectors), presentation, and integrated
  setup UI fixtures: PASS. The latter consumes 14 actual Go-writer envelopes
  and covers all 32 client selections and separate trust allow/deny flows.
- The complete `internal/setup` suite reached its overall ten-minute timeout.
  It had no assertion failure before the timeout. The test then executing,
  `TestFirstClientsRefuseChangedPrerequisitesBeforeAnyClientEffect`, passes
  independently in approximately 12 seconds. The complete suite is therefore
  not reported as passing.
- A read-only call through the existing Codex MCP connection succeeds and
  returns one active workbook session. No workbook contents were requested.

No installed bundle, client configuration, runtime, certificate, or workbook
was changed by these checks. The production executable was built locally;
replacing the installed application remains a separate deployment step.

A read-only status run from the locally built production executable against
the existing installation reports private state and Codex configuration as
`configured`; TLS, system trust, relay and workbook as `verified`; and the
manifest as `configured`. The running service supplies outdated Add-in assets.
Its client-observation response cannot be validated by the current observer,
even though the direct MCP call succeeds. The actual response incompatibility
is reported separately from configuration or server launch errors; no schema
fallback, synthetic connection evidence or service restart is introduced.
