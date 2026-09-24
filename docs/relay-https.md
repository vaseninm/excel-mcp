# HTTPS relay boundary

`internal/relay.HTTPServer` предоставляет библиотечную HTTPS-границу для режима `excel-live-mcp serve`, `TransportHTTPHandler` — versioned SSE/POST transport для уже зарегистрированных workbook sessions, а `ControlHTTPHandler` — host-facing session discovery и отправку команд с явной workbook target. `internal/host.ServeRuntime` объединяет эти endpoints, статические Add-in assets, durable registries, maintenance и state-directory lock; параметры запуска описаны в [`serve` guide](serve.md).

## Сетевые ограничения

- Библиотечный `HTTPServer` по умолчанию использует `127.0.0.1:0` для безопасного встраивания и тестов; CLI `serve` задаёт стабильный default `127.0.0.1:3000`, совпадающий с manifest origin.
- По умолчанию допустимы только точные IP `127.0.0.1` и `::1`. Пустой host, `localhost`, wildcard, другие адреса из `127.0.0.0/8` и IPv4-mapped IPv6 отклоняются до открытия listener.
- Внешний или wildcard numeric IP принимается только при `AllowUnsafeExternalBind: true`. Даже в этом режиме hostname и пустой host не разрешены, чтобы bind target оставался явным; TLS, bearer auth и origin policy не отключаются.
- Listener всегда обёрнут TLS. Вызывающая сторона обязана передать серверный сертификат через `tls.Config`; минимальная версия по умолчанию — TLS 1.2.
- Компонент не создаёт сертификаты, не сохраняет private keys и не меняет trust store операционной системы. Это отдельная packaging-задача с явным подтверждением пользователя.

## Lifecycle и health

`Start` открывает один listener, `Wait` сообщает о завершении accept loop, а `Shutdown(ctx)` перестаёт принимать новые соединения и ждёт активные HTTP handlers в пределах переданного context. Повторный `Shutdown` после успешного запуска безопасен.

`GET /health` возвращает `200` и JSON `{"status":"ok"}`; `HEAD /health` возвращает тот же статус без body. Путь зарезервирован сервером и не передаётся application handler. Остальные методы получают `405`.

Health пока проверяет только живость HTTPS boundary. Остальные transport endpoints требуют bearer credential через внедряемый validator:

| Endpoint | Назначение |
| --- | --- |
| `GET /v1/events?session=…&connection_id=…` | SSE stream: versioned `ready`, периодический `heartbeat` и `command` с `id` текущей delivery |
| `POST /v1/acknowledgements` | Versioned acknowledgement точной корреляции request/session/nonce/delivery/operation |
| `POST /v1/results` | Строго проверенный result envelope; `204` означает, что результат принят, а mutation-result сохранён durable |
| `POST /v1/registrations` | Регистрация открытой workbook: без credential выдаётся новая session и единственная копия resume credential, с credential возобновляется ровно доказанная им session |
| `GET /v1/sessions` | Стабильно отсортированный список подключённых workbook sessions без transport credentials и payloads |
| `GET /v1/sessions/{session}` | Точная проверка, что указанная session сейчас подключена |
| `POST /v1/clients` | Выдача нового случайного `client_connection_id` authenticated MCP subprocess; body отсутствует |
| `POST /v1/commands` | Приём `relay_command` с обязательными `session` и `client_connection_id`, фиксация target и ожидание коррелированного result |

Bearer принимается только в единственном `Authorization` header. `internal/auth.Pairing` сравнивает SHA-256 digests constant-time и никогда не хранит plaintext в runtime-объекте. Query credentials не поддерживаются. POST с protocol envelope принимает только `application/json`, ограничивает envelope 8 MiB по умолчанию и канонизирует result JSON до вычисления digest, чтобы перестановка ключей и whitespace не меняли identity результата; client registration использует пустой body.

## Pairing secret

Без явной конфигурации `OpenPairing` при первом открытии создаёт credential формата `pair-v1.<base64url>` из 256 случайных бит и сохраняет его в `pairing.json` внутри переданного state directory. Готовый и синхронизированный temp-файл публикуется атомарно только при отсутствии state; конкурентный процесс перечитывает credential победителя вместо замены файла. Каталог создаётся с mode `0700`, файл — `0600`; на Unix существующие group/other permissions, symlink или повреждённое/неизвестное состояние приводят к fail-closed ошибке. На Windows каталог, существующий state и новый temp-файл получают protected DACL с полным доступом только текущему пользователю. Последующие открытия используют тот же credential.

Явно настроенный secret имеет приоритет над сохранённым и не копируется автоматически в state directory. Это позволяет передавать credential режимам `serve`/`mcp` через защищённую конфигурацию без создания второй копии. Inbound runtime API сообщает только источник (`configured`, `persisted`, `generated`). Outbound `mcp` boundary загружает credential в authorizer и очищает его при завершении. Чтение plaintext доступно только явному `pairing show` для ручного ввода в taskpane; обычные `serve`, `mcp` и `doctor` его не печатают.

## Browser origin policy

HTTP boundary проверяет любой присутствующий `Origin` точным сравнением, без wildcard, поддоменов или нормализации near-match URL. Production origin по умолчанию совпадает с manifest: `https://localhost:3000`; другой production origin обязан быть HTTPS. Development origins задаются отдельным явным списком и могут использовать HTTP для loopback Vite server. Origin с другим port/scheme, trailing slash, path, credentials, query или fragment не совпадает и получает `403` до application/auth handler.

Локальные non-browser клиенты без `Origin` пропускаются к дальнейшей bearer-проверке. Для разрешённого browser origin boundary отвечает на CORS preflight до bearer auth, но допускает только `GET`, `HEAD`, `POST` и request headers `Authorization`, `Content-Type`. Ответ отражает только уже проверенный точный origin и выставляет `Vary`; wildcard CORS не используется.

SSE завершает блокирующий `Next` через request context и при закрытии stream помечает отключённым только совпадающий `connection_id`; stale teardown не отключает более новое соединение. Реальный HTTP client fixture проверяет разрыв, reconnect, ротацию `delivery_id` при replay чтения, отклонение stale ACK и отсутствие replay возможно отправленной mutation. При replay меняется только transport delivery id: request/session/nonce/operation correlation остаётся точной, а mutation mismatch отклоняется.

Registration принимает только `connection_id`, имя книги и активный лист; session id выбирает relay, а не Add-in. Имя и лист сохраняются как display metadata и никогда не используются для поиска session. Отклонённый resume credential возвращает `403` без указания, существует ли заявленная session, поэтому подбором credential нельзя обнаружить живые sessions. Новая регистрация возвращает единственную копию resume credential; успешный resume его не переиздаёт.

Control boundary не содержит getter/setter общего «текущего workbook»: отдельный MCP subprocess получает собственный relay-issued `client_connection_id`, хранит свой выбор и разрешает его до вызова relay, а принятая команда навсегда связана с явной `session`. Client id не является credential и не заменяет bearer authentication. Add-in регистрирует session, держит reconnect/result-retention loop и исполняет зарегистрированные handlers. Неподдерживаемый доставленный инструмент получает `UNKNOWN_TOOL`; CLI публикует только часть реализованных Add-in handlers (см. [mcp guide](mcp.md)).
