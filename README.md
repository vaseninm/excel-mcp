# Excel Live MCP

Локальный мост между MCP-клиентом и **открытой** книгой Excel. Go-процесс `serve` держит HTTPS relay, Office.js Add-in работает внутри Excel, отдельный `mcp` subprocess обслуживает stdio-клиент. Первая проверяемая платформа — Excel for Mac; сборки также создаются для Windows, но работа на Windows-host пока не подтверждена.

Проект **ещё не готов к публичному релизу**: остаются Mac integration/acceptance checks, Windows smoke test и оформление прав на заимствованный код. Точный прогресс — в [OpenSpec tasks](openspec/changes/build-excel-live-mcp-mvp/tasks.md).

## Установка и сборка

Нужны Go 1.26, Node.js 22.12+ или 24+ и npm. Из корня репозитория:

```sh
npm run setup
npm run check
npm run build
```

Готовый бинарник: `.build/bin/excel-live-mcp` (`.exe` на Windows). `npm run build` сначала собирает Add-in, затем встраивает production assets в Go-бинарник; при запуске `addin/dist` не нужен. `npm run crossbuild` создаёт `darwin/arm64`, `darwin/amd64`, `windows/amd64` и [manifest с контрольными суммами](docs/release-build.md). Это локальные артефакты, не опубликованный релиз. `npm run check` выполняет lint, typecheck, тесты и сборку; живой Excel в этот набор не входит. `npm run clean` удаляет только воспроизводимые build outputs.

## Первый запуск на Mac

1. Подготовьте HTTPS-сертификат и private key для `localhost` с подходящим SAN. Сертификат должен быть доверен **macOS/Excel** и MCP-клиенту. Программа не выпускает сертификат и не меняет trust store. Если используете свою CA, её PEM-файл передайте в `--tls-ca` для `mcp`/`doctor`; одного этого флага недостаточно для доверия Excel. Не добавляйте private key в Git.
2. Перед первым запуском создайте signing keyring, убедитесь, что порт `3000` свободен, и запустите relay (пути замените абсолютными):

   ```sh
   ./.build/bin/excel-live-mcp init --state-dir /absolute/path/to/private-state
   ./.build/bin/excel-live-mcp serve \
     --tls-cert /absolute/path/to/localhost.crt \
     --tls-key /absolute/path/to/localhost.key \
     --state-dir /absolute/path/to/private-state
   ```

   Default listener — `127.0.0.1:3000`, а origin манифеста — `https://localhost:3000`. На проверенном Mac `localhost` сначала разрешался в `::1`, где relay не слушает. Если возникла эта проблема, сделайте **временную копию** манифеста для sideload, замените в ней оба `https://localhost:3000` на `https://127.0.0.1:3000`, запустите `serve` с `--origin https://127.0.0.1:3000`, а `mcp`/`doctor` — с `--relay https://127.0.0.1:3000` и `doctor --manifest <временная копия>`. Сертификат должен иметь IP SAN `127.0.0.1`. Не меняйте только один из адресов: origin и manifest должны совпадать. Если меняете port, аналогично согласуйте все адреса. State directory должен оставаться доступен только владельцу.
3. Во втором терминале **явно** выведите pairing secret:

   ```sh
   ./.build/bin/excel-live-mcp pairing show --state-dir /absolute/path/to/private-state
   ```

   Введите его в форму Add-in. Команда ничего не генерирует и показывает secret только в stdout по прямому запросу; не вставляйте его в скриншоты, общие логи или настройки репозитория. Если `serve` запущен с `EXCEL_LIVE_MCP_PAIRING_SECRET`, тот же environment должен быть доступен командам `pairing show` и `mcp`.
