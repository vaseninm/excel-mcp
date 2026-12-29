## Purpose

Дать пользователю Mac проверяемый путь установки Excel Live MCP без терминала и безопасное обслуживание принадлежащих установке ресурсов после первого запуска.

## ADDED Requirements

### Requirement: No-terminal Mac setup

The system SHALL provide a graphical macOS application containing the production Go executable and embedded Add-in assets. The normal setup path MUST NOT require users to install Go, Node.js, Python, development tools, or enter shell commands. It SHALL show the intended local changes before applying them, allow cancellation, and report unsupported or missing prerequisites without claiming successful setup.

#### Scenario: First installation

- **WHEN** the user opens the application on a supported Mac with Excel and selects the desired installed MCP clients
- **THEN** the wizard offers an explicit setup action and performs the local configuration without asking the user for paths, ports, certificates, or pairing keys

#### Scenario: Setup cancelled before apply

- **WHEN** the user cancels before approving the proposed setup
- **THEN** no client configurations, Excel manifests, autostart registrations, or certificate trust settings are changed

#### Scenario: Required application missing

- **WHEN** Excel or a selected MCP client is not available or is blocked by a detectable policy
- **THEN** the wizard identifies that prerequisite and does not label the affected component ready

#### Scenario: Resized first screen and keyboard focus

- **WHEN** the first screen is opened or resized with long client descriptions and keyboard focus
- **THEN** its heading remains aligned near the top, rows remain readable, scrolling reaches all content, and control focus outlines are not clipped

### Requirement: Linear first setup for nontechnical users

The normal wizard SHALL present four user steps: applications, setup, Excel connection, and completion. It SHALL show found supported clients with readable names and a primary `Начать настройку` action describing the selected configuration changes. That explicit action MAY authorize the corresponding freshly validated setup preview within the same request, without a second technical plan screen; it MUST NOT authorize trust, repair, removal, arbitrary changed clients or unrelated previews. Technical plans, paths, fingerprints, evidence and maintenance SHALL remain available through named controls in the bottom bar instead of dominating the normal flow. The wizard MUST NOT use a generic details disclosure. The completion step SHALL show an example message for any connected assistant with a secondary copy control; its primary `Готово` action opens the home screen.

#### Scenario: Explicit start followed by a validated setup preview

- **WHEN** the user presses `Начать настройку` after reviewing the found clients and changes summary
- **THEN** the wizard authorizes only that request's fresh matching setup preview and advances to installation progress
- **AND** an unsolicited, stale, mismatched or maintenance preview is never automatically approved

#### Scenario: Native permission is needed

- **WHEN** setup requires the user's certificate-trust decision
- **THEN** the normal screen explains the local Excel connection and required concurrent-edit restriction in plain language, stops the work spinner, and offers accent `Разрешить` and secondary `Не сейчас`
- **AND** no separate technical acknowledgement checkbox is required in this normal flow; explicit permission remains bound to the exact fresh trust preview, and denial stops subsequent setup without claiming rollback

#### Scenario: Waiting for Excel and truthful completion

- **WHEN** configuration succeeds but the workbook has not connected
- **THEN** the wizard gives the concrete Excel Add-ins instructions and performs bounded read-only status checks without repeating writes or changing invitation expiry
- **AND** completion claims Excel connected only on current authenticated workbook/transport evidence, while configured applications remain distinct from actual client connections

#### Scenario: Failure or uncertain outcome

- **WHEN** a step fails or has an unconfirmed outcome
- **THEN** the wizard retains the current progress, explains the failed step with one primary safe next action, and exposes redacted diagnostics
- **AND** it does not invent ownership receipts, replay trust writes, regenerate keys or present failed configuration as completed

#### Scenario: Owned Add-in file is missing

- **WHEN** read-only diagnosis confirms the exact owned manifest target is absent
- **THEN** the wizard explains that the Add-in is missing and offers `Починить подключение`
- **AND** only that explicit action authorizes a fresh same-installation missing-manifest effects preview through the existing resource boundary; it does not authorize SSL changes, service operations, removal or other repairs
- **AND** completion is followed by fresh read-only status, while changed files, unsafe paths and failed/cancelled observations are not classified as absence

#### Scenario: Diagnostic history

- **WHEN** the user requests diagnostics
- **THEN** a bug control saves a bounded plain-text `.log` file that identifies actions, stages, waits, outcomes, check states and safe error codes without raw stdout/stderr, credentials, invitations, keys, client settings, workbook or sheet names, or workbook data

#### Scenario: Standard system Applications directory

