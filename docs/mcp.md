# `excel-live-mcp mcp`

`mcp` запускает отдельный MCP stdio server и обращается к уже работающему `serve` по authenticated loopback HTTPS. Он не слушает порт, не владеет workbook sessions и не запускает второй relay.

Пример конфигурации MCP-клиента:

```json
{
  "command": "/absolute/path/to/excel-live-mcp",
  "args": ["mcp"]
}
```

По умолчанию relay origin — `https://localhost:3000`, а pairing state ищется в том же пользовательском config directory, что и у `serve`. Параметры:

- `--relay <https-origin>` — loopback HTTPS origin с явным port;
- `--state-dir <path>` — state directory работающего `serve`;
- `--tls-ca <pem>` — дополнительный CA certificate для development/self-signed relay. Без флага используются системные roots.

Если `serve` использует `EXCEL_LIVE_MCP_PAIRING_SECRET`, переменная должна быть передана и `mcp` subprocess. Иначе `mcp` загружает уже существующий owner-only `auth/pairing.json`; он никогда не создаёт pairing state сам. Secret хранится в opaque credential, применяется непосредственно к HTTP request, очищается после завершения stdio и не выводится в stdout/stderr. Loopback HTTP transport не использует environment proxy.

Каждый subprocess помощника в фоне, не задерживая MCP initialize, регистрируется через authenticated relay endpoint и получает новый случайный `client_connection_id`, выданный `serve`. Временная недоступность relay при MCP initialize не завершает stdio process: первый tool call получает structured `WORKBOOK_NOT_CONNECTED`, а следующая попытка может зарегистрироваться после восстановления relay.

`switch_workbook(session)` проверяет, что session подключена, и меняет выбор только текущего stdio-соединения. Новое соединение всегда начинает без выбора. Workbook-bound handlers фиксируют target при приёме вызова: явный `session` имеет приоритет и не меняет сохранённый выбор, а последующий switch не перенаправляет queued/inflight команду.

На текущем этапе CLI публикует 13 инструментов: `list_workbooks`, `switch_workbook`, `get_operation_status`, `get_workbook_context`, `get_selection`, `get_range`, `find`, `inspect_formula`, `set_range`, `delete_rows`, `set_data_validation`, `modify_sheet` и `restore_operation`. Код обработчиков `modify_structure`, `modify_object` и `recalculate` существует в Add-in, но CLI пока их не публикует. `copy_range` ещё ждёт release gate, а `execute_officejs` после пройденной Mac-проверки 12.11 остаётся закрытым до отдельного решения владельца. Отсутствующие инструменты не маскируются placeholder handlers. Доступный набор проверяйте через `tools/list` MCP-клиента, а не по общему списку схем.

## Управление листами

После выбора книги через `switch_workbook` можно вызвать `modify_sheet` для создания листа:

```json
{
  "action": "create",
  "name": "Отчёт",
  "activate": true,
  "operation_id": "create-report-001"
}
```

Имя должно быть уникальным в целевой книге. `activate` по умолчанию равно `true`. При `false` текущий лист сохраняется. Можно передать явный `session`, который имеет приоритет над выбранной книгой только для этого вызова.

Доступны действия `create`, `rename` (с `new_name`), `activate`, `hide`, `unhide` и `delete`. Все исполняющие действия требуют уникальный `operation_id`. Для `delete` без `force: true` возвращается только предпросмотр. После согласования удаления вызов повторяется с тем же именем листа, `force: true` и `operation_id`. Удаление листа не поддерживает автоматическое восстановление и возвращает `restore_supported: false`. При потерянном ответе проверяйте `get_operation_status` с исходным идентификатором.

После замены приложения перезапустите MCP-подключение в клиенте, чтобы он запустил новый процесс и перечитал `tools/list`. Уже запущенный MCP-процесс использует прежний набор инструментов.

## Изменение существующих расчётов

`set_range` проверяет возможность восстановления до записи. Для смешанного spill/array-диапазона либо недоступных признаков формулы он возвращает предпросмотр с адресом, наблюдёнными `hasSpill`/`savedAsArray` и `restore_supported: false`. После согласования выполнения без отката передайте `force: true`. Обычные скалярные формулы с достоверными признаками сохраняют путь со снимком восстановления. Чистое форматирование проверяет только изменяемое оформление и не требует скалярного содержимого ячеек.

Если запись уже выполнена, а проверка состояния для восстановления завершилась ошибкой, ответ сохраняет `mutation_outcome: applied` и `recovery.state: blocked`. `details.phase: baseline` отличает эту ситуацию от отказа до записи. Повторять такую запись не нужно. При `unknown` продолжайте проверку через `get_operation_status`; новое чтение старой формулы само по себе не разрешает автоматический повтор. Подробнее в [operation recovery](operation-recovery.md).

Код `WORKBOOK_NOT_CONNECTED` объединяет разные ситуации; их различает `error.details.reason`, а `error.message` говорит, что делать дальше:

| `reason` | Что случилось | Следующий шаг |
| --- | --- | --- |
| `workbook_not_selected` | Для соединения ещё не выбрана книга | `list_workbooks`, затем `switch_workbook` или явный `session` |
| `workbook_unknown` | Книги с таким `session` нет | Повторить `list_workbooks`; если книги нет в списке, открыть в ней панель Excel MCP |
| `relay_unavailable` | Служба на Mac не ответила | Подождать около 30 секунд; если не помогло, «Починить подключение» в приложении Excel MCP |

`SESSION_DISCONNECTED` приходит с `reason: workbook_disconnected`. Если служба не ответила на команду изменения, перед повтором проверьте её `operation_id` через `get_operation_status`: изменение могло выполниться. Те же правила сервер передаёт клиенту в `instructions` при initialize.

stdout полностью зарезервирован за MCP framing. Ошибки конфигурации и запуска пишутся только в stderr. Недоступность relay во время tool call возвращается как structured MCP error, не как аварийное завершение stdio server.

## Удаление строк и выпадающие списки

`delete_rows` принимает номер первой строки с 1 и количество целых строк подряд.
Вызов с параметрами `{"sheet":"Данные","row":12,"count":3}` возвращает предпросмотр для строк 12–14. Для выполнения передайте те же параметры с `force: true` и уникальным `operation_id`. Excel сдвинет оставшиеся строки вверх и обновит ссылки на перемещённые ячейки. Ссылки на удалённые ячейки могут стать `#REF!`. Восстановление через MCP недоступно.

`set_data_validation` задаёт встроенный список Excel. Например, для столбца «Тип затрат» в тестовой книге можно передать:

```json
{"sheet":"ШР","range":"E2:E20","options":["Общий","Командный"],"operation_id":"expense-type-list"}
```

`allow_blank` по умолчанию `true`. Если правило уже есть хотя бы в одной ячейке диапазона, добавьте `replace: true`, чтобы применить список ко всему указанному диапазону. Значения и формулы сохраняются. Варианты разделяются запятыми и вместе с разделителями занимают до 255 символов. Запятые внутри вариантов и формулы в качестве источника недопустимы. Проверка действует по правилам Excel, в том числе при прямом вводе пользователем.

При `replace: true` старая проверка очищается внутри целевого диапазона, затем новый список записывается в том же пакете Excel. Если Excel прервёт этот пакет после очистки, проверка может оказаться частично применённой. Ответ с `mutation_outcome: unknown` требует проверки книги и `get_operation_status`.
