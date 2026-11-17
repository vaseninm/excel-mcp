# Общий протокол v1

Источник истины — `shared/schemas/protocol.json` (JSON Schema draft 2020-12).
Публичные аргументы инструментов находятся в `$defs.tool_<name>`, сообщения
доставки — в `command`, ответы — в `result`, статус операции — в `operation_status`.
`relay_command` дополнительно требует `client_connection_id`. Служебные поля
не становятся публичными аргументами инструментов.

Начальная версия сообщения — `1.0.0`. Допускается та же major-версия с другой
minor/patch-версией, только если сообщение также проходит текущую схему.
Неизвестные поля и имена инструментов не игнорируются. Получение валидного
сообщения само по себе не означает разрешения на его исполнение.

## Вызовы и доставка

Все 16 публичных инструментов описаны в общей схеме. `list_workbooks`,
`switch_workbook` и `get_operation_status` относятся к host и запрещены в
команде для Add-in. Остальные команды получают явную `session` в envelope после
разрешения target внутри конкретного MCP-соединения до доставки.

Опциональная `arguments.session` должна совпадать с `command.session`.
Если аргументы содержат `operation_id`, он обязателен также в envelope и должен
совпадать. Эти сравнения выполняются обеими языковыми границами дополнительно
к JSON Schema, поскольку стандартная схема не сравнивает динамические поля.

`operation_id` обязателен для исполняющих изменений, включая `recalculate`
(он изменяет вычисленное состояние), `restore_operation` и подтвержденный
`execute_officejs`. Отсутствие `force` не превращает обычный `set_range` в
предпросмотр: небольшая запись исполняется, поэтому id необходим заранее.
Удаление без `force: true` и неподтвержденный Office.js-сценарий допускают
предпросмотр без operation id. `modify_object` list/inspect — чтение;
refresh — изменение. Регистрация схем не публикует исполняющие заглушки:
регистрироваться должны только явно переданные обработчики.

## Имена полей

- `get_range`: `sheet`, `range`, `include`, `representation: json | csv`, `cursor`.
  Продолжение повторяет исходные связанные параметры; CSV требует ровно
  `include: ["values"]`. Лимиты задаются host, не аргументами вызова.
- `set_range`: отдельные 2D-матрицы `values`, `formulas`, `number_formats`;
  общие настройки — `format`, в том числе скалярный `format.number_format`.
  Формульные строки начинаются с `=`; литерал `=text` в `values` остается
  литералом. Размерность каждой матрицы проверяется относительно target
  будущим range adapter, а не преобразованием данных валидатором.
  `number_formats` и `format.number_format` взаимоисключающие. Border style
  использует canonical lower-snake значения схемы; один edge задаётся не более
  одного раза. `autofit_rows`/`autofit_columns` — одноразовые флаги только со
  значением `true` и не совмещаются с фиксированным размером той же оси.
  Успешный ответ проходит `set_range_result`: `success`, workbook/sheet identity,
  `scope: range`, `affected_range`, краткий `summary`, полный restore contract и
  `after` с адресом, размерностью и live computed values, прочитанными из Excel
  отдельным batch после write sync.
- `modify_sheet`: `name` — целевой/создаваемый лист; для rename — `new_name`.
- `delete_rows` принимает `sheet`, `row` (с 1) и `count`. Вызов с `force: true`
  требует `operation_id`. Вызов для предпросмотра выполняется без `operation_id`.
- `set_data_validation` принимает `sheet`, `range`, `options` и `operation_id`.
  `allow_blank` по умолчанию `true`. Для замены правила в любой части указанного
  диапазона требуется `replace: true`.
- `modify_structure`: строковые операции используют `row` (с 1) и `count`,
  столбцовые — `column` (буквы) и `count`; размеры — `height`/`width`.
  Для autofit, merge/unmerge и freeze используется `range`; для unfreeze
  диапазон не нужен. Freeze задает первую незакрепленную ячейку.
- `modify_object`: `object_type`, `action`, `sheet`, `name` для адресуемого
  объекта. Chart update использует source/type/title/position/size, pivot
  update — `source_range`. `rule` содержит типоспецифичные JSON-настройки
  conditional formatting/data validation, а не исполняемый код.
- `find`: `scope: sheet` требует `sheet`; область workbook его не принимает.
  Поиск поддерживает `value`, `formula`, `sheet`, `named_range`, `table`,
  `chart`, `format` и `error`. Текстовые запросы сопоставляются как
  регистронезависимая подстрока. Для `format` используется точная грамматика
  `field=value`: `font.name`, `font.size`, `font.bold`, `font.italic`,
  `font.underline`, `font.color`, `fill.color`, `number_format`,
  `horizontal_alignment`, `vertical_alignment` или `wrap_text`.
  Непросмотренная часть всегда обозначается `truncated: true` вместе с
  `next_cursor`; следующий вызов повторяет type/query/scope/sheet без изменений.

## Исход и восстановление

