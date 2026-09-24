# Implementation questions and recorded assumptions

Этот файл хранит вопросы и сомнения, которые появились во время автономной реализации. Они не блокируют безопасную работу по уже согласованному OpenSpec; решения, требующие изменения продуктового поведения, здесь не считаются автоматически согласованными.

## 2026-09-12 — task 4.7

- Формат полного restore token относится к task 10.2. В 4.7 keyring подписывает и проверяет переданные вызывающим кодом канонические bytes и возвращает versioned signature с `key_id`; сериализация и привязка token к session/operation/snapshot будут добавлены в 10.2.
- Keyring предполагает одного владеющего им процесса `serve`. Конкурентный первый старт защищён атомарной публикацией, а rotation/revocation сериализуются внутри процесса. Межпроцессный mutable lock не добавляется до появления архитектуры запуска `serve` в 5.3; второй одновременно работающий `serve` должен будет запрещаться на уровне host lifecycle.
- Отзыв активного signing key запрещён: сначала требуется обычная ротация, затем явный отзыв verification-only ключа. Это сохраняет инвариант, что новые tokens всегда можно подписывать.
- Повторный аудит выявил неоднозначность missing state: автоматический `OpenKeyring` не способен отличить первый запуск от потери файла. Выбрана fail-closed граница из двух явных API: `InitializeKeyring` допускает атомарное создание для отдельного setup/bootstrap workflow, `OpenKeyring` требует существующий state и возвращает `ErrKeyringStateMissing`. Будущий обычный `serve` не должен вызывать initialization при каждом старте.

## 2026-09-12 — task 5.2

- До task 5.8 generic proxy принимает только явную `arguments.session`; per-stdio selected workbook state и `switch_workbook` здесь не создаются.
- MCP server продолжает публиковать только реально переданные handlers. Создание proxy factory не означает публикацию Excel tools до готовности соответствующих Add-in handlers и gate 6.6–6.8.
- Relay `result` передаётся как полный validated structured envelope, чтобы не потерять `execution_state`, `mutation_outcome`, `recovery`, `retry_safe` и operation correlation. Transport-only поля можно будет скрыть отдельным совместимым mapping только после появления output schemas; сейчас они не интерпретируются и не теряются.
- При ревью proxy-path найдено, что HTTP timeout стирал mutation outcome metadata. Выбрана fail-safe семантика: очередь, истёкшая до dispatch, возвращает полноценный `TIMEOUT` result с `not_started/not_applied/retry_safe=true`; после возможного dispatch возвращается `OPERATION_OUTCOME_UNKNOWN` с `unknown/unknown/retry_safe=false`. Recovery берётся из durable operation journal, а не конструируется заново в MCP-процессе. Явная отмена caller context до dispatch по-прежнему остаётся отменой MCP-вызова.
- После отмены самого MCP/HTTP caller уже невозможно доставить ему structured response по закрытому запросу. Если mutation могла быть отправлена, relay всё равно атомарно переводит durable operation status в `unknown`; следующий `get_operation_status` обязан показать `retry_safe=false`. Это отдельно проверяется на HTTP cancellation path и не интерпретируется как разрешение повторить mutation.

## 2026-09-12 — task 5.3

- Production `serve` по умолчанию использует стабильный `127.0.0.1:3000`, совпадающий с manifest origin. TLS certificate/key обязательны и только загружаются с диска; host не устанавливает certificate в trust store без отдельного явного workflow.
- До task 5.6 assets передаются host как `fs.FS`, а CLI использует `--assets-dir` (по умолчанию developer path `addin/dist`). Это оставляет ровно одну заменяемую границу для последующего `go:embed`, не встраивая build output преждевременно.
- Один state directory может принадлежать только одному работающему `serve`. Добавляется настоящий advisory lock с Unix/Windows реализациями; конфликтующий процесс завершается до открытия mutable journal/session state. Разные порты не обходят эту защиту.
- Pairing secret читается из `EXCEL_LIVE_MCP_PAIRING_SECRET` либо генерируется/переиспользуется в owner-only state. В диагностике разрешён только источник credential, не plaintext. Signing keyring пока не открывается процессом: он не нужен transport host до появления restore-token runtime в 10.2, а его явная initialize/open граница остаётся fail-closed.
- Shutdown сначала останавливает maintenance и закрывает session registry, чтобы SSE/ожидающие команды завершились с консервативным durable outcome, затем ждёт HTTP handlers. Если заданный deadline истёк из-за постороннего зависшего handler, server connections закрываются принудительно; state lock освобождается только после остановки mutable registry и HTTP listener.

## 2026-09-12 — task 5.4

- `mcp` не создаёт pairing state: он читает configured secret из `EXCEL_LIVE_MCP_PAIRING_SECRET` либо требует уже существующий owner-only `pairing.json`, созданный `serve`. Credential передаётся RelayClient как redacted request authorizer и не возвращается строкой из auth API.
- Для self-signed development certificate поддерживается явный `--tls-ca`; без него используются системные roots. HTTP proxy для loopback relay принудительно отключён, чтобы bearer не мог уйти в environment-configured proxy.
- До task 5.8 client connection id генерируется локально заново для каждого `mcp` subprocess. Authenticated выдача/регистрация id relay и binding preview tokens будут заменять эту временную границу в 5.8.
- CLI `mcp` публикует только реализованный relay-local `list_workbooks`. `switch_workbook` и per-connection selection относятся к 5.8, `get_operation_status` — к status handler, а Add-in-dispatched tools не публикуются до готовности соответствующих handlers и safety gate 6.6–6.8.

## 2026-09-12 — task 5.5

- `doctor` выполняет все независимые проверки и сообщает несколько failures за один запуск: manifest SourceLocation origin, pairing configuration, TLS certificate/hostname, `/health` и authenticated session listing.
- Ноль подключённых workbook sessions считается failed readiness check и даёт ненулевой exit code: transport host сам по себе жив, но Excel Add-in не готов принимать команды. В диагностике выводится только количество sessions, без имён листов, workbook data или credential material.
- Manifest проверяется по origin `SourceLocation`, а не по точному path `taskpane.html`; relay origin обязан уже пройти ту же loopback HTTPS validation, что и MCP client.

## 2026-09-12 — task 5.6

- `go:embed` включается build tag `production`: release workflow сначала создаёт `addin/dist`, затем собирает binary с `-tags production`. Благодаря отдельной `!production` реализации обычные `go test`/`go vet` продолжают работать после `npm run clean`, когда generated `dist` отсутствует.
- В production `serve` без `--assets-dir` использует embedded FS. Явный `--assets-dir` остаётся development override; в обычной non-production Go-сборке он обязателен. Vite dev/preview по-прежнему запускаются отдельно и не подменяются Go asset server.

## 2026-09-12 — task 5.7

- Несколько stdio subprocess проверяются через настоящий `mcp.CommandTransport` и текущий test executable в helper mode: два отдельных OS process одновременно проходят MCP initialize и держат параллельные tool calls к одному HTTPS relay.
- Пока Add-in registration относится к 6.4, его недоступность наблюдаема как успешный пустой `list_workbooks`; это не считается transport failure и stdio server остаётся работоспособным. Недоступный relay возвращается как structured `WORKBOOK_NOT_CONNECTED`, после чего то же stdio-соединение продолжает отвечать на MCP ping.
- Graceful shutdown stdio проверяется закрытием client sessions: stdin закрывается по MCP transport contract, оба subprocess завершаются сами с нулевым кодом, без SIGTERM fallback и без вывода в stderr. Graceful shutdown долгоживущего `serve`, включая активный SSE и forced fallback по deadline, уже проверяется host integration tests и повторно не дублируется новым subprocess harness.

## 2026-09-12 — task 5.8

- Relay выдаёт `client_connection_id` через authenticated `POST /v1/clients`; идентификатор генерируется CSPRNG внутри `serve`, а не принимается от MCP subprocess. В MVP endpoint не хранит долговечный реестр клиентов: pairing уже авторизует caller, а id служит уникальной привязкой состояния/будущих confirmation tokens, не отдельным credential.
- Регистрация выполняется лениво при первом relay-local или workbook tool call и повторяется после временной ошибки. Поэтому недоступный при старте `serve` не ломает MCP initialize/stdio process: tool получает structured `WORKBOOK_NOT_CONNECTED`, а позднейший вызов может зарегистрироваться после восстановления relay.
- Один `ClientConnection` принадлежит ровно одному stdio server и защищает выбранную session mutex. Workbook handler читает explicit override либо текущий выбор ровно один раз до сетевого вызова; последующий `switch_workbook` не способен изменить уже зафиксированный target. Explicit override никогда не записывается как текущий выбор.
- `switch_workbook` публикуется сразу как полностью relay-local handler и меняет выбор только после успешной live validation session. Add-in-dispatched tools получают эту selection boundary, но по-прежнему не публикуются CLI до реализации соответствующих Office.js handlers и safety gate 6.6–6.8.

## 2026-09-12 — task 6.1

- Secret хранится в `localStorage`, а не в `Office.context.document.settings`. Document settings персистятся внутри файла книги и ушли бы с каждой её копией; это сделало бы pairing credential частью пользовательских данных. Явного указания в design на этот счёт не было, выбор зафиксирован здесь.
- Формат credential (`pair-v1.` + 43 символа base64url) продублирован в TypeScript как regex. Он совпадает с `validPairingSecret` в Go, но общего fixture между языками для него нет: при изменении длины секрета нужно править обе стороны. Отдельный cross-language fixture не добавлялся, чтобы не расширять задачу.
- Контроллер проверяет ввод через `isValidPairingSecret` вместо `try/catch` по `InvalidPairingSecretError`: `instanceof` не выдерживает двух раздельно собранных копий модуля (обнаружено тестом). Исключение осталось только для программной ошибки вызывающего кода.
- **Исторический пробел 6.1, закрыт 2026-09-24.** На этом этапе `serve` печатал только источник credential, а пользователь мог получить сгенерированный secret лишь чтением `pairing.json`. Впоследствии пользователь согласовал явную команду `excel-live-mcp pairing show`; её реализация и проверки описаны ниже в release onboarding.

## 2026-09-12 — tasks 6.2–6.4

- Регистрация session потребовала нового endpoint `POST /v1/registrations` и двух схем (`session_registration`, `session_registration_result`). В design они явно не перечислены, но 6.4 без них нереализуема: `RegisterNew`/`Resume` существовали только как Go API. Session id выбирает relay; Add-in передаёт лишь connection id и display metadata.
- Отклонённый resume credential отвечает `403` без различения «session не существует» и «credential не подходит». Иначе подбор credential позволял бы перечислять живые sessions.
- SSE читается через `fetch` + собственный парсер, а не через `EventSource`: браузерный `EventSource` не умеет задавать `Authorization`, а все endpoints relay требуют bearer. Это вынужденное решение, не предпочтение.
- Повторная доставка уже исполненной команды перепривязывает только `delivery_id` сохранённого результата. Это соответствует документированному поведению relay при read replay; request/session/nonce/operation корреляция не меняется.
- При отклонённом resume удерживаемые результаты старой session отбрасываются: доставить их больше некуда. Их исход остаётся в durable journal relay как `unknown` и требует ручной проверки по documented recovery path.
- Dispatcher считает исход mutation `unknown` по умолчанию при любом брошенном исключении. Обработчик может понизить до `not_applied` только явно. Это делает консервативный ответ поведением по умолчанию, а не забытой веткой.
- `instanceof` дважды оказался неверным инструментом: отдельно собранные копии модуля дают разные классы. Для `ResumeRejectedError` добавлен стабильный дискриминатор `resumeRejected` и предикат `isResumeRejected`; пропуск этой проверки вызывал бесконечный цикл переподключения (найдено тестом, который упал по OOM). В тестах транспорта добавлен предел числа повторов, чтобы подобная регрессия падала читаемо.
- `Dispatcher` сериализует и чтения тоже, а не только mutations. Design требует последовательности только для mutations; общая очередь дополнительно не даёт чтению наблюдать частично применённую запись. Если это окажется дорого по latency, разделение очередей — отдельное изменение.
- До task 6.6 таблица обработчиков была пуста: любая доставленная Excel-команда получала `UNKNOWN_TOOL`, и это было наблюдаемо, а не замаскировано заглушкой.

