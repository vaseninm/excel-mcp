## Context

См. [proposal.md](./proposal.md) для мотивации и конечного результата. Репозиторий проекта пока содержит только исходное ТЗ и OpenSpec-артефакты, поэтому обратная совместимость с существующим кодом не требуется.

### Исследование проектов-доноров

Исследование выполнено по состоянию следующих ревизий:

- `BuWH/open-excel`, commit `5bd3d3e4d3fd62bd997992b2e0a4003ecfb595eb` от 2026-04-08.
- `henrysouchien/excel-mcp`, commit `6c912246232e80c282ab4f3d4fc5b27e9901dbe5` от 2026-06-12.

`open-excel` — компактный React/Vite/TypeScript Office.js Add-in. Полезные части находятся в `src/lib/adapters/officeWorkbook.ts`, `src/lib/adapters/types.ts`, `src/lib/agent/tools.ts`, `src/lib/types/workbook.ts`, `src/lib/excel/a1.ts` и `manifest.xml`:

- `OfficeWorkbookAdapter` изолирует Office.js от agent tools;
- формулы при записи направляются в `Range.formulas`, значения — в `Range.values`;
- чтение объединяет computed values, formulas и часть style metadata;
- `execute_office_js` запускает сценарий внутри `Excel.run` и сериализует результат;
- tool factory отделяет JSON schema и обработку результата от Excel execution layer.

Фактический structured API `open-excel` содержит только `get_sheets_metadata`, `get_cell_ranges`, `set_cell_range`, `clear_cell_range`, `get_range_image` и `execute_office_js`. Charts, tables, formatting и другие операции выполняются через escape hatch; selection, multi-workbook transport, rollback, pagination и полноценные object APIs отсутствуют. Пользователь подтвердил, что связался с автором и получил разрешение на копирование нужных частей. Поэтому выбранные файлы и функции разрешено переносить и адаптировать с сохранением происхождения и attribution; для публичного распространения доказательство разрешения должно храниться вместе с release/legal материалами.

`henrysouchien/excel-mcp` — mixed Python/TypeScript проект под MIT:

- `python/excel_mcp/mcp_server.py` регистрирует инструменты в FastMCP и проксирует stdio-вызовы в HTTP relay;
- `python/excel_mcp/relay.py` содержит `McpRelay`, FastAPI endpoints, SSE event stream, request correlation, nonce/delivery id, timeout, reconnect grace, replay и multiple-workbook routing;
- `python/excel_mcp/tool_registry.py` централизует schemas и добавляет явный workbook override;
- `addin/src/taskpane/taskpane.ts` реализует SSE lifecycle, heartbeat/reconnect, acknowledgement и dispatcher;
- `addin/src/taskpane/services/OfficeService.ts` реализует чтение, CSV, sheets, rows/columns, tables, formatting, find и restore snapshots через very-hidden worksheets;
- relay, HTTP, lifecycle и workbook tests фиксируют наиболее рискованные transport/session сценарии.

Python relay тесно смешан с gateway JWT, user/channel model и chat relay. Его перенос на Go требует переписать код, но state machine, protocol behavior и тестовые сценарии остаются ценным эталоном. TypeScript taskpane/OfficeService части можно переносить непосредственно по MIT.

### Выбор Go

Для MCP доступен официальный `modelcontextprotocol/go-sdk`, поддерживающий server API и stdio transport. Go дает один нативный host binary, простую cross-compilation под macOS и Windows, быстрый запуск и подходящую модель concurrency для SSE sessions. Выигрыш end-to-end latency будет небольшим, потому что основная задержка остается в `Excel.run`/`context.sync`; решение принято ради поставки и надежности runtime, а не ради обещания заметно ускорить Excel.

## Goals / Non-Goals

**Goals:**

- Поставлять MCP server, relay, session manager и CLI как один Go binary без Python runtime.
- Сохранить наблюдаемое и покрытое тестами поведение donor relay при переносе на Go.
- Переиспользовать разрешенный Office.js execution layer `open-excel` и MIT operations/rollback patterns из `henrysouchien/excel-mcp`.
- Разделить Office.js layer на небольшие доменные TypeScript-модули с единым dispatcher и versioned protocol.
- Сначала получить сквозной Mac vertical slice, затем расширять его до полного MVP API из specs.
- Сделать workbook mutations адресуемыми, проверяемыми и совместимыми с Excel-native formulas/recalculation.

**Non-Goals:**

- Перенос встроенного LLM/chat runtime и UI из любого проекта-донора.
- Сохранение gateway JWT, multi-user channel registry, cloud deployment или chat relay из `henrysouchien/excel-mcp`.
- Использование Python в runtime или наличие отдельного Node.js relay.
- Переписывание Office.js execution layer на Go: он обязан выполняться внутри TypeScript/JavaScript taskpane.
- Полная защита от локального злоумышленника, уже получившего pairing secret и доступ к MCP-клиенту.
- Обещание одинаковой Office.js функциональности на Mac и Windows без capability probes.

## Decisions

### 1. Переиспользование доноров разделяется по границе процесса

