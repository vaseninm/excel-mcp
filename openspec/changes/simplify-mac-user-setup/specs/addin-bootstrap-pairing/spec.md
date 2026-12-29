## Purpose

Обеспечить безопасное первичное сопряжение Excel Add-in без ручного ввода ключа и последующее подключение из профиля Excel без раскрытия полномочий MCP-клиента.

## ADDED Requirements

### Requirement: Explicit owner-controlled invitation

The system SHALL let the approved local setup workflow create a cryptographically unpredictable, installation-bound invitation with a lifetime no longer than 15 minutes. An invitation SHALL authorise enrollment of at most one Add-in credential identity; replacement or cancellation SHALL invalidate the previous pending invitation. Invitation issuance MUST require owner authentication or the installation's protected local setup boundary. The invitation MUST NOT itself authorise workbook operations or MCP control, and the relay MUST NOT expose an unauthenticated permanent-secret discovery endpoint.

#### Scenario: Fresh approved setup

- **WHEN** the owner approves first connection in the setup wizard
- **THEN** one bounded-lifetime invitation for that installation becomes available to the personalised Add-in launch

#### Scenario: Arbitrary page requests an invitation

- **WHEN** a page or unauthenticated process calls invitation issuance without owner authority
- **THEN** no usable invitation or permanent credential is returned, even if the request targets loopback

### Requirement: Secure no-copy enrollment

The system SHALL convey the invitation to the intended Excel taskpane without requiring key entry or clipboard copying. Enrollment SHALL use the installation's verified HTTPS endpoint, a bounded structured POST request, and the exact configured browser origin. Requests with absent, malformed, or foreign browser origins, invalid invitations, oversized bodies, or unsupported methods SHALL fail without creating credentials. The bootstrap surface MUST NOT accept development-origin exceptions, bypass TLS, or reveal the owner's permanent MCP credential. Neither invitations nor permanent credentials SHALL be stored in workbook settings, compiled assets, command-line arguments, ordinary logs, or shareable diagnostics.

#### Scenario: First taskpane activation

- **WHEN** the user opens the personalised Add-in in Excel while its invitation is valid and HTTPS is trusted
- **THEN** the taskpane completes enrollment and registers its workbook without asking the user for a key

#### Scenario: Foreign or missing origin

- **WHEN** enrollment is attempted with a valid invitation but a foreign or absent Origin header
- **THEN** it is denied and the invitation is not consumed

#### Scenario: Referrer suppression in Excel WebKit

- **WHEN** the managed taskpane sends enrollment or credential-status POSTs while suppressing referrers
- **THEN** its request mode preserves the browser's exact configured Origin rather than producing an opaque null Origin
- **AND** no referrer is sent, redirects remain refused, and absent/null/foreign Origin requests remain denied by the server

#### Scenario: No key in workbook

- **WHEN** a paired workbook is saved or copied
- **THEN** its persisted workbook settings do not contain the invitation, Add-in credential, or owner MCP credential

### Requirement: Separate Add-in authority

Enrollment SHALL establish an unpredictable persistent credential scoped to Add-in transport and its required recovery exchange. That credential MUST NOT authenticate MCP control commands, client registration, setup administration, invitation issuance, or signing-key access. The owner credential used by existing local MCP subprocesses SHALL remain independent. Revocation SHALL survive relay restarts and fail closed on corrupt authentication state.

#### Scenario: Add-in credential used for MCP command

- **WHEN** an enrolled Add-in credential is submitted to a control or setup-administration endpoint
- **THEN** the request is rejected without workbook execution or disclosure of owner credentials

#### Scenario: Valid legacy manual pairing

- **WHEN** an existing manual installation uses its already-valid owner pairing credential
- **THEN** the existing authenticated workflow remains compatible without forced migration or recovery-key rotation

### Requirement: One enrollment despite retries and restarts

Invitation claiming and credential registration SHALL be atomic and durable before success is acknowledged. Concurrent enrollments MUST establish at most one credential identity per invitation. Lost responses SHALL be recoverable by proving possession of the same enrolled credential, without disclosure of a credential to a different claimant or issuance of a second identity. Consumed, expired, cancelled, or revoked invitations SHALL remain unusable after a relay restart.

#### Scenario: Concurrent claimants

- **WHEN** two different credential identities attempt to redeem the same invitation concurrently
- **THEN** only one identity is enrolled and the other is denied

#### Scenario: Response lost after commit

- **WHEN** enrollment is durably committed but the success response is lost
- **THEN** the original taskpane can confirm enrollment using its retained credential without manual key copying, while a different claimant cannot enroll

#### Scenario: Relay restarts after invitation consumption

