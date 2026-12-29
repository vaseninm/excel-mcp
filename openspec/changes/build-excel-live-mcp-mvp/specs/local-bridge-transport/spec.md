## Purpose

Определяет наблюдаемое поведение локального канала связи между MCP-клиентом, relay и Office.js Add-in, включая безопасность, надежность и модель ошибок.

## ADDED Requirements

### Requirement: Локальный MCP bridge
Система SHALL предоставлять MCP server через stdio и SHALL передавать команды в Office.js Add-in через relay, доступный по умолчанию только на `127.0.0.1`.

#### Scenario: Локальное подключение
- **WHEN** MCP server и Excel Add-in запускаются с настройками по умолчанию
- **THEN** relay принимает подключения на loopback-интерфейсе и не слушает внешние сетевые интерфейсы

### Requirement: Аутентификация Add-in
Система SHALL проверять случайный session secret/token при установлении соединения между Add-in и relay и MUST отклонять неаутентифицированные подключения.

#### Scenario: Неверный токен
- **WHEN** Add-in пытается зарегистрировать workbook session с неверным или отсутствующим токеном
- **THEN** relay отклоняет регистрацию и не предоставляет доступ к данным workbook

### Requirement: Коррелированный протокол запросов
Каждая команда SHALL содержать уникальный `id`, целевую `session`, имя `tool` и `arguments`, а каждый ответ SHALL содержать тот же `id` и либо сериализуемый `result`, либо нормализованный `error`.

#### Scenario: Успешная команда
- **WHEN** relay получает корректную команду для подключенной сессии
- **THEN** он возвращает ответ с исходным `id`, `ok: true` и сериализуемым результатом

#### Scenario: Ошибка команды
- **WHEN** выполнение команды в Add-in завершается ошибкой
- **THEN** ответ содержит исходный `id`, `ok: false`, стабильный код ошибки и понятное сообщение

### Requirement: Lifecycle соединения
Система SHALL обнаруживать разрыв соединения, поддерживать повторное подключение той же открытой workbook и завершать зависшие запросы явной ошибкой. Для чтения и заведомо неотправленной записи SHALL возвращаться `TIMEOUT`; для возможно отправленной записи без результата — `OPERATION_OUTCOME_UNKNOWN`.

#### Scenario: Переподключение открытой книги
- **WHEN** Add-in временно теряет связь с relay и подключается повторно
- **THEN** workbook снова становится доступной без перезапуска MCP server

#### Scenario: Истечение таймаута
- **WHEN** Add-in не отвечает на команду чтения в пределах настроенного таймаута
- **THEN** MCP server завершает запрос ошибкой `TIMEOUT`, не оставляя его ожидающим бессрочно

### Requirement: Идентичность и неповторяемость записи
Каждый исполняющий вызов с возможными изменениями SHALL требовать заранее заданный клиентом `operation_id`, включая восстановление и подтвержденный Office.js-сценарий. Повторное использование operation id с тем же target/tool/arguments SHALL возвращать исходный результат или статус без новой delivery; другой target или payload SHALL давать `OPERATION_ID_CONFLICT`. Дедупликация SHALL сохраняться при reconnect Add-in и рестарте relay. Система MUST NOT отправлять запись, если не может надежно сохранить её идентичность до отправки.

#### Scenario: Одновременные дубли
- **WHEN** два одинаковых вызова вставки строк с одним operation id приходят одновременно
- **THEN** Excel получает не более одной команды вставки

#### Scenario: Конфликт идентификатора
- **WHEN** ранее использованный operation id передается с другим диапазоном или workbook
- **THEN** возвращается `OPERATION_ID_CONFLICT` без изменения книги

### Requirement: Неопределенный исход записи
Таймаут или отмена ожидания MUST NOT трактоваться как отмена уже отправленного изменения Excel. Если запись заведомо не отправлена, ответ SHALL содержать `TIMEOUT` и `execution_state: not_started`. После возможной отправки без известного результата ответ SHALL содержать `OPERATION_OUTCOME_UNKNOWN`, operation id и `retry_safe: false`. Система MUST NOT автоматически replay-ить такую запись, даже при отсутствии delivery ACK, или рекомендовать повтор с новым id до выяснения исхода.

#### Scenario: Таймаут в очереди
- **WHEN** срок ожидания записи истек до её отправки
- **THEN** запись удаляется из очереди без последующего исполнения и ответ сообщает `not_started`

#### Scenario: Excel изменен, ответ потерян
- **WHEN** Excel вставил строки, но result POST не дошел до relay до таймаута
- **THEN** клиент получает неопределенный исход с operation id и запретом автоматического повтора, а повтор запроса не вставляет строки снова

#### Scenario: Потерян ACK
- **WHEN** ACK потерян и relay не знает, началось ли исполнение отправленной mutation
- **THEN** reconnect не вызывает повторную delivery этой mutation и исход остается неизвестным до сверки

### Requirement: Проверка исхода без повторного исполнения
Инструмент `get_operation_status` SHALL принимать operation id и SHALL возвращать сохраненный target, состояние `not_started`, `running`, `succeeded`, `failed` или `unknown`, recovery metadata и доступный result/error без повторного запуска операции. Mutation response, включая error/timeout, SHALL отдельно указывать `mutation_outcome: not_applied | applied | unknown` и `recovery` по capability `operation-safety-rollback`; частичная ошибка MUST NOT выдаваться за отсутствие изменений. Статус SHALL быть независим от текущего выбора workbook. Отсутствующий id SHALL давать `OPERATION_NOT_FOUND`, что MUST NOT интерпретироваться как доказательство невыполнения. Поздний результат SHALL обновлять статус после завершения исходного MCP-вызова.