Из `open-excel` разрешено непосредственно переносить и адаптировать:

- `OfficeWorkbookAdapter` и его interface/type boundary;
- A1 utilities и workbook value/style types;
- formula-safe разветвление `Range.formulas`/`Range.values`;
- selective style loading и plain-JSON result serialization;
- Vite/Office.js manifest scaffolding после удаления chat/provider UI.

Из MIT `henrysouchien/excel-mcp` переносятся TypeScript taskpane transport loop, выбранные OfficeService operations и идея хранения snapshots на very-hidden sheets. Копирование формул снимка в A1 не переносится: оно сдвигает относительные ссылки. Формат снимка определяется в решении 13. Python исходники не включаются в runtime: `McpRelay`, registry и server используются как поведенческий эталон для Go, а соответствующие tests портируются scenario-by-scenario с дополнениями для неопределенного результата записи.

Минимальный direct-copy набор определяется по функциям, а не копированием репозиториев целиком. Каждый перенесенный существенный фрагмент получает attribution в `NOTICE` и при необходимости комментарий с donor path/revision.

Альтернатива — продолжить с Python relay — уменьшает первоначальный port, но оставляет Python runtime и усложняет поставку. Полный rewrite Add-in отклонен, потому что разрешение автора теперь снимает прежний барьер для переиспользования.

### 2. Runtime stack — Go host + TypeScript Office.js Add-in

Go-модуль содержит MCP stdio server, HTTP/SSE relay, session state, authentication, schemas, CLI и встроенные статические Add-in assets. TypeScript отвечает только за taskpane UI, bridge dispatcher и Excel operations.

Предлагаемая структура:

```text
excel-live-mcp/
├── README.md
├── LICENSE
├── NOTICE
├── go.mod
├── go.sum
├── cmd/
│   └── excel-live-mcp/
│       └── main.go
├── internal/
│   ├── mcpserver/
│   ├── relay/
│   ├── sessions/
│   ├── protocol/
│   ├── auth/
│   ├── host/
│   └── cli/
├── addin/
│   ├── manifest.xml
│   ├── package.json
│   └── src/
│       ├── taskpane/
│       ├── bridge/
│       │   ├── client.ts
│       │   ├── dispatcher.ts
│       │   └── protocol.ts
│       └── excel/
│           ├── context.ts
│           ├── ranges.ts
│           ├── sheets.ts
│           ├── structure.ts
│           ├── objects.ts
│           ├── formatting.ts
│           ├── calculation.ts
│           ├── rollback.ts
│           └── officejs.ts
├── shared/
│   └── schemas/
└── tests/
    └── e2e/
```

Альтернатива — TypeScript/Node.js для всего host — упростила бы совместное использование типов, но потребовала бы Node runtime или отдельной упаковки. Rust не выбран из-за большей стоимости разработки без преимуществ для текущей нагрузки.

### 3. Один бинарник имеет отдельные режимы `serve` и `mcp`

`excel-live-mcp serve` запускает долгоживущий loopback HTTPS server, session manager, relay endpoints и раздачу встроенного production build Add-in. `excel-live-mcp mcp` запускается MCP-клиентом через stdio и проксирует команды существующему `serve` process. Дополнительный `doctor` проверяет relay health, сертификат, manifest URLs и подключенные workbook sessions.

Такое разделение сохраняет один распространяемый executable, но не связывает lifetime workbook sessions с перезапуском отдельного MCP stdio subprocess и позволяет нескольким MCP-клиентам использовать один relay. При authenticated регистрации каждого `mcp` subprocess relay выдает отдельный `client_connection_id`; он передается в служебных запросах, используется для confirmation-token binding и не заменяет workbook session или pairing auth. После перезапуска subprocess создается новая client connection, а старые preview tokens не переносятся.

```text
MCP client
  ↕ stdio
excel-live-mcp mcp
  ↕ authenticated loopback HTTPS
excel-live-mcp serve
  ├── relay/session state
  └── embedded Add-in assets
          ↕ SSE events / POST results
TypeScript Office.js dispatcher
  ↕ Excel.run
Open workbook
```

Combined process mode отклонен для основного workflow: второй MCP-клиент столкнется с конфликтом порта, а завершение stdio subprocess оборвет все taskpane sessions.

### 4. Go MCP server использует официальный SDK, relay — стандартную библиотеку

MCP stdio реализуется через официальный `modelcontextprotocol/go-sdk/mcp` с зафиксированной major version. Relay использует `net/http`, `http.Server`, `context`, `encoding/json` и `http.Flusher`; отдельный web framework не нужен.

Session manager реализуется как явная state machine с mutex-protected registries и per-session buffered outgoing channels. Каждый inflight request хранит request id, nonce, delivery id, зафиксированную target session, state, deadline и result channel. `context.Context` ограничивает ожидание ответа, но не считается отменой уже отправленного Office.js действия. Add-in последовательно выполняет mutations одной workbook, включая snapshot → write → after-read, без чередования с другой MCP mutation.

