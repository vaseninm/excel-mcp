# Excel for Mac integration tests

These tests are opt-in because they require a paired, sideloaded taskpane in a
disposable workbook. The normal production taskpane does not publish
`copy_range` until copy-specific recovery is implemented.

Build the taskpane with
`VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE=1` and
`VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS=1`, serve it through the local HTTPS
relay, open the installed add-in in a new blank workbook, and run:

```sh
EXCEL_LIVE_MCP_E2E_RELAY=https://127.0.0.1:3000 \
EXCEL_LIVE_MCP_E2E_STATE_DIR=/absolute/path/to/state \
EXCEL_LIVE_MCP_E2E_TLS_CA=/absolute/path/to/localhost.crt \
EXCEL_LIVE_MCP_E2E_WORKBOOK=Book1 \
EXCEL_LIVE_MCP_E2E_EXCEL_VERSION=actual-version \
EXCEL_LIVE_MCP_E2E_OFFICEJS_VERSION=actual-version \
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

For the public deletion and dropdown tools, build the regular CLI and taskpane,
pair the taskpane in a new disposable workbook and set the environment above.
Use `EXCEL_LIVE_MCP_E2E_BINARY=/absolute/path/to/excel-live-mcp` and run
`go test -tags excelintegration ./tests/e2e -run TestPublicRowDeleteAndListValidation -v`.
This test uses the CLI's actual stdio `tools/list`. It checks preview, deletion
of two whole rows, formula references, replay with the same operation id,
and list creation and replacement with values and formulas preserved.

The public-tool test passed on 2026-11-18 in a new blank Book3 using Excel
16.115 on macOS 26.5.2. It verified replacement of D13:D14 after creating a list
on D12:D13. The native dropdown in D13 showed the replacement choices
`Командный` and `Прочий`, and its formula remained `="Общий"`.

The delete-recovery probe independently exercises sheet, row, and column deletion.
For each kind it verifies the fail-closed preview, performs the natural inverse
(recreate the sheet or insert the deleted axis), restores the deleted value, and
then proves that an external formula still contains `#REF!`. These negative Mac
results are the gate that keeps `restore_supported: false`; a future recovery
design must replace the candidate and make the corresponding probe positive
before that operation kind can advertise automatic restore.

The set-range rollback test uses `A1`, `B10:H10`, `B20`, and `B30` plus one
temporary source sheet. It verifies exact relative, absolute, mixed, and
cross-sheet formulas, blank and formula-like text cells, row/column sizing,
conflict retention, and a fail-closed snapshot-registration error. For the last
case it deliberately replaces the internal recovery worksheet with an empty
same-named worksheet, proves that the target cell is unchanged, and removes the
temporary collision. Run it only in a new disposable workbook.

The object capability test uses rows 200-205 and columns A-X. It creates,
updates, lists/inspects where supported, previews deletion, and deletes tables,
charts, PivotTables, named ranges, conditional formats, and data validation.
It also proves that PivotTable source replacement and list operations for
conditional formatting/data validation fail explicitly. The corresponding
versioned evidence lives in `object-capability-matrix.md`. Run this test alone
with:

```sh
go test -tags excelintegration ./tests/e2e -run TestObjectCapabilityMatrix -v
```

The restricted Office.js test requires both version variables above so its log
is usable as release evidence. It creates a uniquely named temporary sheet,
confirms the exact script through the relay, verifies a native write, proves that
the delete preview is non-mutating, then confirms the exact delete script. The
integration-only handler is absent from a normal production build.
