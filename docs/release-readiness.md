# MVP release readiness — historical 2026-09-26 checkpoint

Этот отчёт фиксирует проверенное состояние, а не объявляет релиз. Исходный план — [OpenSpec tasks](../openspec/changes/build-excel-live-mcp-mvp/tasks.md); список должен оставаться источником статуса отдельных gate. Публичную поставку пока не публиковать.

## Mac setup update — 2026-10-08

Отдельный `simplify-mac-user-setup` реализует Go workflow и native GUI 8.1–8.5,
включая progress, add-client, diagnostics, re-pair и resource repair/uninstall.
Текущие проверки и ограничения вынесены в [Mac compatibility/release report](mac-setup-release-status.md)
и [пользовательский local-test guide](mac-user-setup-draft.md).
Это не закрывает исторические MVP/chart/Windows/legal gates ниже и не меняет
публичный registry инструментов. Подпись/notarization и живая Mac setup приёмка
остаются отдельными незавершёнными gates. Старые версии, тестовые fingerprints
и checksums ниже относятся только к указанным историческим запускам.

## Подтверждено

- `npm run check` прошёл повторно 2026-09-26: Go unit/contract suite, 471/471 Add-in tests, lint, typecheck и production build. Race-тесты `internal/auth` и `internal/cli` после `pairing show` прошли ранее. Strict OpenSpec validation прошёл повторно.
- `npm run crossbuild` создал self-contained `darwin/arm64`, `darwin/amd64` и `windows/amd64` binaries со встроенными assets. После добавления `pairing show` повторный build дважды дал одинаковый SHA-256 release manifest `e00453dde26d137127fe941a31bbb0b6a07cb74333dede381b006ffa4221b92a`. При следующих изменениях кода или Add-in assets хэши нужно пересчитать. См. [release-build.md](release-build.md).
- Текущий Mac arm64 binary запустился. На временном локальном `127.0.0.1:33017` с подключённой одноразовой книгой `Книга1` `doctor` дал 5/5 `PASS`: manifest origin, pairing, TLS, relay health и workbook session. Excel for Mac `16.113.1 (26091740)`; точная версия Office.js в этом прогоне отдельно не установлена. После серии тестов все одноразовые книги закрыты без сохранения, исходный sideload manifest восстановлен побайтово, временные certificate/key/state и relay удалены.
- В отдельных новых книгах живые `TestSetRangeRollbackSemantics` (все три подсценария), `TestDeleteRecoveryCandidatesRemainUnsupported` (sheet/row/column), `TestObjectCapabilityMatrix` (все шесть групп), `TestNativeCopyRangeFormulaSemantics` и `TestNativeStructureFormulaReferencesAndErrors` прошли 2026-09-25. Точные варианты объектов и пробелы записаны в [матрице](../tests/e2e/object-capability-matrix.md). Gate 10.10 закрыт, но отрицательные delete probes не дают оснований включать `restore_supported: true`.
- Restricted Office.js в свежей книге сначала выявил `OFFICEJS_ERROR` после удаления листа. После согласованного исправления и регрессионного теста повторный живой `TestRestrictedOfficeJsConfirmationOnMac` прошёл. 2026-09-26 в отдельных пустых книгах дополнительно прошли оба теста 12.11: остановка до `sync` без записи и deadline во время задержанного `sync` с `mutation_outcome: unknown`, фактической записью и ожиданием второго независимого MCP-клиента ~2,9 с. Gate 12.11 закрыт, но `execute_officejs` остаётся непубличным до отдельного решения владельца. Детали — в [implementation questions](../openspec/changes/build-excel-live-mcp-mvp/implementation-questions.md).
- Ранний G1 в Excel for Mac был подтверждён 2026-09-14 на Excel `16.112.4` и записан в [implementation questions](../openspec/changes/build-excel-live-mcp-mvp/implementation-questions.md). Отдельный живой copy-range probe записан там же с Office.js/host `16.0.20431.15130`. Эти результаты не доказывают последующие object/restricted-script/полный acceptance suite.

## Непройденные gate и ограничения