- **WHEN** the app is in the exact `/Applications/Excel MCP.app` location and its system parent is a non-symlink root-owned `admin` directory with mode `0775`
- **THEN** the launcher accepts that system-parent layout while retaining strict owner, type, permission, identity and replacement checks on the bundle and executable
- **AND** it does not chmod the system directory or extend this exception to other group-writable paths, world-writable directories or symlinks

#### Scenario: Setup left unfinished

- **WHEN** the user postpones or declines permission and the first setup is still incomplete
- **THEN** the wizard says setup is unfinished and offers `Продолжить настройку`, not a broken-service message

#### Scenario: Disclosure before access

- **WHEN** the user chooses applications
- **THEN** the screen states that the assistant can read and change the workbook with the open panel, including hidden sheets, and passes what it reads to its AI service

### Requirement: Everyday home screen separate from first setup

After the first installation the wizard SHALL open a home screen without setup
steps. It SHALL list each open workbook and each assistant on its own row with the
name and state, the result of a requested check next to these rows, at most one main next action, and distinct entries for adding an
application and for uninstalling. It SHALL use a light or dark appearance
following macOS.
First setup SHALL require at least one selected application. An Excel connection
MUST NOT be presented as a finished setup while no assistant is configured or an
assistant's own entry is in conflict. Technical checks, paths and plans SHALL open
only from bottom-bar controls.

#### Scenario: Several workbooks or assistants

- **WHEN** a list contains more than four rows
- **THEN** the home screen shows the first three and a control that states how many more it will show
- **AND** workbook names appear only in the owner's window, not in logs or exports

#### Scenario: Everything works

- **WHEN** current evidence confirms the workbook connection and configured assistants without faults
- **THEN** the home screen shows no accent-filled action

#### Scenario: Assistant configuration conflicts while Excel is connected

- **WHEN** the workbook is connected but every known assistant entry is missing or in conflict
- **THEN** the wizard names the assistant and offers its reason or adding an application instead of completion, without overwriting the foreign edit

#### Scenario: Single connection repair

- **WHEN** no workbook is connected, or a fresh diagnosis finds an outdated service, a missing owned Add-in file or an unreachable service
- **THEN** one `Починить подключение` action is visible on the home screen
- **AND** it performs only the diagnosed action (service restart, missing-manifest preview) or otherwise a fresh Excel invitation; it never selects from the list of known resources and never authorizes SSL trust, removal or other repairs
- **AND** other faults offer diagnostics export and state that they are not repaired automatically

#### Scenario: Panel asks to connect

- **WHEN** the service reports a panel waiting for confirmation, also while other workbooks are connected
- **THEN** the window shows `Excel просит подключиться`, the code and one main button `Подключить`, and says not to connect when the panel shows another code or none
- **AND** only that press sends the approval, for exactly the code on screen; afterwards the window shows the connected workbook without asking to restart Excel
- **AND** a changed code or a closed panel is reported as not connected, with a way to check again

#### Scenario: Open panel without a usable invitation

- **WHEN** a panel that cannot ask by a code is open in Excel and the service has just refused its expired or used invitation
- **THEN** the home screen says so and offers `Починить подключение` instead of asking to open the panel
- **AND** once a new invitation waits, the screen asks to restart Excel; the refusal is kept only in memory, for ninety seconds, without the invitation or key

#### Scenario: Assistant added later

- **WHEN** an assistant is added to an existing installation without first-install progress
- **THEN** the wizard returns to a fresh status without requiring an Excel restart

#### Scenario: Background check while the user acts

- **WHEN** a periodic read-only check runs on the home screen
- **THEN** buttons and keyboard focus do not change, and a press made during the check runs once after it finishes

#### Scenario: First question after setup

- **WHEN** setup is complete and no assistant connection has been observed yet
- **THEN** the main action copies a ready question to paste into the assistant

#### Scenario: Destructive action

- **WHEN** the main action removes the installation, trust or recovery data
- **THEN** it is styled as destructive, distinct from the recommended action

#### Scenario: Partial or completed uninstall

- **WHEN** uninstall ends
- **THEN** the screen states whether everything or only part was removed and never waits for the Excel panel

### Requirement: Taskpane shows what the assistant did

The managed taskpane SHALL show the last assistant action in plain language with
its place and whether it can be undone, without copying cell values, credentials
or raw errors. A later read MUST NOT displace the last change. Forgetting the saved
profile key SHALL require a second explicit confirmation, and a message that needs
the Mac application SHALL name the `Починить подключение` action.

#### Scenario: Read after a write

- **WHEN** the assistant changes a range and then reads another one
- **THEN** the last change stays visible with its place and undo state

#### Scenario: Disconnecting one workbook

