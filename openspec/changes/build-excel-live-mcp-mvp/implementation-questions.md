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
- **Пробел вне задачи 6.1.** Ни одна задача плана не реализует безопасный показ сгенерированного pairing secret пользователю. `serve` печатает только источник credential (`configured`/`generated`/`persisted`), а `doctor` его не показывает. Пользователь, у которого secret сгенерирован автоматически, сейчас может получить его только прочитав `pairing.json` вручную. Форма панели без этого недоступна для обычного сценария. Требуется решение: отдельная подкоманда (например `excel-live-mcp pair --show`), флаг у `serve` или явный пункт в 13.6. Задача не добавлялась самостоятельно.

## 2026-09-12 — tasks 6.2–6.4

- Регистрация session потребовала нового endpoint `POST /v1/registrations` и двух схем (`session_registration`, `session_registration_result`). В design они явно не перечислены, но 6.4 без них нереализуема: `RegisterNew`/`Resume` существовали только как Go API. Session id выбирает relay; Add-in передаёт лишь connection id и display metadata.
- Отклонённый resume credential отвечает `403` без различения «session не существует» и «credential не подходит». Иначе подбор credential позволял бы перечислять живые sessions.
- SSE читается через `fetch` + собственный парсер, а не через `EventSource`: браузерный `EventSource` не умеет задавать `Authorization`, а все endpoints relay требуют bearer. Это вынужденное решение, не предпочтение.
- Повторная доставка уже исполненной команды перепривязывает только `delivery_id` сохранённого результата. Это соответствует документированному поведению relay при read replay; request/session/nonce/operation корреляция не меняется.
- При отклонённом resume удерживаемые результаты старой session отбрасываются: доставить их больше некуда. Их исход остаётся в durable journal relay как `unknown` и требует ручной проверки по documented recovery path.
- Dispatcher считает исход mutation `unknown` по умолчанию при любом брошенном исключении. Обработчик может понизить до `not_applied` только явно. Это делает консервативный ответ поведением по умолчанию, а не забытой веткой.
- `instanceof` дважды оказался неверным инструментом: отдельно собранные копии модуля дают разные классы. Для `ResumeRejectedError` добавлен стабильный дискриминатор `resumeRejected` и предикат `isResumeRejected`; пропуск этой проверки вызывал бесконечный цикл переподключения (найдено тестом, который упал по OOM). В тестах транспорта добавлен предел числа повторов, чтобы подобная регрессия падала читаемо.
- `Dispatcher` сериализует и чтения тоже, а не только mutations. Design требует последовательности только для mutations; общая очередь дополнительно не даёт чтению наблюдать частично применённую запись. Если это окажется дорого по latency, разделение очередей — отдельное изменение.
- Таблица обработчиков пуста: Excel-операции относятся к 6.5–6.6. Любая доставленная команда получает `UNKNOWN_TOOL`, и это наблюдаемо, а не замаскировано заглушкой.
