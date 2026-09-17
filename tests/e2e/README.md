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
go test -tags excelintegration ./tests/e2e -v
```

The copy test writes only `A30:F32` in the named disposable workbook. It verifies
that a value beginning with `=` stays a value, that native fill right/down
adjusts relative references while preserving `$A$30`, and that Excel returns
the computed results.

The structure test uses rows 100-101 and columns A-B/J-L, but its native
insert/delete actions temporarily shift an entire row or column. It verifies that
Excel updates formula references on insert, restores them on the matching delete,
and returns explicit `SHEET_NOT_FOUND` and `RANGE_INVALID` errors. Always run it
in a new disposable workbook with no important data.

The delete-recovery probe independently exercises sheet, row, and column deletion.
For each kind it verifies the fail-closed preview, performs the natural inverse
(recreate the sheet or insert the deleted axis), restores the deleted value, and
then proves that an external formula still contains `#REF!`. These negative Mac
results are the gate that keeps `restore_supported: false`; a future recovery
design must replace the candidate and make the corresponding probe positive
before that operation kind can advertise automatic restore.