- **WHEN** the user presses `Отключить эту книгу` in the pane
- **THEN** only that workbook disconnects at once, the pane says so, and one `Подключить снова` press brings it back without a new invitation or code
- **AND** the profile key shared by all workbooks is kept, so other and new workbooks still connect

#### Scenario: Forgetting the key

- **WHEN** the user chooses to forget the profile key
- **THEN** nothing is removed until the separate confirmation, and no unusable retry is offered afterwards
- **AND** the question says the key is shared by all workbooks, and the result says that Excel must be restarted after `Починить подключение`

#### Scenario: Limits of undo and confirmation

- **WHEN** the pane shows a reversible change or an assistant's confirmation request
- **THEN** it says undo is available while the workbook is open, and that Excel MCP neither sees nor checks the answer given in the assistant's chat

#### Scenario: Previous values stored in the workbook

- **WHEN** the workbook contains the owned recovery sheet
- **THEN** the pane warns that previous values travel with the file and offers to remove them
- **AND** removal requires a separate confirmation, never overlaps an assistant command, refuses an unmarked sheet, and reminds the user to save the workbook

### Requirement: Coordinated connection presentation

The native wizard and taskpane SHALL use the approved warm graphite design,
shared branding and an Excel endpoint icon. Completed steps SHALL use checks,
the current step a filled circle, and future steps an outlined circle. Connection
animation SHALL honor reduced motion and SHALL NOT manufacture successful
connection evidence. The wizard SHALL continue bounded read-only observation
after a workbook connection, without repeating setup effects.

#### Scenario: Profile ready while workbook transport is pending

- **WHEN** pairing succeeds but the workbook command stream is not ready
- **THEN** the taskpane continues to display a pending connection rather than success

#### Scenario: Workbook disconnects after wizard completion

- **WHEN** a subsequent bounded wizard status check no longer verifies workbook access
- **THEN** the wizard returns to waiting for Excel and does not retain the completed workbook indication

### Requirement: One consistent private installation

The system SHALL persist one owner-protected installation configuration defining the stable executable, state directory, loopback HTTPS endpoint, certificate paths, and owned resources. The relay, Add-in manifest, diagnostics, and every selected MCP client MUST use that same endpoint and installation. Setup SHALL reject unsafe permissions, symlink redirection, corrupt state, and unauthorised resource substitution rather than silently replacing secrets or recovery keys. Existing manual configurations SHALL remain usable without this installation configuration.

#### Scenario: Default port unavailable on first installation

- **WHEN** an unrelated process occupies the preferred relay port
- **THEN** setup chooses an available loopback port, verifies the actual listener, and consistently configures all installation components without stopping the unrelated process

#### Scenario: Existing setup repeated

- **WHEN** the wizard is run again against a healthy installation
- **THEN** its installation identity, endpoint, valid keys, recovery state, and already-correct resources are retained without duplicate services or Add-ins

#### Scenario: Corrupt private state

- **WHEN** installation or authentication state is corrupt, unexpectedly redirected, or accessible to other users
- **THEN** setup fails with a redacted actionable diagnostic and does not generate replacement authentication or recovery keys

### Requirement: Explicit and narrow certificate trust

The system SHALL generate installation-specific local HTTPS key material and verify hostname/IP coverage and validity. It MUST obtain explicit informed approval before changing macOS certificate trust and use operating-system authorisation where required; it MUST NOT collect or retain the user's password. Trust changes SHALL be limited to the exact installation-owned certificate and SSL purpose. Setup MUST NOT disable TLS verification, relax system security globally, modify unrelated trust entries, or claim Excel readiness solely from a successful keychain import.

#### Scenario: Trust approval declined

- **WHEN** the user declines certificate trust or cancels the system authorisation prompt
- **THEN** the wizard reports the trust step incomplete, preserves unrelated trust settings, and does not claim Excel is connected

#### Scenario: System prompt declined with no change

- **WHEN** publication fails and a fresh observation exactly equals the recorded before-state
- **THEN** the intent is closed as not applied and the same setup can continue with a new explicit approval
- **AND** any other observation, error or interruption keeps the intent open for manual review

#### Scenario: Certificate present but Excel rejects HTTPS

- **WHEN** the certificate is imported but the Excel WebView cannot load the trusted HTTPS taskpane
- **THEN** the wizard identifies the failed Excel HTTPS check and does not mark that check successful based on relay health or a CA-file-only diagnostic

#### Scenario: Native SSL policy name metadata

