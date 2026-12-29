## 1. Согласование и каркас проекта

- [x] 1.1 Согласовать Go + TypeScript architecture, границу переиспользования доноров и режимы единого host binary.
- [x] 1.2 Зафиксировать donor revisions, MIT attribution и предоставленное автором разрешение на копирование `open-excel` в `NOTICE`/developer documentation.
- [x] 1.3 Создать Go module skeleton для MCP server, relay, sessions, protocol, auth, host и CLI с форматированием, lint и test commands.
- [x] 1.4 Создать TypeScript/Vite Office.js Add-in skeleton на основе разрешенных частей `open-excel`, удалив chat/provider runtime и сохранив manifest/build flow.
- [x] 1.5 Добавить единые локальные команды setup, test, build и clean, проверяющие Go и TypeScript части без запущенного Excel.

## 2. Общий protocol и MCP contracts

- [x] 2.1 Описать versioned JSON Schemas для command/result envelopes, operation id/state/mutation outcome, независимого recovery блока, result availability/expiry и расширенной normalized error model.
- [x] 2.2 Описать input schemas всех 16 high-level MCP tools, включая `get_operation_status`, optional `session`, обязательный `operation_id` для исполняющих mutations, confirmation token и range cursor contracts.
- [x] 2.3 Встроить schemas в Go binary и подключить их к MCP registration и boundary validation.
- [x] 2.4 Генерировать или проверять TypeScript types/validators из тех же schemas без независимого дублирования контракта.
- [x] 2.5 Создать общие valid/invalid protocol fixtures и contract tests, выполняемые в Go и TypeScript.
- [x] 2.6 Проверить, что неизвестная protocol major version, tool name и невалидные arguments отклоняются до Office.js execution.

## 3. Go relay и session state machine

- [x] 3.1 Перенести MIT request states в idiomatic Go model, отделив transport lifecycle от execution outcome и добавив possibly-dispatched/unknown semantics из design.
- [x] 3.2 Реализовать thread-safe session/inflight registry и bounded delivery channels; cancellation до dispatch удаляет queued mutation, после dispatch отменяет только ожидание.
- [x] 3.3 Реализовать request id, nonce, delivery id и operation id validation с защитой от stale acknowledgement, duplicate completion и конфликтующего payload.
- [x] 3.4 Реализовать reconnect grace и replay допустимых reads; запретить повторную delivery возможно отправленных mutations даже без ACK.
- [x] 3.5 Портировать donor multi-session/reconnect/timeout tests и обеспечить прохождение `go test -race`.
- [x] 3.6 Проверить bounded queues, cleanup expired requests и отсутствие goroutine leaks при disconnect/timeout.
- [x] 3.7 Реализовать локальный durable operation journal с записью identity и possibly-dispatched state до отправки, ограниченными правами и без автоматического удаления deduplication records в MVP.
- [x] 3.8 Реализовать атомарную дедупликацию одновременных operation ids, late-result persistence, recovery unknown state после рестарта и `get_operation_status` без Excel execution.
- [x] 3.9 Проверить timeout в очереди, потерю ACK, потерю result после вставки, частичную ошибку, повтор с новым transport id/старым operation id, payload conflict, неизвестный id и сбой journal.
- [x] 3.10 Проверить перезапуск relay до/после dispatch и до/после durable result, сохранение unknown без автоматического повтора и документировать ручную проверку при окончательной потере результата.
- [x] 3.11 Разделить минимальный durable ledger и полный result cache; реализовать TTL 24 часа без продления повтором, quota 256 MiB, oldest-terminal eviction и startup/periodic cleanup без удаления deduplication/recovery records.
- [x] 3.12 Проверить result expiry/eviction при повторе operation id, сохранение recovery после очистки cache, отсутствие workbook values/formulas/code/raw errors в ledger и диагностических логах.
- [x] 3.13 Реализовать durable session resume registry и проверяемый credential для того же работающего Add-in; проверить рестарт relay с двумя одноименными workbook и запрет переноса session по имени.

