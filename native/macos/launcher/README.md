# Native local-test launcher (software tasks 8.1–8.4)

The thin AppKit window delegates setup effects to its fixed bundled Go child.
The native subprocess bridge, cancellation/error presentation, client/profile
selection, progress, activation/status and maintenance implement 8.1–8.4.
The approved normal layout uses four Russian stages: applications, setup,
Excel connection and ready. The underlying typed IPC retains its separate
preview phases. One explicit «Начать настройку» click authorizes only a fresh
matching selected-client effects preview, followed by a separate accent
«Разрешить» / «Не сейчас» SSL choice. Technical plan,
fingerprint, profiles and maintenance open from the bottom bar. This is a
local-test installer, not a publicly accepted release: integrated live
acceptance remains 9.x. The Go workflow/CLI tasks 7.1,
7.2 and 7.5 are complete, independently of GUI completion.

After the first installation the window opens a home screen (`isHome`) instead of
the four stages: one row per open workbook and per assistant (first three plus
«Показать ещё N» when there are more than four), at most one main action, and a
bottom bar with «Добавить приложение…», «Проверить всё», «Удалить Excel MCP…» and
other tools. There is no Details disclosure. `WizardDesign.swift` holds the light
and dark palettes, which follow macOS. Workbook names come from the authenticated
report, are shown only in this window and never enter the log. «Починить подключение» uses
`WizardConnectionRepair`, chosen only from fresh report checks: service restart,
missing manifest, relay restart, or a new Excel invitation. It never iterates the
engine's resource suggestions, which list every known resource, and never approves
SSL trust or removal. A panel waiting for its code takes precedence: the window shows
the code and «Подключить», and sends back exactly the request on screen. Technical plans and results stay in `technicalDetail`.

The wire reads at most 64 KiB per newline-terminated frame and 32 frames, rejects
duplicate JSON keys (including nested/escaped aliases), unknown top-level
fields, unsupported versions/actions/phases, malformed UTF-8 and excess depth.
It projects fixed native display enums, bounded public discovery/plan metadata,
canonical paths, exact loopback origin and strictly shaped public SSL fingerprint/
UTC dates. Raw response/error/configuration/preview text is not rendered. Native
effects approval is unavailable without a complete typed setup preview. Empty
synthetic wire fixtures remain parseable, but cannot enable GUI approval.
A native child preview produces a correlated
approve/cancel reply. This reply is owner-child IPC correlation, not a secret,
serialized executable plan, read-only status capability or general trust consent.
Repair/uninstall use separate typed maintenance projections. First installation
has an explicit tagged effects preview followed by a separate exact SSL preview;
generic effects approval cannot approve trust. This wiring does not claim live
acceptance.

`WizardExecutable` derives the child from the actual running bundle/native home,
accepts only the two stable Applications locations, and checks native inode,
owner/type/mode/metadata/Mach-O proofs before and after spawn. No executable or
command from JSON is runnable. Test-only path construction is compiled only
with `WIZARD_BRIDGE_FIXTURE`, not in production packaging.

`WizardProcessBridge` uses single nonblocking bounded POSIX pipe reads/writes,
64 KiB frames, 32-frame cumulative stdout and 16 KiB discarded stderr. Commands
are the allowlisted `setup plan/status/apply/pair/connect/repair/uninstall`; repair/removal is never inferred from a failed check.
The previews and final result must correlate. Existing add-client/pair uses one
approve/decline reply followed by EOF. An approved first-effects choice keeps the
pipe open for the actual CA fingerprint/scope/validity and original-deadline preview.
The separate SSL choice requires a no-concurrent-trust-edits acknowledgement and
then EOF. In the normal flow the visible permission instruction supplies this
context and the explicit Allow click sets the existing typed boolean, without
an extra checkbox. Expert maintenance retains its checkbox. The spinner stops
while awaiting permission; the bridge rejects out-of-order/repeated SSL and
unapproved success.
Cancellation targets only its owned
child and reports retained-effects review; no relay stop, rollback or replay.
New work is unavailable until that child exits and its pipes drain.