4. Загрузите [манифест](addin/manifest.xml) в Excel for Mac. По [инструкции Microsoft](https://learn.microsoft.com/en-us/office/dev/add-ins/testing/sideload-an-office-add-in-on-mac) для ручного sideload скопируйте его в `/Users/<username>/Library/Containers/com.microsoft.Excel/Data/Documents/wef`, перезапустите Excel и откройте через Home → Add-ins. Откройте нужную книгу и дождитесь подключения панели. Для нескольких книг панель должна быть открыта в каждой книге отдельно.
5. Запустите диагностику после подключения книги:

   ```sh
   ./.build/bin/excel-live-mcp doctor \
     --state-dir /absolute/path/to/private-state \
     --manifest /absolute/path/to/addin/manifest.xml \
     --tls-ca /absolute/path/to/localhost-ca.pem
   ```

   Уберите `--tls-ca`, если сертификат уже доверен системными roots. Ноль подключённых книг — ошибка готовности, даже когда `/health` отвечает. Подробности: [serve](docs/serve.md), [doctor](docs/doctor.md), [HTTPS boundary](docs/relay-https.md).

## Подключение MCP-клиента и Codex

Команда `mcp` использует stdio и подключается к **уже запущенному** `serve`; второй relay она не запускает. Пример для Codex CLI (используйте абсолютный путь к бинарнику):

```sh
codex mcp add excel-live-mcp -- /absolute/path/to/excel-live-mcp mcp \
  --relay https://localhost:3000 \
  --state-dir /absolute/path/to/private-state \
  --tls-ca /absolute/path/to/localhost-ca.pem
codex mcp list
```

Если системный trust уже настроен, опустите `--tls-ca`. При необходимости можно задать тот же сервер вручную в конфигурации Codex как `command` и `args`; синтаксис регистрации описан в [официальной документации Codex MCP](https://learn.chatgpt.com/docs/extend/mcp?surface=cli). `mcp` берёт pairing state из того же `--state-dir`; secret не передаётся аргументом командной строки. Другие MCP-клиенты должны запускать тот же executable в stdio-режиме. См. [mcp guide](docs/mcp.md).

Сначала вызовите `list_workbooks`, затем `switch_workbook` с точным `session`. Имя книги — только отображаемые метаданные; при двух открытых книгах не выбирайте target по имени. Выбор локален для каждого MCP-соединения, новый subprocess начинает без выбора. Перед изменением проверяйте live context и нужные диапазоны; для мутации задавайте уникальный `operation_id`. При неизвестном исходе смотрите `get_operation_status`, **не повторяйте запись с новым id**. Восстановление поддержано не для всех действий; сверяйте `restore_supported` и [recovery guide](docs/operation-recovery.md).

Сейчас CLI публикует 12 инструментов: `list_workbooks`, `switch_workbook`, `get_operation_status`, `get_workbook_context`, `get_selection`, `get_range`, `find`, `inspect_formula`, `set_range`, `delete_rows`, `set_data_validation`, `restore_operation`. Обработчики `modify_sheet`, `modify_structure`, `modify_object`, `recalculate` есть в Add-in, но **не опубликованы в CLI**. Экспериментальные `copy_range` и `execute_officejs` закрыты до специальных Mac-проверок. Наличие схемы инструмента не означает его публикацию. Примеры вызова приведены в [руководстве MCP](docs/mcp.md). Контракт описан в [docs/protocol.md](docs/protocol.md).

## Если не подключается

| Симптом | Что проверить |
| --- | --- |
| `serve` не открыл порт | Порт `3000` уже занят, указан неверный key/certificate или state directory занят другим `serve`. Не завершайте чужой процесс вслепую. |
| Excel показывает ошибку HTTPS/пустую панель | Сертификат доверен именно Excel/macOS, SAN включает используемый hostname/IP, manifest origin и `serve --origin` совпадают, taskpane URL открывается. Проверьте известный конфликт IPv6 `localhost`/IPv4 listener выше. |
| `pairing show` сообщает `pairing state missing` | Сначала запустите `serve` с тем же `--state-dir`; если secret задан environment, передайте его и этой команде. |
| Панель не подключает книгу | Проверьте введённый secret, запущенный `serve`, доступность HTTPS, статус панели и отдельное открытие Add-in в нужной книге. |
| `doctor` проходит TLS/health, но не sessions | Откройте книгу и Add-in, дождитесь регистрации; `/health` не доказывает готовность Excel. |
| MCP сообщает `WORKBOOK_NOT_CONNECTED` | Вызовите `list_workbooks`/`switch_workbook`; проверьте, что `mcp` и `serve` используют одинаковые state directory и relay origin. |
| Mutation вернула `unknown` | Сверьте `get_operation_status` и живую книгу; автоматический повтор небезопасен. |

## Разработка, безопасность и права

Add-in browser-only preview: `npm --prefix addin run dev`. Он не заменяет trusted HTTPS sideload. Mac integration suite запускается отдельно по [инструкции тестов](tests/e2e/README.md). Дополнительные материалы: [session continuity](docs/session-continuity.md), [performance](docs/performance.md), [контекст проектов пользователей](docs/workbook-project-context.md).

Происхождение адаптированных частей и границы разрешения автора зафиксированы в [NOTICE](NOTICE) и [provenance](docs/provenance.md). Пользователь сообщил о согласии автора `open-excel` на копирование; письменные условия публичного распространения не приложены, собственная лицензия проекта не выбрана. До публичной поставки эти вопросы необходимо закрыть.
