# Excel for Mac object capability matrix

This matrix is generated from the public `modify_object` contract and is
verified by `TestObjectCapabilityMatrix` through the real MCP -> relay -> Add-in
-> Excel route. A row is marked verified only after a successful run on the
recorded host version.

## Verification environment

- Platform: macOS arm64, 2026-09-25
- Excel for Mac: 16.113.1 (26091740)
- Office.js host: taskpane `_host_Info` reported `Excel$Mac$16.01`; the exact
  Office.js runtime version was not separately measured.
- Workbook: new disposable, unsaved `Книга1`; repeated on a separate new `Книга2` during the 2026-09-25 Mac suite.
- Test: `go test -tags excelintegration ./tests/e2e -run TestObjectCapabilityMatrix -v -count=1` — PASS on both runs, all six subtests.

`PASS` below means the concrete variant asserted by this test passed through
MCP → relay → Add-in → Excel. It does not certify other variants of the same
schema action; those remain explicitly untested.

The complete 81-name chart-type inventory and per-type verification checklist
is in [chart-type-mac-checklist.md](../../docs/chart-type-mac-checklist.md).
On 2026-09-27, `TestObjectCapabilityMatrix` passed again in disposable
`Книга8` on Excel for Mac 16.113.2 (26092012): all six object subtests,
including delete preview and non-mutating capability/argument rejections,
passed through the live MCP → relay → Add-in → Excel route. This workbook
had already been used for the separate chart-type diagnostic, so this is a
regression run, not a new clean-workbook acceptance run.

`TestChartTypeSampleMac` is a separate ten-type Mac probe. On 2026-09-27,
using a new disposable `Книга7` on Excel for Mac 16.113.2 (26092012), all
ten native types passed create, list, non-mutating delete preview, and
confirmed delete. Line-to-type update passed for `BarStacked`, `Pie`,
`XYScatter`, `Area`, `Doughnut`, and `Radar`; `Histogram`, `Boxwhisker`,
`Treemap`, and `Funnel` returned `OFFICEJS_ERROR` on update, with no observed
change in list metadata. The overall test process therefore failed in four
subtests. The underlying host error details were captured in the later run
described below.
These results cover a selected sample, not a statistical estimate or a
completion of OpenSpec task 11.6; see the checklist for per-type outcomes.

The ten-type diagnostic was repeated in disposable `Книга8` after installing
SSL-only trust for the local test certificate. Its result was identical:
six type updates passed, while Line → Histogram/Boxwhisker/Treemap/Funnel
returned `OFFICEJS_ERROR` with underlying `RichApi.Error` and the localized
host message “Аргумент недопустим, отсутствует или имеет неправильный формат.”
Each rejected update left the chart list metadata unchanged. A Mac-specific
preflight fallback for these four types has been proposed to the owner but
is not yet implemented.

The expanded harness ran on 2026-09-26 in a separate unsaved `Книга3` on
Excel for Mac 16.113.2 (26092012). Five object subtests passed: table,
PivotTable, named range, conditional format, and data validation. The chart
subtest passed create/list and a line-to-clustered-column update, then failed
on clustered-column-to-waterfall update with Office.js `InvalidArgument`; the
chart delete assertions were therefore not reached in this run. This is a
partial live run, not a complete matrix PASS.

After the user-approved Mac-only preflight fallback, the expanded test was
repeated in a fresh unsaved `Книга2` on the same Excel build: all six subtests
and all data-validation variants passed. An update to Waterfall now returns
`API_NOT_SUPPORTED` before `Excel.run`, and list metadata proves the original
chart was unchanged. Creating and then deleting a separate native Waterfall
chart succeeded. The earlier host-level `InvalidArgument` remains recorded
above as the reason for this capability limit.

At 2026-09-26T09:32:14.039Z, the taskpane loaded the Office.js script from
`https://appsforoffice.microsoft.com/lib/1/hosted/office.js`. Runtime probes
returned `true` for ExcelApi 1.5, 1.6, 1.7, 1.8, 1.9, 1.13, 1.15 and 1.17.
These are requirement-set results, not a separately versioned Office.js
runtime. A direct host probe confirmed that creating a Waterfall chart works,
while changing an existing Line chart to Waterfall fails with
`RichApi.Error` / `InvalidArgument`; ExcelApi 1.9 alone is insufficient to
advertise that update path on this Mac build.

