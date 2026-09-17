# Происхождение материалов

Этот реестр относится к начальному каркасу проекта — задачам 1.2–1.4 изменения `build-excel-live-mcp-mvp`. Он отличает уже адаптированные материалы от запланированного переноса. Уведомления об авторстве и полный текст MIT донора сохранены в [NOTICE](../NOTICE). Собственная лицензия проекта пока не выбрана; этот документ её не устанавливает.

## Проверенные источники

| Донор | Зафиксированная ревизия | Обнаруженные сведения |
| --- | --- | --- |
| [BuWH/open-excel](https://github.com/BuWH/open-excel/tree/5bd3d3e4d3fd62bd997992b2e0a4003ecfb595eb) | `5bd3d3e4d3fd62bd997992b2e0a4003ecfb595eb` | В проверенной ревизии не найден файл LICENSE, COPYING или NOTICE; `manifest.xml` указывает провайдера Wenhe. |
| [henrysouchien/excel-mcp](https://github.com/henrysouchien/excel-mcp/tree/6c912246232e80c282ab4f3d4fc5b27e9901dbe5) | `6c912246232e80c282ab4f3d4fc5b27e9901dbe5` | Корневой [LICENSE](https://github.com/henrysouchien/excel-mcp/blob/6c912246232e80c282ab4f3d4fc5b27e9901dbe5/LICENSE) содержит MIT и строку `Copyright (c) 2026` без имени правообладателя. |

Ревизии и сведения проверены по локальным checkout доноров 2026-09-10. При дальнейшем переносе следует ссылаться на конкретный commit, а не считать изменяемую ветку источником уже перенесённого кода.

## Разрешение на open-excel

Пользователь сообщил в этой задаче: «Если надо копировать - копируй. Я связался с автором и он не против». На основании этого сообщения согласован перенос нужных частей для данного проекта с сохранением происхождения.

Это сообщение пользователя, а не приложенная переписка с автором. Сам текст разрешения автора, его точный объём и условия публичного распространения в репозитории отсутствуют. Нельзя обозначать донор как MIT или распространять наше собственное лицензионное обозначение на его материалы по умолчанию. До публичного релиза нужно получить у владельца проекта подтверждение разрешения и зафиксировать применимые условия в release/legal материалах; частную переписку не следует публиковать без отдельного согласования.

## Уже адаптировано в каркасе Add-in

Все строки ниже относятся к ревизии open-excel, указанной выше. Это адаптация scaffold, а не перенос полного приложения.

| Исходный путь | Путь в нашем проекте | Что сохранено и изменено |
| --- | --- | --- |
| `manifest.xml` | `addin/manifest.xml` | Базовая структура TaskPaneApp, Workbook host, ReadWriteDocument и SourceLocation. Новые UUID, название и локальный HTTPS URL; донорские ribbon VersionOverrides и иконки не перенесены. |
| `vite.config.ts` | `addin/vite.config.ts` | Каркас Vite config и локального server/preview/build flow. Удалены React plugin, provider/API proxies и автоматическое создание сертификатов. |
| `package.json` | `addin/package.json` | Шаблон команд разработки, сборки, typecheck, lint и format; Vite/TypeScript/Office.js types/Biome как инструменты разработки. Donor chat/provider runtime dependencies не перенесены. Версии нашего набора фиксируются отдельно. |
| `tsconfig.app.json` | `addin/tsconfig.json` | Strict TypeScript, bundler module resolution, Vite/Office.js types и проверки неиспользуемого кода. Удалены React JSX и build-info настройки; target изменён на ES2022, добавлены Node types и проверка `vite.config.ts`. |
| `biome.json` | `addin/biome.json` | Настройки форматирования и lint, включая запрет explicit `any`. Обновлены schema и исключения файлов под наш scaffold; JSX-настройки и часть отдельных правил донора не перенесены. |

Taskpane UI, проверки и сопроводительная документация каркаса написаны для этого проекта. OfficeWorkbookAdapter, donor execution handlers, chat UI, LLM orchestration, provider code и donor icons в этом блоке не копируются. Статус исполнения Office.js операций не следует выводить из наличия scaffold.

## Адаптированная основа Excel execution layer

| Исходный путь | Путь в нашем проекте | Что сохранено и изменено |
| --- | --- | --- |
| `src/lib/excel/a1.ts` | `addin/src/excel/a1.ts` | Сохранены преобразования A1 row/column; добавлены `$` markers, canonical rectangles, реальные границы A:XFD/1:1048576 и отказ от qualified/unbounded addresses. |
| `src/lib/adapters/types.ts`, `src/lib/types/workbook.ts` | `addin/src/excel/types.ts` | Граница adapter сокращена до непубличного foundation `setRange`; agent/chat types исключены, transport/session остаются вне Excel layer. |
| `src/lib/adapters/officeWorkbook.ts` | `addin/src/excel/office-workbook-adapter.ts` | Сохранено строгое разделение native `Range.values`/`Range.formulas`; добавлены размерности матриц, mixed slots, защита буквальных строк с начальными `+`/`-`/`=`/`'` и один batch/sync plan. Handler ещё не опубликован. |

Тесты `addin/tests/excel-adapter.test.mjs` характеризуют как сохранённые идеи донора, так и новые ограничения проекта. Донорский image compositor, preview/chat функции и другие handlers в этот перенос не входят.

## Characterization baseline Office.js escape hatch

| Исходный путь | Путь в нашем проекте | Что сохранено и изменено |
| --- | --- | --- |
| `src/lib/adapters/officeWorkbook.ts`, метод `executeOfficeJs` | `addin/src/excel/officejs-characterization.ts` | Сохранены наблюдаемые границы: один `Excel.run`, точная передача code/runtime context, ожидание runtime, финальный `context.sync()`, nullish fallback `{ success: true }` и JSON clone результата. Нативный `new Function` не перенесён: runtime обязателен как dependency без default implementation. Модуль не импортируется taskpane и handler не публикуется. |

`addin/tests/officejs-characterization.test.mjs` фиксирует порядок вызовов,
fallback/serialization и границы ошибок, а также проверяет отсутствие native
evaluator и production registration. Этот baseline не является sandbox и не
исполняет пользовательский код; безопасная замена строится последующими
задачами 12.2–12.11.

## Уже адаптировано в Go transport/session layer

Go-модели `internal/relay` и `internal/sessions` написаны заново для этого проекта. Они используют `python/excel_mcp/relay.py` из закреплённой MIT-ревизии `henrysouchien/excel-mcp` как поведенческий ориентир для request lifecycle, явной адресации workbook sessions, reconnect grace и replay чтений. Python runtime, FastAPI/gateway/chat code и исходные Python-модули в продукт не включены.

Тесты `internal/sessions/registry_test.go` и `internal/sessions/registry_external_test.go` адаптируют scenario-by-scenario существенные multi-session/reconnect/timeout случаи из `python/tests/test_relay_multi_session.py` и дополняют их специфичными для нашего design проверками `possibly_dispatched`, неизвестного исхода mutation, bounded queues, stale delivery, конкурентной отмены и освобождения ресурсов. Это поведенческий порт тестовых сценариев, а не дословная копия Python test suite.

## Адаптированные операции листов и структуры

| Исходный путь и ревизия | Путь в нашем проекте | Что сохранено и изменено |
| --- | --- | --- |
| `addin/src/taskpane/services/OfficeService.ts` из `henrysouchien/excel-mcp` `6c912246232e80c282ab4f3d4fc5b27e9901dbe5` | `addin/src/excel/sheets.ts` | По отдельности адаптированы native create, rename, delete и activate worksheet: null-object lookup, проверка конфликта имени, same-name no-op, запрет удаления последнего листа и used-range metadata. Добавлены typed results, stable sheet id, workbook identity и dependency-injected `Excel.run`. |
| тот же источник | `addin/src/excel/structure.ts` | По отдельности адаптированы native insert/delete rows и columns с направлениями `Down`/`Up`/`Right`/`Left`; hide/unhide добавлены через native whole-range `rowHidden`/`columnHidden`. Добавлены явный target sheet, null-object lookup, строгая проверка integer/count и границ сетки Excel до `Excel.run`. |

Донорские unsigned restore tokens, backup-copy orchestration и preview из этих методов не переносились: destructive preview, подписанный recovery contract и snapshot lifecycle реализуются отдельно по разделу 10 OpenSpec. `addin/tests/structure-adapters.test.mjs` фиксирует наблюдаемое поведение перенесённых примитивов. Публичные `modify_sheet` и базовые row/column actions `modify_structure` используют эти adapters; delete до раздела 10 честно сообщает `restore_supported: false`.

## Планируемое переиспользование — ещё не перенесено

Следующий список фиксирует источники для будущих согласованных блоков, а не утверждает наличие реализации.

Из open-excel:

- `src/lib/agent/tools.ts` — структура tool boundary как ориентир; agent runtime не переносится.
- оставшиеся методы `src/lib/adapters/officeWorkbook.ts` — только по отдельным будущим задачам; нативный `new Function` не переносится.

Из henrysouchien/excel-mcp под MIT:

- `python/excel_mcp/mcp_server.py`, `python/excel_mcp/tool_registry.py` — поведенческий эталон для будущих частей Go MCP server и tool registry; не Python runtime нашего продукта.
- `addin/src/taskpane/taskpane.ts` — выбранные SSE/reconnect/acknowledgement patterns.
- оставшиеся методы `addin/src/taskpane/services/OfficeService.ts` — только по отдельным будущим задачам; snapshot-copy формул в A1 не переносится.
- `python/tests/test_http_transport.py`, `python/tests/test_workbook_tools.py` — тестовые сценарии для последующего поэтапного портирования.

Небезопасный `new Function` из donor escape hatch не включается в продукт. Characterization baseline сохраняет только orchestration semantics через обязательную dependency injection; безопасная замена определена в design и не реализована одним лишь указанием источника.

## Как поддерживать реестр

При переносе существенного фрагмента добавляйте фактический исходный путь, commit, новый путь и описание адаптации в раздел уже перенесённых материалов. При необходимости оставляйте короткую ссылку на источник рядом с фрагментом. Не отмечайте запланированный перенос как выполненный заранее.

Сохраняйте upstream notices для реально перенесённых материалов и включайте их в соответствующую поставку. При обновлении доноров заново проверяйте их license/notice файлы. Зависимости Vite, TypeScript, Office.js tooling и будущего Go SDK имеют собственные условия; этот donor-реестр не является полным реестром зависимостей или готовым релизным лицензионным пакетом. Его подготовка остаётся отдельной задачей перед публикацией.