Mutation response содержит `execution_state`, `mutation_outcome`, `recovery`
и `retry_safe` независимо от `ok`. Частичная ошибка может иметь
`mutation_outcome: applied` и `recovery.state: ready`.

Каждый успешный непредпросмотровый write-result дополнительно проходит общую
схему `write_result_safety`: `success: true`, явный `scope`, непустой `summary`,
`restore_supported` и адресуемая цель для range/sheet/object scope. При
`restore_supported: true` обязательны совпадающий `restore_token` и
`undo_tool: restore_operation`; при `false` оба поля запрещены. Dispatcher
проверяет это на общей protocol boundary, поэтому новый handler не сможет
случайно опубликовать неполный или противоречивый safety contract.

Предпросмотр с `result.requires_confirmation: true` — отдельный успешный ответ,
не успешная mutation: при наличии operation id он требует `not_started` и
`not_applied`. Snapshot для него не создается. Office.js preview содержит
`code_hash`, `effects: unknown`, `confirmation_token` и не обещает rollback.

`OPERATION_OUTCOME_UNKNOWN` требует operation id, unknown state/outcome и
`retry_safe: false`. Обычный `TIMEOUT` для mutation допустим только при
`not_started`/`not_applied`. Неизвестный исход не разрешает повтор с новым id.
Даже для `retry_safe: true` повтор известного id не должен обходить дедупликацию.

Recovery `ready` требует snapshot id и token; `pending`/`blocked` — snapshot
id и причину ограничения. `unavailable` не выдает token. После `restored`
token не возвращается. Криптографическая проверка, baseline, readiness и
привязка к сессии остаются обязательными проверками будущего host/executor.

Status отделяет body от идентичности операции: `result_available: false`
запрещает result/error body; `result_expired: true` не удаляет recovery.
Для succeeded/failed отсутствие body обязательно обозначается как expired.
Статус unknown не превращается в terminal только по истечении времени.

## Границы текущей реализации

Go host уже содержит transport lifecycle, bounded session queues и durable
operation journal. Journal хранит payload-free identity до dispatch, переводит
незавершенную отправленную mutation в `unknown` после рестарта и отделяет
полные terminal bodies от бессрочного ledger. Status читается без Excel
execution. Практическая процедура для окончательно потерянного результата
описана в [operation-recovery.md](./operation-recovery.md).

Result cache реализует настраиваемые TTL/quota со значениями по умолчанию 24
часа и 256 MiB, startup/periodic cleanup и oldest-terminal eviction. Истечение
не продлевается status query или повторной доставкой terminal result; ledger и
recovery metadata сохраняются независимо от body.

Durable session continuity хранит owner-only registry идентификаторов и
digest непрозрачного resume credential, но не имя workbook и не сам secret.
После рестарта только relay тот же работающий Add-in восстанавливает точный
session id по credential; новый runtime без credential получает новый id даже
для книги с тем же именем. Подробная граница описана в
[session-continuity.md](./session-continuity.md).

Реализованы authenticated HTTP/SSE transport endpoints для уже
зарегистрированных sessions: command использует канонический `command`
envelope, acknowledgement — отдельный versioned `acknowledgement`, а result
POST — существующий `result`. Relay-owned `ready` и `heartbeat` используют
`stream_control`; HTTP success result POST является durable ACK для Add-in.
Host-facing control boundary перечисляет только подключённые sessions, точно
валидирует session id и принимает `relay_command` только с уже разрешённой
явной `session`. Relay удаляет служебный `client_connection_id` перед доставкой
Add-in и не хранит общий selected-workbook state MCP-клиентов. Этот выбор
принадлежит отдельному stdio subprocess; explicit override не меняет его.

Pairing-secret validator реализован отдельно от transport: он генерирует либо
принимает конфигурационный 256-bit credential, повторно использует owner-only
state и сравнивает bearer constant-time. Add-in регистрирует session после
ручного ввода secret, полученного только через явное `pairing show`.

Реализованы публичный MCP status handler, Excel execution, snapshot,
подписи restore tokens, cursor registry и ограниченный interpreter. Это не
означает публикацию всех схем как инструментов: текущий CLI регистрирует только
10 перечисленных в [mcp guide](mcp.md), а interpreter закрыт Mac integration
gate. Наличие строки token не доказывает её подлинность; regex A1 не доказывает
геометрию, grid bounds или существование диапазона. Проверки размерностей,
внешних ссылок, object-specific rule semantics, Office capabilities и
UTF-8/AST/runtime budgets выполняются соответствующими адаптерами до
исполнения. Live capability также требует проверки на целевых версиях Excel.

Go и TypeScript используют один набор `shared/fixtures/protocol.json`.
Генерируемые TypeScript-типы не заменяют runtime validation (условные
ограничения JSON Schema могут быть строже статического типа). После изменения
схемы следует обновить типы командой `npm --prefix addin run generate:protocol`
и выполнить `npm run check`; проверка типов также обнаруживает рассинхронизацию
сгенерированного файла со схемой.