## 2026-09-12 — audit 5.9/6.1–6.4 и task 6.5

- **Решено пользователем.** Fallback `defaultConnectionId()` теперь fail-closed при отсутствии Web Crypto и покрыт regression test; детерминированный `addin-000…` больше не создаётся.
- **Решено пользователем.** Строковые values, начинающиеся с `+`, `-` или `=`, экранируются ведущим Excel text-prefix апострофом. Mac gate дополнительно должен подтвердить, что прочитанное значение равно точному исходному тексту, а формула отсутствует.
- **Решено пользователем.** `null` в `formulas` без матрицы `values` отклоняется до `Excel.run` как `INVALID_ARGUMENTS`. Условие добавлено в общую schema и продублировано защитой adapter boundary.
- **Решено пользователем после аудита.** Excel использует ведущий апостроф как text-prefix и не возвращает его как часть значения. Adapter теперь удваивает любой ведущий апостроф; unit test покрывает `'foo`, `'=foo` и `''foo`, а Mac gate должен подтвердить их точный round trip.

## 2026-09-12 — task 6.6

- Production Dispatcher публикует только безопасные чтения `get_workbook_context` и `get_selection`. Formula-safe `set_range` handler существует отдельно для тестирования vertical slice, но намеренно не входит в read handler table и не импортируется taskpane entry point до snapshot/recovery 6.7–6.8.
- Минимальный `get_workbook_context` возвращает workbook, active sheet, optional live selection и sheets/used ranges. `include_objects: true` явно отвечает `API_NOT_SUPPORTED`, а не молча выдаёт неполный ответ; object lists относятся к 7.1.
- Минимальный `get_selection` пока возвращает values и отделённую матрицу A1 formulas; number formats и formatting metadata относятся к 7.2. Каждый вызов заново использует `workbook.getSelectedRange()`, кэш выделения не вводится.
- Минимальный `set_range` handler принимает только values/formulas. `number_formats` и `format` явно отклоняются до обращения к workbook; полноценное совместное применение относится к 8.1–8.2.
- **Решено пользователем после аудита.** `Range.formulas` возвращает значение обычной ячейки, если формулы нет, поэтому проверка только по ведущему `=` ошибочно классифицировала literal `=text` как формулу. Adapter теперь получает точную маску через `getSpecialCellsOrNullObject(Excel.SpecialCellType.formulas)` и накладывает её на `Range.formulas`; при отсутствии ExcelApi 1.9 возвращается `API_NOT_SUPPORTED`, без эвристики. Unit test проверяет literal/formula рядом, G1 должен повторить сценарий в Excel for Mac.
- Загрузка computed after-state для `set_range`, отмеченная повторным аудитом, намеренно остаётся в task 8.3. В 6.6 handler не публикуется, а задача требует только formula-safe execution foundation; преждевременно расширять результат записи не нужно.

## 2026-09-12 — task 6.7

- **Решено пользователем.** Добавляется явная идемпотентная команда `excel-live-mcp init --state-dir …`, которая вызывает `InitializeKeyring`. Обычный `serve` только открывает существующий keyring через `OpenKeyring` и fail-closed завершается при missing/corrupt state, не подменяя потерянный signing state. Developer `npm run setup` не изменяет пользовательское runtime state.
- **Решено пользователем.** Чтобы host действительно проверял snapshot digest, а не доверял хешу Add-in, typed snapshot JSON передаётся через authenticated loopback endpoint только транзитом. Host канонизирует payload, вычисляет SHA-256, подписывает claims (`session`, исходный `operation_id`, `set_range`, `snapshot_id`, digest) и durable-регистрирует `recovery: pending` до HTTP 200; значения/формулы не сохраняются в Go ledger или result cache. Сам payload остаётся в книге как base64url chunks на namespaced very-hidden sheet.
- **Решено пользователем.** Минимальный rollback fail-closed ограничивается ExcelApi 1.13+: `valueTypes` отличает blank/string/number/boolean и запрещает неподдерживаемые constant types; `hasSpill`/`savedAsArray` (1.12) запрещают dynamic/legacy arrays; `getMergedAreasOrNullObject` (1.13) запрещает merged target. На старом API `set_range` с rollback возвращает `API_NOT_SUPPORTED`, а не выполняется без доказанного snapshot round trip. Это раньше общего task 10.8, но необходимо, чтобы публикуемый после 6.8 G1 slice не обещал restore для неподдерживаемого состояния.
- Snapshot и фактический baseline хранятся отдельными наборами base64url chunks на листе `_xlmcp_recovery_v1` с marker в `A1`; лист каждый раз принудительно переводится в `VeryHidden`. В snapshot cells отсутствуют computed values: формула хранится только как точная A1 string, константа — как typed JSON, пустота — отдельным variant. Number format сравнивается и восстанавливается только когда он входил в write footprint.
- Add-in до mutation перечитывает сохранённые chunks, валидирует payload общей schema и сверяет локальный SHA-256 канонического JSON с digest из durable host ACK. Локальная канонизация повторяет сортировку ключей и HTML/U+2028/U+2029 escaping `encoding/json`, используемые Go host; несовпадение прерывает запись.
- После любого начавшегося write handler пытается снять фактический baseline, включая ветку ошибки `context.sync`; baseline не строится из ожидаемого input. Если baseline не удалось проверить, recovery остаётся `blocked`, snapshot не удаляется и mutation не повторяется.
- `OfficeRecoveryStore.restore` принимает только уже проверенный host-ом `snapshot_id` и signed digest, сравнивает текущий footprint с baseline, восстанавливает formulas через `Range.formulas`, typed constants через `Range.values`, проверяет результат и только затем очищает snapshot rows. Парсинг/проверка token и durable readiness намеренно остаются host-side связкой task 6.8; raw token не доверяется Add-in adapter.
- Исполняющие `set_range` и `restore_operation` по-прежнему не подключены к production taskpane до завершения 6.8. Task 6.7 добавляет их concrete adapter/handler boundaries и tests, но не снимает safety gate, установленный в 6.6.

## 2026-09-13 — task 6.8

- **Решено пользователем.** `blocked` сохраняет `restore_token` только при точном совпадении token/snapshot с ранее durable-зарегистрированным состоянием `pending`; подмена отклоняется как completion conflict. Host всё равно авторизует `restore_operation` только из `ready`, поэтому наличие ссылки в `blocked` не обходит baseline verification.

## 2026-09-13 — task 6.9

- Fault injection оставлен исключительно в test doubles: `fakeRelay.failResults` теряет первый POST результата именно для `set_range`, затем reconnect повторно отправляет сохранённый envelope при единственном execution; отдельный fake adapter фиксирует применённые values, падает до formatting и позволяет recovery снять фактический partial baseline.
- Production transport, Office adapter, taskpane, env/CLI и HTTP API не получили fault flags или диагностических endpoints. Эти тесты доказывают orchestration semantics, но не подменяют G1 в реальном Excel for Mac.

## 2026-09-13 — gate G1 preparation

- Проверенное окружение: macOS 26.5.2 (25F84), arm64; Excel for Mac 16.112.4 (16.112.26090911); Go 1.26.6; Node.js 26.8.1; npm 11.19.0; исходная ревизия workspace `f0770f4` с незакоммиченным change implementation.
- Перед реальным gate зелёные проверки: `go test ./...`, `go test -race ./...`, `go vet ./...`, Add-in 248 tests, TypeScript typecheck, Biome lint, production Vite build, `git diff --check`, strict OpenSpec validation. Test-only G1 fault scenarios отдельно подтверждают потерю result без второго `set_range` execution и partial values state до formatting с фактическим baseline.
- **Разрешено пользователем.** Создан отдельный двухдневный development certificate с SAN `localhost`/`127.0.0.1`, private key находится вне репозитория во временном каталоге; certificate импортирован и доверен в пользовательском login Keychain. Установка sideload manifest также явно разрешена.
- **Требует подтверждения перед исправлением production logic.** На этом Mac `localhost` сначала резолвится в `::1`, тогда как default relay bind — только `127.0.0.1:3000`, а manifest использует `https://localhost:3000`. Проверка `https://127.0.0.1:3000/health` успешна с системным trust, но `https://localhost:3000` попадает в другой IPv6 listener и TLS handshake завершается ошибкой. Возможные исправления: согласованно перейти в manifest/origin на `127.0.0.1` либо добавить dual-stack/отдельный `::1` listener. До решения G1 использует временный sideload manifest/origin `https://127.0.0.1:3000`, не изменяя production source.
- До sideload фактические сценарии G1 (две книги/два MCP-клиента, B10 `=A1`, rollback, потеря result, partial failure и restart только relay со старым token) не запускались, поэтому task 6.10 остаётся незакрытой и API из разделов 7–12 не расширяется.

## 2026-09-14 — gate G1 execution

- Реальный Excel for Mac подтвердил две независимые книги и два MCP stdio-клиента, точное исходное `B10 =A1`, запись `B10 = 99`, сохранение `recovery: ready`, restart только relay с тем же state directory и восстановление старым token обратно в точную формулу `=A1`. Вторая книга сохраняла собственное `B10 = 222`. Secrets и plaintext restore tokens в evidence не выводились; локальный token file имел mode `0600`.
- Потеря ответа воспроизведена на единственной реальной mutation `C11 = 314`: клиент отменил ожидание после dispatch, новый MCP-клиент получил через `get_operation_status` поздний `succeeded/applied/ready`, а durable correlation сохранила один delivery id. Попытка повторить тот же operation id не дошла до Excel, но ошибочно вернула `OPERATION_ID_CONFLICT` вместо исходного результата.
- **Решено пользователем.** Cached terminal result по-прежнему хранит исходную transport correlation, но identical replay теперь перепривязывает только копию внешнего result envelope к новым `id`/`session`/`nonce`/`delivery_id` и тому же `operation_id`. Семантический result/error, execution state, mutation outcome и recovery metadata не меняются; durable cached body не перезаписывается и новая Excel delivery не создаётся. Сквозной regression test через настоящий control HTTP handler проверяет HTTP 200, новую корреляцию ответа, неизменность durable body и пустые queued/active delivery.
- Реальный partial fault выполнен отдельной временной sideload-сборкой вне репозитория: в `C10` исходная формула `=A1`; values sync применил `123`, fault сработал до number format, Excel визуально сохранил `General`, а host durable-зафиксировал фактический baseline и `recovery: ready` при `possibly_dispatched/unknown`.
- **Решено пользователем.** Завершившийся handler error теперь возвращает терминальный `execution_state: failed`, сохраняя независимый `mutation_outcome: unknown`, если фактический workbook effect нельзя доказать. Host принимает такой error-envelope как terminal late result. Строго verified источник `possibly_dispatched/unknown/unknown` с durable `recovery: ready` разрешён для restore только при прежних точных session/tool/token/snapshot/baseline checks; running и любые иные нетерминальные комбинации остаются запрещены. Dispatcher, journal и настоящий transport HTTP handler покрыты regression tests.
- Повторный реальный partial fault выполнен обновлённой временной sideload-сборкой: `C10` была заранее установлена в точную формулу `=A1`; values sync применил `456`, затем test-only fault сработал до number format. MCP получил terminal `failed/unknown/ready`, `restore_operation` успешно восстановил snapshot, Excel formula bar подтвердил точную `=A1`, а durable journal сохранил источник как `terminal/failed/unknown` с `recovery: restored`. Вместе с ранее пройденными двумя книгами/двумя клиентами, relay-only restart со старым token и потерей ответа без второй mutation это закрывает gate G1; production API разделов 7–12 при проверке не расширялся.

## 2026-09-15 — task 7.1

- `get_workbook_context` по умолчанию сохраняет прежний компактный ответ: workbook, active sheet, optional selection и sheets с used ranges. Object collections не загружаются без явного `include_objects: true`.
- Расширенный ответ перечисляет только компактную identity metadata: tables `{id,name,sheet}`, charts `{id,name,sheet,type}`, pivot tables `{id,name,sheet}` и named ranges `{name,scope,sheet?}`. Workbook- и worksheet-scoped named constants отфильтровываются по `NamedItem.type`; значения, формулы, formatting и object contents не читаются.
- Метаданные объектов загружаются вместе с used ranges во втором Office.js metadata batch после получения списка worksheets, сохраняя один `Excel.run` и два `context.sync()`. Focused adapter/handler tests и полный Add-in suite подтверждают optional behavior и отсутствие object keys в обычном ответе.