## 4. Go HTTP/SSE relay и локальная безопасность

- [x] 4.1 Реализовать loopback-only HTTPS relay через `net/http` с health endpoint и корректным graceful shutdown.
- [x] 4.2 Реализовать authenticated SSE events, heartbeat, acknowledgement и result POST endpoints через versioned envelopes.
- [x] 4.3 Реализовать первоначальную генерацию и защищенное сохранение/configuration pairing secret, повторное использование при старте и constant-time bearer validation; не выводить secret вне явного pairing workflow.
- [x] 4.4 Реализовать точный production/dev origin allowlist и запрет внешнего bind без явной небезопасной настройки.
- [x] 4.5 Реализовать relay session listing/validation и прием только явной workbook target; не хранить общий текущий выбор MCP-клиентов в relay.
- [x] 4.6 Портировать HTTP transport/auth/routing tests и проверить disconnect/reconnect реальным SSE client fixture.
- [x] 4.7 Реализовать отдельный durable HMAC-SHA256 signing keyring с key id, owner-only доступом, atomic persistence, обычной ротацией с verification-only старыми ключами и явным отзывом с предупреждением.
- [x] 4.8 Проверить независимость pairing rotation от restore signatures, restart/key rotation/revocation, missing/corrupt state и отсутствие signing keys в taskpane/CLI/logs.

## 5. Go MCP stdio server, CLI и host assets

- [x] 5.1 Подключить официальный `modelcontextprotocol/go-sdk/mcp` с зафиксированной совместимой версией.
- [x] 5.2 Реализовать stdio MCP server, публикующий registry из общих schemas и проксирующий structured results/errors в relay.
- [x] 5.3 Реализовать подкоманду `serve` для долгоживущего relay и раздачи Add-in assets.
- [x] 5.4 Реализовать подкоманду `mcp` для MCP client configuration и подключения к существующему `serve` process.
- [x] 5.5 Реализовать `doctor` для проверки relay health, pairing configuration, HTTPS certificate, manifest origin и подключенных workbook sessions.
- [x] 5.6 Встроить production `addin/dist` через `go:embed` и сохранить отдельный Vite development mode.
- [x] 5.7 Добавить tests нескольких одновременных stdio subprocess, недоступного relay/Add-in и корректного graceful shutdown.
- [x] 5.8 Реализовать регистрацию отдельного client connection id, `switch_workbook` и независимый selected session в каждом stdio-соединении, explicit override без смены выбора и атомарную фиксацию target при приеме команды.
- [x] 5.9 Проверить клиентов А/Б с разными книгами, переключение при queued command, пустой выбор нового соединения и отключение target без перенаправления в другую книгу.

## 6. Add-in transport и первый vertical slice

- [x] 6.1 Реализовать taskpane pairing form и локальное хранение введенного secret без включения его в bundle.
- [x] 6.2 Адаптировать MIT SSE reconnect/heartbeat/acknowledgement pattern: удерживать terminal mutation result до durable ACK relay, при reconnect повторять result POST, но не execution; покрыть stale/replayed delivery tests.
- [x] 6.3 Реализовать явный dispatcher с boundary validation, последовательным исполнением MCP mutations одной workbook, сериализуемыми result envelopes и normalized errors.
- [x] 6.4 Реализовать регистрацию независимой workbook session с именем книги и активным листом.
- [x] 6.5 Перенести и адаптировать разрешенный `OfficeWorkbookAdapter`, A1 utilities и formula-safe `set_range` foundation.
- [x] 6.6 Реализовать минимальные handlers `get_workbook_context`, `get_selection` и small-range formula-safe `set_range`; не публиковать исполняющую запись до готовности 6.7–6.8.
- [x] 6.7 Реализовать минимальный typed snapshot и `restore_operation` для констант/scalar formulas и number format, регистрацию snapshot/token до mutation и footprint baseline без computed values по решению 13.
- [x] 6.8 Подключить recovery states к success/error/status, безопасное завершение pending sync, проверку partial-failure baseline и restart-safe key/session semantics.
- [x] 6.9 Подготовить test-only fault injection для потери result и ошибки после value sync до formatting; она не должна публиковаться как production endpoint.
- [x] 6.10 Пройти gate G1 в Excel for Mac: два клиента/две книги, B10 с исходной `=A1`, запись и rollback, потеря ответа без второй mutation, partial failure с restore и restart только relay со старым token. Зафиксировать evidence/versions и не расширять API до прохождения gate.

