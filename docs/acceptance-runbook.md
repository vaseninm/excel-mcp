# Mac MVP acceptance runbook

Этот протокол соответствует 20 пунктам [исходного ТЗ](../excel-live-mcp-tz.md) и **не является отметкой о прохождении**. Тестировать только две новые disposable workbook без пользовательских данных. Фиксировать версию macOS, точный Excel build, Office.js CDN URL и время проверки, результаты `ExcelApi` requirement-set probes, commit, SHA-256 бинарника, сертификат/origin и точные session ids (не pairing secret). Значение `_host_Info` — версия Office host, не отдельная версия обновляемой библиотеки Office.js. Два окна Excel и действия глазами подтверждаются отдельно от MCP result.

| № | Действие и наблюдаемое условие | Статус/gate |
| --- | --- | --- |
| 1 | Открыть Excel Desktop for Mac; зафиксировать версию. | Live check |
| 2 | Открыть первую новую книгу, затем вторую новую книгу с отличимыми данными. | Live check |
| 3 | Sideload Add-in в обе книги; обе панели показывают connected state. | Live check |
| 4 | Запустить `init`, `serve`, затем `mcp`; `doctor` даёт все `PASS`. | Live check |
| 5 | Подключить stdio MCP к Codex; `tools/list` совпадает с заявленным CLI API. | Live check |
| 6 | Попросить Codex показать листы первой книги; не давать ему угадывать session по имени. | Live check |
| 7 | Проверить `list_workbooks`/`get_workbook_context` и фактические имена листов в Excel. | Live check |
| 8 | Выделить небольшой заполненный диапазон мышью. | Live check |
| 9 | Попросить показать текущее выделение через `get_selection`. | Live check |
| 10 | Сверить значения и точные формулы, включая отдельный literal `=text`. | Live check |
| 11 | Попросить записать `=SUM(B2:B9)` в `B10` через `set_range` с новым `operation_id`. | Live check |
| 12 | Проверить formula bar, computed value и `get_operation_status`; не считать один MCP success достаточным. | Live check |
| 13 | Попросить протянуть формулу вправо до `M10` через поддержанный native copy/fill path. | **Blocked:** `copy_range` не опубликован в production CLI. |
| 14 | Сверить relative references и computed values во всех целевых ячейках. | Зависит от 13. |
| 15 | Попросить bold + gray fill `A1:M1` и autofit columns через `set_range` с новым id. | Live check |
| 16 | Визуально сверить форматирование, размеры колонок и ответ. | Live check |
| 17 | Создать новый лист через `modify_sheet`, сверить точную книгу/session. | **Blocked:** handler есть в Add-in, но не опубликован в CLI по решению пользователя. |
| 18 | Создать chart через `modify_object`, проверить отсутствие дубликата и вид в Excel. | **Blocked:** handler есть в Add-in, но не опубликован в CLI по решению пользователя. |
| 19 | Переключиться между двумя одновременно открытыми книгами через `switch_workbook`, прочитать разные контрольные ячейки и проверить отсутствие cross-book mutation. | Live check |
| 20 | Восстановить одну поддерживаемую запись `set_range` только при `restore_supported: true`, затем визуально и адресным чтением сверить точный исходный текст формулы/формат. | Live check |

Для каждой строки записывать `pass`/`fail`/`blocked` и краткое evidence (ответ инструмента без секретов, адрес проверенной ячейки, визуальное наблюдение). Не считать ошибку инструмента прохождением. Любая mutation с `unknown` требует [ручной проверки](operation-recovery.md); нельзя создавать новый operation id для повтора. Не использовать integration-only test wiring как замену реальному публичному `tools/list`: это скрыло бы пробел шага 13/17/18.

После согласованной публикации нужных инструментов, успешных Mac capability tests и выполнения всех 20 строк можно закрывать OpenSpec 13.3. До этого итог MVP — **не принят**.