- **WHEN** Security.framework returns the supported `kSecTrustSettingsPolicyName = sslServer` alongside the exact SSL server policy and local hostname
- **THEN** the helper recognizes this metadata without flagging a foreign constraint
- **AND** missing/malformed/foreign policy-name values when present, unsupported policies and other unknown constraints remain rejected

#### Scenario: Interrupted read-only descriptor opens

- **WHEN** the operating system interrupts a descriptor open for reading a managed file or directory with EINTR
- **THEN** setup retries only that read-only open within a fixed finite attempt budget, preserving the same target and no-follow flags
- **AND** it preserves all owner, permissions, identity, content and metadata checks; other errors remain refusals and no write, publication, removal or setup effect is retried

#### Scenario: Native trust is observed by default during Mac status

- **WHEN** status is requested for an existing protected Mac installation without an injected trust observer
- **THEN** the system observes the exact installation certificate using the native read-only SSL policy boundary instead of reporting a missing observer
- **AND** it verifies the current snapshot and certificate identity before and after observation, rejects changed/foreign/unsupported evidence, and never writes trust, replays setup or manufactures an ownership receipt
- **AND** successful SSL observation remains separate from an authenticated workbook connection and from configuration-only manifest evidence

#### Scenario: Native trust write has no atomic compare-and-set

- **WHEN** macOS authorisation is required to replace the exact certificate's trust settings and the native API cannot compare the before-state atomically through that prompt
- **THEN** the wizard explains that trust for this certificate must not be edited concurrently during authorisation, verifies the exact target before and after the call and preserves unrelated trust entries
- **AND** an uncertain result or changed proof is retained for explicit reconciliation without automatic retry, trust deletion or whole-domain restoration; before/after checks are not presented as a global Keychain lock

### Requirement: Certificate maintenance without routine re-pairing

The system SHALL renew installation-owned server certificates before expiry under an already-approved, still-valid local trust anchor without asking the user to copy keys or re-pair Excel. Server certificates SHALL have a validity period no longer than 30 days. Replacing or extending the trusted anchor SHALL require fresh informed approval. Missing, corrupt, or expired trust-anchor state SHALL produce a repair-required status, without automatic broadened trust or TLS bypass.

#### Scenario: Server certificate renewal

- **WHEN** the server certificate approaches expiry and the installation's valid approved trust anchor remains available
- **THEN** the server certificate is renewed without changing the endpoint, Add-in credential, MCP credential, or recovery keyring

#### Scenario: Trust anchor replacement required

- **WHEN** the trusted anchor expires or cannot safely be reused
- **THEN** the wizard requests approval for the exact replacement and preserves recovery state rather than silently trusting a new anchor

#### Scenario: Interrupted TLS-only publication

- **WHEN** renewal is interrupted and strict journal and native file proofs establish only the recorded TLS-generation switch with unchanged installation authentication scope
- **THEN** enrollment continues through a read-only installation view with fresh durable authentication checks and unchanged revocation, without completing or replaying publication
- **AND** ordinary runtime and identity remain unavailable until explicit recovery; corrupt authentication state, foreign files, unproven leaf data or other pending changes fail closed

#### Scenario: Resumed handshake after certificate expiry

- **WHEN** a new full or resumed TLS handshake starts after the current server leaf or trust anchor expires
- **THEN** the provider rejects it even if the client's clock still accepts a previously issued session, without disabling verification or interrupting requests on existing connections

### Requirement: Automatic Mac Add-in installation

The system SHALL install a personalised Excel for Mac manifest during the wizard's automatic configuration phase, before asking the user to open the Add-in in a workbook. It SHALL update only its own identified manifest, preserve other manifests, and explain any required Excel restart. It MUST NOT automatically open, modify, save, close, or discard user workbooks. First activation of the taskpane SHALL remain an explicit user action through Excel's Add-ins UI.

#### Scenario: Manifest installed during setup

- **WHEN** the user approves setup and the Excel sideload location is writable
- **THEN** the wizard installs its manifest pointing at the configured HTTPS taskpane and directs the user to restart Excel if needed, save documents first, and select Excel MCP through Home → Add-ins

#### Scenario: Unrelated manifest already present

- **WHEN** the destination contains a manifest not proven to belong to this installation
- **THEN** it is preserved and any target collision is reported without overwriting it

### Requirement: Shared per-user relay autostart

The system SHALL register and start one installation-owned relay for the current user and arrange for it to run after subsequent user logins. MCP subprocesses MUST NOT start competing relays. Restart/repair SHALL identify the owned service and allow safe completion of in-flight workbook operations rather than terminate arbitrary processes or conceal an unknown mutation outcome.

#### Scenario: Multiple clients start

- **WHEN** Codex and either Claude client start their own MCP subprocesses
- **THEN** all subprocesses use the same existing relay without a port conflict or duplicate service