## 2026-09-15 — task 7.2

- `get_selection` продолжает вызывать `workbook.getSelectedRange()` заново при каждом запросе и в том же Office.js batch загружает values, native formulas, `numberFormat` и compact range-level formatting.
- Formatting ограничен ключевой uniform metadata: font name/size/bold/italic/underline/color, fill color, horizontal/vertical alignment и wrap text. Смешанное или недоступное единое значение нормализуется в JSON `null`; per-cell style dump, borders и размеры строк/столбцов не добавляются на этом этапе.
- Exact formula mask через `getSpecialCellsOrNullObject(Formulas)` сохранена, поэтому literal `=text` остаётся значением, а не формулой. Focused tests проверяют смену live selection, прямоугольные number formats и formatting; полный Add-in suite, typecheck, lint и production build проходят.

## 2026-09-15 — task 7.3

- `get_range` принимает только один ограниченный прямоугольный A1-адрес без квалификатора листа. Absolute markers разрешены, перевёрнутые углы канонизируются, а целые строки/столбцы и адреса за пределами сетки Excel отклоняются до `Excel.run` как `INVALID_ARGUMENTS`.
- Если `include` не задан, читаются `values` и `formulas`; при явном `include` Office.js загружает только запрошенные категории из `values`, `formulas`, `number_formats` и `formatting`. Ответ всегда сохраняет двумерные матрицы и возвращает workbook, sheet, абсолютный адрес фактического chunk и его размеры, не добавляя незапрошенные поля.
- Формулы снова определяются по exact formula mask, но values-only запрос не требует ExcelApi 1.9. `cursor` и CSV намеренно остаются явными `API_NOT_SUPPORTED` до задач 7.4 и 7.5. Целевые тесты (26), полный Add-in suite (256), typecheck, lint и production build проходят.

## 2026-09-15 — task 7.4

- 2D chunk planner живёт в Add-in: исходный прямоугольник сначала ограничивается по `max_cells` до Office.js load, а не после получения слишком большого массива. Очередь хранит непересекающиеся right/bottom rectangles в детерминированном row-major порядке; широкая одна строка естественно делится по колонкам.
- После чтения candidate измеряется точный UTF-8 размер полного success result envelope с transport correlation, page metadata и фактическим opaque cursor. Не помещающийся candidate делится по более длинной оси и перечитывается; discarded candidate cursors удаляются. Одиночная непомещающаяся ячейка уже завершается `CELL_TOO_LARGE`, а окончательная проверка минимального error-envelope остаётся в 7.9.
- Cursor state хранится только в памяти Go relay через authenticated `/v1/range-cursors`; Excel получает opaque token и не хранит continuation локально. `serve` задаёт `--range-max-cells` и `--range-max-bytes`, Add-in читает эти limits у relay. Текущий store обеспечивает рабочее продолжение и исчезает при restart; binding, TTL/eviction, атомарное одноразовое продвижение и различение `CURSOR_INVALID`/`CURSOR_EXPIRED` остаются задачей 7.9.
- `range_page` возвращает session, устойчивый worksheet id, фактический абсолютный chunk address, canonical original range, include/representation, `truncated` и optional `next_cursor`. Formatting `get_range` приведён к прямоугольной per-cell матрице, как требует schema, а отсутствие формулы кодируется пустой строкой внутри read-page formula matrix.
- После прохождения G1 read slice опубликован в MCP: `get_workbook_context`, `get_selection` и `get_range`. Чистые planner/coverage tests, relay store/HTTP tests, schema validation каждой страницы, полный Go suite, Add-in suite (264), lint, typecheck и production build проходят.

## 2026-09-15 — task 7.5

- `representation: "csv"` использует тот же 2D cell/byte planner, relay cursor и original-range binding, но разрешён только с явным `include: ["values"]`. В page возвращается поле `csv`, а JSON `values` и другие матрицы не дублируются.
- Encoder использует CRLF между строками, удваивает кавычки и заключает в кавычки поля с запятой, кавычкой, CR или LF. `null`/`undefined` становятся пустыми полями, boolean и finite number сериализуются однозначно; объекты, non-finite числа и непрямоугольные/пустые матрицы отклоняются вместо неявного преобразования.
- CSV page проверяется тем же лимитом полного UTF-8 envelope уже после escaping, поэтому кавычки и переводы строк входят в byte budget. Focused continuation/schema tests, полный Add-in suite (268), lint, typecheck и production build проходят.

## 2026-09-15 — task 7.9

- **Согласовано пользователем.** Cursor transport обобщён до authenticated `/v1/cursors` с явным kind `range | find`, чтобы `find` использовал тот же жизненный цикл без копирования range-specific хранилища. State остаётся только в памяти relay; restart считается потерей и даёт `CURSOR_EXPIRED`.
- Cursor имеет настраиваемый TTL (`--cursor-ttl`, по умолчанию 5 минут) и атомарно потребляется при continuation. Повторное либо конкурентное использование уже потреблённого token возвращает `CURSOR_EXPIRED`, а malformed token, другой kind или несовпавшая привязка возвращают `CURSOR_INVALID` без повторной страницы.
- Range binding проверяет session, исходно запрошенное имя листа, устойчивый worksheet id, canonical original range, include/representation, номер страницы и непересекающуюся очередь оставшихся прямоугольников. Used-range geometry читается в том же `Excel.run`; её известное изменение между страницами инвалидирует continuation.
- Host не принимает `--range-max-bytes` меньше 2048 байт. Regression test с максимально длинными correlation identifiers подтверждает, что полный `CELL_TOO_LARGE` error envelope помещается в этот минимум, содержит адрес/required/limit и не усекает oversized cell.
- Полный Go suite, Add-in suite (273), typecheck, lint и production build проходят после изменения контракта.

## 2026-09-15 — task 7.6

- `find` опубликован через MCP и поддерживает `value`, `formula`, `sheet`, `named_range`, `table`, `chart`, `format` и `error` с областью workbook или одного листа. Текстовые совпадения — регистронезависимая подстрока; formula использует точную маску формульных ячеек, поэтому literal `=text` не считается формулой, а error требует native `Range.valueTypes = Error`.
- **Согласовано пользователем.** Format query использует канонический `field=value`. Поддержаны `font.name`, `font.size`, `font.bold`, `font.italic`, `font.underline`, `font.color`, `fill.color`, `number_format`, `horizontal_alignment`, `vertical_alignment` и `wrap_text`; строки сравниваются без учёта регистра, числа и boolean — по типизированному равенству.
- Cell search строит компактный индекс всех worksheets, включая hidden, и за один вызов загружает не больше общего `max_cells`. Курсор хранит только прогресс, исходные параметры и snapshot workbook/sheet identity/used-range geometry; результаты не складываются в relay. Metadata search использует те же cell/byte limits как предел числа совпадений и полного success envelope.
- Непросмотренная область всегда возвращает `truncated: true` и `next_cursor`, в том числе если текущий chunk не содержит совпадений. Byte overflow делит candidate и перечитывает его без пропусков/дубликатов; одиночное непомещающееся совпадение завершается `CELL_TOO_LARGE`. Изменение параметров, identity, geometry или object snapshot даёт `CURSOR_INVALID`; истечение/потеря state сохраняет `CURSOR_EXPIRED`.
- Добавлен строгий `find_page` result schema с типоспецифичными match shapes и valid/invalid fixtures. Целевые тесты покрывают скрытые листы, формулы, значения, errors, formatting, metadata, pagination и cursor binding; полный Go suite, Add-in suite (288), vet, lint, typecheck, production build и strict OpenSpec validation проходят.

## 2026-09-15 — task 7.7

- **Согласовано пользователем.** `inspect_formula` возвращает только прямые зависимости (`scope: direct`), а не транзитивный граф. Формула определяется exact formula mask через ExcelApi 1.9, поэтому literal `=text` остаётся строковым значением с `formula: null` и `is_formula: false`; computed value и native `value_type` возвращаются независимо от dependency APIs.
- Precedents и dependents читаются отдельными Office.js batches и имеют независимые статусы `available`, `none`, `unsupported` или `error`. `Range.getDirectPrecedents` проверяется по ExcelApi 1.12, `Range.getDirectDependents` — по ExcelApi 1.13; отсутствие requirement set или метода даёт структурированный `API_NOT_SUPPORTED`, а Office.js `ItemNotFound` нормализуется в `none` с пустым массивом.
- Адреса из `WorkbookRangeAreas.addresses` сохраняют квалификатор листа. Любая другая ошибка dependency lookup остаётся локальной для одной стороны как `OFFICEJS_ERROR`, не удаляя formula/value и успешно прочитанную вторую сторону.
- Добавлен строгий `inspect_formula_result` schema: он связывает `formula` с `is_formula`, запрещает пустой `available`, различает limitation/error payload и не допускает лишние поля. Инструмент опубликован в Add-in и MCP registry; целевые тесты, полный Go suite, Add-in suite (298), vet, lint, typecheck, production build и strict OpenSpec validation проходят.

## 2026-09-15 — task 7.8

- **Согласовано пользователем.** Opt-in `excel-live-mcp perf` измеряет полный путь через один прогретый production subprocess: официальный MCP client/stdio → relay → paired Add-in → `Excel.run`. Инициализация процесса и явный `switch_workbook` выполняются до замеров; затем по умолчанию идут три warm-up и 15 чередующихся samples для value-only small `get_range` и live `get_selection`.
- JSON-отчёт содержит исходные samples, median, nearest-rank p95, maximum и цели 1000/500 мс, но не содержит pairing credential или workbook values. Tool/transport errors, неполные/непрямоугольные ответы и неожиданная pagination малого диапазона всегда дают `functional_pass: false` и ненулевой exit code.
- Latency target miss по умолчанию остаётся advisory с exit code 0, чтобы различия машины и текущего состояния Excel не превращали обычные проверки в flaky test; `--enforce-targets` включает строгий exit code 1. Harness не входит в `go test`, не запускает Excel, не выполняет sideload и не меняет сертификаты/trust store.
- Детерминированные tests покрывают порядок warm-up/samples, conventional median, nearest-rank p95, advisory/enforced policy, input validation и functional failures. Полный Go suite, Add-in suite (298), lint, vet, typecheck и production build проходят. Реальный latency report не создавался без явно подготовленной открытой книги; наличие harness не записывается как доказательство достижения targets.

## 2026-09-15 — task 7.10

- **Согласовано пользователем.** Добавлен test-only сборщик страниц, который размещает каждую матрицу по абсолютному chunk address относительно `original_range` и немедленно отклоняет неверную геометрию, выход за исходный диапазон, повторную ячейку или незаполненную позицию.
- Одна широкая строка с длинными и требующими JSON escaping значениями принудительно разбивается по колонкам и после реальной JSON serialization восстанавливается побайтно эквивалентно исходной матрице. Многострочный широкий диапазон с per-cell formatting принудительно продолжается по обеим осям; values и formatting собираются без пропусков и дубликатов.
- CSV continuation проверен на запятых, кавычках, CRLF внутри ячейки, Unicode и literal `=text`; test-only parser собирает страницы обратно по их абсолютным адресам. JSON и CSV oversized single-cell reads завершаются `RangePageTooLargeError` с точным адресом, `requiredBytes > limitBytes`, без cursor, усечения или повторного чтения.
- Production pagination менять не потребовалось. Полный Add-in suite проходит: 304/304 tests.

## 2026-09-15 — task 8.1

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** `set_range` независимо проверяет прямоугольную размерность `values`, `formulas` и `number_formats` относительно canonical target до snapshot и `Excel.run`; ошибка любой матрицы даёт `INVALID_ARGUMENTS`/`not_applied` и не создаёт recovery state.
- Перед одним `context.sync()` могут быть одновременно назначены values, sparse/full native formulas и number formats. Formula-like literals остаются на values path с Excel text prefix, а итоговый summary считает фактические value/formula/number-format cells.
- Устранено расхождение со схемой: number-format-only запись теперь разрешена и не обращается к `Range.values`/`Range.formulas`. Recovery footprint получил независимый boolean `contents`; format-only restore сравнивает и восстанавливает только number formats и не перезаписывает более позднюю ручную правку содержимого. Пустой footprint отклоняется общей схемой.
- Добавлены общие protocol fixtures и adapter/handler/recovery tests для format-only, всех трёх матриц в одном batch и независимых ошибок размерности. Полные suite/lint/typecheck/build и strict OpenSpec validation выполняются перед коммитом задачи.