Каждый исполняющий вызов с возможными изменениями, включая `restore_operation` и подтвержденный `execute_officejs`, требует заранее выбранный клиентом `operation_id`, независимый от transport request id. Relay до отправки сохраняет в локальном durable journal идентификатор, target session, hash нормализованных tool/arguments и состояние. Полные workbook inputs в журнал не пишутся. Переход в `possibly_dispatched` фиксируется до сетевой отправки; сбой в этом окне консервативно означает неизвестный исход. При недоступном journal запись не отправляется. Одновременные вызовы с одним operation id атомарно объединяются; несовпадающий target/payload дает `OPERATION_ID_CONFLICT`.

До dispatch таймаут удаляет команду из очереди атомарно и возвращает `TIMEOUT` с `execution_state: not_started`. После возможного dispatch таймаут возвращает `OPERATION_OUTCOME_UNKNOWN`, `operation_id` и `retry_safe: false`. Он не отменяет обработку позднего результата и не разрешает повторное исполнение. Уже отправленные mutations не replay-ятся даже при потерянном ACK; reads допускают donor reconnect/replay semantics. Повтор с тем же operation id только возвращает известный результат/статус и никогда не создает новую delivery.

`get_operation_status(operation_id)` читает журнал без Excel execution: `not_started`, `running`, `succeeded`, `failed` или `unknown`, target, recovery metadata и доступный result/error. `failed` не означает отсутствие изменений: отдельно возвращается `mutation_outcome: not_applied | applied | unknown`; частичная запись не выдается за безопасный повтор. Неизвестный id дает `OPERATION_NOT_FOUND`, а не утверждение о невыполнении. Add-in удерживает terminal result до подтверждения его durable приема relay и при reconnect повторяет только result POST. После рестарта relay незавершенные отправленные операции остаются `unknown` до сверки с Add-in. Если Add-in также потерял результат, исход остается неизвестным и требует ручной проверки книги; клиенту запрещено автоматически создавать новый operation id для повторения.

Хранение разделяется на минимальный durable ledger и отдельный result cache. Ledger содержит opaque operation/session ids, fingerprints, состояния/исход, timestamps, correlation metadata, result digest и recovery reference; без значений ячеек, формул, кода сценария и raw error details. Записи дедупликации не удаляются автоматически в MVP. Полные result/error bodies хранятся в локальном cache не более 24 часов с первого terminal результата; повторный POST/опрос не продлевает TTL. Cache ограничен 256 MiB, при переполнении первыми удаляются самые старые terminal bodies. TTL и quota конфигурируемы; cleanup выполняется при старте до выдачи результатов и периодически во время работы. После удаления body статус и запрет повторного исполнения сохраняются, ответ содержит `result_available: false`, `result_expired: true`. Recovery reference/token живет отдельно до завершения restore либо явного удаления snapshot пользователем: очистка cache не удаляет snapshot и не лишает клиента пути восстановления. Snapshot payload и baseline остаются внутри workbook, не дублируются в бессрочный ledger. Все локальные state files доступны только пользователю ОС; удаление cache — логическое удаление из активного хранилища, без обещания стирания OS backups или forensic recovery. Рост metadata ledger отслеживается `doctor`; автоматическая очистка не должна сбрасывать дедупликацию.

Альтернатива — дословно воспроизвести Python asyncio structure — скрыла бы Go ownership model и увеличила риск races. Наблюдаемое поведение сохраняется, внутреннее устройство делается idiomatic Go.

### 5. Transport остается SSE + POST

Add-in держит authenticated SSE stream с relay, подтверждает доставку по `delivery_id`, выполняет команду и POST-ит result/error. Heartbeat обнаруживает мертвое соединение, reconnect grace предотвращает немедленную потерю inflight read и управляет replay только по правилам решения 4. Поздний mutation result проверяется по сохраненным operation id, session, nonce и delivery id даже после таймаута ожидания; повторный идентичный terminal result получает ACK без повторного применения или перезаписи результата. Конфликтующий terminal result отклоняется. Восстановление registry после рестарта сохраняет данные этой корреляции.

WebSocket отклонен для MVP: SSE + POST покрывает однонаправленный command stream, проще диагностируется в taskpane WebView и имеет готовую donor semantics. Go одинаково эффективно обслуживает оба транспорта, поэтому performance не является причиной менять протокол.

### 6. Локальная аутентификация и origin policy

При первом старте `serve` генерирует криптографически случайный pairing secret, если он не задан конфигурацией, и сохраняет его в пользовательском state directory с доступом только владельцу. Следующие старты используют тот же secret; CLI показывает его только в явном pairing workflow. `mcp` получает его из защищенного config/env, а taskpane — через pairing form и локальное Office/taskpane storage. Все relay endpoints требуют bearer secret. Server слушает только `127.0.0.1`/`::1`, а browser requests принимаются только с точного Add-in HTTPS origin.