## Matrix

| Object | Action / field group | Minimum ExcelApi enforced by adapter | Expected result | Live result |
| --- | --- | --- | --- | --- |
| Table | list | native table API | supported | PASS: created table appears, deleted table absent |
| Table | create | native table API | supported | PASS: headered `A200:B204` |
| Table | update headers | native table API | supported | PASS 2026-09-26: true → false → true |
| Table | update source range | 1.13 | supported | PASS: resized to `A200:B205` |
| Table | delete with preview | native table API | supported; restore unavailable | PASS 2026-09-26: preview non-mutating, `restore_supported: false` before and after delete |
| Chart | list | 1.7 | supported | PASS: created chart appears, deleted chart absent |
| Chart | create | 1.7 (`waterfall` needs 1.9) | supported | PASS 2026-09-26: line and native Waterfall from `D200:E205` |
| Chart | update source/type/title/position/size | 1.7 (`waterfall` needs 1.9) | supported without duplicate, except Mac Waterfall update | PASS 2026-09-26: line → clustered column with new source/title/geometry; Waterfall update returns `API_NOT_SUPPORTED` without changing chart metadata |
| Chart | delete with preview | 1.7 | supported; restore unavailable | PASS 2026-09-26: both charts previewed/deleted; `restore_supported: false` before and after delete |
| PivotTable | list | 1.5 | supported and returns capability flags | PASS 2026-09-26: capability flags asserted; created pivot appears, deleted pivot absent |
| PivotTable | create | 1.8 | supported | PASS: `H200:J205` → `M200` |
| PivotTable | inspect | 1.8; source metadata needs 1.15 | supported, with explicit metadata availability | PASS 2026-09-26: source availability and reference asserted |
| PivotTable | refresh | 1.5 | supported | PASS: refresh command |
| PivotTable | update source | no production Office.js replacement API | `API_NOT_SUPPORTED`, no mutation | PASS 2026-09-26: `API_NOT_SUPPORTED`, identity/source baseline unchanged |
| PivotTable | delete with preview | 1.8 | supported; restore unavailable | PASS 2026-09-26: preview non-mutating, `restore_supported: false` before and after delete |
| Named range | list | native named-item API | supported | PASS: created name appears, deleted name absent |
| Named range | create | native named-item API | supported for range or range-resolving formula | PASS 2026-09-26: range and formula variants |
| Named range | update | 1.7 | supported | PASS: `T200:T204` → `T201:T205` |
| Named range | delete with preview | native named-item API | supported; restore unavailable | PASS 2026-09-26: preview non-mutating, `restore_supported: false` before and after delete |
| Conditional format | list | 1.6 | `API_NOT_SUPPORTED` by public adapter | PASS: `API_NOT_SUPPORTED` |
| Conditional format | create | 1.6 | supported for custom/cell-value rules | PASS 2026-09-26: custom and cell-value variants |
| Conditional format | update rule/format | 1.6 | supported without replacement | PASS: custom rule and format updated |
| Conditional format | move range | 1.17 | supported | PASS: `V200:V205` → `W200:W205` |
| Conditional format | delete with preview | 1.6 | supported by native id; restore unavailable | PASS 2026-09-26: `restore_supported: false` before and after delete |
| Data validation | list | 1.8 | `API_NOT_SUPPORTED` by public adapter | PASS: `API_NOT_SUPPORTED` |
| Data validation | create | 1.8 | supported for allowlisted rules | PASS 2026-09-26: list, whole-number, custom, decimal and text-length variants |
| Data validation | update rule | 1.8 | supported on the same target range | PASS: list → whole-number rule |
| Data validation | move range | 1.8 | `INVALID_ARGUMENTS`; target identity is its qualified range | PASS 2026-09-26: rejected; source remains and target has no validation |
| Data validation | delete with preview | 1.8 | supported by qualified range; restore unavailable | PASS 2026-09-26: `restore_supported: false` before and after delete |

`inspect` and `refresh` are intentionally valid only for PivotTable in the
public schema. They are therefore not runtime actions for the other object
types and are rejected at the schema boundary before Office.js execution.
