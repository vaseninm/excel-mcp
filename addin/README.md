# Надстройка: каркас

Здесь пока только статическая панель «Не подключено», TypeScript/Office.js types,
manifest и Vite build. Нет pairing, relay, регистрации сессии, чтения или записи
книги. Загрузка Office.js с официального Microsoft CDN не означает подключения к
Excel или локальному серверу. Функции надстройки не проверены в живом Excel.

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