## 2026-09-15 — task 8.2

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** Добавлен отдельный pure formatting mapper: он до `Excel.run` валидирует и переводит canonical protocol values в Office.js enum strings для font, fill, scalar number format, horizontal/vertical alignment, wrap, borders, row/column size и autofit.
- Border edge/style/weight имеют явные allowlist mappings; повтор одного edge, border без изменяемого свойства, неизвестные поля и невалидные размеры отклоняются. One-shot `autofit_rows`/`autofit_columns` принимают только `true` и конфликтуют с фиксированным размером той же оси; matrix `number_formats` конфликтует со scalar `format.number_format` вместо зависимости от порядка присваивания.
- Все подготовленные свойства, border operations, размеры и autofit планируются в том же Office.js batch до одного `context.sync()`. Adapter tests проверяют точные Office.js значения (`DoubleAccountant`, `CenterAcrossSelection`, `InsideVertical`, `DashDot` и т. д.), scalar number-format matrix и fail-before-Excel поведение.
- Mapper реализован и протестирован, но `format` пока намеренно не передаётся публичным `set_range` handler: публикация ждёт полного formatting snapshot/footprint/restore из задач 10.3–10.4, чтобы mutation не обещала неполный rollback. Matrix `number_formats`, уже покрытый recovery, остаётся доступен.

## 2026-09-15 — task 8.3

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** После write batch адаптер выполняет отдельный after-read batch и загружает workbook name, фактические worksheet id/name, canonical affected address, geometry и live `Range.values`. Поэтому ответ с формулой содержит именно вычисленное Excel значение, а не локальную попытку вычисления.
- After-read строго проверяет canonical address, размеры и прямоугольную primitive-value матрицу. Ошибка второго sync или неверные данные не превращаются в success после уже отправленной записи: handler проходит существующий post-dispatch recovery path, фиксирует фактический baseline и сохраняет честный unknown/applied outcome.
- Добавлен строгий `set_range_result`: `success: true`, workbook, sheet, stable `sheet_id`, `affected_range`, непустой summary и `after {address,row_count,column_count,values}`. Handler валидирует этот result перед формированием terminal envelope.
- Adapter/handler/shared contract tests покрывают computed formula value, literal values, format-only after-read, обязательный summary и отказ от unverifiable geometry/matrix. Полный Add-in suite проходит: 323/323 tests; Go suite, lint, typecheck/build и strict OpenSpec validation также проходят.

## 2026-09-15 — task 8.4

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** `copy_range` реализован на границе Office.js исключительно через `destination.copyFrom(source, copyType, false, false)`. Режимы `all`, `values`, `formulas` и `formats` отображаются соответственно в нативные `All`, `Values`, `Formulas` и `Formats`; отсутствие mode означает `all`.
- Источник передаётся в Excel как объект `Range`, а не как считанные формулы или значения. Поэтому заполнение более широкого/высокого destination, относительные ссылки, абсолютные ссылки и межлистовое копирование остаются нативной семантикой Excel. Требуется ExcelApi 1.9; неподдерживаемый host получает явный `API_NOT_SUPPORTED` до `Excel.run`.
- Source/destination sheets и ограниченные A1 ranges валидируются и канонизируются до Office.js. После отдельного write sync выполняется after-read destination: проверяются фактический address, geometry и прямоугольная primitive-value matrix, а результат содержит workbook и устойчивые id обоих листов.
- Adapter tests покрывают все четыре copy types, default `all`, межлистовое fill-right из одной ячейки, точные native arguments, два sync и fail-before-Excel для неверного ввода/requirement set. Публичный mutation handler намеренно остаётся закрыт до copy-specific snapshot/restore в разделе 10, как и rich formatting из 8.2.

## 2026-09-15 — task 8.5

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** Оба режима `recalculate` ограничены выбранной workbook: адаптер загружает её worksheet collection и вызывает нативный `Worksheet.calculate` для каждого листа, включая hidden. Это не затрагивает другие одновременно открытые книги, в отличие от application-wide `Application.calculate`.
- `workbook` передаёт `markAllDirty: false` и пересчитывает отмеченные Excel зависимости; `full` передаёт `markAllDirty: true`, чтобы Excel пометил все ячейки каждого листа выбранной книги dirty и полностью пересчитал их. Собственного вычислителя формул нет. Оба пути требуют ExcelApi 1.6 и выполняют discovery sync перед calculation sync.
- Инструмент опубликован как mutation с обязательным operation id. Строгий `recalculate_result` возвращает workbook scope, mode, число рассчитанных листов и summary; успешный envelope честно сообщает `recovery: unavailable` со стабильной протокольной причиной `recovery_not_supported`, поскольку пересчёт не меняет формулы, константы или formatting и rollback к нему неприменим.
- Adapter/handler/contract/scaffold tests покрывают оба режима, default `workbook`, все листы, fail-before-Excel для неверного mode/requirement set, строгий result contract и наличие production handler.

## 2026-09-16 — task 8.6

- Unit tests доказывают запрет formula-as-value для `set_range`, передачу исходного `Range` напрямую в native `copyFrom`, точные copy types, fill-right destination и отдельное чтение computed destination values. Полный Add-in suite проходит: 334/334 tests; TypeScript typecheck и compile-check opt-in Go integration test также проходят.
- Реальный opt-in MCP → relay → Add-in → Excel for Mac прогон выполнен в отдельной одноразовой несохранённой книге `Книга1`, диапазон `A30:F32`. Версии: Microsoft Excel `16.112.4` (`16.112.26090911`), Office.js/host `16.0.20431.15130`.
- Исходная формула `B30 = A30*10+$A$30` скопирована native `copyFrom(..., Formulas, false, false)` вправо в `C30:E30` и вниз в `B31:B32`. Excel вернул точные формулы `=B30*10+$A$30`, `=C30*10+$A$30`, `=D30*10+$A$30`, `=A31*10+$A$30`, `=A32*10+$A$30`: относительные ссылки преобразованы, абсолютная ссылка сохранена.
- После workbook recalculation прочитаны computed values `22`, `222`, `2222`, `22222`, `32`, `42`. Значение `=literal` в `F30` осталось константой, а не формулой. Пустые Excel cells представлены Office.js как `""` и именно так проверяются отдельно в `values` и `formulas` matrices.
- Первый диагностический прогон выявил, что нестабильные причины `copy_range_integration_only` и `recalculation_not_reversible` отклонялись durable journal. Оба handler теперь используют разрешённый протоколом `recovery_not_supported`; неизвестная операция не повторялась, а финальное доказательство выполнено отдельными operation ids на новом диапазоне.
- Integration-only `copy_range` handler включается только флагом сборки `VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE=1`; обычная production-сборка его не регистрирует до copy-specific snapshot/restore из раздела 10. Временный localhost certificate после успешного прогона удалён из login keychain.

## 2026-09-16 — task 9.1

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** Выбранные MIT-операции `OfficeService.ts` перенесены не монолитом, а в два внутренних доменных adapter-модуля: `sheets.ts` для create/rename/delete/activate и `structure.ts` для insert/delete rows/columns. Они пока не регистрируются в production dispatcher; публикация `modify_sheet`/`modify_structure` относится к 9.2–9.3.
- Sheet adapter сохраняет donor-поведение null-object lookup, проверки конфликта имени, same-name rename no-op, активации с used-range metadata и запрета удалить последний worksheet. Результаты дополнены workbook name и стабильным worksheet id, а target names нормализуются до `Excel.run`.
- Structure adapter использует только native `Range.insert`/`Range.delete` с направлениями `Down`, `Up`, `Right`, `Left`, чтобы Excel сам обновлял ссылки формул. В отличие от донора, вход строго проверяется как integer/count и не может пересечь границы 1:1048576 или A:XFD; неизвестный лист даёт собственную `SHEET_NOT_FOUND` ошибку после null-object check.
- Донорские preview, backup worksheets и unsigned restore tokens намеренно не перенесены: они конфликтуют с принятым signed recovery contract и будут компоноваться вокруг этих execution primitives в разделе 10. Characterization tests фиксируют порядок sync, отсутствие mutation при конфликте/last-sheet/missing-sheet, точные native shift directions и fail-before-Excel для невалидной геометрии.

## 2026-09-16 — task 9.2

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** `modify_sheet` опубликован в production taskpane и маршрутизирует create, rename, delete, activate, hide и unhide в отдельный `OfficeSheetAdapter`; все исполняющие действия требуют operation id и проходят существующую durable deduplication очередь.
- Delete без `force: true` не вызывает адаптер и возвращает общий schema-valid preview с session, sheet scope, affected object, summary и честным `restore_supported: false`. Подтверждённый delete выполняет native primitive, но до доказанного snapshot/rollback из раздела 10 возвращает `recovery: unavailable/recovery_not_supported`.
- Все lookup используют `getItemOrNullObject`; отсутствующий target нормализуется в `SHEET_NOT_FOUND`, duplicate/same-name/last-sheet/last-visible условия проверяются до mutation. Hide активного листа сначала активирует другой видимый worksheet, потому что Excel не позволяет скрыть единственный либо текущий активный лист без смены active sheet.
- Успешные ответы содержат workbook, action, sheet name/id, active sheet, summary и action-specific metadata. Adapter/handler/scaffold tests покрывают все шесть actions, idempotent rename/visibility, preview без execution, native visibility и production registration.

## 2026-09-16 — task 9.3

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** `modify_structure` опубликован для восьми row/column actions: insert/delete/hide/unhide. Операции insert/delete делегируются native `Range.insert`/`Range.delete` с `Down`/`Up`/`Right`/`Left`, поэтому ссылки формул остаются ответственностью движка Excel; hide/unhide назначают `rowHidden`/`columnHidden` на целый адрес строк/столбцов.
- Delete rows/columns без `force: true` проходит полную проверку sheet/row-or-column/count/grid bounds, но не вызывает adapter/`Excel.run`, и возвращает range-scoped preview с `restore_supported: false`. Подтверждённое удаление требует operation id и до rollback-задач раздела 10 сообщает `recovery_not_supported`.
- Row/column address строится канонически и проверяется до Excel: строки не могут выйти за 1048576, столбцы — за XFD, count обязан быть положительным integer. Missing worksheet проходит null-object lookup и нормализуется в `SHEET_NOT_FOUND`; sizing, panes и merge actions пока явно отвечают `API_NOT_SUPPORTED` до 9.4–9.5.
- Adapter/handler/scaffold tests покрывают точные native directions, boolean hide/unhide assignments, оба delete preview, все восемь execution routes, grid-bound failure до Excel и production registration. Полный Add-in suite проходит: 348/348 tests.

## 2026-09-16 — task 9.4

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** `modify_structure` дополнен четырьмя действиями: `set_row_height`, `set_column_width`, `autofit_rows` и `autofit_columns`. Фиксированные размеры назначаются через `RangeFormat.rowHeight`/`columnWidth` на канонический диапазон целых строк или столбцов; autofit делегируется нативным `RangeFormat.autofitRows()`/`autofitColumns()` на явный ограниченный A1-диапазон.
- Row/column/count, конечное неотрицательное значение размера и bounded A1 range валидируются и канонизируются до `Excel.run`. Квалифицированные листом, неограниченные и выходящие за сетку диапазоны отклоняются как `INVALID_ARGUMENTS`; вызов Office.js при этом не начинается.
- Успешный ответ содержит фактический affected range, ось либо установленный размер. До задач раздела 10 sizing/autofit честно возвращают `recovery: unavailable/recovery_not_supported`: восстановление потребует snapshot фактических размеров всех затронутых строк или столбцов, включая результат autofit, и будет добавлено в 10.9.
- Adapter/handler tests фиксируют точные Office.js assignments/calls, canonical reversed/absolute ranges и fail-before-Excel ошибки. Полный Add-in suite проходит: 350/350 tests; Go suite, lint, typecheck/build и strict OpenSpec validation также проходят.