GUI apply opts into `stream_progress:true`; existing CLI requests retain their
original framing. First-install progress contains only ordered known receipts,
not live connection evidence. Original consent/lease checks still guard each
phase and the output callback; a failed output stops dependent phases. The
bridge rejects unsolicited, repeated/regressing and uncorrelated progress.
The invitation's actual expiry survives diagnostic checks without renewal.
Expiry asks for explicit re-pair and does not revoke healthy saved credentials.
Save/restart and Home → Add-ins instructions apply independently to each book.

Launch first runs `excel-live-mcp ensure-service --update`, and the window opens
when it returns. If this installation's own service answers its authenticated
identity check and runs exactly this program (the kernel's code hash, not a path
or date), it is left alone and workbooks keep their connection. Otherwise, and
always for the repair button (`--restart`), it gets SIGTERM and up to three
seconds to finish dispatched workbook commands. The stopped job is then removed
from launchd and registered again at once from the same unchanged plist. A plain
start would be refused after an update: macOS binds a job loaded at login to the
old binary, and launchd holds the next start back for 30 seconds. If the start is
still refused, the command requests one more and the window shows a lost
connection, not a failed setup. A build without a code signature cannot prove its
version and is restarted on every launch. The window reads status every two
seconds in the first minute after a start, while no workbook is connected, or
during a short outage, otherwise every ten. MCP clients run the plain form, which only starts a stopped
service, when the relay port refuses a connection, with backoff.
Repeat launch then starts read-only status. A typed installation report opens status;
add-client returns to independent selection and a fresh Go preview. Component
checks show bounded state, source and UTC observation separately for relay,
Excel and clients. A command-probe result, if present, is explicitly labelled
as wizard evidence, not an actual client connection. Only explicit detailed
checking opts into Go's bounded protected-runtime initialize/tools-list probe;
initial status and background polls do not. No tool is called and
no executable/argv comes from IPC. All selected eligible clients share one
eight-second deadline, with private state checked again after probes. CLI status
without `probe_managed_command:true` still runs no command. The GUI never
invents a check absent from Go's report. Verified
rows are invalidated when a new change is approved, not reused as new readiness.

Maintenance initially requests a new Go plan/review. Resource suggestions
contain only validated selectors; each button starts a new child and requires
a fresh, separately typed resource approval. The GUI exposes individual steps,
not a saved JSON plan or automatic multi-step replay. Metadata-only legacy
repair is labelled as such. SSL write/removal, CA selection and owned service
start have their own choice types. Uninstall retains recovery by default;
requesting erase merely requests another preview. The final erase decision
requires three explicit loss acknowledgements; decline never requires them.
Partial nonzero results preserve known steps/retained resources without claiming
success. Previously recorded erasure remains visible as an observation, not a
new erase decision. No cleanup, trust, ownership or write logic exists in Swift.

Visible enabled controls have an explicit Tab/Shift-Tab cycle, accessible
labels/help/current-stage indication, Escape-owned-child cancellation and no
default destructive Return button. Acknowledgements and long resource titles
wrap at the minimum width. Software fixtures verify these AppKit properties;
interactive keyboard/VoiceOver and real-system acceptance remain in 9.x.

The AppKit UI displays fixed native strings/enums plus the validated public SSL
fingerprint and UTC dates. It warns about the security-sensitive local CA/key,
exact user-domain SSL-only 127.0.0.1 scope and lack of native atomic trust CAS.
Refusing trust leaves known private preparation for review, without claiming
no-effect cancellation. A terminal frame is not
rendered as success until normal exit and EOF; later malformed/extra output
instead leaves review-required. Configuration, invitation preparation and live
Excel/client connections are deliberately not conflated. Window/quit cancellation
keeps the bridge alive while the child is unresolved. No password field or forced
restart of Excel/clients is provided.

Initial discovery is read-only. All five supported clients are
independent choices; at least one must be selected. Missing unselected clients do not
block available choices; missing Excel, unsafe private state or an ambiguous
selected profile prevents continuation. «Расположения и профили…» displays exact
selected config paths, necessary directories, effect kinds and original UTC
plan expiry. An existing config file is not described as proof of an owned entry.