Разделы 7–12 расширяют прошедший G1 slice. При провале G1 разрешены диагностика и согласованные исправления slice, но не расширение API. Раздел 10 обобщает уже реализованный минимальный rollback, а не откладывает его до конца.

## 7. Чтение контекста и диапазонов

- [x] 7.1 Реализовать компактный `get_workbook_context` с sheets/used ranges и optional tables/charts/pivots/named ranges без cell dump.
- [x] 7.2 Расширить `get_selection` до values, formulas, number formats и ключевого formatting metadata, всегда читая live selection.
- [x] 7.3 Реализовать `get_range` с selective include, проверкой диапазона и сохранением прямоугольной формы данных.
- [x] 7.4 Реализовать двумерное cell/byte-limited pagination с absolute chunk address, original range, `truncated` и `next_cursor`, проверяя размер полного сериализованного ответа.
- [x] 7.5 Добавить optional CSV representation для больших value-only ranges с тем же continuation contract.
- [x] 7.6 Реализовать `find` по value, formula, sheet, named range, table, chart, format и error с ограниченными результатами без silent truncation.
- [x] 7.7 Реализовать `inspect_formula` с formula/value и capability-aware precedents/dependents response.
- [x] 7.8 Добавить end-to-end performance harness для small range и selection без flaky микробенчмарков Go-only слоя.
- [x] 7.9 Реализовать binding/TTL cursor, `CURSOR_INVALID`/`CURSOR_EXPIRED` и явный `CELL_TOO_LARGE` без silent truncation, пропуска ячейки или бесконечного продолжения.
- [x] 7.10 Проверить одну широкую строку, многострочный диапазон с длинными строками/formatting, oversized cell, JSON/CSV escaping и сборку всех chunks без пропусков/дубликатов.

## 8. Запись, копирование, форматирование и расчет

- [x] 8.1 Завершить `set_range`: независимая валидация размерностей values/formulas/number formats и одновременное применение переданных частей.
- [x] 8.2 Реализовать formatting mapper для font, fill, number format, alignment, wrap, borders, row/column size и autofit.
- [x] 8.3 После записи загружать computed values и возвращать workbook/sheet/affected range/summary/after metadata.
- [x] 8.4 Реализовать `copy_range` modes `all`, `values`, `formulas`, `formats` через native Excel copy behavior.
- [x] 8.5 Реализовать `recalculate` modes `workbook` и `full` через Excel calculation engine.
- [x] 8.6 Добавить adapter tests для запрета formula-as-value и Mac integration tests относительных/абсолютных ссылок, fill right/down и computed results.

## 9. Листы и структура workbook

- [x] 9.1 Перенести нужные MIT OfficeService sheet/row/column operations в модульные adapters с characterization tests.
- [x] 9.2 Реализовать `modify_sheet` actions create, rename, delete, activate, hide и unhide с null-object checks.
- [x] 9.3 Реализовать insert/delete/hide/unhide rows и columns через native Excel structural operations.
- [x] 9.4 Реализовать set row height, set column width и autofit rows/columns.
- [x] 9.5 Реализовать freeze/unfreeze panes и merge/unmerge.
- [x] 9.6 Добавить Mac integration tests обновления formula references при insert/delete и явных `SHEET_NOT_FOUND`/`RANGE_INVALID` errors.
- [x] 9.7 По согласованию владельца от 2026-11-05 опубликовать готовый `modify_sheet` целиком в обычном и managed MCP, синхронизировать setup probe, проверить stdio discovery/routing/validation и существующие sheet adapters, обновить документацию и собрать локальные Mac-приложения.

