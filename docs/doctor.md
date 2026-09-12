# `excel-live-mcp doctor`

`doctor` проверяет готовность локального bridge, не выполняя Excel-команд и не меняя workbook/state. За один запуск он сообщает все независимые результаты:

1. origin `SourceLocation` в Office Add-in manifest совпадает с настроенным relay origin;
2. pairing credential задан через environment или доступен в owner-only state;
3. TLS certificate доверен и подходит hostname relay;
4. `/health` отвечает корректным JSON;
5. authenticated session listing содержит хотя бы одну подключённую workbook.

```sh
excel-live-mcp doctor \
  --relay https://localhost:3000 \
  --tls-ca /absolute/path/to/development-ca.pem \
  --manifest /absolute/path/to/manifest.xml
```

`--state-dir` должен совпадать с `serve`; `--tls-ca` не нужен для certificate, уже доверенного системными roots. Проверки используют прямое loopback-соединение без environment proxy. Успешные строки начинаются с `PASS`, неуспешные — с `FAIL`; итоговый exit code равен `0` только при полной готовности.

Ноль workbook sessions считается failure: relay работает, но Add-in пока не может принять команду. Doctor выводит количество соединений, а не workbook contents, pairing secret или signing keys. Он не создаёт отсутствующий pairing state, не устанавливает certificate и не меняет trust store.
