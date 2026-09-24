# `excel-live-mcp serve`

`serve` — долгоживущий Go-процесс, который владеет workbook sessions и durable state, слушает HTTPS relay и раздаёт собранные Add-in assets. Один state directory одновременно может принадлежать только одному процессу; advisory lock действует независимо от выбранного порта.

Production executable содержит собранные Add-in assets внутри binary. Для запуска из исходников сначала соберите Vite-приложение и явно передайте development override:

```sh
npm --prefix addin run build
go run ./cmd/excel-live-mcp init --state-dir /absolute/path/to/private-state
go run ./cmd/excel-live-mcp serve \
  --assets-dir addin/dist \
  --state-dir /absolute/path/to/private-state \
  --tls-cert /absolute/path/to/localhost.crt \
  --tls-key /absolute/path/to/localhost.key
```

`npm run build` всегда сначала пересобирает `addin/dist`, проверяет production embedding и затем создаёт executable с build tag `production`. Такой executable не зависит от текущего каталога и не требует `addin/dist` во время запуска. Обычный `go build`/`go run` намеренно не содержит сгенерированные assets: для отдельного Vite development mode используйте `--assets-dir addin/dist`.

Перед первым `serve` команда `init` обязана создать signing keyring в том же state directory; `serve` не создаёт отсутствующий keyring автоматически. По умолчанию relay слушает `127.0.0.1:3000`, production origin равен `https://localhost:3000`, а state хранится в `excel-live-mcp` внутри пользовательского config directory ОС. На Mac, где `localhost` разрешается сначала в `::1`, используйте согласованный IPv4 manifest/origin/relay workaround из [главного README](../README.md). Другие основные параметры:

- `--listen <numeric-ip:port>` — адрес HTTPS listener; внешний bind требует отдельного `--unsafe-external-bind`;
- `--state-dir <path>` — owner-only state directory;
- `--assets-dir <path>` — development override: каталог Vite build с обязательным `taskpane.html`; symbolic links отклоняются;
- `--origin <https-origin>` и повторяемый `--dev-origin <origin>` — точный browser allowlist.
- `--cursor-ttl <duration>` — срок жизни неиспользованного cursor (по умолчанию `5m`); cursor потребляется атомарно и не может вернуть одну страницу дважды;
- `--range-max-cells <count>` — максимальное число ячеек, загружаемых для одной страницы (по умолчанию `10000`);
- `--range-max-bytes <bytes>` — лимит полного UTF-8 result envelope (по умолчанию `1048576`, минимум `2048`, чтобы всегда помещалась явная ошибка `CELL_TOO_LARGE`).

Certificate и private key только читаются с диска. Команда не создаёт их, не меняет trust store и не выполняет sideload. Pairing credential берётся из `EXCEL_LIVE_MCP_PAIRING_SECRET` или атомарно создаётся в state directory. В stderr выводятся только адрес и источник credential (`configured`, `generated`, `persisted`), но не secret. После старта отдельная команда `excel-live-mcp pairing show --state-dir <тот же путь>` показывает активный secret в stdout для ручного ввода в Add-in. Она не создаёт новый secret и не должна запускаться с перенаправлением вывода в общие логи.

Завершение по `SIGINT` закрывает listener, ожидает активные HTTP handlers в ограниченный срок, останавливает maintenance и только затем освобождает state lock. Periodic maintenance очищает истёкшие session requests, memory-only cursor states и ограниченный result cache; durable operation/recovery records не удаляются.
