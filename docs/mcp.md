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

Каждый subprocess лениво регистрируется через authenticated relay endpoint и получает новый случайный `client_connection_id`, выданный `serve`. Временная недоступность relay при MCP initialize не завершает stdio process: первый tool call получает structured `WORKBOOK_NOT_CONNECTED`, а следующая попытка может зарегистрироваться после восстановления relay.

`switch_workbook(session)` проверяет, что session подключена, и меняет выбор только текущего stdio-соединения. Новое соединение всегда начинает без выбора. Workbook-bound handlers фиксируют target при приёме вызова: явный `session` имеет приоритет и не меняет сохранённый выбор, а последующий switch не перенаправляет queued/inflight команду.

На текущем этапе CLI публикует `list_workbooks`, `switch_workbook`, `get_operation_status`, `get_workbook_context`, `get_selection`, `get_range`, `find`, `inspect_formula`, `set_range`, `delete_rows`, `set_data_validation` и `restore_operation`. Код обработчиков `modify_sheet`, `modify_structure`, `modify_object` и `recalculate` существует в Add-in, но CLI пока их не публикует. `copy_range` и `execute_officejs` также не опубликованы до Mac integration gate. Отсутствующие инструменты не маскируются placeholder handlers. Доступный набор проверяйте через `tools/list` MCP-клиента, а не по общему списку схем.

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