Подпись restore tokens использует отдельный сохраняемый 256-bit HMAC-SHA256 keyring, доступный только Go host; ключи не передаются taskpane и не выводятся в CLI/logs. Token содержит version и `key_id`; активный ключ подписывает новые tokens, прежние ключи остаются verification-only. Ротация pairing secret требует повторного pairing, но не меняет restore keyring. Обычная ротация signing key не удаляет ключи для существующих snapshots; явный отзыв ключа требует предупреждения о потере восстановления. Отсутствующий/отозванный ключ дает `RESTORE_KEY_UNAVAILABLE`, без обхода проверки подписи. Keyring и ledger записываются атомарно с durable flush; поврежденное или недоступное состояние блокирует новые поддерживаемые записи, а не вызывает молчаливую генерацию замены.

При рестарте только relay открытый Add-in возобновляет прежнюю workbook session по сохраненному в памяти Add-in непрозрачному resume credential, проверяемому через durable session registry. Имена workbook не используются для такого сопоставления. Перезапуск самого Add-in или повторное открытие файла не обещают автоматического восстановления session: tokens другой session отклоняются, snapshots сохраняются для документированной ручной recovery. Эта граница отдельно указывается в `doctor`/README; устойчивый signing key сам по себе не расширяет срок жизни workbook session.

Development certificates могут по-прежнему создаваться Office Add-in tooling. Go binary устраняет Python из runtime, но не отменяет требования Excel к доверенному HTTPS origin; автоматизация установки сертификата является packaging-задачей и требует явного подтверждения пользователя перед изменением trust store.

Альтернатива — неаутентифицированный loopback — отклонена, потому что любой локальный процесс смог бы управлять workbook.

### 7. Add-in production assets встраиваются в Go binary

TypeScript/Vite build формирует статический `addin/dist`. Release build включает его через `go:embed`, а `serve` раздает taskpane, icons и bridge API с согласованного localhost HTTPS origin. В development Vite может работать отдельно с явным dev-origin allowlist.

Это не убирает Node.js из процесса сборки Add-in, но конечному пользователю relay/MCP не требуется Node runtime для обслуживания уже собранных assets.

### 8. Протокол versioned и schema-first

В `shared/schemas` хранятся JSON Schemas для command envelope, result envelope, normalized error и публичных tool inputs. Go встраивает schemas в binary и использует их при MCP registration/boundary validation. TypeScript types/validators генерируются или проверяются из тех же schemas в build.

Command envelope содержит `version`, `id`, явную `session`, `tool`, `arguments`, `nonce`, `delivery_id` и `operation_id` для исполняющих mutations; служебный MCP → relay envelope дополнительно содержит `client_connection_id`. Result envelope содержит тот же `id`, `operation_id` для mutation, `ok` и ровно одно из `result`/`error`. Mutation response дополнительно содержит `mutation_outcome` и независимый от успешности блок `recovery`: `state: unavailable | pending | ready | blocked | restored`, `snapshot_id`/`restore_token` при наличии и `reason` при ограничении. Status response также указывает доступность/истечение result body. Неизвестная major version отклоняется до выполнения Office.js.

Альтернатива — независимые Go structs и TypeScript definitions без contract fixtures — быстрее в начале, но создает protocol drift.

### 9. Публичный MCP API состоит из 16 high-level tools

Registry публикует:

`list_workbooks`, `switch_workbook`, `get_workbook_context`, `get_selection`, `get_range`, `set_range`, `copy_range`, `modify_sheet`, `modify_structure`, `modify_object`, `find`, `inspect_formula`, `recalculate`, `execute_officejs`, `restore_operation`, `get_operation_status`.

Публикация выполняется по согласованным этапам. С 2026-11-05 владелец согласовал добавление готового `modify_sheet` со всеми шестью действиями в production CLI и его setup probe. Текущий production набор содержит 11 инструментов. Существующие schema validation, connection-local selection, operation journal и preview удаления применяются к этому инструменту без отдельного execution path.

`session` является опциональным общим параметром workbook-bound tools и имеет приоритет над выбранной сессией. Текущий выбор хранится в отдельном `mcp` subprocess для каждого stdio-соединения, а не в общем relay. `switch_workbook` валидирует подключение и изменяет только этот выбор; explicit override его не меняет. При приеме workbook-bound команды subprocess атомарно разрешает target и передает relay уже явную session. Позднейшее переключение не меняет queued/inflight target. Новое stdio-соединение начинает без выбранной книги и требует `switch_workbook` или explicit session; выбор не наследуется от других клиентов и после отключения не заменяется другой книгой.

Relay-local tools не отправляются в Add-in. `get_operation_status` использует сохраненный target операции независимо от текущего выбора книги и не выполняет её повторно. Dispatcher использует явную таблицу handlers; неизвестные tool names отклоняются до `Excel.run`. Дополнительный status tool выбран вместо перегрузки каждого write tool режимом опроса: получение статуса явно отделено от mutation.

Альтернатива — сохранить 25 узких donor tools — увеличивает agent surface, требует `switch_sheet` для active-sheet операций и не соответствует ТЗ.

### 10. Office.js execution layer модульный и использует один sync plan на операцию

Разрешенный `OfficeWorkbookAdapter` становится начальной границей execution layer. Каждый handler принимает нормализованные arguments, выбирает workbook/sheet/range явно и выполняет одну логическую операцию внутри одного `Excel.run`. Свойства предварительно batch-load, затем выполняется минимально необходимое количество `context.sync()`.

