# Narrow macOS SSL trust helper

This is the task 3.2/7.5 native boundary, not an accepted public installer or a standalone
user command. `LocalMacSSLTrustNative` derives the exact executable
`Contents/MacOS/excel-mcp-trust` from the protected installation's app bundle.
The helper is included in reproducible local-test app bundles. Go workflow and
GUI integration are implemented; full live and public artifact acceptance
remain open. Users need no Swift or
Go toolchains.

The helper takes no command-line arguments. A single bounded, versioned JSON
request arrives on stdin; the reply is bounded JSON on stdout. The only actions
are `observe`, `apply_ssl` and `remove_ssl`. Requests contain public CA/leaf DER,
an exact target and (for writes) before-proof and action-specific explicit consent. No password, private
key, executable path, shell action or certificate-file contents are returned.
The certificate stamp path is a binding value, not a path opened by this helper.
Only the owner engine may treat a locally validated request as consent; reading
the same JSON from untrusted IPC must never grant authority.

`SecurityTrustNative` selects the current user's native default keychain and
refuses paths outside that user's `Library/Keychains`, symlink components or
unsafe ownership/modes. It queries/imports only public certificate objects and
matches exact DER; proof includes the native persistent reference and canonical
trust-settings digest. It checks user/admin/system domains, projects all policy
constraints without dropping unknown fields, and evaluates the exact IP SSL
chain with normal system trust and network fetching disabled. Import alone is
not success; no explicit trust anchors or TLS exceptions are supplied.

The native policy-name metadata key `kSecTrustSettingsPolicyName` is accepted
only with the exact `sslServer` value and the required SSL-server, 127.0.0.1,
trustRoot policy shape. Unknown names/types, foreign/client policies and extra
constraints remain refusal conditions. Regression vectors use real in-memory
SecPolicy objects. A read-only observation of the owner's already-present rule
confirms this projection fix; it does not reconstruct a lost write receipt or
grant ownership of that record.

The write is exactly one SSL-server/127.0.0.1/trustRoot rule for the exact
installation CA in the user trust domain. The operating system owns any
authorisation prompt. `remove_ssl` separately removes only the exact owned
user-domain SSL record, never a certificate or private key. This process never
collects a password, restores a whole trust domain, retries a lost reply, or touches another
certificate. Before/after export hashes also check unrelated user trust entries.

Apple's setter replaces the existing settings for this certificate and has no
atomic compare-and-set across the OS prompt. The separately approved restriction
is therefore mandatory: **do not concurrently edit trust for this certificate
during authorisation**. The implemented wizard displays it. Before/after checks
do not constitute a global Keychain lock; uncertainty is retained for explicit
reconciliation rather than automatic replay or rollback.

## Developer compile and fixture checks

Use an existing/new project-owned build directory, for example `.build/bin`:

```sh
mkdir -p .build/bin
swiftc -target arm64-apple-macos13 -module-cache-path "$PWD/.cache/swift-module-cache" \
  native/macos/ssl-trust/TrustBoundary.swift native/macos/ssl-trust/main.swift \
  -o .build/bin/excel-mcp-trust
swiftc -target x86_64-apple-macos13 -module-cache-path "$PWD/.cache/swift-module-cache" \
  native/macos/ssl-trust/TrustBoundary.swift native/macos/ssl-trust/main.swift \
  -o .build/bin/excel-mcp-trust-amd64
swiftc -target arm64-apple-macos13 -module-cache-path "$PWD/.cache/swift-module-cache" \
  native/macos/ssl-trust/TrustBoundary.swift tests/setup/mac-ssl-adapter-test.swift \
  -o .build/bin/mac-ssl-adapter-test
.build/bin/mac-ssl-adapter-test
swiftc -target arm64-apple-macos13 -module-cache-path "$PWD/.cache/swift-module-cache" \
  native/macos/ssl-trust/TrustBoundary.swift tests/setup/mac-ssl-removal-test.swift \
  -o .build/bin/mac-ssl-removal-test
.build/bin/mac-ssl-removal-test
```

Select the fixture executable's architecture for the host. SDK deprecation
warnings for legacy default-keychain/interaction APIs are expected; they are
not hidden. Compile success on macOS 26 does not prove runtime support on the
declared macOS 13 deployment target or a clean user profile.

The fixture executable never constructs `SecurityTrustNative` or opens a
Keychain. It uses in-memory native capabilities, real in-memory `SecPolicy`
objects and ordinary temporary path fixtures. Go process-budget tests execute a
test-only child, not this helper. Do not send a valid production request to the
real helper as a routine developer test: actual import/trust changes require
separate exact-certificate consent and an isolated acceptance environment.

Positive native import/removal/authorisation, locked/custom keychains, actual system
trust proof and Excel HTTPS must still be covered by live acceptance; fixture
success does not close those gates. See [verification](../../../docs/mac-setup-verification.md).