## 2026-09-16 — task 9.5

- **Согласовано пользователем в режиме последовательной реализации без промежуточных вопросов.** `freeze_panes.range` окончательно закреплён как одна первая незакреплённая ячейка. Например, `C4` преобразуется в `freezeRows(3)` и `freezeColumns(2)` после сброса прежнего состояния; `A1` эквивалентен отсутствию закреплённых panes. Схема теперь отклоняет многоклеточный freeze range, а `unfreeze_panes` по-прежнему не принимает range.
- Freeze/unfreeze используют нативный `Worksheet.freezePanes` и требуют ExcelApi 1.7. Merge/unmerge используют `Range.merge(false)`/`Range.unmerge()` и требуют ExcelApi 1.2. Requirement-set и семантическая валидация выполняются до `Excel.run`; отсутствующий лист по-прежнему определяется через null-object lookup.
- Merge/unmerge работают с каноническим bounded A1 range и не имитируют Excel локально. Все четыре действия опубликованы через `modify_structure`, требуют operation id и пока честно возвращают `recovery: unavailable/recovery_not_supported`; для merge это особенно означает, что вызывающая сторона не должна считать текущий MVP обратимым.
- Adapter/handler/protocol-fixture tests покрывают pane counts, `A1`, unfreeze, merge/unmerge, canonical reversed/absolute ranges, requirement sets и fail-before-Excel ошибки. Полный Add-in suite проходит: 355/355 tests; полный Go suite, lint, typecheck/build и strict OpenSpec validation также проходят.

## 2026-09-16 — task 9.6 (ожидает live-прогон)

- Добавлен opt-in `excelintegration` тест для одноразовой Excel for Mac workbook. Он проверяет native insert/delete строки 100 и столбца J, точные изменения формул `=A100*2` ↔ `=A101*2` и `=J100+1` ↔ `=K100+1`, а также terminal codes `SHEET_NOT_FOUND` и `RANGE_INVALID` через реальный MCP → relay → Add-in маршрут.
- Для structural range input исправлена нормализация: семантически неверный A1 адрес теперь даёт документированный `RANGE_INVALID`; row/count/height и другие не-A1 ошибки остаются `INVALID_ARGUMENTS`. Compile-only запуск integration build tag и unit tests проходят.
- Реальный прогон пока не выполнен. В Excel открыта новая пустая несохранённая `Книга6`, важная существующая книга не затрагивалась. Порт 3000 занят сторонним пользовательским dev server, поэтому для теста подготовлен отдельный relay на 3001. Система безопасности потребовала отдельного явного разрешения на два временных внешних изменения: заменить sideload manifest Excel на порт 3001 и добавить self-signed localhost certificate как trusted root в login keychain. После прогона manifest должен быть восстановлен из backup, сертификат удалён, а `Книга6` закрыта без сохранения.

## 2026-09-17 — task 10.1

- **Согласовано пользователем.** `large overwrite` означает target `set_range` строго больше 10 000 ячеек. При `force` не равном `true` handler валидирует вход и возвращает range-scoped preview до snapshot и Office.js; ровно 10 000 ячеек остаются обычной записью.
- Preview large overwrite сообщает канонический affected range, число ячеек и `restore_supported: true`, поскольку подтверждённый `set_range` продолжает проходить обязательный snapshot/recovery path. `force: true` не обходит snapshot.
- До object adapters раздела 11 production публикует только безопасную ветку `modify_object delete` preview. Она не обращается к Excel, сообщает `restore_supported: false`; подтверждённое удаление и остальные object actions явно возвращают `API_NOT_SUPPORTED`, а не имитируют исполнение.

## 2026-09-17 — task 10.2

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Исходный `restore-v1` token остаётся неизменяемым после регистрации snapshot и сохраняет совместимость раннего `set_range` slice. Его versioned claims теперь принимают общий allowlist recoverable operation kinds: `set_range`, `delete_sheet`, `delete_rows`, `delete_columns`; реальная публикация `restore_supported: true` для delete по-прежнему запрещена до отдельных Mac tests из 10.6.
- Snapshot token подписывает отдельным persistent keyring session, source operation id, operation kind, snapshot id и канонический snapshot digest. После фактического post-mutation read host независимо хеширует baseline и выпускает второй opaque `baseline-v1` attestation с собственными version/key id, теми же snapshot bindings, footprint digest и baseline digest. Исходный token при этом не перевыпускается.
- Relay вычисляет footprint digest из канонического snapshot сам. При baseline registration Add-in возвращает snapshot/footprint bindings, host сверяет их с durable snapshot record и отдельно доказывает, что footprint baseline payload имеет тот же digest, прежде чем подписывать attestation и переводить recovery в ready.
- Durable ledger хранит только ids, digests, opaque token/attestation и два независимых readiness flags; workbook values/formulas в него не попадают. Restore требует одновременно snapshot-ready и baseline-ready, проверяет обе HMAC-подписи и полное совпадение session/operation kind/snapshot/footprint/baseline bindings. После успешного restore readiness и активные proof fields очищаются.
- Старые записи раннего slice без signed footprint/baseline не ломают startup и не получают доверия задним числом: они атомарно мигрируют в `blocked/baseline_unverified`, сохраняя snapshot reference/token для ручной проверки. Unit tests покрывают четыре operation kinds, tamper detection, key id/rotation, независимую readiness, restart persistence и migration; полный Go suite, 358 Add-in tests, lint/typecheck/build и strict OpenSpec validation проходят.

## 2026-09-17 — task 10.3

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Инертный `set_range` snapshot расширен на все свойства formatting mapper из 8.2: выборочные font fields, fill, horizontal/vertical alignment, wrap, запрошенные border edges, а также фактические высоты целых строк и ширины целых колонок для fixed-size и autofit операций.
- Footprint хранит только свойства, которые собиралась изменить исходная mutation. Per-cell formatting сохраняется прямоугольной матрицей, размеры — отдельными массивами по строкам и колонкам; обязательное соответствие footprint и геометрии проверяется перед хешированием и после чтения chunk payload.
- Содержимое по-прежнему сериализуется как typed constants/blanks и точные исходные A1 formula strings, полученные только из native formula mask. Snapshot не содержит computed values, общую formulas matrix или native copy-all payload, поэтому формулы на recovery sheet остаются инертными данными.
- Rich formatting ещё не опубликован в production `set_range`: восстановление и каноническое сравнение новых свойств относятся к 10.4/10.9. Полный `npm run check` проходит (360 Add-in tests и весь Go suite), strict OpenSpec validation также проходит.

## 2026-09-17 — task 10.4

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** `restore_operation` восстанавливает полный `set_range` footprint: contents, number format, выборочные font fields, fill, alignment, wrap, borders и фактические размеры целых затронутых строк/колонок. Rich `format` теперь проходит production handler только через обязательные snapshot registration и verified baseline.
- Restore назначает исключительно свойства footprint. Свойство, изменённое пользователем вне footprint после baseline, не создаёт ложный конфликт и не перезаписывается; изменение свойства внутри footprint даёт `RESTORE_CONFLICT` без mutation и сохраняет snapshot.
- Range-level `top/bottom/left/right/inside` borders переводятся при snapshot в физические per-cell edges. В частности, `inside_vertical` хранится как `left` у не-первого столбца, а `inside_horizontal` — как `top` у не-первой строки. Это сохраняет неоднородные исходные границы и позволяет border-only snapshot иметь пустые записи для незатронутых ячеек.
- После применения restore состояние повторно читается и сравнивается по полному footprint. Workbook snapshot удаляется только после успешной проверки и durable host commit `restored`; ошибка commit не вызывает cleanup, а ошибка самого cleanup возвращает `cleanupPending` без ложного сообщения о провале уже выполненного restore.
- Полный `npm run check` проходит: 365 Add-in tests, весь Go suite, lint/typecheck и production build. Strict OpenSpec validation также проходит.

## 2026-09-17 — task 10.5

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Новые recovery chunks получают ISO UTC timestamp в шестой колонке namespaced worksheet `_xlmcp_recovery_v1`; старые пятиколоночные записи остаются полностью читаемыми и в inventory получают `createdAt: null`.
- Добавлен read-only inventory snapshots, который классифицирует отдельно snapshot и baseline как `missing`, `complete` или `incomplete`, показывает их timestamps и считает повреждённые строки. Инвентаризация ничего не удаляет и сохраняет snapshot-only, неполные, устаревшие и malformed записи для расследования.
- Возраст snapshot никогда сам по себе не является основанием для удаления. TTL/eviction durable result cache, restart relay и истечение result body не затрагивают workbook recovery data; автоматический cleanup остаётся разрешён только после проверенного restore и durable host commit `restored`.
- Документирована безопасная ручная процедура: сначала backup, остановка mutations и проверка статуса/области каждого snapshot id; затем явное решение о восстановлении либо отказе. В MVP нет bulk-cleanup command, а удаление всей recovery worksheet допускается только как крайняя мера после разбора каждой записи; отдельные chunks вручную менять или удалять нельзя.
- Полный `npm run check` проходит: 366 Add-in tests, весь Go suite, lint/typecheck и production build. Strict OpenSpec validation также проходит.

## 2026-09-17 — task 10.6 (ожидает live-прогон)

- Добавлен отдельный opt-in Mac integration probe для `delete_sheet`, `delete_rows` и `delete_columns`. Каждый сценарий проверяет fail-closed preview, выполняет естественную обратную операцию, возвращает удалённое значение и затем требует доказательства, что внешняя формула всё ещё содержит `#REF!`; это фиксирует, почему простая реконструкция не является rollback.
- Все три operation kinds намеренно продолжают возвращать `restore_supported: false` и не получают token path, пока live-прогон не подтвердит результаты и пока не появится механизм, восстанавливающий также ссылки вне удалённого объекта/диапазона. Compile-only `excelintegration` gate проходит.
- Реальный запуск подготовлен на пустой несохранённой `Книга7`, но Mac оказался заблокирован, а временное доверие localhost certificate требует системного подтверждения. Ожидающий процесс остановлен, исходный sideload manifest восстановлен байт-в-байт, certificate не добавлен. Задача 10.6 остаётся незакрытой до разблокировки Mac и фактического прогона.

## 2026-09-17 — task 10.7

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Введён общий schema-контракт `write_result_safety` для каждого успешного непредпросмотрового write result: `success: true`, явный `scope`, непустой `summary`, `restore_supported` и адресуемая цель для range/sheet/object scope.
- При `restore_supported: true` result обязан содержать `restore_token` и `undo_tool: restore_operation`; при `false` оба поля запрещены. `set_range` теперь возвращает тот же token и в самодостаточном result, и в transport recovery metadata; оба значения берутся из одного prepared snapshot. Preview по-прежнему не выдаёт token до создания snapshot.
- Все текущие write handlers приведены к контракту: `set_range`, sheet/structure mutations, recalculation, integration-only copy и `restore_operation`. Restore result теперь использует внешние snake_case поля, affected range, summary и честно не обещает rollback уже выполненного восстановления.
- Общая result schema применяет safety-контракт централизованно ко всякой successful mutation с operation id, кроме preview. Поэтому даже будущий handler, забывший обязательные поля, на protocol boundary превращается в `INVALID_RESULT`, а не публикует двусмысленный ответ.
- Полный `npm run check` проходит: 372 Add-in tests, весь Go suite, lint/typecheck и production build. Strict OpenSpec validation также проходит.