`set_range` валидирует размерности отдельно для values/formulas/number formats, пишет формулы только в `Range.formulas`, применяет formatting и после sync загружает computed values. `copy_range` использует `Range.copyFrom`/native copy types. Structural operations используют native insert/delete, чтобы Excel обновлял formula references. `recalculate` вызывает Excel calculation engine.

Большой MIT `OfficeService.ts` не переносится как монолит: нужные методы и snapshot utilities мигрируются по одному в `ranges`, `sheets`, `structure`, `formatting` и `rollback`, объединяясь с adapter layer `open-excel`.

### 11. Чтение ограничивается по cells и serialized bytes, но никогда не усекается молча

`get_workbook_context` загружает только metadata и optional object lists. `get_range` делит исходный прямоугольник по обеим осям. Кандидаты ограничиваются по числу ячеек до Office.js load; если полный сериализованный ответ с metadata/cursor превышает byte limit, кандидат делится по строкам или колонкам и проверяется снова. Один ответ содержит один прямоугольный chunk с абсолютным `address`, original range, `truncated` и `next_cursor`. Очередь непересекающихся оставшихся прямоугольников определяет детерминированное продолжение без пропусков и повторов; координаты позволяют собрать исходную 2D-матрицу независимо от размера chunks. Построчный алгоритм с неизменной шириной отклонен, потому что одна широкая строка может превышать любой выбранный cell limit.

Opaque cursor привязан к session, устойчивому sheet id, original range, include/representation и очереди оставшихся прямоугольников. Изменение этих параметров дает `CURSOR_INVALID`; истечение ограниченного TTL или потеря cursor state при рестарте relay — `CURSOR_EXPIRED`, без неявного начала заново. Успешное продолжение всегда продвигает позицию. Если даже одна ячейка с запрошенными полями не помещается, возвращается `CELL_TOO_LARGE` с адресом, размером и лимитом; она не пропускается и не усекается. Клиент может явно уменьшить include либо изменить лимит и повторить чтение. Лимит конфигурации не может быть меньше минимального error envelope. Чтение порциями не является snapshot: при ручных/структурных изменениях между страницами консистентность всей выгрузки не обещается, известное изменение геометрии листа инвалидирует cursor.

Formatting читается только по явному `include`, поскольку per-cell style loading дорого. Лимиты задаются config `serve`; полный ответ проверяется после JSON serialization, включая CSV escaping и protocol metadata.

CSV допускается как дополнительное представление крупных value-only ranges, но не заменяет 2D JSON для formulas/formatting и использует тот же continuation contract.

### 12. Ошибки нормализуются на границе Add-in и сохраняются Go relay без потери кода

Office.js error mapping определяет стабильные codes из specs; исходный `name`, `code`, `debugInfo` и stack разрешены только в optional `details`. Go relay декодирует typed result envelope и не преобразует известный code в generic HTTP error. MCP server возвращает structured error content. Capability checks используют `Office.context.requirements.isSetSupported` и null-object APIs.

### 13. Safety и rollback используют snapshots в very-hidden worksheets

Для preview destructive handler вычисляет target и restore capability без mutation. При подтвержденной поддерживаемой операции, а также перед любой поддерживаемой записью `set_range`, исходное состояние фиксируется до mutation. Донорское `Range.copyFrom(..., all)` в A1 не используется для snapshot формул: native copy сдвигает относительные ссылки, вплоть до необратимого `#REF!`.

Snapshot `set_range` — versioned typed payload: sheet id, исходный address/размерности, маска формульных ячеек, точные A1 formula strings, типизированные константы/пустые ячейки и поддерживаемое formatting. Payload сериализуется как инертные кодированные текстовые chunks на namespaced very-hidden sheet; формулы снимка никогда не исполняются Excel и не меняются от последующих пересчетов/структурных правок. Для MVP formatting snapshot явно покрывает font/fill/number format/alignment/wrap/borders и затрагиваемые row heights/column widths; он не полагается на copy-all для условного форматирования или объектов. Restore записывает константы с сохранением типов и literal strings, формулы — только через `Range.formulas` в исходные координаты, формат и размеры — через соответствующие свойства. Размеры, digest payload и возможность полного round trip проверяются до mutation; сбой создания/проверки снимка прерывает запись.

Гарантия распространяется на обычные диапазоны констант и scalar formulas с перечисленным formatting. Spill/array formulas, merged ranges, rich/error value types и другие состояния, для которых нет доказанного round trip, заранее дают `restore_supported: false`; выполнение без snapshot требует отдельного preview/подтверждения. Snapshot и mutation сериализованы относительно других MCP mutations; Office.js не обеспечивает транзакцию против ручного редактирования, поэтому приемка rollback выполняется без конкурентных ручных правок.

