# Надстройка: каркас и pairing

Здесь панель с формой pairing, TypeScript/Office.js types, manifest и Vite build.
Нет relay-соединения, регистрации сессии, чтения или записи книги: принятый secret
пока никуда не отправляется. Загрузка Office.js с официального Microsoft CDN не
означает подключения к Excel или локальному серверу. Функции надстройки не
проверены в живом Excel.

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