## 2026-09-17 — task 10.8

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Snapshot validation теперь явно отделяет доказанно неподдерживаемое исходное состояние от сбоя механизма recovery. Spill/dynamic-array и legacy array formulas, merged ranges и неподдерживаемые native value types дают внутренний тип `SNAPSHOT_STATE_UNSUPPORTED` со стабильной причиной; отсутствие API, недостоверные свойства Excel, ошибка хранения/round trip, relay registration или digest mismatch остаются настоящими snapshot failures.
- Для small `set_range` неподдерживаемое состояние до mutation возвращает range-scoped preview с `restore_supported: false`; без `force: true` adapter записи не вызывается. Подтверждённый вызов повторно пытается подготовить snapshot и только при том же распознанном неподдерживаемом состоянии выполняет запись без recovery token. Успешный result и transport recovery честно сообщают `restore_supported: false`/`unavailable` с причиной ограничения.
- Large overwrite preview выполняет read-only snapshot validation, не создавая recovery worksheet, snapshot chunks или host registration. Поэтому preview заранее и честно различает поддерживаемый rollback и запись без rollback; фактическое подтверждённое исполнение всё равно повторно валидирует и пытается создать полный snapshot непосредственно перед write.
- `force: true` не обходит инфраструктурный snapshot failure: при ошибке capture/storage/verification/registration операция остаётся `not_applied`, adapter не вызывается и token не выдаётся. Контракт `set_range_result` расширен условием: при `restore_supported: true` token/undo tool обязательны, при `false` запрещены.
- Tests отдельно покрывают spill, legacy array, merged и error value states, read-only preflight, small/large preview, подтверждённую запись без rollback и запрет обхода snapshot failure. Полный Add-in suite проходит: 377/377; весь Go suite, lint, typecheck, production build и strict OpenSpec validation также проходят.

## 2026-09-17 — task 10.9

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Footprint comparison сохраняет исходную модель данных: точные A1 formula strings и typed constants/blanks сравниваются без computed values, а formatting — только по свойствам, затронутым исходной mutation. Для всех матриц и записей formatting/sizing сравнение теперь использует каноническую сериализацию с независимым от порядка ключей результатом.
- Snapshot получает подписанную `geometry_revision` целевого листа. Один workbook-scoped tracker регистрирует native worksheet events и увеличивает монотонную revision при вставке/удалении строк, колонок или ячеек, неизвестном структурном событии и удалении листа; обычный `RangeEdited` не считается изменением геометрии. Restore требует неизменные sheet id, адрес, размеры диапазона и revision как до чтения baseline, так и после него.
- Старые snapshot payload без `geometry_revision` остаются декодируемыми для диагностики, но restore по ним fail-closed завершается `RESTORE_CONFLICT`: структурная непрерывность не может быть доказана задним числом. Любой конфликт сохраняет snapshot и baseline для расследования и повторного решения.
- Свойства sizing/autofit сравниваются по полным затронутым строкам или колонкам, поэтому поздняя смена ширины столбца вне исходного прямоугольника обнаруживается как конфликт. Изменение selection, пересчёт формулы или правка свойства вне footprint не создают ложный конфликт.
- Tests покрывают канонический порядок ключей, регистрацию и классификацию событий, structural drift, legacy snapshot, безопасный `RangeEdited` и whole-column width conflict с сохранением snapshot. Полный Add-in suite проходит: 384/384; весь Go suite, lint, typecheck, production build и strict OpenSpec validation также проходят.

## 2026-09-17 — task 10.10 (ожидает live-прогон)

- Подготовлен отдельный opt-in `excelintegration` test полного `set_range` rollback в Excel for Mac. Он проверяет точные relative/absolute/mixed/cross-sheet formula strings, B10 с `=A1`, пустую ячейку и literal `=text`, а также возврат фактически прочитанных row height/column widths после restore.
- Конфликтующий restore сначала обязан вернуть `RESTORE_CONFLICT`, затем после восстановления промежуточной mutation тот же исходный token используется повторно и возвращает `=A1`. Это доказывает, что конфликт не удаляет snapshot. Отдельный сценарий заменяет recovery worksheet пустым same-named листом, требует `OFFICEJS_ERROR` до записи и проверяет, что target остался неизменным.
- Для автоматического readback размеров `get_range` formatting расширен необязательными фактическими `rowHeight` и `columnWidth`; существующие responses без этих чисел остаются совместимыми. Unit test фиксирует новые поля, compile-only integration gate и `go vet -tags excelintegration` проходят.
- Реальный прогон не выполнен: macOS заблокирована, автоматический доступ к Excel невозможен; порты 3000/3001 заняты dev servers другого проекта, relay этого репозитория не запущен. Тест не менял книгу и trust store. Пункт 10.10 остаётся незакрытым до запуска в новой disposable workbook после разблокировки Mac.
- Полный `npm run check` проходит: 384/384 Add-in tests, весь Go suite, lint, typecheck и production build. Strict OpenSpec validation также проходит.

## 2026-09-17 — task 10.11

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Добавлена сквозная fake-Office.js регрессия: после сохранения baseline формульной mutation меняется только computed value, selection переводится на другую ячейку и поступает обычное `RangeEdited`; restore не считает это конфликтом, возвращает точную исходную formula string и не меняет selection.
- Тест formatting footprint дополнен независимой правкой font/fill color при исходной mutation только `font.bold`: цвета не сравниваются и не перезаписываются. При этом поздняя смена ширины затронутого столбца, сделанная вне строк исходного прямоугольника, уже проверяется как реальный `RESTORE_CONFLICT` по whole-column sizing footprint, а snapshot сохраняется.
- Таким образом ложные конфликты исключены для вычисляемого значения формулы, UI selection и свойств вне footprint; содержимое/formula mask, затронутое formatting и размеры целых осей остаются защищёнными. Полный `npm run check` проходит: 385/385 Add-in tests, весь Go suite, lint, typecheck и production build. Strict OpenSpec validation также проходит.

## 2026-09-17 — task 10.12

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Реальный `OfficeWorkbookAdapter` теперь проверяется на каждой границе partial failure `set_range`: первый `context.sync()` до применения queued write, тот же sync после фактического применения и второй sync post-write readback. Во всех случаях handler фиксирует baseline из фактически наблюдаемого состояния, возвращает ошибку с `mutation_outcome: unknown`, `recovery.state: ready` и исходным restore token; отдельная test-only граница после values до formatting сохраняет уже применённые значения и исходный формат.
- Dispatcher-регрессия доказывает, что normalized partial error сериализует snapshot id и restore token в итоговый `ok: false` envelope. Durable journal/registry tests уже подтверждают тот же token в `get_operation_status`, переход snapshot registration в `pending/baseline_pending`, точный переход в `ready` после baseline и согласованный `blocked/baseline_unverified`, если baseline проверить нельзя.
- Добавлен запрет поздней регистрации baseline: после terminal blocked completion исходной операции и начала следующей mutation старая correlation отклоняется как mismatch, durable blocked recovery/token остаются неизменными, а baseline digest не появляется. Это не позволяет молча переснять старый baseline после освобождения очереди.
- Ошибка самого `store.restore()` теперь отдельно проверяется до durable `markRecoveryRestored` и cleanup: последовательность останавливается после authorize/restore, snapshot не удаляется и остаётся доступным для расследования или повторного решения. Существующая проверка также сохраняет snapshot при сбое durable restored commit.
- Полный `npm run check` проходит: 388/388 Add-in tests, весь Go suite, lint, typecheck и production build. `go test -race ./...` и strict OpenSpec validation проходят.

## 2026-09-17 — task 11.1

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** `modify_object` теперь использует единый dispatcher и строго типизированный registry из шести изолированных capability adapters: table, chart, pivot table, named range, conditional format и data validation. Маршрутизация не допускает fallback между типами и проверяет, что adapter вернул результат для исходных `object_type` и `action`.
- Handler нормализует общий вход всех object paths, оставляет delete preview полностью немутирующим, требует operation id для исполнения и заворачивает каждую успешную mutation в общий `write_result_safety` с object scope. Автоматический rollback для объектов пока честно не обещается: `restore_supported: false`, recovery `unavailable/recovery_not_supported`.
- Production registry остаётся fail-closed: до реализации конкретного типа в 11.2–11.5 его adapter возвращает `API_NOT_SUPPORTED`, поэтому добавление dispatcher само по себе не публикует фиктивные Office.js возможности. Каждый следующий пункт заменяет только соответствующие registry entries.
- Добавлен стабильный `OBJECT_NOT_FOUND`; известные adapter errors нормализуются по protocol code, а не по identity конструктора, поэтому сохраняются через отдельные сборочные границы. Tests покрывают все шесть маршрутов, preview/fail-closed поведение, общий mutation contract и `OBJECT_NOT_FOUND` без неявной замены объекта.
- Полный `npm run check` проходит: 391/391 Add-in tests, весь Go suite, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-17 — task 11.2

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Production registry теперь заменяет fail-closed entries для table и named range реальными Office.js adapters; chart, PivotTable, conditional format и data validation остаются явно недоступными до своих пунктов 11.3–11.5.
- Table adapter поддерживает list/create/update/delete. Create проверяет уникальность имени на уровне всей workbook до mutation, канонизирует локальный/квалифицированный A1 source и запрещает external workbook или source другого листа. Ответы всегда возвращают native table id, фактическое имя и range. Update принимает native name либо id; `source_range` использует `Table.resize` только при ExcelApi 1.13, а `has_headers` управляет текущим `showHeaders`. Delete после sync отдельно проверяет исчезновение исходного id.
- Поскольку protocol обязательно передаёт `sheet`, но не содержит неоднозначного `scope`, named-range adapter намеренно управляет только worksheet-scoped names из `Worksheet.names`. List исключает named constants; create/update требуют ровно один `range` или `formula`, а formula обязана начинаться с `=` и реально разрешаться в range. Неразрешившийся create удаляется до ошибки; update восстанавливает прежнюю formula до `INVALID_ARGUMENTS`. Update требует ExcelApi 1.7; delete проверяет отсутствие имени после sync.
- Неизвестный лист и объект различаются как `SHEET_NOT_FOUND` и `OBJECT_NOT_FOUND`; ни один path не создаёт неявную замену. Интеграционный fake-Office.js test проводит protocol snake_case input через общий dispatcher, native adapter и централизованный write-safety result.
- Полный `npm run check` проходит: 398/398 Add-in tests, весь Go suite, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-17 — task 11.3

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Conditional-format adapter поддерживает create/update/delete поверх ExcelApi 1.6 и возвращает native format id как стабильный `affected_object`; update/delete находят его во всех conditional formats листа. Перенос диапазона использует `setRanges` только при ExcelApi 1.17. MVP поддерживает custom и cell-value rules, а также доступные conditional font/fill/number-format свойства; смена типа rule и неподдерживаемые format fields отклоняются до mutation.
- Data-validation adapter поддерживает create/update/delete поверх ExcelApi 1.8. Поскольку Office.js не предоставляет отдельный validation id, стабильным идентификатором служит возвращённый квалифицированный range; он передаётся как `name` в update/delete. Create не перезаписывает существующее правило, update/delete возвращают `OBJECT_NOT_FOUND` для range без validation, а delete проверяет итоговый type `None`.
- Поддерживаемый `rule` контракт опубликован в общей schema: custom/cell-value для conditional formatting; list/custom/whole-number/decimal/text-length для data validation. Неизвестные поля, неподдерживаемые rule types, внешние workbook references и попытка перенести validation на другой range отклоняются fail-closed.
- Production registry включает четыре готовых типа (table, named range, conditional format, data validation); chart и PivotTable остаются `API_NOT_SUPPORTED`. Полный `npm run check` проходит: 402/402 Add-in tests, весь Go suite, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — task 11.4

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** Chart adapter реализует list/create/update/delete поверх native `Worksheet.charts` и требует ExcelApi 1.7 для стабильного native id и чтения/изменения типа. Типы, впервые доступные в ExcelApi 1.9, дополнительно проверяют этот requirement set и fail-closed возвращают `API_NOT_SUPPORTED` до `Excel.run`.
- `chart_type` принимает как нативные Office.js значения, так и регистронезависимые имена из ТЗ (`line`, snake/kebab/space-варианты); неоднозначные короткие aliases `column`, `bar`, `scatter` и `donut` отображаются в `ColumnClustered`, `BarClustered`, `XYScatter` и `Doughnut`. `Invalid` и неизвестные типы отклоняются до mutation.
- Create разрешает источник на отдельном явно названном листе, канонизирует A1, запрещает external workbook references и проверяет существование обоих листов до mutation. Имя проверяется регистронезависимо; после sync adapter доказывает появление ровно одного нового native id. Update находит chart по имени либо native id, использует `setData` и прямые native свойства type/title/left/top/width/height, а после sync проверяет тот же id и неизменное количество charts, поэтому дубликат не создаётся.
- List возвращает `{id,name,chart_type,title,left,top,width,height}`; скрытый/очищенный title представлен `null`. Delete сначала фиксирует полную identity metadata, затем проверяет отсутствие исходного id. Неизвестный chart возвращает `OBJECT_NOT_FOUND` без изменения других диаграмм; автоматический rollback для object mutations по-прежнему честно не обещается.
- Production registry теперь включает пять готовых типов (table, chart, named range, conditional format, data validation); PivotTable остаётся fail-closed до 11.5. Полный `npm run check` проходит: 407/407 Add-in tests, весь Go suite, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — task 11.5