- **WHEN** the relay restarts after successfully enrolling an invitation
- **THEN** that invitation cannot enroll another credential and the existing enrolled credential remains valid

### Requirement: Profile persistence and normal workbook activation

The taskpane SHALL retain its credential only in storage scoped to the local relay origin and the user's Excel profile, validate persistence rather than infer it from an API's existence, and reconnect on later activation without using a stale manifest invitation when a valid credential exists. Opening taskpanes in additional workbooks in the same supported profile SHALL not require new key entry. Blocked or cleared storage, a changed origin, a revoked credential, and an expired invitation SHALL be distinguished from a healthy persistent pairing and SHALL direct the user to the code-confirmed connection or, where that cannot help, to the wizard's no-copy re-pairing action.

#### Scenario: Consistent branding without resetting pairing

- **WHEN** the Add-in uses the approved Excel MCP name and local 32/64 pixel variants of the selected application icon
- **THEN** its manifest and panel expose that branding without changing its installation-owned ID, endpoint, storage keys or credentials
- **AND** the exact previous generated manifest remains readable only with the existing private ownership and native identity proofs; status/no-op does not rewrite it, and explicit manifest refresh uses the new format
- **AND** hybrid or edited manifests and foreign icon URLs remain rejected

#### Scenario: Another workbook in the same profile

- **WHEN** a paired user opens the Add-in in another workbook using the same supported Excel profile and origin
- **THEN** its saved credential is reused and a separate workbook session is registered without asking for a pairing key

#### Scenario: Invitation expired before first activation

- **WHEN** the user first opens the Add-in after the invitation expires and has no valid saved credential
- **THEN** the taskpane shows a short code for confirmation in the wizard, without returning to manual key entry as the normal setup path
- **AND** with a service that does not support codes it explains expiry and asks the user to repeat connection from the wizard

#### Scenario: Profile storage unavailable

- **WHEN** the taskpane cannot safely retain a credential in the Excel profile
- **THEN** it reports that persistent setup is incomplete and does not promise reconnect or cross-workbook key reuse

### Requirement: No-copy re-pairing and revocation

The wizard SHALL provide an explicit repeat-connection action that renews the launch invitation without changing the owner's MCP credential, valid certificates, endpoint, or recovery keyring. Merely adding an MCP client SHALL not initiate re-pairing. The user SHALL be able to revoke an enrolled Add-in credential; revoked credentials MUST no longer establish or continue Add-in transport, and dependent session access SHALL be closed or marked disconnected safely without replaying uncertain operations.

#### Scenario: Repeat connection after cleared profile

- **WHEN** the user requests repeat connection because the Excel profile credential was cleared
- **THEN** the wizard issues a fresh invitation and explains how to reload the owned Add-in launch, with no secret display or clipboard step

#### Scenario: Credential revoked while connected

- **WHEN** the owner revokes the credential used by an active taskpane
- **THEN** its transport is stopped, dependent workbooks become disconnected, and outstanding mutation outcomes are preserved for status/recovery checks rather than replayed

#### Scenario: Saved key is no longer accepted

- **WHEN** the relay refuses the saved profile key as revoked or unknown
- **THEN** the pane offers `Подключить заново`, and only that explicit press discards exactly the refused key and connects again by a waiting invitation or by a code

### Requirement: Connection confirmed by a short code

A taskpane that has no usable invitation SHALL be able to ask for connection with its own newly generated or retained pending credential. The request SHALL use the exact configured browser origin, grant no authority, change no durable state and return only a random four-digit code. The relay SHALL keep at most one such request, in memory only, bound to the digest of its credential, and SHALL forget it ninety seconds after the panel last asked. Connection SHALL require an owner-authenticated approval naming exactly the waiting digest and its code; it SHALL then be recorded durably as one issued and consumed invitation whose secret never leaves the relay. The request MUST NOT be approved automatically. The credential SHALL NOT appear in any response, status, report or log; the code SHALL NOT appear in logs or the saved journal.

#### Scenario: Panel connected without restarting Excel

- **WHEN** a panel without a usable invitation is open and the user confirms in the wizard the same code the panel shows
- **THEN** the panel connects by itself within seconds, without an Excel restart, a new manifest or a deadline

#### Scenario: Another code or key

- **WHEN** an approval names a different code or digest, or the request has expired or been replaced
- **THEN** it is denied and no credential is registered

#### Scenario: Second panel key while one waits

- **WHEN** another credential asks while a request is alive
- **THEN** it receives no code and the waiting request, its code and its digest stay unchanged

#### Scenario: Service without codes

- **WHEN** the panel talks to a running service that does not know this request
- **THEN** it falls back to the invitation instructions and reports no success
