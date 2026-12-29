## Context

Мотивация и пользовательский результат — в [proposal.md](proposal.md). Этот change дополняет незавершённый `build-excel-live-mcp-mvp`, не закрывает его gates и не публикует скрытые workbook tools.

В текущем коде:

- `internal/cli/run.go` предоставляет `init`, `serve`, `pairing show`, `mcp`, `doctor`; нет установки, системного автозапуска или выдачи сертификатов.
- `internal/host/serve.go` собирает единственный TLS relay, durable sessions/journal/keyring и embedded assets; `mcp` — отдельный stdio-процесс.
- `internal/auth/pairing.go` хранит owner-only 256-bit owner credential. Сейчас одинаковый bearer проверяется Add-in transport и MCP control endpoints.
- `addin/src/bridge/pairing.ts` и taskpane controller поддерживают ручной secret и origin-scoped browser storage, но не bootstrap и не проверенную запись/чтение credentials между несколькими книгами.
- Default listener `127.0.0.1:3000` и default origin `https://localhost:3000` расходились на проверенном Mac из-за IPv6-разрешения `localhost`. Установка должна получать адрес из одного источника.
- `.build/release` содержит Go binaries со встроенными production assets, а не подписанный Mac GUI. Рабочее дерево содержит несвязанные незакоммиченные изменения; их сохраняем.

Документированные внешние границы, сверены 2026-09-30:

