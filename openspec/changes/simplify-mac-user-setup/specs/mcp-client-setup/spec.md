## Purpose

Настраивать Codex, Claude Desktop, Claude Code, Gemini CLI и Antigravity независимо на один локальный Excel relay, сохраняя пользовательские настройки и реальные границы подтверждённого подключения.

## ADDED Requirements

### Requirement: Independently selectable clients

The system SHALL offer Codex, Claude Desktop, Claude Code, Gemini CLI, and Antigravity as separate setup targets. Each detected available client SHALL be independently selectable; unavailable clients SHALL be identified. Adding a client later MUST reuse the existing relay, endpoint, valid certificates, and Add-in pairing without reinstalling unrelated clients. Setup MUST NOT install or sign the user into the AI clients themselves. Gemini CLI support SHALL NOT imply support for the Gemini web application or select an Antigravity model.

#### Scenario: All five clients selected

- **WHEN** all five supported installed clients are selected
- **THEN** the wizard configures each one for its own stdio MCP subprocess against the same installation

#### Scenario: Client added later

- **WHEN** the user later enables Claude Code in a working Codex installation
- **THEN** only the new selected client configuration is added and existing keys, workbook pairing, and relay identity are retained

#### Scenario: Desktop application aliases

- **WHEN** ChatGPT Desktop with the verified Codex bundle identity or Gemini Desktop with the verified Antigravity host identity is installed
- **THEN** it is discovered as the corresponding existing Codex or Antigravity target with an accurate display name and the same supported profile
- **AND** an unrelated same-name bundle or ambiguous installation is not silently accepted, and Gemini CLI remains independent

#### Scenario: Native Claude Code installer link

- **WHEN** the installed `claude` command uses the supported final link to the owner's native version directory
- **THEN** discovery verifies the bounded link, target, parent ownership/permissions and unchanged identity without executing the command
- **AND** config/directory redirects, dangling links, foreign targets and changed link identities remain blocked

### Requirement: Non-secret absolute stdio configuration

Every managed client entry SHALL launch the installation's stable absolute Go executable with arguments selecting the shared installation configuration. The entry MUST NOT contain a permanent pairing secret, private key, invitation, shell wrapper, or project-relative path. Setup SHALL honour discovered supported per-user configuration locations, including explicitly configured client home overrides, and report ambiguity rather than silently register the wrong profile. Client credentials SHALL be loaded from protected installation state at runtime.

#### Scenario: Application and state paths contain spaces

- **WHEN** the stable application or user state path contains spaces or non-ASCII characters
- **THEN** the client starts the executable directly with correct argument boundaries and does not require shell escaping by the user

#### Scenario: Non-default client configuration location

- **WHEN** a selected client uses an explicitly discovered supported configuration-home override
- **THEN** setup identifies that target profile and configures it without modifying another default profile silently

#### Scenario: Google client configurations

- **WHEN** Gemini CLI or Antigravity is selected
- **THEN** setup uses its verified user-scope configuration and a direct absolute stdio command with a distinct client label, without changing project configs, login credentials or native approval policies

#### Scenario: Ambiguous Antigravity profile

- **WHEN** legacy and current Antigravity configuration locations cannot be resolved unambiguously
- **THEN** setup requires an explicit supported profile choice and does not silently edit or migrate either file

### Requirement: Preserve configuration and user authority

The system SHALL add or update only its own named MCP entry in user-scope client settings. It MUST preserve other servers, unrelated settings, project configurations, native approval settings, and disabled-server choices. Existing same-name entries not owned by this installation, malformed configurations, duplicate/ambiguous keys, symlink destinations, and concurrent edits SHALL block the affected write with a useful diagnostic. Existing files SHALL be backed up privately before authorised modification and writes SHALL be atomic and conflict-checked. Unselected clients MUST NOT be changed.

#### Scenario: Other servers configured

- **WHEN** the user's valid configuration includes other MCP servers and unrelated settings
- **THEN** setup adds its entry while retaining those settings and, for editable TOML, unrelated comments and formatting

#### Scenario: Same-name unmanaged server

- **WHEN** an entry named `excel-live-mcp` exists but is not proven to belong to this installation
- **THEN** setup reports the collision and does not overwrite or duplicate the entry silently

#### Scenario: Configuration changed during apply

- **WHEN** the client configuration changes between planning and the atomic write
- **THEN** the affected write is rejected as a conflict and can be replanned without losing the concurrent change

#### Scenario: Existing native restrictions

- **WHEN** the client's managed policy, workspace settings, or user choice disables the server or restricts tools
- **THEN** setup leaves those restrictions intact and explains the connection limitation instead of changing permissions or bypassing policy

### Requirement: Independent client connections and workbook selection

The system SHALL retain a distinct relay client connection for each MCP subprocess and independent workbook selection and confirmation bindings. A newly started subprocess SHALL begin without a selected workbook. Setup MUST NOT register shared selected-workbook state or select books by display name.

#### Scenario: Two clients target different workbooks

- **WHEN** two selected clients connect and each chooses a different exact workbook session
- **THEN** reads and mutations from each client are routed only to its own selected session without cross-client selection changes

### Requirement: Verified and truthful client status

The system SHALL validate installed client configuration and provide a bounded stdio initialization/tools-list probe of the managed command. It SHALL report configuration validation, wizard probe success, and an actual client connection as distinct evidence. It MUST NOT label a client connected based only on a written file, an unrelated MCP connection, or a launched wizard probe. A client label SHALL be informational and MUST NOT substitute for authentication. Client restart instructions and ordinary tool approvals SHALL remain visible user actions.

#### Scenario: Probe succeeds before client restart

- **WHEN** the wizard's managed command completes MCP initialization and tools listing but the selected client has not connected
- **THEN** the wizard displays command verified and client awaiting connection, without reporting that client connected

#### Scenario: Real selected client connects

- **WHEN** the selected client's configured subprocess establishes an authenticated relay connection
- **THEN** status can attribute the observed connection to the configured client label, while keeping its workbook selection independent
