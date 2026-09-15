# End-to-end performance harness

Команда `excel-live-mcp perf` измеряет полный рабочий путь чтения:

```text
performance client → MCP stdio subprocess → HTTPS relay → paired Add-in → Excel.run
```

Это opt-in integration harness, а не Go benchmark и не часть обычного `go test`.
Инициализация MCP-процесса и выбор книги выполняются до замеров. Один прогретый
процесс последовательно чередует `get_range` и `get_selection`, чтобы не измерять
стоимость перезапуска и уменьшить влияние долгого дрейфа окружения.

## Подготовка

1. Соберите production binary командой `npm run build`.
2. Запустите `serve` с тем же state directory и сертификатом, которые используются
   для Add-in.
3. Откройте книгу в Excel, загрузите Add-in и дождитесь состояния «Книга подключена».
4. Получите точный `session` через `list_workbooks`. При нескольких книгах harness
   никогда не выбирает цель по имени или времени подключения.
5. Выберите небольшой заполненный диапазон, который помещается в одну страницу.
   Текущее выделение также должно оставаться небольшим на время запуска.

Пример:

```sh
./.build/bin/excel-live-mcp perf \
  --relay https://127.0.0.1:3000 \
  --state-dir /absolute/path/to/state \
  --tls-ca /absolute/path/to/localhost-ca.pem \
  --session session-id-from-list-workbooks \
  --sheet Data \
  --range A1:B2 > performance-report.json
```

`--tls-ca` не нужен, если сертификат relay уже доверен системой. Если `serve`
использует `EXCEL_LIVE_MCP_PAIRING_SECRET`, переменная должна присутствовать и у
`perf`: дочерний `mcp` наследует окружение. Credential и значения ячеек в отчёт не
попадают.

## Измерения и результат

По умолчанию выполняются три непротоколируемых прогревочных вызова и 15 замеров
каждого инструмента. Настройки можно изменить через `--warmup`, `--samples` и
`--call-timeout`. JSON-отчёт содержит каждый sample, median, nearest-rank p95,
maximum и результат сравнения с целями:

- `get_range`: p95 меньше 1000 мс;
- `get_selection`: p95 меньше 500 мс.

Превышение latency-цели по умолчанию остаётся наблюдаемым результатом с exit code
0: это не превращает различия машин и состояние Excel в flaky CI. Флаг
`--enforce-targets` включает exit code 1 при непройденной цели. Независимо от
флага transport/tool error, неверная форма результата либо неожиданная pagination
малого диапазона всегда завершают harness с exit code 1 и
`functional_pass: false`.

Harness не запускает Excel, не выполняет sideload, не создаёт сертификаты и не
меняет trust store. Отчёт конкретного запуска является evidence только для
указанной локальной среды; наличие harness само по себе не доказывает достижение
latency-целей.
