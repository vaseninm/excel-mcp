# MVP release readiness — 2026-09-24

Этот отчёт фиксирует проверенное состояние, а не объявляет релиз. Исходный план — [OpenSpec tasks](../openspec/changes/build-excel-live-mcp-mvp/tasks.md); список должен оставаться источником статуса отдельных gate. Публичную поставку пока не публиковать.

## Подтверждено

- `npm run check` прошёл 2026-09-24: Go unit/contract suite, 464 Add-in tests, lint, typecheck и production build. Race-тесты `internal/auth` и `internal/cli` после `pairing show` прошли. Strict OpenSpec validation прошёл.
- `npm run crossbuild` создал self-contained `darwin/arm64`, `darwin/amd64` и `windows/amd64` binaries со встроенными assets. После добавления `pairing show` повторный build дважды дал одинаковый SHA-256 release manifest `e00453dde26d137127fe941a31bbb0b6a07cb74333dede381b006ffa4221b92a`. При следующих изменениях кода или Add-in assets хэши нужно пересчитать. См. [release-build.md](release-build.md).
- Текущий Mac arm64 binary запустился. Изолированный временный `serve` на `127.0.0.1:33017` после `init` поднялся без Excel; `doctor` дал `PASS` для manifest origin, pairing, TLS и health и ожидаемый `FAIL workbook sessions: no Excel workbook is connected`. Временные key/certificate/state и relay удалены после теста. Это **не** полный green `doctor` и не Mac integration evidence.
- Ранний G1 в Excel for Mac был подтверждён 2026-09-14 на Excel `16.112.4` и записан в [implementation questions](../openspec/changes/build-excel-live-mcp-mvp/implementation-questions.md). Отдельный живой copy-range probe записан там же с Office.js/host `16.0.20431.15130`. Эти результаты не доказывают последующие object/restricted-script/полный acceptance suite.

## Непройденные gate и ограничения

- Mac integration suite для формул/структуры, удаления, расширенного rollback, объектов и restricted Office.js нужно выполнить на **новой одноразовой книге** по [tests/e2e/README.md](../tests/e2e/README.md), записав фактические версии и capability matrix. Пока соответствующие OpenSpec пункты открыты.
- Все 20 acceptance steps ТЗ через настоящий MCP-клиент, две одновременно открытые книги и визуальный Excel ещё не подтверждены. [Пошаговый runbook](acceptance-runbook.md) отдельно помечает шаги 13, 17 и 18, которые сейчас блокируются непубличными инструментами; ручной test wiring не считается прохождением.
- Полный `doctor` с подключённой книгой не подтверждён в текущем release pass; Windows binary cross-built, но не запускался на Windows. [Windows smoke procedure](windows-smoke.md) подготовлена.
- CLI публикует 10 работающих инструментов. Реализованные в Add-in `modify_sheet`, `modify_structure`, `modify_object`, `recalculate` не подключены к CLI по текущему решению пользователя; `copy_range` и `execute_officejs` также закрыты до Mac gate. `tools/list`, а не схема, определяет доступный API.
- На проверенном Mac `localhost` разрешался сначала в `::1`, но default listener — только IPv4 `127.0.0.1`; ранний G1 использовал временный IPv4 manifest. До согласованного изменения defaults см. workaround в [README](../README.md).
- Автоматический rollback заявлен только там, где фактический ответ содержит `restore_supported: true`; delete sheet/rows/columns остаётся `false`. При неизвестном результате мутации повтор с новым id небезопасен.

## Права и комплект поставки

`NOTICE` и [provenance](provenance.md) сохраняют происхождение адаптированных материалов. Пользователь сообщил о согласии автора `open-excel` на копирование, но текст разрешения и условия публичного распространения не приложены. Собственная лицензия проекта также не выбрана. Не обозначайте `open-excel` как MIT и не объявляйте весь продукт открытым под MIT только на основании второго донора. Перед публичным релизом владелец должен получить пригодное к распространению письменное разрешение/условия, выбрать лицензию собственного кода и проверить notices зависимостей. Частную переписку без отдельного согласия не публиковать.

Кандидат комплекта после закрытия gate: три бинарника и новый `manifest.json` из `.build/release`, `addin/manifest.xml`, `README.md`, `NOTICE`, выбранная `LICENSE`, проверенный compatibility/capability report и инструкции сертификата/sideload. Private key, pairing state, signing keyring, рабочие книги и внутренние recovery snapshots в комплект не входят.

## Передача следующему исполнителю

Сначала сверить [tasks](../openspec/changes/build-excel-live-mcp-mvp/tasks.md) и не отмечать живые Mac/Windows проверки без реального evidence. Запускать тесты только на disposable workbook; не завершать занятый чужой процесс на порту `3000`, не менять trust store и не трогать существующие пользовательские книги без явного решения владельца. Новые сведения о версии Excel/Office.js, исходе каждого probe и ограничениях записывать в capability matrix/implementation questions, затем повторять `npm run check`, race-тесты и `openspec validate ... --strict` перед release build.