- [OpenAI MCP documentation](https://learn.chatgpt.com/docs/extend/mcp?surface=cli): локальный stdio задаётся `command`/`args` в пользовательском `config.toml`; конфигурация разделяется локальными клиентами одного Codex host.
- [Claude Desktop local MCP](https://modelcontextprotocol.io/docs/2026-07-28/develop/connect-local-servers): пользовательский JSON с `mcpServers`; для загрузки изменений требуется перезапуск приложения.
- [Claude Code MCP](https://code.claude.com/docs/en/mcp): user-scope configuration отдельно от project/local scopes; нативные ограничения и разрешения остаются в силе.
- [Microsoft Mac sideload](https://learn.microsoft.com/en-us/office/dev/add-ins/testing/sideload-an-office-add-in-on-mac): WEF-каталог, перезапуск Office и открытие через Home → Add-ins; это описанный путь тестового развёртывания.
- [SourceLocation](https://learn.microsoft.com/en-us/javascript/api/manifest/sourcelocation?view=common-js-preview): HTTPS URL taskpane. Документация не доказывает сохранение fragment при фактическом запуске Excel.
- [Apple per-user agents](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html) и [notarization](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution): пользовательский background service и distribution pipeline; локальная сборка не равна нотариализованной поставке.

## Goals / Non-Goals

**Goals:**

- Вся изменяющая состояние логика находится в тестируемом Go setup engine; GUI показывает план и явное согласие, не дублируя установочную логику.
- Настройка адреса, identity и paths атомарна на уровне installation generation, а частичные внешние эффекты наблюдаемы и восстанавливаемы.
- Excel получает отдельные Add-in полномочия, а не owner credential, позволяющий посылать MCP commands и администрировать сопряжение.
- Проверка неизвестного поведения WebView предшествует зависящему от него полноценному мастеру. При провале gate меняем дизайн после согласования, не заменяем автоматическое сопряжение ручным вводом молча.

**Non-Goals:**

- Защита от процесса с полным доступом к этому же macOS user account, root или скомпрометированного подписанного приложения; такие субъекты уже читают owner state. Не представляем localhost/Origin как удостоверение личности Excel.
- Запуск установки с root, системный daemon для всех пользователей, автоматическая установка/авторизация AI-клиентов, изменение их tool approval policy.
- Настройка Windows, автоматическое открытие панели в каждой книге, принудительный перезапуск Excel/клиентов, изменение рабочих книг или очистка всего Office cache.
- Импорт тестовых `.cache/mac-live-*` сертификатов или state в пользовательскую установку. Существующий доверенный тестовый сертификат не затрагивается.

## Decisions

### Approved flow prototype — 2026-12-27

Владелец утвердил `docs/design/flow-prototype/index.html`. Для мастера и панели
Excel он заменяет прежний визуальный источник ниже: разделы от 2026-11-02 и
2026-11-03 остаются историей. «Подробностей» больше нет, инструменты находятся
внизу окна, журнал сохраняется кнопкой с жуком в `.log`, тема следует macOS,
книги и помощники перечисляются построчно. Имена книг передаются только в отчёт
для окна владельца. Осознанные отличия от прототипа: журнал панели копируется,
а не сохраняется файлом; подтверждения удаления и стирания сохранены.

### Approved visual implementation — 2026-11-02

Визуальное уточнение 2026-11-03: источником размеров и иерархии остаётся
утверждённый `excel-mcp-quiet-connect.html`. Нативное окно сопоставляется с теми
же waiting/connected состояниями, а не только с отсутствующей надстройкой.
Перенос включает подпись над двухстрочным заголовком, отдельную поверхность
sidebar, main padding 42/30, sidebar width 137, узлы 64 с каналом 115,
основную кнопку на ширину колонки высотой 43, спокойную локальную подпись.
Сохранение документов перед перезапуском остаётся видимым под действием;
технический disclaimer доступен в подробностях. Несколько изображений реального
AppKit view и их размеры сохраняются по итерациям. Это не разрешает изменять
макет ради совпадения или выдавать fixture-render за live-приёмку Excel.

Последующее уточнение владельца: отсутствие точного собственного WEF-файла
получает отдельный `MANIFEST_MISSING` с repair-required/none/repair, а не общий
identity conflict. Ошибки пути/чтения, изменённый файл и отмена не означают
отсутствие. Status по-прежнему только читает. Кнопка «Починить подключение»
разрешает только свежий missing-manifest effects preview той же установки;
SSL/service/removal/прочие операции не получают это согласие. После подтверждённого
завершения ресурса выполняется новый status, а не утверждается подключение книги.
Нативный экран проверяется изображением AppKit view и геометрией; тест наличия
контролов не заменяет сравнение с согласованным макетом. Реальная установка
исключена из этого программного согласования.

Мастер и taskpane используют согласованный `excel-mcp-quiet-connect.html`:
тёплый графит, кремовая основная кнопка, мягкий свет шампанского и сдержанное
подтверждение подключения. Завершённые шаги отмечаются галочкой, текущий —
заполненным кружком, будущие — контуром. Сохраняется выбранная app icon;
иконка Excel обозначает другой конец соединения. Нативная оболочка остаётся
AppKit. Анимация идёт только при фактическом подключении/проверке и учитывает
Reduce Motion. Demo timers не переносятся: taskpane получает успех только по
transport ready, мастер — по authenticated workbook/relay/trust report. Мастер
обновляется существующим bounded status polling, поэтому кадры двух процессов
не обещаются синхронными по времени. Авторизация профиля не равна связи с
книгой; конфигурация клиентов не равна наблюдаемому подключению клиентов.

### 1. Go engine и тонкая нативная Mac-оболочка

Согласованный пользовательский сценарий от 2026-11-01: четыре отображаемых шага «Приложения / Настройка / Подключение Excel / Готово», одна основная следующая кнопка. Первый экран показывает найденные приложения и понятное описание конфигурационных изменений; явное «Начать настройку» разрешает только свежий проверенный general setup preview этого же request/selected clients, без второго технического подтверждения. Первое доверие остаётся отдельным действием: акцентная «Разрешить», вторичная «Не сейчас» (до 2026-12-27 — «Запретить и прервать настройку»); спиннер при ожидании решения выключен, нет отдельной checkbox для normal trust, понятная инструкция о недопустимости параллельного редактирования сертификата остаётся перед действием. Maintenance/recovery erase не получают автоматического согласия. Details содержат прежний проверяемый план, technical evidence и отдельные служебные действия. После конфигурации мастер показывает точные инструкции Excel, проверяет подключение read-only и не называет configured clients фактически подключёнными. Ошибки получают понятный этап/следующее безопасное действие и bounded redacted diagnostics; OS event history и пользовательский export не содержат raw pipe data/secrets. Неопределённая текущая trust intent запись не превращается автоматически в owned receipt и не повторяется: такое продолжение требует отдельного безопасного решения.

Уточнение read-only status от 2026-11-02: при отсутствии внедрённого SSL observer
на Mac диагностика создаёт нативный наблюдатель по точному свежему snapshot и
защищённому CA fingerprint. Он вызывает только observe, сверяет состояние и CA
до/после и использует существующую проверку narrow SSL policy. Проверка не читает
закрытые TLS-ключи, не записывает trust, не повторяет apply, не продлевает
приглашение и не восстанавливает ownership receipt. Ошибка наблюдения не означает
подтверждённое доверие. Текущий файл манифеста проверяется прежними строгими
правилами; их ослабление в это исправление не входит.

Отдельно согласованное уточнение read-only open от 2026-11-02: прерванные
EINTR открытия файлов/каталогов повторяются максимум восемь раз с тем же
дескриптором родителя, именем и O_RDONLY/O_NOFOLLOW/O_CLOEXEC flags. Для файлов
сохраняется O_NONBLOCK, для каталогов O_DIRECTORY. В записи, публикацию,
удаление или close retry не добавляется; прочие errno и все проверки владельца,
прав, inode, содержимого и metadata сохраняют прежний отказ.

Исправление фактической проверки SSL: `projectTrustRule` распознаёт только точное строковое metadata `kSecTrustSettingsPolicyName = sslServer` при проверенном SSL server policy/hostname; неправильные типы/имена и остальные unknown keys по-прежнему означают unsupported constraints. Это не изменение Keychain или разрешение широкого trust.

Добавляем `internal/setup` с injectable filesystem, clock/random, service/trust/client adapters и структурированным результатом шагов. CLI получает `setup plan`, `setup apply`, `setup status`, `setup repair`, `setup pair`, `setup uninstall`. Read-only plan/status не создают directories, не чинят права и не меняют trust. Apply требует утверждённый plan и заново проверяет версии, identities и hashes перед каждым эффектом; JSON plan не является произвольным списком команд или путей для исполнения.

Mac GUI — небольшая Swift/AppKit оболочка внутри `Excel MCP.app`, рядом с Go executable. Использует прямой запуск child process и bounded versioned JSON через stdin/stdout; stderr — только redacted diagnostics. В GUI нет localhost web server, произвольного JS, передачи secrets в argv или зависимостей Electron/Node/Python. Системные authorization dialogs не передают пароль в Go или Swift UI. Swift/macOS SDK нужны разработчику для упаковки, не пользователю.

Альтернативы: raw CLI оставляет терминал в основном пути; web/Electron wizard добавляет runtime и административную HTTP-поверхность; полный перенос setup engine в Swift теряет общие Go tests. Поэтому native view остаётся platform adapter, Go — источником workflow state.

### 2. Установочная модель, стабильные пути и endpoint

Стабильный app location — выбранный пользователем Applications-каталог (`~/Applications/Excel MCP.app` либо `/Applications/Excel MCP.app`, если пользователь сам разместил приложение там). До apply мастер проверяет, что bundle не запускается из temporary/translocated/download location, и предлагает переместить его; не записывает бинарник в защищённый каталог молча. Managed client/service commands ссылаются на абсолютный `Contents/MacOS/excel-live-mcp` внутри стабильного bundle.

Согласованное уточнение 2026-11-01: точный системный `/Applications` допускает штатный root-owned `admin` layout `0775`, без symlink/world-write/special-bit исключений. Это не разрешение произвольных group-writable parents: сам bundle, Contents, binaries и metadata сохраняют прежние строгие проверки и fresh identity validation. Права системного каталога не меняются; пользовательский Applications и private/config paths не получают такого исключения.

State root — пользовательский `os.UserConfigDir()/excel-live-mcp`, но обнаруженная ручная установка не усыновляется автоматически. Без записанного installation ownership wizard показывает конфликт/отдельную миграцию. Новый installation id случайный и сохраняется. Основные файлы:

- `installation.json`: version, id, generation, состояние шагов, ownership identifiers и fingerprints;
- `runtime.json`: version/id/generation, exact `127.0.0.1:<port>` listener, `https://127.0.0.1:<port>` origin, абсолютные certificate/state paths;
- `setup/journal.json` и private backups: intent/commit records только для setup effects, отдельно от workbook operation journal;
- `tls/`: уникальные CA/key и 30-day leaf/key/chain;
- `auth/`: существующий owner pairing state и новая durable invitation/Add-in enrollment registry;
- существующие `recovery/`, `operations/`, `sessions/` сохраняют свои форматы и назначение.

Directories — `0700`, private files/backups — `0600`. Проверяем owner, тип пути и symlink components в управляемых user-writable деревьях; запрещаем подстановку файлов через симлинки и небезопасные permissions. Atomic publish + durable flush + installation lock исключают параллельные мастера. Ownership определяется installation id и записанной идентичностью/content digest ресурса, не одним basename/CN/port.

На первой установке предпочитаем порт 3000, при занятом выбираем свободный высокий loopback port. Свобода предварительного probe не гарантирует успешный bind: конечный start проверяется; при гонке с чужим процессом first-install plan пересобирается целиком до объявления успеха. После установки порт стабилен. Занятый позднее порт — repair-required, без самовольной смены origin, остановки чужого process или сброса browser credentials.

`serve`, `mcp`, `doctor` принимают `--config <absolute runtime.json>`. Смешивание `--config` с конфликтующими endpoint/state/TLS flags запрещаем; старые explicit CLI flags и defaults без `--config` сохраняем. Generated MCP args — `mcp --config <path> --client-name <codex|claude-desktop|claude-code|gemini-cli|antigravity>`; label не является credential. Секреты в runtime config не входят, owner credential читается из private auth state.

Альтернатива — везде генерировать независимые flag lists — оставляет несколько источников адреса и усложняет repair. Изменение глобальных CLI defaults не нужно этому change: исправляем адрес именно managed installation.

### 3. Транзакционный workflow и порядок установки

Минимальная state machine:

```text
discover → plan → approve → private state/TLS → explicit trust
  → service start → invitation + owned Excel manifest → selected client configs
  → restart instructions → wait for Excel → verify clients → completed/waiting
```

Manifest устанавливается в automatic configuration phase, до запроса открыть панель. Состояние `waiting` допустимо, пока пользователь сохраняет документы, перезапускает приложения и открывает taskpane; это не ошибка установки и не live-ready.

Перед каждым внешним write фиксируем intent и before-identity/hash; после write — committed after-identity/hash. Crash между ними сверяется по текущему content, не выполняет write повторно без доказательства. Applied service/trust changes также отражаются в journal. Зависимые steps не продолжаются после failure; независимые завершённые эффекты не скрываются. Retry не регенерирует здоровые owner/recovery keys. Rollback/repair выполняют resource-level compare-and-swap, не восстанавливают старый целый config поверх новых user edits.

Trust consent — отдельный проверяемый step с exact certificate fingerprint, SSL scope, сроком, последствиями и возможностью отказа. Approval установки не является blanket approval повторно менять доверенный root при repair. При отмене сохраняем честное состояние уже сделанных эффектов и предлагаем безопасное undo, не выдаём partial success за полную готовность.

### 4. Локальная CA, короткий leaf и проверка реального доверия

Go `crypto/x509` создаёт уникальную на установку CA и leaf с IP SAN `127.0.0.1`, EKU serverAuth, без внешних DNS names. Leaf действителен максимум 30 дней; CA — один год. CA key хранится только owner-only на машине. CA имеет path-length zero, serverAuth usage и критические name constraints: допустимые IP ограничены `127.0.0.1/32`, DNS — только namespace `localhost`; leaf не использует DNS SAN. Одного IP constraint недостаточно, чтобы исключить сертификаты для внешних DNS names. Support/enforcement на целевом macOS проверяются в trust gate с отрицательными пробами внешнего DNS/IP и non-SSL purpose, не предполагаются по Go TLS тесту.

Mac trust adapter меняет только SSL trust точного собственного certificate в пользовательском trust domain/keychain с OS authorisation. Не использует «Always Trust» для всех назначений, не импортирует shared development CA, не выполняет `sudo` shell snippets, не удаляет сертификаты по одному CN. Если narrow trust или ограничения anchor не применяются фактически, gate не пройден; не делаем fallback к глобальному root trust без нового согласования. UI объясняет, что доверенный издатель и его private key — security-sensitive, несмотря на loopback endpoint.

Уточнение, отдельно согласованное 2026-10-03: `SecTrustSettingsSetTrustSettings` заменяет настройки точного certificate и не предоставляет атомарный compare-and-set через системный authorization prompt. Адаптер проверяет exact native before state перед вызовом, затем exact SSL settings/system evaluation и неизменность чужих user-domain records после него. Пользователь не должен параллельно редактировать доверие этому certificate во время системного запроса; мастер обязан явно сообщать это ограничение. Проверки не объявляются глобальной блокировкой Keychain. При mismatch, отмене после dispatch, потерянном ответе или неподтверждённом trust исход остаётся unknown/conflict для reconciliation без автоматического повтора/удаления/отката. Согласие на программную реализацию не разрешает живой import/trust change в developer tests.

Leaf renewal начинается за пять дней до expiry и также проверяется на старте после долгого offline периода. Новый key/cert публикуется как согласованная generation и подхватывается TLS certificate provider без остановки активных workbook mutations. CA и owner/Add-in/recovery credentials не меняются. Root replacement после expiry — отдельный GUI repair с fresh consent; старый fingerprint удаляется только после явного решения и успешной проверки replacement.

Уточнение для repair 7.5, согласованное 2026-10-06: root replacement имеет отдельный installation-bound anchor selector и защищённую историю, а не используется как leaf renewal. Immutable bundle, exact native publication/selection proofs и отдельный SSL consent должны подтверждать выбор; путь или fingerprint из публичного JSON не дают authority. До переключения сохраняются полная прежняя installation/runtime scope, точное владение старой trust entry, TLS leaf receipts и история внешних эффектов. Старый fingerprint не удаляется вместе с заменой текущего ресурса: его removal требует отдельного решения и проверки после replacement. Endpoint и owner/Add-in/recovery credentials сохраняются. Cross-CA reload через same-CA provider запрещён; нужен контролируемый переход собственной службы. Если загруженную службу с истёкшим TLS нельзя подтвердить owner-authenticated проверкой, repair оставляет manual-review без автоматического bootout и продолжается только после доказанного unloaded состояния. Это не разрешение на TLS bypass, проверку в прошлом или остановку по label/PID; тесты этого блока изолированы от реальных trust/service настроек.

Уточнение, отдельно согласованное 2026-10-03 для 3.3: leaf/key поколения публикуются в неизменяемых private каталогах, а точная активная пара выбирается journalled переключением managed runtime. Optional leaf-generation selector и его certificate/key paths валидируются как единое installation-bound поколение; обычные generation updates могут сохранять уже выбранный leaf. CA/key и исходный `tls/` bundle не переписываются; initial ownership proofs сохраняются. Legacy explicit CLI остаётся совместимым. Публикация двух фиксированных leaf файлов по очереди не называется атомарной заменой пары. Prepared/published generation привязана к private receipt, native directory/file identities и content digests; crash/lost acknowledgement требует сверки именно записанного поколения, без нового выпуска, усыновления чужих файлов, удаления неизвестных staging данных или автоматического replay. In-memory provider переключает только полностью проверенную пару под той же CA и не выдаёт истёкший сертификат; при неудачном renewal текущая ещё действительная пара остаётся доступной до expiry.

Дополнение к 3.3, согласованное продолжением 2026-10-03: при доказанной TLS-only незавершённой публикации enrollment получает отдельный read-only view installation scope по точным journal/native proofs, без завершения публикации. Auth ledger продолжает читаться с диска и сохраняет прежние CAS/revoke правила; это не stale-cache и не новые полномочия. Ordinary runtime/identity остаются fail-closed до явного recovery. Любая подмена auth, чужие файлы, неподтверждённый leaf или иной pending update исключают этот view. Сроки текущего leaf и CA проверяются на каждом полном и resumed TLS handshake через certificate provider; session resumption не отключается, уже открытые запросы не прерываются. Default clock provider нормализуется в UTC, не ослабляя проверки явно переданного времени.

Readiness: Go TLS с явным CA подтверждает путь MCP→relay, а taskpane loading плюс authenticated enrollment подтверждают Excel→relay. Import/keychain listing, browser вне Excel и `doctor --tls-ca` не доказывают Excel WebView trust.

Альтернатива — новый self-signed leaf на каждый запуск — возвращает повторяющиеся trust prompts. Долгоживущий shared certificate создаёт общий private key. Собственная ограниченная CA позволяет обновлять короткий leaf без повторного pairing; пригодность выбранного trust profile — обязательный Mac gate.

### 5. Per-user relay service

Уточнение 2026-11-03: принадлежность процесса установке не доказывает актуальность
встроенной панели. Status дополнительно сравнивает публичные HTML и локальные
assets с текущей embedded сборкой по точному содержимому, с CA-verified HTTPS,
фиксированными лимитами и без изменения состояния. Отсутствующие/другие assets
при подтверждённом owner relay дают отдельное предложение обновить службу.
Явная кнопка разрешает только свежий same-installation `restart-service`
preview; stop/start используют прежний durable journal и не повторяются после
неопределённого исхода. Успех требует нового status с актуальными assets.
Мастер отдельно сопровождает сохранение книг и закрытие старого процесса Excel,
предлагает открыть Excel и явно выбрать «Главная → Надстройки → Excel MCP».
Он не закрывает Excel сам и не объявляет приложение подключённым по его запуску.

Уникальный installation-owned LaunchAgent в пользовательском `Library/LaunchAgents` запускает абсолютный Go executable `serve --config <runtime.json>`. RunAtLoad и ограниченный restart policy обеспечивают запуск после login и восстановление после crash без бесконечного busy-loop при corrupt state/port collision. GUI не держит service lifetime; MCP не запускает `serve`.

При повторной установке проверяем label, plist identity и process/service metadata; occupied port не доказывает, что это наш relay. Собственный relay подтверждаем TLS identity и owner-authenticated installation status. Stop/restart только собственного service — graceful shutdown с existing operation status semantics; unknown write outcome не превращается в retry. Certificate reload не требует service restart. В uninstall сначала блокируем новый traffic/отзываем credentials, затем bounded graceful service shutdown; если исходы не определены, сохраняем их и предупреждение.

### 6. Пять клиентов, отдельные adapters, отсутствие слепой перезаписи

Adapters обнаруживают executable/application, поддерживаемую user-scope конфигурацию, restrictions и exact owned entry:

| Target | User configuration | Managed entry |
| --- | --- | --- |
| Codex | discovered `CODEX_HOME` либо `~/.codex/config.toml` | `mcp_servers.excel-live-mcp` |
| Claude Desktop | `~/Library/Application Support/Claude/claude_desktop_config.json` | `mcpServers.excel-live-mcp` |
| Claude Code | user profile `~/.claude.json` с учётом подтверждённого config-dir override | top-level user-scope `mcpServers.excel-live-mcp` |
| Gemini CLI | `~/.gemini/settings.json` с учётом подтверждённого `GEMINI_CLI_HOME` | `mcpServers.excel-live-mcp` |
| Antigravity | `~/.gemini/config/mcp_config.json`; legacy `~/.gemini/antigravity/mcp_config.json` только при однозначном или явно подтверждённом выборе | `mcpServers.excel-live-mcp` |

Расширение на Gemini CLI/Antigravity согласовано 2026-11-01. Оба используют тот же self-contained stdio executable и общий relay, но distinct informational labels и independent selected sessions. Не меняем Google login/API keys, policy/trust/approval switches, project configs и миграционные markers. Одновременные legacy/current Antigravity locations без подтверждённого профиля дают ambiguity, не двойную запись. JSON/поддерживаемый JSONC сохраняют чужие значения; повреждения и duplicate keys отклоняются до эффекта. Дополнительные клиенты подключаются к тем же ownership/backup/conflict, repair/uninstall, add-client-later и bounded probe механизмам; старая установка из трёх клиентов остаётся валидной. Все 32 сочетания выбора и ошибки новых profiles проверяются в фикстурах; старые трёхклиентские результаты не заменяют эти проверки.

Источники Google, сверены 2026-11-01: [Gemini CLI MCP](https://geminicli.com/docs/tools/mcp-server/), [Antigravity MCP](https://antigravity.google/docs/mcp). Gemini означает CLI, не веб-приложение или выбор модели внутри Antigravity.

GUI может не получить shell environment overrides. Не угадываем: показываем detected profile, advanced выбрать подтверждённый profile; неоднозначность блокирует affected adapter. Не пишем `.mcp.json`, project-local Codex settings, managed policies или approval flags. Повторный run не превращает снятую checkbox в destructive uninstall: отключение/removal существующего client entry — отдельное действие с планом.

Уточнение по пользовательской проверке 2026-11-01: поддерживаем известные desktop aliases `ChatGPT.app` с `com.openai.codex` и `Gemini.app` с `com.google.GeminiMacOS`, сохраняя существующие internal IDs `codex`/`antigravity`, профили и labels соединений. Новые aliases требуют bounded, identity-checked bundle metadata; malformed/foreign/ambiguous bundles не превращаются в успешное обнаружение. Gemini Desktop на проверенной машине содержит Antigravity; Gemini CLI остаётся отдельной целью. Для Claude Code разрешается только штатная конечная ссылка в native version directory с проверкой владельца, прав и стабильности link/target; config/directory symlinks не разрешаются, CLI не запускается. Первый экран получает top-aligned padded scroll document, выровненные описания и geometry/focus/resize/scroll проверки. Выбор уточнён пользователем приложенным изображением: «Лист и мост», светлая плитка с зелёным листом и цепочкой (`02-sheet-bridge.png`); ранняя нумерация не является источником выбора. Исходный PNG и native ICNS хранятся в `native/macos/assets/`, ресурс присутствует в обеих архитектурах, Info.plist, checksum inventory и строгом signing-source allowlist. Генерация размеров — только упаковка выбранного изображения, без изменения рисунка. Проверка не заменяет установленный app и не применяет реальные настройки.

TOML adapter валидирует полный файл и делает минимальную region-preserving правку owned table, сохраняя unrelated comments/format. Он должен понимать quoted keys, dotted/nested tables, multiline values и неоднозначные/duplicate declarations: при неподдерживаемом безопасном edit shape — отказ, не regexp rewrite. Если потребуется сторонний TOML parser, фиксируем версию и attribution до использования. JSON adapters строго проверяют duplicate keys/types и меняют только target subtree; сохраняют семантику остальных keys/unknown fields. Syntax error не исправляется генерацией пустого config.

До apply private backup и hash; перед rename повторная identity/hash validation под advisory coordination и проверка outcome после write. Для приложений, способных переписывать config, мастер предлагает закрыть выбранное приложение перед apply и перепланирует изменения при обнаруженном конфликте; не обещает блокировать произвольного стороннего writer одной atomic rename. File metadata/permissions не ослабляем.

Native CLI helpers рассматриваются как альтернативный adapter только если подтверждён весь preservation/backup/conflict contract; наличие `codex mcp add` или `claude mcp add` само по себе этого не доказывает. Claude Desktop `.mcpb` — возможный будущий способ дистрибуции, не часть этой поставки.

Каждый `mcp` процесс по-прежнему получает новый `client_connection_id` и начинает без selected workbook. Новое optional metadata для client label/connection health не меняет workbook commands, schemas их arguments или confirmation binding. Без metadata legacy registration остаётся допустимой. Wizard probe маркируется `setup-probe`, никогда `codex`/Claude; label informational, не security boundary.

### 7. Bootstrap с отдельным Add-in credential

Согласованное оформление от 2026-11-02: generic и managed manifests, заголовок
и title панели используют «Excel MCP»; локальные PNG 32/64 получены только
масштабированием выбранного `native/macos/assets/ExcelMCP.png`. IconUrl и
HighResolutionIconUrl указывают на assets того же exact HTTPS origin, без
приглашений/query/fragment. Панель использует тот же значок; early fragment
isolation остаётся перед загрузкой icon/CDN. Add-in ID, filename, origin,
storage keys и credentials не переименовываются. Декодер распознаёт только
точные два канонических формата: прежний «Excel Live MCP» без иконок и новый;
private stamp/native identity guards сохраняются. Status/no-op не переписывает
старый манифест; обычное явное обновление с приглашением публикует новый формат
с прежним ID. Неизвестные, смешанные и изменённые XML и чужие icon URLs не принимаются.

Owner bearer из существующего `pairing.json` не передаём Add-in. Новая registry содержит digests invitation/Add-in credentials, install id, state, expiry, consumed identity и revocation; raw secrets не записываются в diagnostics. Префиксы credential типов отличны от legacy `pair-v1.`. Add-in transport validator принимает scoped Add-in credential и legacy owner credential для совместимости; MCP control/admin validator принимает только owner credential. Signing keyring не меняется.

Protected owner endpoints создают/отзывают invitations и читают redacted setup status; браузерный bootstrap endpoint допускает только `POST` JSON до 4 KiB с exact production Origin, в том числе отвергает отсутствующий Origin. Global dev allowlist не разрешает bootstrap. Origin — CSRF/cross-site ограничение, не доказательство запуска внутри Excel; possession invitation остаётся основанием enrollment. Loopback не является authentication. Конечный rate/concurrency limit и no-store response headers обязательны.

Отдельно согласованное исправление 2026-11-02: bootstrap enrollment/status fetch
использует `mode: cors` вместе с `referrerPolicy: no-referrer`. В настоящем Excel
WebKit прежнее сочетание `same-origin`/`no-referrer` отправляет `Origin: null`,
который правильно отклоняется сервером до проверки приглашения. Адрес запросов
по-прежнему берётся из проверенного numeric HTTPS origin текущей страницы;
Origin выставляет браузер, а не JavaScript. Сохраняются omit/no-store,
запрет redirects, ограниченные body/response/timeout и все exact-origin/authority
checks. CORS mode не добавляет разрешённых сервером источников или dev exceptions.

Передача приглашения: персонализированный `SourceLocation` вида `https://127.0.0.1:<port>/taskpane.html#bootstrap=<invite>`. Manifest создаётся owner-only отдельным именем, со стабильным installation-owned Add-in ID; другие WEF manifests не меняются. Встроенный generic manifest/production assets invitation не содержат. Fragment предотвращает передачу invitation обычным HTTP asset request/referrer, но не защищает от локального user process или чтения Office cache; TTL и one-identity redemption ограничивают риск. Taskpane забирает и удаляет fragment из своей history перед прочей инициализацией и любыми network calls; не подключает стороннюю телеметрию. Office.js CDN остаётся доверенной зависимостью; fragment-credential не даёт защиты от кода, уже исполняющегося в taskpane origin.

**Feasibility gate до полноценного wizard:** отдельный diagnostic probe с несекретным маркером проверяет сохранение fragment, корректное удаление из URL, reload после обновления манифеста и shared origin storage между двумя disposable workbooks. Generic браузер или unit test не заменяет Excel. Если gate не пройден, bootstrap tasks не исполняются по ложному предположению: документируем evidence и согласуем другой no-copy канал. Этот риск не переносится в «открытый вопрос» после реализации.

Enrollment без проблемы потерянного ответа:

1. Taskpane, получившая invitation, сначала создаёт 256-bit Add-in credential через Web Crypto и сохраняет его как pending в origin/profile storage с read-back verification. На healthy stored credential сначала проверяет reconnect, не пытается consume устаревшее приглашение.
2. Отправляет `POST` с invitation и выбранным pending credential по verified HTTPS. Само имя Add-in credential не возвращает его raw value в exceptions/toJSON.
3. Relay под lock атомарно и durably связывает digest invitation с digest единственной credential identity, затем сообщает только success, не owner secret и не новый raw credential. Другая identity не может redeem. До flush success запрещён.
4. Если response потерян, taskpane проверяет pending credential на отдельном exact-origin authenticated status endpoint. Тот возвращает только valid/revoked state, без credential. Если commit не произошёл, можно повторить redeem той же identity в срок invitation; уже consumed invitation не создаёт новую credential. Replay после commit не нужен для восстановления.
5. Успешный credential становится active и transport регистрирует отдельную workbook session. Raw invitation забывается. Сохранённый manifest может содержать уже consumed fragment, но не usable permanent key; нормальный запуск предпочитает saved credential.

Текст «обмен ключами» не требует server-generated key: credential создаётся taskpane и одобряется possession invitation, что избавляет server от выдачи raw постоянных ключей и позволяет хранить лишь digest. Не используем unauthenticated `/pairing/secret`, broad-origin cookies или user passwords.

При заблокированном storage не считаем установку persistent-complete; показываем repair action. Для legacy manual users форма/`pairing show` сохраняются в advanced workflow. При clean managed setup ручная форма не является fallback незавершённого bootstrap.

Revocation отслеживается на каждом transport request и для уже открытого SSE stream, а registry связывает enrolled credential identity с зависимыми sessions. Отзыв закрывает active streams, помечает books disconnected и сохраняет operation outcome journal. Добавить validator без закрытия ранее authenticated streams недостаточно. Forget в taskpane очищает свой профиль, owner revoke в мастере отзывает durable authority; actions различаются.

### 8. Диагностика и no-copy repair

Переиспользуем проверки doctor как structured diagnostics без workbook contents. Master states: `not-configured`, `configured`, `waiting-for-restart`, `waiting-for-workbook`, `verified`, `repair-required`, `failed`, с timestamp/source evidence для каждого component. Не маркируем все selected clients connected по одному `/v1/clients` или собственной test initialization.

Wizard запускает bounded stdio handshake/tools-list без mutation, показывает `команда MCP проверена`; только наблюдаемые authenticated labeled client connections дают отдельное `подключение наблюдалось`. Не объявляем label криптографическим доказательством конкретного AI app. Если taskpane не загрузилась, native UI объясняет trust/manifest checks; отсутствие sessions не является доказательством единственной причины.

`Повторить подключение` требует owner setup action, создаёт новую invitation, заменяет только owned manifest и показывает reload/restart шаг. Первое приглашение выдаётся ближе к окончанию automatic configuration, после выбора клиентов и trust/service steps; TTL отсчитывается от выдачи, не продлевается диагностическими polls. Если пользователь задержался с перезапуском Excel более 15 минут, мастер явно предлагает fresh invitation и требуемый reload, не раздаёт бессрочное приглашение. Новое invitation не меняет CA, MCP owner credential или recovery keys. Прежний active credential отзывается только отдельным осознанным revoke action; повторное сопряжение не отключает другие здоровые taskpanes молча.

**Подключение по коду (2026-12-27).** Приглашение живёт 15 минут, и Excel читает его только при запуске, поэтому любое истечение требовало починки и перезапуска. Теперь панель без годного приглашения сама просит службу подключить её ключ и показывает случайный код из четырёх цифр. Служба держит одну такую просьбу в памяти (отпечаток ключа, код, время последнего опроса) и забывает её через 90 секунд молчания. Мастер видит просьбу в отчёте и по нажатию «Подключить» отправляет от имени владельца точную пару «отпечаток и код»; `setup connect` ничего не меняет в файлах. Служба записывает одобрение как обычную пару «приглашение выдано, приглашение использовано», поэтому формат хранения и проверки прежние. Вторая просьба с другим ключом получает `busy`: иначе код на экране мог бы смениться на чужой. Код защищает от путаницы и от чужой просьбы, которую владелец увидит как несовпадение; прав он сам не даёт. Приглашение остаётся для первой установки, а также как запасной путь для службы прежней версии. Предел истории (16 ключей, 32 приглашения) не изменён и расходуется каждым одобрением.

### 9. Repair/uninstall и ограничения пакета

Удаление закрывает bootstrap, отзывает owned Add-in keys, отключает/останавливает own LaunchAgent и удаляет own unchanged manifest/client entries. Пользователь подтверждает removal exact CA fingerprint/trust record. Если запись изменилась или не принадлежит установке, не удаляем и включаем manual-review item. Private backups имеют digest/target metadata и ограниченное количество; содержимое чужих configs не попадает в отчёт.

Recovery/signing state остаётся по умолчанию, как и минимальная необходимая auth/installation metadata для безопасного compatible recovery. Явное полное удаление с отдельным предупреждением о потере restore подписей — отдельная подтверждаемая опция, без удаления snapshot sheets из workbook. Если путь occupied unknown data, не рекурсивно удаляем directory. Cache Office не чистим автоматически; устаревшую tile описываем как host cache limitation, не «доказываем удаление» её исчезновением.

Packaging создаёт arm64 и amd64 Mac app artifacts, Info.plist, version/checksum report, включённый Go binary с production assets без integration flags. Go cross-build остаётся CGO-free; Swift UI собирается отдельным macOS packaging step. Local unsigned/ad-hoc developer artifact явно помечен; production pipeline требует supplied Developer ID signing identity, notarization credentials и stapling evidence. Их отсутствие не обходится отключением Gatekeeper и не блокирует обычные unit/build tasks, но блокирует public artifact acceptance. Этот change не разрешает выкладывать приложение или использовать чужой Apple account.

### 10. Отказ, отмена и данные в книге (2026-12-27)

Отказ в системном окне macOS оставлял открытое trust intent и навсегда закрывал продолжение. Теперь после неуспешной публикации делается одно свежее наблюдение: если оно точно равно записанному `Before`, intent закрывается как `EffectNotApplied`, и продолжение создаёт новую попытку с новым согласием. Любое отличие, ошибка наблюдения или обрыв процесса по-прежнему оставляют запись для ручного разбора; ownership receipt не создаётся.

Прежние значения для отмены лежат в книге на VeryHidden листе и уходят вместе с файлом. Панель предупреждает об этом и удаляет лист только по отдельному подтверждению. Панель не видит ответ пользователя на запрос подтверждения в чате помощника и прямо об этом говорит: проверяемое согласие в самой панели — отдельная будущая работа.

Фоновая проверка (раз в 10 секунд, в первую минуту после запуска и при коротком обрыве раз в 2 секунды) не меняет кнопки и фокус; нажатие во время неё запоминается и выполняется после её завершения.

## Risks / Trade-offs

- [Excel strips/caches fragment или не разделяет credential storage между книгами] → feasibility gate до bootstrap/GUI зависимости; при провале согласовать другой no-copy механизм, не ослаблять spec.
- [Наличие CA в Keychain не даёт нужного SSL trust или name constraints не соблюдаются] → live WebView gate и negative hostname/purpose trust probes; отказ от broad trust fallback.
- [Private CA key compromise] → owner-only state, уникальный installation anchor, ограниченные срок/назначение/IP, exact revoke; не обещать защиту от same-user compromise.
- [Параллельный внешний writer client config] → закрыть затронутый client для apply, hashes/identities/private backup, conflict reporting; advisory lock не является универсальным lock всех приложений.
- [Тесты на Mac разработчика маскируют prerequisite/trust] → отдельный clean user/VM smoke без preexisting cert/state; реальные версии всех клиентов/Excel в evidence.
- [Sign/notarization credentials и Intel test host отсутствуют] → явно непроверенные release checks, runnable packaging commands и documented gates без фиктивной отметки успеха.
- [Repair перезапускает relay во время записи] → graceful owned-service actions и сохранение durable unknown outcomes; certificate renewal через live reload без restart.
- [Подмена install journal или managed target] → строгие private permissions, symlink/type/owner checks, id/fingerprint/hash verification; corruption fail closed, не regen signing keys.

## Migration Plan

1. Реализовать безопасные diagnostic probes и пройти два ранних Mac gates: manifest/storage и narrow trust. Для живой проверки нужны точные disposable books/paths и отдельное согласие на реальные trust/config mutations; прежнее согласие на конкретный `.cache/mac-live-11-6` certificate не расширяется на новый anchor.
2. Реализовать setup model/runtime config/journal, scoped bootstrap/auth и pure client adapters с unit/race/contract tests. Старые CLI/manual pairing scenarios остаются обязательными.
3. Подключить platform service/trust/WEF effects и native wizard к готовому engine, сохраняя отдельные consent/restart/waiting steps.
4. Проверить first install, abort/retry, leaf renewal, two books/three clients, subsequent login, re-pair, repair и uninstall на изолированном user profile. Записать версии, identities без secrets, status evidence и cleanup.
5. Обновить setup/repair guide и build/report. Local test artifact допускается до credentials; public distribution остаётся gated на signing/notarization, права и прежние MVP acceptance checks.

Откат реализации не меняет legacy owner state/keyring. Uninstall нового мастера снимает только его owned external effects; старый binary остаётся совместимым с прежними manual states. Новый Add-in-only credential не считается legacy owner secret: для перехода обратно на старый binary нужна явная manual pairing процедура, без генерации нового recovery keyring. Пока незавершённые workbook operations есть, downgrade/service removal откладывается либо оставляет явный unknown/recovery status, но не выполняет replay.