Перед записью фиксируется точный write footprint — пары «объект/свойство», которые операция может изменить и restore будет возвращать. Для содержимого ячеек baseline сравнивает маску формул и точные A1 strings либо типизированную константу/пустоту; computed values формульных ячеек не входят в сравнение. Для formatting сравниваются только затрагиваемые свойства по канонической сериализации загруженных Office.js значений: font/fill/number format/alignment/wrap/borders. Row height/column width/autofit расширяют footprint до свойств целых строк/колонок, даже за пределами исходного прямоугольника. Restore не переписывает свойства вне footprint, даже если они присутствуют в полном snapshot. Метаданные включают sheet id, исходную геометрию и проверяемую непрерывность наблюдения за structural changes; переименование листа с сохраненным id само по себе не конфликт. Известная структурная правка target или потеря возможности доказать неизменность геометрии дает `RESTORE_CONFLICT`. Любое отличие сравниваемого свойства дает тот же код без записи/удаления snapshot; изменение computed value, selection или незатронутого свойства не блокирует restore.

Snapshot регистрируется в Go ledger по operation id до первой target mutation: Add-in сохраняет payload, host проверяет digest, выдает restore token и durable-ACK регистрации; без ACK запись не начинается. Это подготовка той же операции, не новый пользовательский tool. При успехе или исключении handler, пока удерживается очередь workbook mutations, пытается прочитать фактическое состояние footprint после завершения всех отправленных sync. Этот фактический baseline (не ожидаемый успешный результат) сохраняется на snapshot sheet и подписывается host вместе с footprint/digest. Только после durable регистрации baseline `recovery.state` становится `ready`; частичная ошибка сохраняет `ok: false` и возвращает token через `recovery` и `get_operation_status`. Токен ссылается на неизменный исходный snapshot, а readiness/baseline проверяются отдельно, без пересоздания исходного снимка.

Пока sync еще исполняется, recovery остается `pending` и restore отклоняется как `RESTORE_NOT_READY`; таймаут клиента не освобождает очередь для новой mutation поверх незавершенного sync. Если финальное состояние достоверно прочитать/подписать не удалось, recovery становится `blocked` с причиной и сохраненным token, требуя ручной проверки. После отпускания очереди baseline нельзя молча переснять и принять за результат старой операции. Если при рестарте не удалось восстановить baseline или подтвердить непрерывность наблюдения, restore также блокируется; никакой автоматический rollback не запускается в catch. Сбой самого restore сохраняет snapshot и фиксирует частичный исход по тем же правилам.

`restore_operation` заменяет набор donor restore tools. Restore token versioned, содержит `key_id`, привязан к workbook session, operation kind и digest payload и подписан отдельным persistent keyring из решения 6; snapshot metadata и baseline не доверяются без проверки подписи. Snapshot удаляется только после успешного restore и проверки восстановленного состояния; durable recovery record затем получает `restored`. Гарантированный MVP path — rollback `set_range` в указанной границе поддержки, в том числе после частичной ошибки с проверенным baseline. Живые Mac-пробы удаления sheet/rows/columns показали, что recreate/inverse insert с возвратом значений не восстанавливают внешние ссылки `#REF!`; поэтому в MVP для этих operation kinds preview сохраняет `restore_supported: false` и не выдает restore token. Поддержку можно рассматривать позже только с новым механизмом, отдельно доказавшим полный round trip ссылок. `Worksheet.copy` для структурного rollback — только кандидат после проверки ссылок, не гарантия восстановления.

Native Excel Undo не используется как основной механизм из-за отсутствия надежного детерминированного Office.js API для произвольной предыдущей MCP operation.

### 14. `execute_officejs` использует ограниченный AST evaluator

