# Mac setup feasibility probes

These diagnostics support tasks 1.1–1.4 of `simplify-mac-user-setup`.
They are not a user installer, and passing unit tests does not establish live
Excel or system-trust acceptance. The Go fixture generator is not linked into
`cmd/excel-live-mcp`.

## Fragment and profile-storage probe

Build the Add-in with the explicit diagnostic flag:

```sh
cd addin
VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE=1 npm run build
node --test tests/setup-integration-probe.test.mjs
```

The diagnostic entry replaces the normal taskpane. It never starts pairing or
transport, calls `Excel.run`, or reads/writes workbook data. The page accepts
only two public fragments:

```text
#setup-probe=excel-live-mcp-setup-probe-v1.a
#setup-probe=excel-live-mcp-setup-probe-v1.b
```

The page removes the fragment using `history.replaceState`, verifies that the
hash is gone, then accesses only `excel-live-mcp:setup-probe:v1` in profile
localStorage. Unknown fragment/key values and exception text are not echoed.
Unexpected stored content is neither overwritten nor deleted. The cleanup
button removes only this test key after checking its content, then verifies
removal. `excel_runtime_available` is a snapshot at diagnostic mount time, not
proof of an Office.js request completing.

The shared HTML preserves native `replaceState`/`pushState` around the
synchronous Office.js load, which otherwise nulls them. See Microsoft's
[Office.js history workaround](https://learn.microsoft.com/en-us/office/dev/add-ins/develop/referencing-the-javascript-api-for-office-library-from-its-cdn#officejs-specific-web-api-behavior).
Regression tests are in `addin/tests/office-history.test.mjs`; the temporary
cache contains only native function references and is deleted after restore.

Live procedure, requiring permission for the exact manifest and disposable
books:

1. Record Excel/macOS versions and the hashes of existing manifests. Use a new
   diagnostic filename/ID, not an existing manifest. Use already-approved TLS
   or obtain separate permission for an exact certificate/trust change.
2. Serve the diagnostic build on the agreed loopback endpoint. Put marker A in
   `SourceLocation` of the separate owner-only WEF manifest. Fully restarting
   Excel may be necessary; the user must save their own books first. Do not
   force-close other books or clear Office caches.
3. In the first new blank book open the exact diagnostic tile. Record the
   fixed-status report: `fragment=marker_a`, `history=cleared`,
   `storage=written`, `readback=marker_a` on a clean test key.
   On the observed Excel 16.113.3 gallery, a tile marked disabled in AX could
   still be activated with the ordinary keyboard route: search for the exact
   diagnostic name, Tab to the developer section, Tab to that tile, Return.
   Inspect the current visible/focused target before activation; do not reuse
   stale AX indices or activate another Add-in. This is an observed host route,
   not a guarantee for every Excel version.
4. Close/reopen that taskpane and record reuse. Update only the owned diagnostic
   manifest to marker B (and its version), reload through the supported host
   flow, then open the pane in a second new blank book. It must receive marker
   B but reuse stored marker A. Record any restart needed for manifest refresh
   separately from profile-storage behavior.
5. Use the probe's cleanup button, verify `test_marker_cleanup: cleared`, and
   close only the two disposable books without saving. Remove only the created
   diagnostic manifest and stop only the test relay. Restore the default Add-in
   build and verify existing-manifest hashes. Retain approved certificates.

If fragment cleanup, persistence/reuse, or manifest refresh is unverified, leave
task 1.2 open. A browser preview is not an Excel WebView acceptance result.

## Diagnostic certificate generator

From the repository root, choose a **new absolute directory**, with an existing
non-symlink parent that is not group/other writable:

```sh
GOTOOLCHAIN=local GOCACHE="$PWD/.cache/go-build" go test -race ./tests/setup/...
GOTOOLCHAIN=local GOCACHE="$PWD/.cache/go-build" go run ./tests/setup/certprobe \
  --output-dir "$PWD/.cache/setup-cert-probe-<unique-run>"
```

The generator never overwrites an existing output directory. It creates mode
0700 directories and mode 0600 files; private keys are in this directory only.
Its stdout report contains only the root CN, SHA-256 fingerprint, validity,
probe identifier, and `trust_store_changed=false`. Do not print key files.

The unique P-256 diagnostic root and all leaves expire after 30 days. The root
has serverAuth EKU, path length zero, and critical constraints allowing only the
127.0.0.1/32 IP and localhost DNS namespace. Fixtures include a valid leaf, a
replacement leaf, and deliberately invalid external DNS/IP, clientAuth-only,
and subordinate-CA chains. Diagnostic validity is not the production CA policy.

## Read-only macOS trust evaluator

```sh
swiftc -module-cache-path "$PWD/.cache/swift-module-cache" \
  tests/setup/mac-trust-probe.swift -o "$PWD/.build/bin/mac-trust-probe"
.build/bin/mac-trust-probe "$PWD/.cache/setup-cert-probe-<unique-run>" explicit-anchor
```

This uses Security.framework with network fetching disabled. It never imports
certificates or writes trust settings. `explicit-anchor` affects only its
individual `SecTrust` objects and **does not prove SSL-only system trust**. It
expects the two valid SSL chains to pass and external DNS/IP, wrong-purpose,
sub-CA, and code-signing cases to fail. Exit codes: 0 all expectations matched,
1 mismatch, 2 input/API failure. Only numeric trust errors are reported.

A sandbox unable to reach macOS trustd can return the same internal error for
all cases. Run this read-only diagnostic with the required local execution
permission before treating that as a certificate-policy failure.

After explicit approval of the exact root fingerprint and cleanup policy,
task 1.4 can install **user-domain SSL-only** trust and run:

```sh
.build/bin/mac-trust-probe "$PWD/.cache/setup-cert-probe-<unique-run>" system
```

`system` supplies no explicit anchors. In addition to the previous cases,
basic-X.509 evaluation must fail. Actual Excel WebView HTTPS, replacement-leaf
HTTPS without a new trust prompt, exact installed fingerprint, and trust scope
must be recorded separately. Do not infer these from explicit-anchor tests or
use broad trust to get a passing result. Importing into Keychain alone does not
establish effective trust. Do not delete any existing approved certificate or
change unrelated trust settings.

For the original/replacement-leaf WebView check, use a separately approved
isolated relay and one disposable blank book. Record the actual original peer
fingerprint and native pane report. Close only that pane, stop only the own
relay, verify the endpoint is free and start the same isolated binary/assets/
state with the prepared replacement leaf from the same approved CA. Confirm
the new peer fingerprint, reopen the exact pane and record its fresh report and
any trust prompt. Do not change trust or substitute a cached different Add-in
to force success. Use the narrow marker cleanup button, visibly discard only
the test book, retire only the own manifest recoverably and stop the test relay.
Retain or remove the exact diagnostic CA only according to its separate consent.

The eight system-policy cases and two native WebView loads were observed on
2026-10-02; both early live gates and their cleanup now pass. Production trust
installation/renewal and clean-user installation remain open. The negative
system-policy cases are not negative WebView requests to external destinations.

Evidence: [Mac setup feasibility report](../../docs/mac-setup-feasibility.md).
Regression results: [Mac setup verification](../../docs/mac-setup-verification.md).

## Integrated setup acceptance (9.x)

The completed early feasibility gates above do not close the later clean-user
installer/client/lifecycle gates. Current local-test user steps are in the
[Mac guide](../../docs/mac-user-setup-draft.md); remaining live and public-release
boundaries are in the [compatibility report](../../docs/mac-setup-release-status.md).
Native GUI fixtures and production packaging are described in
[GUI coverage](../../docs/mac-setup-gui-coverage.md).

Full automatic 9.1 verification is recorded separately, with failed/pending
runs preserved. Do not run a valid production trust helper request or managed
first install on this developer profile merely to turn a fixture PASS into
host evidence. 9.2–9.5 need an agreed isolated clean user/VM, exact disposable
books/clients/resources, separate SSL/erase decisions and an agreed cleanup.

## Native SSL adapter fixtures (task 3.2)

`mac-ssl-adapter-test.swift` is a separate pure native-capability/policy/JSON/path
fixture. It never constructs the real Security.framework trust writer, opens a
Keychain, imports a certificate or changes trust. Compile/run instructions and
the approved no-concurrent-edit restriction are in
[the native helper README](../../native/macos/ssl-trust/README.md).

The Go `TestMac*`, `TestLocalMac*` and `TestJournalledMacSSLTrust*` cases verify
target/consent scope, exact public bundle/helper ownership, outcome journalling
and bounded child execution. The child is a test-only executable, not the native
trust helper. `FuzzMacTrustHelperResponse` decodes only in-memory bytes.
These checks are not live clean-user/OS authorisation/Excel acceptance. Valid
requests to the production helper require separate exact-target permission;
ordinary regression tests must not install a CA to obtain a positive result.