## 10. Safety и rollback

- [x] 10.1 Реализовать preview response для delete sheet/rows/columns, large overwrite и object delete при `force: false` без mutation.
- [x] 10.2 Расширить token/recovery contract раннего slice на все поддерживаемые operation kinds: key id из отдельного keyring, snapshot digest, signed footprint/baseline и независимые readiness checks.
- [x] 10.3 Расширить инертный snapshot раннего slice на полное поддерживаемое formatting и размеры строк/колонок без copy-all формул в A1.
- [x] 10.4 Расширить `restore_operation` на полный `set_range` footprint, восстанавливая только затронутые свойства и удаляя snapshot после проверки успешного restore.
- [x] 10.5 Добавить cleanup/recovery правила для orphaned/expired snapshot sheets без автоматического удаления потенциально нужных данных.
- [x] 10.6 По отдельности проверить Mac integration probes для delete sheet/rows/columns; доказать, что обратное создание/вставка не устраняет внешние `#REF!`, и оставить `restore_supported: false` для всех трёх operation kinds в MVP.
- [x] 10.7 Проверить, что каждый preview/write response содержит affected scope, summary и честный restore capability/token contract.
- [x] 10.8 Реализовать snapshot validation до write, прерывание при сбое снимка, detection неподдерживаемых spill/array/merged/value states и подтверждение записи без rollback.
- [x] 10.9 Реализовать канонический footprint comparison: formula strings/typed constants без computed values, только затронутый formatting, свойства целых строк/колонок при sizing/autofit, sheet identity/geometry continuity; сохранять snapshot при конфликте.
- [x] 10.10 Проверить Mac rollback B10 с `=A1`, относительных/абсолютных/смешанных/межлистовых формул, пустых ячеек, literal `=text`, размеров строк/колонок, snapshot failure и конфликтующего restore.
- [x] 10.11 Проверить отсутствие ложного конфликта при пересчете формулы/смене selection/правке цвета вне footprint и реальный конфликт при поздней смене ширины столбца вне исходного прямоугольника.
- [x] 10.12 Проверить recovery после каждого partial-failure checkpoint, token в error/status, pending/blocked baseline, запрет позднего переснятия baseline после следующей mutation и сохранение snapshot при неудаче самого restore.

## 11. Объекты Excel

- [x] 11.1 Реализовать `modify_object` dispatcher и adapters для table, chart, pivot table, named range, conditional format и data validation.
- [x] 11.2 Реализовать table и named-range create/update/delete/list paths с проверяемыми identifiers.
- [x] 11.3 Реализовать conditional-format и data-validation create/update/delete paths в пределах доступных Office.js APIs.
- [x] 11.4 Реализовать chart list/create/delete и update source/type/title/position/size без создания дубликатов.
- [x] 11.5 Реализовать PivotTable capability probe и поддерживаемые list/create/inspect/refresh/modify-source paths с `API_NOT_SUPPORTED` fallback.
- [ ] 11.6 Проверить на Excel for Mac capability matrix по всем публичным object actions и поддерживаемым вариантам полей, включая preview/`restore_supported` для delete и отсутствие mutation на `API_NOT_SUPPORTED`/`INVALID_ARGUMENTS`.

## 12. Ограниченный Office.js escape hatch

