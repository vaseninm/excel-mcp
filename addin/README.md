# Надстройка: каркас и pairing

Здесь панель с формой pairing, транспорт к локальному relay, регистрация сессии
книги и dispatcher команд. Dispatcher отвечает на два безопасных чтения:
`get_workbook_context` и `get_selection`. Он читает текущее состояние Excel при
каждом вызове; кэш выделения не используется. Formula-safe `set_range` handler
подготовлен отдельно для unit tests, но намеренно не подключён к production
dispatcher до появления snapshot/recovery в задачах 6.7–6.8, поэтому MCP пока не
может менять книгу. Ничего из этого ещё не проверено в живом Excel.

## Транспорт

Панель открывает SSE-поток `GET /v1/events` с bearer-заголовком. Браузерный
`EventSource` не умеет задавать заголовки, поэтому поток читается через `fetch` и
разбирается собственным парсером.

Правила доставки:

- терминальный результат удерживается в памяти, пока relay не подтвердит его
  durable-приёмом (`204` на `POST /v1/results`); при переподключении он
  отправляется повторно;
- команда, для которой результат уже получен, никогда не исполняется второй раз —
  повторная доставка только перепривязывает `delivery_id` к сохранённому
  результату, остальная корреляция остаётся точной;
- при переподключении Add-in предъявляет memory-only resume credential и получает
  ровно ту же session. Отклонённый credential создаёт новую session, а результаты,
  привязанные к потерянной, отбрасываются намеренно: доставить их некуда.

Dispatcher проверяет конверт по общей схеме до любого вызова Office.js, ищет
обработчик в явной таблице и всегда возвращает сериализуемый result envelope с
нормализованным кодом ошибки. Mutation одной книги не чередуются. Брошенная
ошибка не считается доказательством, что книга не изменилась: без явного
подтверждения обработчика исход помечается `unknown` и `retry_safe: false`.

## Pairing secret

Панель принимает credential формата `pair-v1.` плюс 43 символа base64url — тот же
формат, который генерирует Go host. Secret проверяется до сохранения, хранится в
`localStorage` под ключом `excel-live-mcp:pairing-secret:v1` и применяется только
как заголовок `Authorization` будущих запросов к локальному relay.

Он намеренно **не** хранится в `Office.context.document.settings`: эти настройки
записываются внутрь файла книги и разошлись бы с каждой её копией. Secret не
входит в bundle; отдельный тест проверяет, что ни исходники, ни production build
не содержат строку такого формата. Введённое значение удаляется из поля ввода
сразу после обработки и не выводится обратно при ошибке.

Если WebView запрещает storage, pairing продолжает работать, но только до
закрытия панели; состояние об этом сообщается явно.

Из корня репозитория:

```sh
npm --prefix addin ci
npm --prefix addin test
npm --prefix addin run typecheck
npm --prefix addin run lint
npm --prefix addin run format
npm --prefix addin run build
npm --prefix addin run dev
```

Для локального просмотра страницы откройте
<http://127.0.0.1:5173/taskpane.html>. Development и preview слушают только
loopback. Это **browser-only HTTP preview**, не sideload-сервер Excel. Команды не
создают сертификаты и не изменяют системное доверие. Не меняйте manifest на HTTP
ради подключения Excel.

Manifest резервирует `https://localhost:3000/taskpane.html` для будущего Go HTTPS
host. Этот endpoint пока не реализован. Перед sideload потребуются отдельно
согласованные certificate/trust setup и HTTPS host. Build создаёт
`dist/taskpane.html` и связанные статические assets; встраивание в Go относится к
следующему блоку. В manifest нет ribbon-команд и ссылок на отсутствующие иконки.

Smoke tests проверяют проектный UUID, Workbook host, HTTPS entry, честное
состояние панели, loopback-настройки и реальную production-сборку в памяти. Это не
полная Office manifest schema validation и не Excel integration test.

Каркас адаптирует `package.json`, `vite.config.ts` и базовый `manifest.xml` из
`BuWH/open-excel` ревизии `5bd3d3e4d3fd62bd997992b2e0a4003ecfb595eb`.
Chat/LLM/provider runtime, прокси, donor branding/assets, ribbon overrides и
автоматическая установка сертификатов не перенесены. `tsconfig.json` и
`biome.json` также адаптируют настройки этих инструментов из донора, без React.
Панель и smoke tests написаны для этого проекта. Происхождение и границы
разрешения указаны в [NOTICE](../NOTICE).
