# Office.js Add-in

Панель подключает каждую открытую книгу к локальному HTTPS relay после ручного ввода pairing secret. Получите secret явной командой `excel-live-mcp pairing show --state-dir <state>`, запущенной после `serve`; сам `serve` его не печатает. Панель хранит secret в localStorage данного Excel WebView, а при недоступном storage — только до закрытия панели. Secret не включён в bundle и не записывается в workbook document settings.

Production taskpane регистрирует live workbook session, держит authenticated SSE/reconnect/ACK/result loop и выполняет отдельные обработчики чтения, `set_range`/`restore_operation`, операций с листами/структурой/объектами и пересчёта. Публикация MCP-инструментов — отдельная граница в Go CLI: текущий список см. в [mcp guide](../docs/mcp.md). `copy_range` и ограниченный `execute_officejs` находятся за integration-only build flags и не входят в обычную production-сборку до live Mac gate.

Mutation result удерживается до durable ACK relay. Повторная delivery не повторяет уже исполненную команду; при неизвестном исходе нужно смотреть status и книгу, а не отправлять новую mutation. Для `set_range` предусмотрены snapshot/restore в границах [recovery guide](../docs/operation-recovery.md). Другие операции не следует считать отменяемыми без явного `restore_supported: true`.

Из корня репозитория:

```sh
npm --prefix addin ci
npm --prefix addin test
npm --prefix addin run typecheck
npm --prefix addin run lint
npm --prefix addin run build
```

`npm --prefix addin run dev` даёт browser-only HTTP preview на loopback; это **не** sideload-сервер Excel. Для Excel нужен trusted HTTPS host `serve`, а manifest указывает `https://localhost:3000/taskpane.html`. Порядок сертификата, pairing и sideload описан в [главном README](../README.md). Manifest не содержит ribbon-команд и отсутствующих иконок. Сборка создаёт `dist/taskpane.html` и связанные assets, которые затем встраиваются в Go production binary.

Каркас build/manifest адаптирован из `BuWH/open-excel` на закреплённой ревизии, без donor chat/provider runtime. Источники и границы разрешения — в [NOTICE](../NOTICE) и [provenance](../docs/provenance.md).