- [x] 12.1 Перенести разрешенный `execute_office_js` adapter как characterization baseline без публикации небезопасного handler.
- [x] 12.2 Зафиксировать Acorn parser и реализовать TypeScript tree-walking interpreter подмножества из design без eval/Function/native execution, с явными AST whitelist и typed local values.
- [x] 12.3 Реализовать opaque host handles и runtime get/set/call allowlist с контролем computed keys, arguments/returns, запретом prototypes/native functions/callbacks и workbook-external effects.
- [x] 12.4 Интегрировать подтвержденный interpreter с trusted Excel.run executor, явным sync plan, bounded plain-JSON serialization и normalized errors; публиковать handler только после выполнения 12.5–12.11.
- [x] 12.5 Добавить positive Office.js сценарии и negative security tests для network, globals, prototype escapes и несериализуемых результатов.
- [x] 12.6 Реализовать default preview для любого кода без execution/snapshot с hash, workbook scope, unknown effects, `restore_supported: false` и короткоживущим confirmation token.
- [x] 12.7 Реализовать relay registry preview tokens с привязкой к client connection id, точному коду/session и однократно к operation id; требовать `force: true` для исполнения, обрабатывать известные повторы через journal до expiry check.
- [x] 12.8 Проверить удаление листа без force, force без token, подмену кода/книги, истекший/reused token, однократное подтвержденное исполнение и сохранение sandbox checks после подтверждения.
- [x] 12.9 Реализовать source/AST/depth/steps/iterations/calls/cells/local-data/result budgets и 10-секундный deadline; проверки до allocations/host calls и после await, bounded yielding и запрет отключения budgets аргументами.
- [x] 12.10 Проверить unsupported loops/functions/regex, глубокий AST, computed constructor через alias/returned object, превышение памяти/шага/host call, oversized result и запрет late continuation после deadline.
- [x] 12.11 Проверить остановку до sync без скрытой отправки pending commands, deadline во время sync с честным unknown outcome и удержанием workbook queue; подтвердить Mac integration и документировать границы интерпретатора до публикации.

## 13. Сквозная проверка и cross-platform поставка MVP

- [x] 13.1 Выполнить полный Go и TypeScript unit/contract test suites, `go test -race`, lint, typecheck, build и strict OpenSpec validation.
- [ ] 13.2 Выполнить Mac integration suite в отдельных чистых temporary workbooks и зафиксировать точный Excel build, Office.js CDN URL/время проверки, результаты `ExcelApi` requirement-set probes и capability matrix; не выдавать версию Office host за отдельную версию обновляемой Office.js-библиотеки.
- [ ] 13.3 Пройти все 20 acceptance steps из ТЗ через реальный MCP client, две одновременно открытые книги и визуальную проверку Excel.
- [x] 13.4 Настроить reproducible cross-build минимум для `darwin/arm64`, `darwin/amd64` и `windows/amd64` с embedded Add-in assets.
- [x] 13.5 Проверить `doctor` и запуск binary на macOS; подготовить Windows smoke-test procedure до появления Windows test host.
- [x] 13.6 Добавить README с установкой, certificate/sideload, pairing, `serve`/`mcp`, подключением Codex и troubleshooting.
- [x] 13.7 Добавить MODEL/DECISIONS/CHANGELOG conventions для проектов пользователей без автоматического логирования мелких правок.
- [ ] 13.8 Подготовить лицензирование/attribution, разрешение автора, release artifacts и финальный handoff report с известными platform limitations.

## 14. Согласованное исправление редактирования свода и доставки результатов

- [x] 14.1 Различить mixed spill/array и недоступные признаки, ограничить форматные snapshots изменяемыми свойствами, сохранить preview/force без отката и добавить диагностику B5 и регрессии snapshot/baseline/outcome.
- [x] 14.2 Исправить AUD-04: повторять доставку готовых terminal results с ограниченным backoff при живом SSE, без повторного исполнения, с защитой от одновременной отправки, stop и смены session.
- [x] 14.3 Обновить документацию, выполнить профильные проверки и собрать/проверить локальные Mac-архивы. Живая проверка пользовательского свода отдельно, без автоматических изменений его книги.