- Mac gates 11.6 и 13.2 остаются открытыми. Расширенный object test на Excel `16.113.2 (26092012)` после согласованного Mac fallback прошёл все шесть групп: Waterfall создаётся, а обновление существующей диаграммы до Waterfall безопасно отвергается до `Excel.run` без изменения объекта. Точные результаты, Office.js CDN URL/время и ответы `ExcelApi` requirement-set probes — в [матрице](../tests/e2e/object-capability-matrix.md); URL и host build не являются отдельной версией обновляемой Office.js-библиотеки. Для закрытия оставшихся gates ещё нужны оценка полноты вариантов object matrix и полный чистый integration suite. Каждый named test запускать в отдельной новой одноразовой книге по [tests/e2e/README.md](../tests/e2e/README.md).
- Выборка ещё десяти типов диаграмм на Excel for Mac `16.113.2` проверена 2026-09-27: все десять создаются, перечисляются, предварительно просматриваются перед удалением и удаляются; смена типа существующей Line-диаграммы прошла для шести, а для `Histogram`, `Boxwhisker`, `Treemap`, `Funnel` вернула `OFFICEJS_ERROR` без наблюдаемого изменения метаданных диаграммы. Общий тест завершился с ошибкой в этих четырёх подсценариях. Это не оценка вероятности сбоя для остальных типов и не закрытие 11.6; подробности — в [чеклисте](chart-type-mac-checklist.md). Логика адаптера не менялась.
- Все 20 acceptance steps ТЗ через настоящий MCP-клиент, две одновременно открытые книги и визуальный Excel ещё не подтверждены. [Пошаговый runbook](acceptance-runbook.md) отдельно помечает шаги 13, 17 и 18, которые сейчас блокируются непубличными инструментами; ручной test wiring не считается прохождением.
- Windows binary cross-built, но не запускался на Windows. [Windows smoke procedure](windows-smoke.md) подготовлена; это отдельный release gate, не покрытый успешным Mac `doctor`.
- CLI публикует 10 работающих инструментов. Реализованные в Add-in `modify_sheet`, `modify_structure`, `modify_object`, `recalculate` не подключены к CLI по текущему решению пользователя; `copy_range` ждёт release gate, а `execute_officejs` после пройденного 12.11 остаётся закрытым до отдельного решения владельца. `tools/list`, а не схема, определяет доступный API.
- На проверенном Mac `localhost` разрешался сначала в `::1`, но default listener — только IPv4 `127.0.0.1`; ранний G1 использовал временный IPv4 manifest. До согласованного изменения defaults см. workaround в [README](../README.md).
- После Mac-тестов 12.11 временный сертификат SHA-256 `9D47F6C04D20826E5D5AA2E3521D1892A8CAEDEAF57005ACB453729C4F1CE40D` удалён из login Keychain вместе с trust settings. Повторный поиск по CN пуст; user trust settings содержат только прежние `ac-radius-01.ac.dzm` и `localhost`. Временный private key/state удалены, relay на `127.0.0.1:33017` остановлен.
- Автоматический rollback заявлен только там, где фактический ответ содержит `restore_supported: true`; delete sheet/rows/columns остаётся `false`. При неизвестном результате мутации повтор с новым id небезопасен.

## Права и комплект поставки

`NOTICE` и [provenance](provenance.md) сохраняют происхождение адаптированных материалов. Пользователь сообщил о согласии автора `open-excel` на копирование, но текст разрешения и условия публичного распространения не приложены. Собственная лицензия проекта также не выбрана. Не обозначайте `open-excel` как MIT и не объявляйте весь продукт открытым под MIT только на основании второго донора. Перед публичным релизом владелец должен получить пригодное к распространению письменное разрешение/условия, выбрать лицензию собственного кода и проверить notices зависимостей. Частную переписку без отдельного согласия не публиковать.

Кандидат комплекта после закрытия gate: три бинарника и новый `manifest.json` из `.build/release`, `addin/manifest.xml`, `README.md`, `NOTICE`, выбранная `LICENSE`, проверенный compatibility/capability report и инструкции сертификата/sideload. Private key, pairing state, signing keyring, рабочие книги и внутренние recovery snapshots в комплект не входят.

## Передача следующему исполнителю

Сначала сверить [tasks](../openspec/changes/build-excel-live-mcp-mvp/tasks.md) и не отмечать живые Mac/Windows проверки без реального evidence. Запускать тесты только на disposable workbook; не завершать занятый чужой процесс на порту `3000`, не менять trust store и не трогать существующие пользовательские книги без явного решения владельца. Записывать точный Excel build, Office.js CDN URL/время проверки, результаты `ExcelApi` probes, исход каждого сценария и ограничения в capability matrix/implementation questions; затем повторять `npm run check`, race-тесты и `openspec validate ... --strict` перед release build.