Выбран собственный небольшой TypeScript tree-walking interpreter ограниченного языка поверх [Acorn parser](https://github.com/acornjs/acorn), с зафиксированной версией parser в lockfile. Acorn только строит AST и не считается sandbox. Пользовательский текст и AST никогда не передаются native `eval`, `Function`, script injection или другому обычному JS evaluator; trusted interpreter работает внутри подготовленного `Excel.run`. Поддерживается тело async-сценария: `const`/`let`, блоки, литералы, массивы/простые записи, локальные присваивания, арифметика/сравнения/логические выражения, `if`, `return`, ограниченный `for...of` по собственному массиву и `await` разрешенного host-вызова. Пользовательские функции/рекурсия, `while`/обычный `for`/`do`, классы, getters/setters, imports, `new`, callbacks, произвольные promises, regex и неизвестные AST nodes отклоняются до исполнения как `OFFICEJS_UNSUPPORTED_SYNTAX`.

Значения интерпретатора — типизированные данные без JS prototype chain и opaque host handles. Имена `Excel`/`context` обозначают таблицу разрешенных enum constants и handle текущего workbook context, а не native globals/proxies. Каждый get/set/call, включая computed property keys и объекты, возвращенные методом, проходит runtime allowlist по типу handle, имени, аргументам и возвращаемому типу. Доступ к `constructor`, `prototype`, `__proto__`, browser/Node/network/storage APIs и свойствам вне списка дает `OFFICEJS_POLICY_VIOLATION`, независимо от конкатенации имени или alias. Native functions, getters и raw proxy objects не выходят в среду сценария; `call`/`apply`/`bind`, prototype traversal и передача callback из неё запрещены. Host adapters ограничены целевой workbook; workbook creation/open/import, внешние data connections и методы с файловыми/сетевыми побочными эффектами не включаются. Новое Office.js свойство доступно лишь после явного добавления adapter и policy tests. Результат копируется в bounded plain JSON; handle в результате отклоняется.

Начальные бюджеты MVP: code ≤64 KiB UTF-8, AST ≤10 000 nodes и depth ≤64, ≤100 000 interpreter steps, ≤1 000 итераций `for...of` суммарно, ≤1 000 host calls, ≤10 000 адресованных cells, ≤4 MiB собственных данных интерпретатора и result ≤1 MiB (либо меньший transport limit). Wall-clock deadline — 10 секунд. Проверки выполняются до allocation/конкатенации, обращения к host и после каждого await; bounded квант ≤1 000 steps уступает управление event loop. Source size/depth ограничиваются до глубокого parse/обхода; переполнение дает `SCRIPT_BUDGET_EXCEEDED`, не RangeError из бесконтрольной рекурсии. Budgets опубликованы в tool description и не отключаются через arguments. Большие задачи разбиваются клиентом или выполняются structured tools.

При исчерпании бюджета interpreter запрещает дальнейшие host calls и инвалидирует run handle; late await continuation не возобновляет сценарий. Невыполненные команды не отправляются через скрытый финальный sync: trusted executor имеет явный sync plan и завершает callback ошибкой при остановке. Уже отправленный Office.js sync отменить не обещается: ожидание клиента может закончиться с `OPERATION_OUTCOME_UNKNOWN`, а очередь workbook удерживается до фактического завершения sync; новая команда не считается безопасной только по истечении 10 секунд. После урегулирования исхода бюджетная ошибка содержит честный mutation outcome. Проверка бюджета — не обещание жесткого ограничения памяти/времени внутри самого Excel.

`new Function` из donor не переносится вообще. Альтернатива «AST-фильтр плюс native JS execution» отклонена: она не дает явного контроля доступа к возвращенным объектам и выполнения каждого шага. Отдельный Web Worker с raw Office.js proxies также не выбран. Цена ограниченного interpreter — поддержка подмножества синтаксиса и capability adapters вместо обещания выполнить любой JavaScript; собственная реализация требует negative/adversarial tests до публикации, а не считается доказанно безопасной лишь по наличию parser.

Изоляция среды не заменяет подтверждение изменений. В MVP любой сценарий, включая предполагаемое чтение, по умолчанию получает `force: false`: AST проверяется, но код не запускается, `Excel.run` не вызывается и snapshot не создается. Preview возвращает `requires_confirmation: true`, hash точного кода, target session, scope `workbook`, `effects: unknown`, `restore_supported: false` и непрозрачный короткоживущий `confirmation_token`. Токен связан с MCP-соединением, точным кодом и зафиксированной workbook session. Preview не обещает определить затронутые диапазоны произвольного сценария.

Выполнение разрешается только с `force: true`, соответствующим неистекшим confirmation token и `operation_id`. Registry preview tokens хранится в relay и проверяет `client_connection_id`. Замена кода/книги либо повторное использование токена для другой операции дает `DESTRUCTIVE_CONFIRMATION_REQUIRED` до execution. При первом запуске токен атомарно привязывается к operation id; повтор той же операции обслуживается journal до проверки срока token, не запускает код снова и остается доступным через `get_operation_status` после истечения preview. Даже подтвержденный код проходит sandbox checks. Статическое распознавание «безопасных» Office.js вызовов отклонено для MVP: aliases, setters и динамические ветвления делают такую классификацию ненадежной. Таким образом удаление листа через escape hatch не обходит явное подтверждение, хотя автоматический rollback произвольного сценария не обещается.

### 15. Object API использует capability adapters

Tables, charts, named ranges, conditional formatting и data validation получают отдельные adapters за общим `modify_object`. Для PivotTable сначала выполняется runtime capability check и Mac integration probe. Handler возвращает `API_NOT_SUPPORTED` с operation и requirement-set details, если функция недоступна.

Chart MVP реализуется поверх native `Worksheet.charts` и включает list/create/delete/source/type/title/position/size. Более богатое редактирование остается Phase 2.

### 16. Проверка строится слоями и завершается реальным Excel for Mac acceptance run

- Go unit/race tests: schemas, два независимых MCP client selections, фиксация queued target, timeout до/после dispatch, потерянный ACK/result, durable ledger/restart/deduplication, status-only queries, recovery в error, result TTL/quota, session resume и независимая ротация ключей.
- TypeScript unit tests с fake Office.js adapter: dispatcher, двумерное pagination/oversized cell, formula/value separation, инертные snapshots, partial-failure baseline/footprint, preview tokens, interpreter syntax/capability/budget adversarial tests и запрет late continuation.
- Contract tests: один набор protocol fixtures проходит Go и TypeScript validators.
- Mac integration tests: ранний gate G1 перед расширением; затем каждый Office.js handler на temporary workbook, rollback B10 с `=A1`, mixed/absolute/cross-sheet references и literal formula-like strings, partial failure и property-level conflicts, удаление через escape hatch до/после подтверждения, deadline во время sync и потеря result после единственной вставки строк.
- Mac evidence фиксирует точный build Excel, URL используемого Office.js CDN и время проверки, а также фактически поддержанные `ExcelApi` requirement sets и capability matrix. `Office.context.diagnostics.version` относится к Office host, а обновляемому CDN endpoint нельзя приписывать невыявленную «точную версию Office.js runtime».
- End-to-end acceptance: все 20 шагов из ТЗ, включая две книги и rollback, выполняются через реальный MCP client и sideloaded Add-in.
- Release tests: `go test -race`, cross-build минимум для `darwin/arm64`, `darwin/amd64`, `windows/amd64` и запуск `doctor` на целевых системах.

### 17. Уточнение снимков и доставки результатов

Согласованное уточнение от 2026-11-08: snapshot содержимого различает false, известный mixed/array state и недоступные признаки. Форматный footprint сохраняет только затрагиваемое оформление без содержимого. Невозможность гарантировать rollback возвращается через существующий preview/force контракт с адресом и наблюдёнными признаками. Сбой baseline после записи сохраняет `applied` и `recovery: blocked`. Готовые transport results получают отдельный отменяемый backoff повторной доставки при живом SSE, с дедупликацией POST и проверкой принадлежности retained entry перед обработкой позднего ACK.

## Risks / Trade-offs

- [Port Python relay может изменить edge-case semantics] → переносить state machine по состояниям, портировать donor tests до расширения API и запускать Go race detector.
- [Официальный Go MCP SDK развивается] → фиксировать совместимую major/minor version, использовать только server/tools/stdio core и держать protocol contract tests.
- [Разрешение автора `open-excel` не выражено стандартной лицензией в репозитории] → сохранить attribution и подтверждение разрешения; до публичного release получить или приложить письменное разрешение в форме, пригодной для распространения.
- [SSE timeout не доказывает отсутствие mutation] → durable operation ids, status query и late-result reconciliation; запрет replay всех возможно отправленных mutations, неизвестный исход требует ручной проверки, не автоматического повтора.
- [Office.js APIs различаются между Mac/Windows builds] → capability probes, explicit `API_NOT_SUPPORTED` и platform capability matrix.
- [Один Go binary не устраняет Office Add-in HTTPS/certificate requirements] → автоматизировать и документировать dev certificate flow отдельно, не изменять trust store без подтверждения.
- [Very-hidden snapshots увеличивают workbook и могут пережить сбой] → namespaced snapshot names, timestamp metadata, recovery даже при partial failure и безопасная ручная cleanup процедура; result cache TTL не удаляет snapshots.
- [Большие ranges создают память и latency] → bounded loads, двумерное chunking, полный envelope byte limit, явный `CELL_TOO_LARGE`, selective formatting и bounded Go channels.
- [`execute_officejs` остается чувствительной поверхностью] → interpreter без native evaluation, opaque handles и runtime capability allowlist, budgets, adversarial tests и structured tools по умолчанию.
- [Полные результаты содержат данные workbook] → отдельный cache с TTL/quota, бессрочно только минимальная дедупликация/recovery references, отсутствие raw payload в ledger/logs.
- [Go быстрее relay runtime, но не Excel] → не строить acceptance вокруг микробенчмарков host; измерять end-to-end small-range latency и оптимизировать количество `context.sync()`.

## Migration Plan

1. Зафиксировать donor revisions, attribution и разрешение на `open-excel`; создать Go/TypeScript skeleton без продуктовой логики.
2. Реализовать Go protocol, MCP stdio и relay state machine, портируя donor tests и удаляя gateway/chat модель.
3. Перенести разрешенный `open-excel` adapter/Vite scaffold и MIT taskpane transport, затем реализовать узкий safe slice: две книги/два клиента, small-range `set_range`, собственный snapshot/restore, durable status и lost-result recovery. Поддерживаемая запись не публикуется даже в slice без snapshot-before-write и доступного recovery status.
4. Пройти обязательный gate G1 в Excel for Mac до расширения API: разные target у двух клиентов; запись B10 с исходной `=A1` и rollback; потерянный ответ без второй mutation; частичная ошибка с восстановлением; рестарт только relay с рабочим старым token. Зафиксировать versions, результаты и связанные tests в существующих planning artifacts. Непройденный G1 останавливает расширение функций, но допускает исправления самого slice после согласования пользователя.
5. После G1 по capability specs добавить полные range copy/format/recalculate, structure, objects, search/inspect, расширенные rollback paths и restricted escape hatch.
6. Встроить production Add-in assets в Go binary, выполнить cross-build, contract/integration tests и полный acceptance run.

Развертывание MVP локальное: остановка `excel-live-mcp serve` и удаление/отключение sideloaded Add-in прекращают доступ. При откате версии незавершенные snapshot sheets не удаляются автоматически; recovery выполняется совместимой версией `restore_operation` либо документированной ручной процедурой после визуальной проверки.

## Open Questions

- Точная доступность отдельных PivotTable операций зависит от установленного build Excel for Mac; она будет записана в capability matrix после integration probe, не меняя общий API или архитектуру.
