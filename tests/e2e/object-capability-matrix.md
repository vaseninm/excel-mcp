# Excel for Mac object capability matrix

This matrix is generated from the public `modify_object` contract and is
verified by `TestObjectCapabilityMatrix` through the real MCP -> relay -> Add-in
-> Excel route. A row is marked verified only after a successful run on the
recorded host version.

## Verification environment

- Platform: pending live run
- Excel for Mac: pending live run
- Office.js host: pending live run
- Workbook: new disposable workbook
- Test: `go test -tags excelintegration ./tests/e2e -run TestObjectCapabilityMatrix -v`

## Matrix

| Object | Action / field group | Minimum ExcelApi enforced by adapter | Expected result | Live result |
| --- | --- | --- | --- | --- |
| Table | list | native table API | supported | pending |
| Table | create | native table API | supported | pending |
| Table | update headers | native table API | supported | pending |
| Table | update source range | 1.13 | supported | pending |
| Table | delete with preview | native table API | supported; restore unavailable | pending |
| Chart | list | 1.7 | supported | pending |
| Chart | create | 1.7 | supported | pending |
| Chart | update source/type/title/position/size | 1.7 (`waterfall` and newer types need 1.9) | supported without duplicate | pending |
| Chart | delete with preview | 1.7 | supported; restore unavailable | pending |
| PivotTable | list | 1.5 | supported and returns capability flags | pending |
| PivotTable | create | 1.8 | supported | pending |
| PivotTable | inspect | 1.8; source metadata needs 1.15 | supported, with explicit metadata availability | pending |
| PivotTable | refresh | 1.5 | supported | pending |
| PivotTable | update source | no production Office.js replacement API | `API_NOT_SUPPORTED`, no mutation | pending |
| PivotTable | delete with preview | 1.8 | supported; restore unavailable | pending |
| Named range | list | native named-item API | supported | pending |
| Named range | create | native named-item API | supported for range or range-resolving formula | pending |
| Named range | update | 1.7 | supported | pending |
| Named range | delete with preview | native named-item API | supported; restore unavailable | pending |
| Conditional format | list | 1.6 | `API_NOT_SUPPORTED` by public adapter | pending |
| Conditional format | create | 1.6 | supported for custom/cell-value rules | pending |
| Conditional format | update rule/format | 1.6 | supported without replacement | pending |
| Conditional format | move range | 1.17 | supported | pending |
| Conditional format | delete with preview | 1.6 | supported by native id; restore unavailable | pending |
| Data validation | list | 1.8 | `API_NOT_SUPPORTED` by public adapter | pending |
| Data validation | create | 1.8 | supported for allowlisted rules | pending |
| Data validation | update rule | 1.8 | supported on the same target range | pending |
| Data validation | move range | 1.8 | `INVALID_ARGUMENTS`; target identity is its qualified range | pending |
| Data validation | delete with preview | 1.8 | supported by qualified range; restore unavailable | pending |

`inspect` and `refresh` are intentionally valid only for PivotTable in the
public schema. They are therefore not runtime actions for the other object
types and are rejected at the schema boundary before Office.js execution.