- **Согласовано пользователем в режиме реализации без промежуточных вопросов.** PivotTable adapter выполняет runtime probes через `Office.context.requirements.isSetSupported`: ExcelApi 1.5 нужен для стабильного native id, 1.8 — для create/delete/layout inspection, 1.15 — для чтения source metadata. List и refresh остаются доступны при базовом 1.5; inspect при отсутствии 1.15 возвращает layout и явный локальный limitation для source metadata вместо потери всей полезной части ответа.
- У protocol create отсутствовала обязательная destination для native `PivotTableCollection.add(name, source, destination)`. Поле `range` теперь однозначно служит неqualified single-cell destination на целевом листе и обязательно только для `pivot_table/create`; update не может подменить им destination. Source остаётся `source_range`, может указывать другой лист той же workbook, канонизируется как A1 и запрещает external workbook reference.
- Create проверяет workbook-wide уникальность имени без учёта регистра, existence source/target sheets и оба native ranges до mutation; после sync доказывает появление ровно одного нового id. List возвращает native `{id,name}` и capability matrix. Inspect возвращает output range и при ExcelApi 1.15 native source type/reference. Refresh сохраняет id, delete проверяет исчезновение исходного id; неизвестный объект не затрагивает другие PivotTables.
- Актуальные production и preview typings/docs Microsoft на 2026-09-18 содержат `getDataSourceString()`/`getDataSourceType()`, но не содержат API замены source. Поэтому `update` с новым `source_range` проходит contract validation, но adapter до `Excel.run` возвращает стабильный `API_NOT_SUPPORTED` с точным ограничением; неизвестный Office.js method не вызывается и объект не пересоздаётся. Это честный modify-source fallback, требуемый спецификацией.
- Production registry теперь включает все шесть object adapters. Полный `npm run check` проходит: 417/417 Add-in tests, весь Go suite, protocol fixtures, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — подготовка object capability matrix

- Добавлен opt-in `excelintegration` test, который покрывает все публичные object actions через MCP → relay → Add-in → Excel, и versioned matrix, отделяющая поддерживаемые действия, schema-boundary exclusions и явные capability errors.
- Live-прогон пока не является evidence: macOS заблокирована, автоматический доступ к Excel недоступен, а порты 3000/3001 заняты посторонними Node dev servers. Workbook, sideload manifest, trust store и запущенные процессы не изменялись. Пункт 11.6 остаётся открытым до успешного прогона в новой disposable workbook и замены pending-ячеек матрицы фактическими версиями Excel/Office.js и результатами.

## 2026-09-18 — task 12.1

- **Согласовано пользователем в режиме продолжения реализации.** Из зафиксированной ревизии `open-excel` перенесены только наблюдаемые границы `executeOfficeJs`: один `Excel.run`, точная передача кода и host context в runtime, ожидание runtime, финальный `context.sync()`, nullish fallback и JSON clone результата. Сам donor `new Function` не перенесён; baseline требует явно injected runtime и не имеет default evaluator.
- Characterization module не импортируется production taskpane и не регистрируется как handler. Tests фиксируют порядок, сериализацию, runtime/sync failures, несериализуемый result после sync, отсутствие `eval`/`Function` и отсутствие публикации. Это не sandbox и не продуктовый escape hatch; реализация начинается с Acorn/interpreter в 12.2.
- **Найденный дефект, не исправлен без отдельного согласования:** `internal/cli/run.go` пока публикует только 10 handlers и не включает уже реализованные `modify_sheet`, `modify_structure`, `modify_object`, `recalculate` и integration-gated `copy_range`. Поэтому прямые integration tests могут собрать handler вручную, но обычный `excel-live-mcp mcp` ещё не публикует эти готовые tools. Нужно отдельно согласовать расширение CLI handler list и его regression test.
- Полный `npm run check` проходит: 422/422 Add-in tests, весь Go suite, lint, typecheck и production build.

## 2026-09-18 — task 12.2

- **Согласовано пользователем отдельным подтверждением.** Parser зафиксирован exact dependency `acorn@8.18.0` и вызывается только с `ecmaVersion: 2024`, `sourceType: script`, `allowAwaitOutsideFunction` и `allowReturnOutsideFunction`. Исполнение построено как собственный TypeScript tree-walking interpreter: исходный JavaScript никогда не передаётся в `eval`, `Function` или другой native evaluator.
- Язык закрыт явным frozen AST whitelist. Поддержаны lexical `const`/`let`, блоки, примитивы, локальные массивы и prototype-free records, безопасные unary/binary/logical/assignment expressions, `if`, `return` и конечный `for...of` только по локальному массиву. Functions/classes, `new`, `var`, обычные циклы, regex/bigint/templates, spread/destructuring, direct/global calls и browser/Node globals отклоняются с явным кодом до исполнения.
- Локальные значения имеют собственные типы, не наследуют host prototype chain и сериализуются в bounded-compatible plain JSON только после успешного исполнения. Ключи `constructor`, `prototype` и `__proto__` запрещены также после вычисления computed property; host handles, non-finite numbers и циклические локальные структуры не могут попасть в result.
- Host access существует только через абстрактный `ScriptHostRuntime`; конкретный Office.js allowlist остаётся задачей 12.3. Двухфазный контракт `prepareCall`/`invoke` позволяет интерпретатору отклонить awaitable host call без `await` до вызова host и тем самым исключает скрытый side effect. Модуль не импортируется production taskpane и не публикует handler.
- Tests покрывают разрешённое подмножество, lexical/const semantics, каждый основной класс запрещённого синтаксиса, недоступные globals, computed forbidden keys, host get/set/call, обязательный `await`, отсутствие host-вызова при missing await, ограничения массивов и отказ сериализации host/cyclic/non-finite values. Полный `npm run check` проходит: 433/433 Add-in tests, весь Go suite, lint, typecheck и production build.

## 2026-09-18 — task 12.3

- **Пользователь разрешил продолжать без отдельных согласований до порога 5% по пятичасовому или недельному лимиту.** Реализован закрытый `AllowlistedOfficeJsHostRuntime`: native Office.js objects хранятся только в приватных identity maps, а interpreter получает frozen opaque handles, которые невозможно подделать структурно. Каждый get/set/call повторно проверяет identity, handle type и точное имя capability независимо от direct/computed/alias обращения.
- Начальный current-workbook allowlist включает только `RequestContext`, выбранный `Workbook`, его `WorksheetCollection`, `Worksheet` и `Range`: контролируемые loads/reads, basic sheet/range writes и операции внутри текущей книги. `Excel` представлен только локальной таблицей разрешённых enum strings. Application/workbook opening, `addFromBase64`, imports, refresh внешних data connections, browser/network/storage и любые неизвестные члены отсутствуют; подтверждение будущего вызова не сможет расширить этот список.
- Аргументы проверяются до host effect: точное число и тип, закрытые enum sets, разрешённые load selectors, rectangular scalar/string matrices и настоящие range handles. Callback/function syntax не входит в язык, native methods нельзя прочитать как values или вызвать через `call`/`apply`/`bind`; `context.sync()` остаётся awaitable и при missing `await` не вызывается.
- Результаты разрешённых properties/methods либо явно оборачиваются в известный handle type, либо рекурсивно переводятся в typed script data через data descriptors. Raw functions, promises на synchronous boundary, class/proxy objects, accessors, hidden/symbol properties, holes, cycles, non-finite numbers и forbidden property names отклоняются с `OFFICEJS_POLICY_VIOLATION` и не попадают в script environment/result.
- Модуль всё ещё не импортируется production taskpane и не публикует `execute_officejs`; trusted `Excel.run` executor и sync/error integration относятся к 12.4, а окончательная публикация остаётся закрытой до 12.5–12.11. Полный `npm run check` проходит: 440/440 Add-in tests, весь Go suite, lint, typecheck и production build.

## 2026-09-18 — task 12.4

- Restricted executor сначала полностью парсит и whitelist-валидирует AST вне `Excel.run`, поэтому unsupported syntax не создаёт Office.js batch. Затем один trusted runner создаёт только policy host текущего `RequestContext` и выполняет уже проверенный AST; default runner — единственный `Excel.run`, тесты могут внедрить fake runner без изменения политики.
- Sync plan опубликован как кодовый контракт: mid-script sync возможен только через явный `await context.sync()`, после успешной интерпретации executor делает ровно один final `context.sync()`, а после interpreter error дополнительный sync не вызывается. Ошибка до/во время final sync имеет консервативный `mutationOutcome: unknown`; ошибка сериализации после успешного sync — `applied`.
- Result преобразуется только из typed local values в prototype-free plain JSON, `undefined` нормализуется в `null`, затем измеряется реальный UTF-8 JSON. Default ceiling — 1 MiB, injectable только trusted executor option; превышение даёт `SCRIPT_BUDGET_EXCEEDED`. Host handles, cycles, non-finite/untyped values и JSON failure дают `OFFICEJS_POLICY_VIOLATION` вместо утечки proxy или повреждённого transport body.
- Все ошибки переводятся в `OfficeJsScriptExecutionError` с документированным code, phase (`parse`, `execute`, `final_sync`, `serialize`) и mutation outcome. Native Office code извлекается только из собственного data descriptor; getters/raw debug objects не исполняются и не переносятся. Syntax errors сохраняют offset. Внешний сбой самого `Excel.run` также нормализуется.
- Executor по-прежнему отсутствует в production taskpane/dispatcher и handler не опубликован до завершения 12.5–12.11. Tests фиксируют pre-parse, один run, explicit/final sync ordering, отсутствие error sync, bounded/null result, handle/cycle rejection, safe error normalization и отсутствие production registration. Полный `npm run check` проходит: 449/449 Add-in tests, весь Go suite, lint, typecheck и production build.

## 2026-09-18 — task 12.5

- Positive tests выполняют через тот же interpreter и policy host разрешённые current-workbook сценарии: чтение и изменение worksheet/range, `load`, явный `sync`, добавление/активацию/удаление листа, выбор диапазона, очистку и присваивание scalar matrices. End-to-end executor test подтверждает, что browser, network, storage, Node и Office globals (`globalThis`, `window`, `document`, `fetch`, `XMLHttpRequest`, `WebSocket`, storage/indexedDB, `process`, `require`, `Office`, `OfficeRuntime`) отсутствуют внутри script environment.
- Negative tests закрывают prototype escapes через direct/computed `constructor`, `prototype` и `__proto__` как для context/returned handles, так и для локальных массивов; forged handle records, native method extraction, callbacks, promises, proxies, accessors, class instances, cycles, functions, host handles и oversized results не пересекают boundary. Проверяется, что такие попытки не вызывают workbook mutation.
- Allowlist дополнительно ужесточён против workbook-external effects: `range.formulas` доступно только для чтения, `worksheet.calculate` отсутствует, а formula-like строки на `range.values` path экранируются ведущим апострофом по тому же правилу, что и `set_range`. Формулы и явный recalculation остаются в структурированных tools; escape hatch не может запустить `WEBSERVICE`/external-link formula или принудительный пересчёт внешних данных.
- Executor по-прежнему не импортируется production taskpane/dispatcher и `execute_officejs` не опубликован до 12.6–12.11. Полный `npm run check` проходит: 452/452 Add-in tests, весь Go suite, protocol fixtures, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — task 12.6