#### Scenario: Next user login

- **WHEN** the configured user logs in again with a valid installation
- **THEN** its relay starts without reopening the wizard, while workbook access still requires the Add-in to be open in each target book

#### Scenario: Wizard opened while its service already runs

- **WHEN** the wizard is opened and the owned service answers its identity check and runs exactly the installed program
- **THEN** the service is not restarted and connected workbooks keep their connection
- **AND** a service of another version, of an unprovable version or one that does not answer is replaced after dispatched workbook commands get their time to finish

#### Scenario: Application replaced by a new version

- **WHEN** the wizard restarts its owned service after the application was replaced
- **THEN** the stopped job is registered again from the same unchanged plist, so the new program starts without waiting for launchd's restart throttle
- **AND** open panels try to reconnect at least every 1.5 seconds during the first minute of an outage, and ever more rarely afterwards
- **AND** a service that is not registered stays removed

### Requirement: Evidence-based readiness

The system SHALL expose separate states for configuration applied, certificate/trust verified, relay available, Add-in installed, workbook connected, and each client's MCP connection. Configuration alone MUST NOT be displayed as a live connection. Diagnostics SHALL avoid workbook contents and secret material and provide a next action for failed or waiting checks. A wizard-owned stdio probe SHALL be distinguished from a connection originating in an actual selected client.

#### Scenario: Running relay serves a previous Add-in build

- **WHEN** installation identity is authenticated but bounded CA-verified reads of the taskpane and local assets differ from the current embedded build or return missing resources
- **THEN** the wizard offers an explicit update of only that installation's owned service through a fresh correlated restart preview and the existing journalled stop/start boundary
- **AND** an unavailable observation is not treated as proof of an old build; uncertain restart outcomes are retained without replay, and readiness requires fresh matching asset evidence

#### Scenario: Excel was running while the manifest or service was updated

- **WHEN** the wizard completes configuration or service update while Excel is running
- **THEN** it asks the user to save work and close Excel, observes that process exit, and offers to open Excel and select Home → Add-ins → Excel MCP
- **AND** it never closes workbooks automatically or substitutes application launch for authenticated workbook connection evidence

#### Scenario: Relay ready but no book connected

- **WHEN** HTTPS and relay health pass but no authenticated workbook is registered
- **THEN** the wizard shows the relay ready and Excel waiting for an open workbook taskpane, not overall live readiness

#### Scenario: Client configured but not restarted

- **WHEN** a client configuration was installed but that client has not established a new MCP connection
- **THEN** it is shown as configured and awaiting restart or connection, not connected

### Requirement: Recoverable repair and removal

The system SHALL journal setup effects and support resuming a failed installation, repairing managed resources, and removing the installation. It SHALL preserve concurrent user changes and remove or restore external resources only when their current identity/content is proven to match the recorded managed version. Uninstall SHALL remove the owned autostart and trust entry with the required consent, revoke owned bootstrap/Add-in credentials, and preserve recovery state by default; deleting recovery state MUST require separate explicit approval. It MUST NOT clear the entire Office cache or delete the Excel container.

#### Scenario: Failure midway through installation

- **WHEN** a setup step fails after earlier effects were applied
- **THEN** the wizard reports completed and pending effects and can retry or safely undo recorded owned effects without whole-file restoration over later user edits

#### Scenario: Removal after user changed a client entry

- **WHEN** the user requests uninstall and an installed MCP entry has since been edited
- **THEN** that modified entry is preserved and reported for manual review while unrelated settings remain untouched

#### Scenario: Recovery state retained

- **WHEN** uninstall is requested without separate approval to erase recovery data
- **THEN** signing keys and recovery records are retained in protected storage and the user is told how to perform compatible recovery later

### Requirement: Honest distribution status

The system SHALL produce a self-contained Mac application for supported CPU architectures and distinguish local test builds from distribution-signed/notarized artifacts. Public release MUST remain gated on actual signing/notarization evidence, legal readiness, and the outstanding workbook acceptance gates. Mac sideload support MUST NOT be presented as Office Marketplace approval or verified Windows installation support.

#### Scenario: Local build without signing credentials

- **WHEN** the developer builds the application without distribution credentials
- **THEN** a clearly identified local-test artifact is produced without claiming a notarized public release or advising users to disable Gatekeeper

#### Scenario: Selected application icon

- **WHEN** either supported Mac architecture is packaged
- **THEN** the selected ivory icon with a green spreadsheet sheet and interlocking connection is included as native application icon resources, referenced by bundle metadata and covered by the package inventory and signing-source checks