#### Scenario: Позднее подтверждение результата
- **WHEN** клиент получил неопределенный исход, затем Add-in доставил успешный результат и клиент запросил статус
- **THEN** возвращается `succeeded` с исходным результатом и restore token при его наличии, без новой Excel mutation

#### Scenario: Временный отказ result POST при живом SSE
- **WHEN** terminal result не принят из-за временного сетевого отказа, а поток SSE остаётся подключённым
- **THEN** Add-in повторяет только доставку сохранённого результата с ограниченным backoff и без параллельных POST одной записи, прекращает фоновые повторы при stop или потере session continuity и не выполняет mutation заново

#### Scenario: Ошибка после частичной записи
- **WHEN** операция завершилась ошибкой после возможного изменения части target
- **THEN** статус не сообщает `not_applied` без доказательства, не разрешает автоматический повтор и содержит доступный recovery token/state независимо от `ok: false`

#### Scenario: Перезапуск relay
- **WHEN** relay перезапущен после возможной отправки mutation, но до сохранения её результата
- **THEN** запись доступна как `unknown` до сверки с Add-in и тот же operation id не исполняется заново

#### Scenario: Результат потерян окончательно
- **WHEN** relay и Add-in не могут восстановить достоверный результат отправленной операции
- **THEN** статус остается `unknown` и требует ручной проверки книги, не превращаясь по истечении времени в разрешение повторить изменение

### Requirement: Ограниченное хранение полных результатов
Полные result/error bodies SHALL иметь отдельный настраиваемый срок хранения и квоту: по умолчанию 24 часа с первого terminal результата и 256 MiB суммарно. Повторная доставка и запрос статуса MUST NOT продлевать срок. По TTL либо при вытеснении body система SHALL сохранять минимальную идентичность/исход операции и дедупликацию, возвращая `result_available: false`, `result_expired: true`. Бессрочная запись MUST NOT содержать значения ячеек, формулы, исходный код сценария или raw error details. Recovery reference SHALL сохраняться до завершения восстановления либо явного удаления snapshot пользователем независимо от result cache; очистка cache MUST NOT удалять workbook snapshot. Подробные диагностические логи MUST NOT обходить эту политику сохранением полных payloads.

#### Scenario: Результат удален по TTL
- **WHEN** прошло 24 часа с terminal результата при настройках по умолчанию
- **THEN** статус сообщает истечение body, сохраняет исход/recovery reference и не выполняет повторно запрос с тем же operation id

#### Scenario: Заполнена квота cache
- **WHEN** добавление результата превышает квоту result cache
- **THEN** самые старые terminal bodies вытесняются без удаления deduplication records и snapshots

#### Scenario: Перезапуск после истечения TTL
- **WHEN** relay запускается с просроченными cache bodies
- **THEN** они удаляются из активного cache до выдачи результатов, а ledger продолжает предотвращать повторные mutations

### Requirement: Возобновление той же сессии после рестарта relay
При сохраненном локальном состоянии restart только relay SHALL позволять тому же работающему Add-in возобновить прежнюю workbook session через проверяемое подтверждение её идентичности, не через имя workbook. Обычный restart MUST NOT самопроизвольно менять pairing credentials. При утрате session continuity система SHALL явно ограничивать автоматическую recovery, а не сопоставлять книги по сходству имен.

#### Scenario: Две одноименные книги при reconnect
- **WHEN** после restart relay переподключаются два Add-in с одинаковыми отображаемыми именами workbook
- **THEN** каждый возобновляет только свою подтвержденную session и получает только относящиеся к ней операции

### Requirement: Нормализованные ошибки
Система SHALL преобразовывать transport и Office.js failures в документированные коды, включая `WORKBOOK_NOT_CONNECTED`, `WORKBOOK_NOT_FOUND`, `SHEET_NOT_FOUND`, `RANGE_INVALID`, `OBJECT_NOT_FOUND`, `API_NOT_SUPPORTED`, `OFFICEJS_ERROR`, `TIMEOUT`, `SESSION_DISCONNECTED`, `DESTRUCTIVE_CONFIRMATION_REQUIRED`, `OPERATION_OUTCOME_UNKNOWN`, `OPERATION_ID_CONFLICT`, `OPERATION_NOT_FOUND`, `RESTORE_CONFLICT`, `RESTORE_NOT_READY`, `RESTORE_KEY_UNAVAILABLE`, `OFFICEJS_UNSUPPORTED_SYNTAX`, `OFFICEJS_POLICY_VIOLATION`, `SCRIPT_BUDGET_EXCEEDED`, `CELL_TOO_LARGE`, `CURSOR_INVALID` и `CURSOR_EXPIRED`.

#### Scenario: Ошибка Office.js
- **WHEN** Office.js возвращает техническое исключение
- **THEN** MCP-клиент получает нормализованную ошибку, а raw details при наличии передаются отдельно и не являются единственным описанием ошибки

### Requirement: Отсутствие самостоятельной внешней передачи данных
Bridge MUST NOT самостоятельно отправлять содержимое workbook во внешние сервисы; данные SHALL передаваться только подключенному MCP-клиенту в рамках вызванной команды.

#### Scenario: Обработка workbook data
- **WHEN** Add-in читает значения или формулы по MCP-команде
- **THEN** данные проходят только через локальный bridge к запросившему MCP-клиенту