- Default `execute_officejs` preview реализован отдельным непубликуемым Add-in handler: он проверяет тот же AST whitelist, но не вызывает executor, `Excel.run` или recovery/snapshot path. Любой валидный сценарий, включая чтение и удаление листа, получает workbook-scoped preview с `effects: unknown`, `requires_confirmation: true` и `restore_supported: false`; unsupported syntax завершается до Office.js.
- Add-in вычисляет SHA-256 по точным UTF-8 bytes кода через Web Crypto и формирует schema-valid внутренний preview с фиксированным `relay-pending` marker. Relay независимо пересчитывает hash, проверяет session/scope/effects/no-restore, принимает только совпадающий hash и marker, затем заменяет marker настоящим opaque token. Несовпадение либо отсутствие trusted issuer закрывает запрос как transport failure, поэтому внутренний marker не может выйти MCP-клиенту.
- В long-lived relay добавлен memory-only confirmation registry: 256-bit CSPRNG tokens с versioned prefix, default TTL 5 минут, lazy cleanup и claims для `client_connection_id`, workbook session и exact code hash. Restart намеренно инвалидирует все preview tokens. На этом шаге registry умеет только выдавать и читать unexpired claims; атомарная привязка/потребление по `operation_id` относится к 12.7 и пока не авторизует execution.
- Handler остаётся detached от production taskpane/CLI до выполнения 12.7–12.11. Tests покрывают read/delete preview без Excel, AST rejection, schema-valid envelope, Unicode hash parity между Add-in и relay, fail-closed decoration, opaque token/expiry/input validation. Полный `npm run check` проходит: 455/455 Add-in tests, весь Go suite, protocol fixtures, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — task 12.7

- Confirmation registry теперь атомарно привязывает token к первой operation id после проверки exact `client_connection_id`, workbook session и SHA-256 исходного кода. Повторная bind той же operation идемпотентна для race с journal reservation; другая operation, другой client/session/code и unbound expired token закрываются `DESTRUCTIVE_CONFIRMATION_REQUIRED` до доставки в Add-in.
- Durable fingerprint подтверждённого вызова включает доверенный relay `client_connection_id` вместе с полными validated arguments, но journal по-прежнему сохраняет только canonical hash: source code, token и аргументы не попадают в ledger. Exact known repeat сначала читается из journal и поэтому возвращает сохранённый результат/статус даже после expiry token или disconnect workbook, не создавая второй delivery.
- Add-in execution handler требует `force: true`, совпадающие top-level/argument operation id и непустой token, после чего вызывает только restricted interpreter executor. Успех возвращает workbook-scoped write-safety metadata без обещания rollback; normalized executor errors сохраняют phase, безопасный Office code и честный mutation outcome. Handler остаётся detached от production taskpane до 12.11.
- Tests покрывают атомарную one-operation bind, token reuse rejection до delivery, успешное confirmed execution, fail-closed Add-in boundary и journal replay после expiry/disconnect. Полный `npm run check` проходит: 457/457 Add-in tests, весь Go suite, protocol fixtures, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — task 12.8

- Adversarial tests подтверждают: delete-script без `force` остаётся preview и не вызывает executor; `force` без token, expired token, подмена exact code, workbook session или client connection возвращают `DESTRUCTIVE_CONFIRMATION_REQUIRED` без queue/delivery. Token, уже связанный с одной operation, не может авторизовать другую.
- При проверке найдено и закрыто TTL-окно: ранее `Bind` той же operation id мог повторно пройти после expiry, если первая попытка успела связать token, но не создала journal reservation. Теперь registry всегда проверяет expiry до idempotent binding; после TTL повтор допускается исключительно pre-bind journal lookup уже известной identity. Отдельный replay test доказывает сохранение результата без повторного delivery после expiry и workbook disconnect.
- Confirmed Add-in handler повторно проходит restricted parser/interpreter: попытка обратиться к `globalThis` после корректно оформленного confirmation отклоняется `OFFICEJS_POLICY_VIOLATION`, не доходит до final sync и не расширяет host surface. В совокупности с positive delete coverage executor это фиксирует одинаковый sandbox до и после подтверждения.
- Полный `npm run check` проходит: 459/459 Add-in tests, весь Go suite, protocol fixtures, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — task 12.9

- Опубликован единый fixed budget contract: 64 KiB UTF-8 source, 10 000 AST nodes/depth 64, 100 000 interpreter steps, 1 000 суммарных iterations, 1 000 host boundary calls, 10 000 явно адресованных/matrix cells, 4 MiB interpreter-owned local data, максимум 1 MiB result и 10-second monotonic deadline. Request arguments не имеют пути к budget config; уменьшенные limits доступны только как trusted test/executor injection.
- Source измеряется до Acorn, parser `RangeError` нормализуется как budget overflow, а AST nodes/depth считаются итеративно до рекурсивного whitelist validation. Runtime meter проверяется на каждом statement/expression, до host get/set/call и known A1 range access, после каждого await и вокруг final sync. Исчерпание инвалидирует meter, поэтому late continuation не может сделать следующий host call.
- Interpreter-owned arrays/records/keys/string literals и concatenation резервируют локальный byte budget до создания нового контейнера/строки; returned host data и bindings также учитываются. Matrix reads/writes и exact worksheet A1 range calls списывают cell budget. Result ceiling нельзя поднять trusted option выше 1 MiB, но можно уменьшить под transport limit.
- Каждые максимум 1 000 шагов interpreter уступает event loop и повторно проверяет deadline. Tests фиксируют source/node/depth rejection, step/yield, iteration, explicit-cell, local-data и post-await deadline budgets, включая отсутствие второго late host call. Полный `npm run check` проходит: 461/461 Add-in tests, весь Go suite, protocol fixtures, lint, typecheck и production build. Strict OpenSpec validation проходит.

## 2026-09-18 — task 12.10

- Adversarial coverage сведено на одном shipped interpreter/executor: обычные/`do`/`while` loops, functions/arrows, regex, constructors и unknown AST nodes дают `OFFICEJS_UNSUPPORTED_SYNTAX`; AST depth/node overflow даёт `SCRIPT_BUDGET_EXCEEDED` до рекурсивного whitelist walk.
- Direct и computed `constructor`/`prototype`/`__proto__` остаются запрещены после вычисления alias. Дополнительный сценарий получает opaque range handle из host call, собирает `constructor` конкатенацией и доказывает rejection до host getter; native object/prototype не раскрывается.
- Инъецированные малые trusted ceilings доказывают исчерпание step, cumulative iteration, host-call, explicit-cell и local-data budgets. Host-call overflow останавливается до `prepareCall`; post-await deadline останавливает сценарий до следующего host call. Existing executor tests подтверждают oversized result после sync с честным `applied`, а handle/cycle results не сериализуются.
- Targeted interpreter/host/executor suites, lint и typecheck проходят. Полный workspace regression на том же implementation state прошёл в 12.9; task 12.10 добавляет только adversarial assertions.

## 2026-09-18 — task 12.11 (частично)

- Автоматические tests доказали stop-before-sync: после постановки range write в Office.js batch истечение deadline завершает interpreter с `SCRIPT_BUDGET_EXCEEDED`, `phase: execute`, `mutationOutcome: unknown`, и executor не вызывает скрытый final `context.sync()`.
- Отдельный сценарий переводит monotonic clock через deadline внутри уже начатого final sync. Executor дожидается завершения неотменяемого Office.js promise, после sync повторно проверяет budget и возвращает `SCRIPT_BUDGET_EXCEEDED`, `phase: final_sync`, `mutationOutcome: unknown`.
- Office.js-specific dispatcher test удерживает общую workbook queue до фактического settle первого confirmed handler promise; второй mutation не начинает executor раньше. Границы языка, host allowlist, budgets, confirmation, sync plan и outcome semantics опубликованы в `docs/officejs-interpreter.md`.
- **Task 12.11 остаётся незакрытой:** opt-in Mac integration scenario в disposable workbook ещё не выполнен и версии Excel/Office.js не зафиксированы. До этого production taskpane по-прежнему не регистрирует `execute_officejs`; публикацию handler нельзя считать разрешённой.
- Подготовлен opt-in Mac integration path: отдельный build flag включает `execute_officejs` только для испытательной сборки. Тест через настоящий MCP → relay → Add-in создаёт временный лист подтверждённым сценарием, сверяет запись, проверяет отсутствие удаления на preview и затем подтверждает точное удаление. Тест требует указать версии Excel/Office.js для evidence log. Обычный production bundle проверен на отсутствие handler; профильные Add-in tests, typecheck и compile-only Go integration gate проходят. Это подготовка к живому прогону, а не его результат.

## 2026-09-24 — task 13.4

- Добавлена `npm run crossbuild`: она собирает production Add-in, проверяет его Go embedding и с фиксированными `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false`, `-buildid=` и `-mod=readonly` создаёт три executable для `darwin/arm64`, `darwin/amd64` и `windows/amd64`.
- Результаты лежат в `.build/release/<os>-<arch>/`, рядом записывается `manifest.json` с SHA-256 бинарников и зафиксированного Add-in lockfile. `file` подтвердил Mach-O arm64/x86_64 и Windows PE32+ x86-64. Повторный запуск с теми же исходниками и зависимостями дал побайтово одинаковый manifest SHA-256 `f028fa29595739c2060b5ced70a7a715bb1c09913a365b69377c454a415d112f`.
- Это доказательство воспроизводимой cross-сборки на текущем Mac. Запуск Windows executable на настоящем Windows host остаётся отдельной проверкой 13.5.

## 2026-09-24 — task 13.1

- После opt-in registration два старых теста ошибочно запрещали любое упоминание `execute_officejs` в исходнике taskpane. Они теперь проверяют нужную границу: characterization adapter не импортируется, а interpreter handler доступен только через integration flag; отдельный build test доказывает его отсутствие в production bundle.
- `npm run check` прошёл полностью: workspace tests, весь Go suite, 464/464 Add-in tests, Go vet/gofmt, Biome lint, TypeScript typecheck, production Vite build и Go embedding test. `go test -race ./...` прошёл для всех пакетов. `openspec validate build-excel-live-mcp-mvp --strict` вернул valid.
- Первый запуск внутри ограниченной песочницы не смог открыть временные loopback listeners в HTTP/SSE тестах (`EPERM`); тот же suite был повторён с разрешённым локальным доступом и завершился успешно. Это не ошибка реализации.

## 2026-09-24 — release onboarding и решения пользователя

- Пользователь согласовал явную команду `pairing show`, но попросил пока **не подключать** четыре уже готовых Add-in handler (`modify_sheet`, `modify_structure`, `modify_object`, `recalculate`) к публичному CLI: по ним обновлена только документация. Integration-gated `copy_range` и `execute_officejs` также не публикуются.
- `pairing show` повторно использует проверку существующего owner-only pairing state либо настроенного environment secret, не создаёт state и печатает credential только в stdout по прямому вызову. Тесты покрывают persisted/configured/missing/invalid-arguments, redacted ordinary formatting и очистку credential после close.
- README теперь включает `init` перед первым `serve`, pairing, trusted HTTPS/sideload, Codex stdio configuration, реальные 10 опубликованных tools и troubleshooting. Добавлены правила `MODEL.md`/`DECISIONS.md`/`CHANGELOG.md` для пользовательских проектов без автоматического лога мелких правок и отдельная Windows smoke procedure. Пункты 13.6 и 13.7 закрыты.
- `npm run check` повторно прошёл: весь Go suite, 464 Add-in tests, lint, typecheck и build. Race-тесты изменённых `internal/auth` и `internal/cli` прошли. Strict OpenSpec validation прошёл.
- Изолированный собранный Mac arm64 binary запущен на временном `127.0.0.1:33017` после `init`. `doctor` подтвердил manifest origin, pairing, TLS и health; отсутствие Excel workbook ожидаемо дало единственный FAIL. Временные сертификат, private key, state и listener удалены. Это частичное свидетельство для 13.5, не green readiness.
- Обнаруженное в G1 расхождение `localhost`→`::1` при IPv4-only listener по-прежнему актуально; документация описывает временный IPv4 manifest/origin workaround. Отдельное изменение production defaults запрошено у пользователя и до согласования не выполнено.
- Итоговые Mac integration, 20 acceptance steps, Windows host test, письменное разрешение автора и лицензия проекта остаются release blockers; см. `docs/release-readiness.md`.
- После `pairing show` повторная cross-сборка трёх platform binaries дважды дала идентичный SHA-256 manifest `e00453dde26d137127fe941a31bbb0b6a07cb74333dede381b006ffa4221b92a`; предыдущий release manifest от 13.4 относится к более раннему коду.
