# Excel Live MCP

Локальный мост между MCP-клиентом и открытой книгой Excel: Go host и TypeScript Office.js Add-in. Первая проверяемая платформа — Excel for Mac.

## Текущий статус

Реализованы подготовительный каркас, общий протокол, конкурентный registry workbook sessions и durable operation journal: mutation identity сохраняется до dispatch, известный `operation_id` не создает повторную delivery, а незавершенная отправленная операция после рестарта остается `unknown`. Полные terminal bodies отделены от бессрочного payload-free ledger и очищаются по настраиваемым TTL/quota (по умолчанию 24 часа и 256 MiB) без удаления дедупликации и recovery metadata. Работающий Add-in может после рестарта relay возобновить точную session по memory-only credential; совпадающие имена книг не используются для сопоставления. Схемы 16 инструментов и transport envelopes проверяются в Go/TypeScript, типы генерируются из общего источника, а явно переданные обработчики регистрируются через официальный Go MCP SDK. Команда `serve` собирает loopback-only HTTPS host с health, authenticated SSE/ACK/result/control endpoints, встроенными production Add-in assets, graceful shutdown, periodic cleanup и exclusive state-directory lock; явный `--assets-dir` сохраняет отдельный Vite development mode. Отдельная команда `mcp` запускает официальный stdio transport, безопасно загружает pairing credential, ходит к существующему relay напрямую без environment proxy, лениво получает relay-issued client id и публикует реализованные `list_workbooks`/`switch_workbook`. Каждый stdio process хранит независимый выбранный workbook; explicit session фиксируется на конкретном вызове и не меняет выбор. `doctor` независимо проверяет manifest origin, pairing, TLS, health и наличие подключённой workbook. Pairing boundary генерирует и атомарно сохраняет owner-only 256-bit secret, повторно использует его после старта либо принимает явную конфигурацию и предоставляет constant-time bearer validation. Независимый durable HMAC-SHA256 keyring сохраняет старые verification keys при обычной rotation и требует явного подтверждения необратимого revoke. Browser requests проходят точную production/dev origin allowlist; внешний numeric bind требует явного unsafe-флага. Host-facing control boundary перечисляет и проверяет подключённые sessions и принимает только команды с уже зафиксированной явной workbook target; общего selected-workbook состояния в relay нет. Session registration endpoint, рабочие обработчики Excel и rollback пока отсутствуют. Add-in пока остаётся статической страницей без доступа к книге.

План реализации находится в [OpenSpec change](openspec/changes/build-excel-live-mcp-mvp/tasks.md). Расширение API будет возможно только после ранней сквозной проверки G1: две книги, независимые клиенты, безопасная запись/rollback и потеря ответа без повторного изменения.

## Проверки без Excel

Для разработки нужны Go 1.26 и Node.js 22 (от 22.12) либо 24+ с npm. Версии зависимостей Add-in фиксируются в его lockfile. Из корня проекта:

```sh
npm run setup
npm run check
```

Команды работают без Make и без обязательного Unix shell, чтобы один workflow можно было использовать на macOS и Windows. Windows пока не проверен на реальном host.

| Команда | Назначение |
| --- | --- |
| `npm run setup` | Проверка Go, загрузка Go modules и установка Add-in dependencies через `npm ci` |
| `npm test` | Тесты workspace tooling, Go и Add-in |
| `npm run lint` | Проверка gofmt, go vet и Add-in lint |
| `npm run typecheck` | Проверка актуальности сгенерированных типов протокола и TypeScript |
| `npm run format` | Форматирование Go и Add-in |
| `npm run build` | Сборка Add-in и Go executable |
| `npm run check` | Lint, typecheck, tests и build |
| `npm run clean` | Удаление только `.build/` и `addin/dist/` |

Go build/module caches и npm cache дочерних команд находятся в `.cache/`, Go executable — в `.build/bin/`, Add-in build — в `addin/dist/`. `clean` сохраняет исходники, `node_modules`, caches и настройки; symbolic-link targets отклоняются. Удаленные build outputs восстанавливаются командой `build`.

Проверка схем OpenSpec отдельно: `openspec validate build-excel-live-mcp-mvp --strict`. Это не заменяет проверки работающего Excel.

Контракт, именование параметров и границы валидации описаны в [документации протокола](docs/protocol.md). Go и TypeScript проверяют один набор из 176 valid/invalid примеров; дополнительные тесты проверяют регистрацию MCP и отклонение некорректных сообщений. После изменения `shared/schemas/protocol.json` обновите типы: `npm --prefix addin run generate:protocol`.

Граница возобновления открытой workbook после рестарта relay описана в [документации session continuity](docs/session-continuity.md). Перезапуск Add-in или повторное открытие файла создают новую session и не переносят recovery по совпадению имени.

Состояния durable mutation, ручная проверка неизвестного исхода и консервативные правила хранения/очистки workbook snapshots описаны в [operation recovery guide](docs/operation-recovery.md). Истечение result-cache body само по себе не удаляет recovery data из книги.

Отдельный от pairing credential durable HMAC keyring, его rotation/revocation и fail-closed persistence описаны в [документации signing keyring](docs/signing-keyring.md).

Сетевые ограничения HTTPS boundary, lifecycle, pairing и transport/control endpoints описаны в [документации relay HTTPS](docs/relay-https.md), запуск host — в [`serve` guide](docs/serve.md), stdio subprocess — в [`mcp` guide](docs/mcp.md), а readiness checks — в [`doctor` guide](docs/doctor.md). Pairing UI/явный вывод, session registration и Add-in transport loop ещё не подключены.

Полный локальный путь чтения через реальный Excel измеряется отдельной opt-in командой `excel-live-mcp perf`; подготовка, JSON-отчёт и нефлейковая политика latency-порогов описаны в [performance guide](docs/performance.md).

## TypeScript protocol

Единый источник протокольных типов и проверок — [`shared/schemas/protocol.json`](shared/schemas/protocol.json). Add-in использует Draft 2020-12 validator; типы в `addin/src/bridge/protocol.generated.ts` генерируются из этой схемы. После изменения схемы запустите `npm --prefix addin run generate:protocol`; `npm run typecheck` и `npm run build` намеренно завершаются ошибкой при расхождении сгенерированного файла. Общие valid/invalid cases лежат в `shared/fixtures/protocol.json` и выполняются как Go- и TypeScript contract tests.

## Add-in и HTTPS

```sh
npm --prefix addin run dev
```

Development preview предназначен только для обычного браузера и слушает loopback. Manifest указывает будущий доверенный HTTPS origin Go host; браузерный preview не является способом sideload в Excel. Сертификаты, доверие ОС и sideload на этом этапе не устанавливаются. Не добавляйте private keys или secrets в исходники.

## Происхождение кода

Сведения о проектах-донорах и статусе разрешений: [NOTICE](NOTICE) и [provenance](docs/provenance.md). Разрешение автора `open-excel` сообщено пользователем; отдельная лицензия для публичного распространения всего проекта пока не выбрана.