Detected `CODEX_HOME`/`CLAUDE_CONFIG_DIR` values are validated and sent explicitly
in the bounded selected-client discovery request, never forwarded as ambient
child overrides. Ambiguity requires an explicit profile confirmation. Advanced
native pickers do not edit configs or silently replace an observed active
override; cancelling a picker changes nothing. Claude Code executable detection
checks known locations only; it never runs a shell or the CLI, resolves a
symlink to guess the active CLI, or weakens Go's ownership/path checks. A failed
or incomplete discovery response cannot enable setup.

Developer wire fixture (in-memory JSON, no host effects):

```sh
swiftc -swift-version 6 -target arm64-apple-macos13 \
  -module-cache-path "$PWD/.cache/swift-module-cache" \
  native/macos/launcher/WizardWire.swift \
  native/macos/launcher/WizardMaintenance.swift tests/setup/mac-wizard-wire-test.swift \
  -o .build/bin/mac-wizard-wire-test
.build/bin/mac-wizard-wire-test
```

Choose the fixture architecture for the host. The source also compiles for
`x86_64-apple-macos13`; both complete launchers link. The bridge fixture adds
`WizardExecutable.swift`, `WizardProcessBridge.swift` and
`tests/setup/mac-wizard-bridge-test.swift` with `-D WIZARD_BRIDGE_FIXTURE`. It
copies only its own Mach-O test child into UUID cache directories and never runs
the real Go setup or trust helper. The presentation fixture adds
`WizardPresentation.swift`, `WizardDesign.swift`, `WizardWindow.swift` and
`tests/setup/mac-wizard-presentation-test.swift`; it builds the AppKit view without
showing a window. Run these from the repository root.

The setup UI fixture is `tests/setup/mac-wizard-setup-ui-test.swift`. Build it
with the seven launcher sources (excluding `ExcelMCPMain.swift`) and
`-D WIZARD_BRIDGE_FIXTURE`; it uses only its own copied test child. Pipe
`go run ./tests/setup/wizardwire` into it to verify the exact public Go-writer
envelopes as well as native selection/preview/trust/cancellation scenarios.
For a standalone run use `</dev/null`, because it optionally consumes stdin.
The operations fixture is `tests/setup/mac-wizard-operations-test.swift` with
the same seven sources/macro. Pipe `go run ./tests/setup/wizardwire --operations`
into it for 41 production-writer frames and all 29 resource preview types,
plus 19 native operation/UI scenarios. It also runs only its own test child.
See [GUI coverage](../../../docs/mac-setup-gui-coverage.md) for reproducible
commands, failed attempts, current results and live-test limits.

`npm run mac:package` builds both self-contained local-test bundles/zip archives
in a fresh `.build/mac-local-*` directory. It includes the production Go/Add-in
payload, Swift launcher, exact native trust helper and notices. It never executes
the helper, changes trust, installs the app, signs/notarizes or publishes it.
An existing output is never overwritten (`-- --output-dir <new-absolute-path>`).
See `scripts/package-macos.mjs` and the verification report for checksum and
deployment metadata. Local compilation does not prove runtime support on macOS
13, Intel runtime, a clean user profile or public release. Developer Swift/Go/Node
tools are build prerequisites, not runtime prerequisites of the user artifact.

`npm run mac:sign -- --plan --source-dir <absolute-packaging-output>` is a
read-only candidate signing plan. Actual signing/upload requires specific
credentials and explicit confirmation; it is never part of normal packaging.
The mock-tested pipeline and still-open 8.6 gate are documented in
[Mac distribution pipeline](../../../docs/mac-distribution-pipeline.md).

The per-run diagnostic ring contains at most 128 enum-only events with timestamp,
action, stage, outcome/error and exit code. The same safe codes go to native
OSLog. The bug button saves a plain-text `.log` with these events and the check
states through an NSSavePanel, at most 64 KiB and an atomic 0600 write. Raw pipe output, credentials, config paths/contents, book
and sheet names and book data are excluded; no automatic upload occurs. Ready requires current typed
configuration plus authenticated workbook/relay/system SSL evidence. A failed
refresh clears previous completion authority.
