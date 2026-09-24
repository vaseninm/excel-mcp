# Cross-platform release build

From a checkout with Go 1.26 and Node.js 22.12+ or 24+, install the pinned
dependencies with `npm run setup`, then run:

```sh
npm run crossbuild
```

The command typechecks and builds the production Add-in, checks its Go embedding,
and creates self-contained executables at:

- `.build/release/darwin-arm64/excel-live-mcp`
- `.build/release/darwin-amd64/excel-live-mcp`
- `.build/release/windows-amd64/excel-live-mcp.exe`

`.build/release/manifest.json` records each executable's SHA-256 and the
`addin/package-lock.json` SHA-256. The build disables CGO and variable Go build
metadata and uses read-only Go module resolution. Rebuilding the same source and
locked dependencies should produce the same manifest; compare its SHA-256 before
shipping. The exact Go and Node toolchain versions also need to match for a
strict byte-for-byte comparison.

These are local build artifacts. They are not a public release until the live
Excel acceptance gates, Windows host smoke test, and license/permission review
are complete.
