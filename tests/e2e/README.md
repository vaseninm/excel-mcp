# Excel for Mac integration tests

These tests are opt-in because they require a paired, sideloaded taskpane in a
disposable workbook. The normal production taskpane does not publish
`copy_range` until copy-specific recovery is implemented.

Build the taskpane with
`VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE=1`, serve it through the local HTTPS
relay, open the installed add-in in a new blank workbook, and run:

```sh
EXCEL_LIVE_MCP_E2E_RELAY=https://127.0.0.1:3000 \
EXCEL_LIVE_MCP_E2E_STATE_DIR=/absolute/path/to/state \
EXCEL_LIVE_MCP_E2E_TLS_CA=/absolute/path/to/localhost.crt \
EXCEL_LIVE_MCP_E2E_WORKBOOK=Book1 \
go test -tags excelintegration ./tests/e2e -run TestNativeCopyRangeFormulaSemantics -v
```

The test writes only `A30:F32` in the named disposable workbook. It verifies that
a value beginning with `=` stays a value, that native fill right/down adjusts
relative references while preserving `$A$30`, and that Excel returns the
computed results.
