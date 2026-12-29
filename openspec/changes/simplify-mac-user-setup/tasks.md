## 1. Early Excel for Mac feasibility gates

- [x] 1.1 Добавить изолированный test-only probe с несекретным marker для SourceLocation fragment, history cleanup и profile storage; unit-test и default production build должны исключать probe.
- [x] 1.2 На двух согласованных disposable книгах проверить fragment delivery, storage read-back/reuse, закрытие/повторное открытие taskpane и обновление owned diagnostic manifest; записать Excel/macOS versions и evidence без secrets, восстановить временные ресурсы. При провале не переходить к зависимым bootstrap/GUI tasks без согласованного пересмотра дизайна.
- [x] 1.3 Подготовить изолированный diagnostic CA/30-day leaf и trust evaluation probe для SSL-only user trust, path-length/name constraints и отказа внешнему DNS/IP/non-SSL purpose; тест генерации не меняет реальный trust store.
- [x] 1.4 После отдельного разрешения на точный diagnostic certificate проверить доверие в настоящем Excel WebView и отрицательные trust cases; записать fingerprint/evidence и согласованный cleanup. Не продолжать зависимую trust реализацию через broad-trust fallback при провале gate.

## 2. Private installation model and runtime configuration

- [x] 2.1 Добавить versioned installation/runtime/plan/report модели и валидаторы с injectable platform/filesystem/clock/random boundaries; tests: invalid versions, paths, origins, поколения и неизвестные поля.
- [x] 2.2 Реализовать private state creation/loading, owner/type/symlink-component checks, installation lock, atomic durable publication и fail-closed corruption; проверить concurrent masters и отсутствие regeneration auth/recovery keys.
- [x] 2.3 Реализовать read-only discovery/plan/status для stable app location, Excel и выбранных client profiles; tests: отсутствие toolchain prerequisites, ambiguity/overrides, malformed/manual existing state и отсутствие writes при plan/cancel.
- [x] 2.4 Реализовать stable IPv4 endpoint selection с preferred-port fallback при first install и проверкой actual bind/identity; tests: занятый порт, probe/bind race, existing endpoint conflict, отсутствие остановки чужого процесса.
- [x] 2.5 Добавить `--config` в `serve`, `mcp`, `doctor`, запрет конфликтующих flags и общий runtime validation; сохранить legacy CLI behavior и проверяемые owner credential paths без secrets в config/argv.
- [x] 2.6 Реализовать setup effect journal, private bounded backups и intent/commit reconciliation с recovery после injected failures; tests: crash до/после publish, retry, changed targets и отсутствие whole-config clobber.

## 3. Certificates and user-owned service

- [x] 3.1 После gate 1.4 реализовать unique installation CA и 30-day leaf generation/validation с exact IP SAN, usage/name constraints и private storage; unit tests: сроки, неправильный SAN/purpose, missing/corrupt ключи.
- [x] 3.2 Добавить narrow macOS trust adapter с exact fingerprint/user-domain/SSL purpose, отдельным consent и OS authorisation; fake-adapter tests: отказ, cancellation, existing unrelated certificates, keychain import без effective trust.
- [x] 3.3 Реализовать leaf renewal за пять дней до expiry и startup renewal после offline периода с atomic generation/live TLS reload; tests: no trust/keyring/pairing changes, active requests, exact-proof TLS-only pending auth continuity без recovery/replay, full/resumed handshake expiry, UTC-default provider и root-expiry repair requirement.
- [x] 3.4 Реализовать installation-owned per-user LaunchAgent generation/start/status с absolute args, login autostart, bounded restart policy и owner-authenticated relay identity; tests: label/plist collisions, stale/foreign process и один relay для нескольких клиентов.
- [x] 3.5 Реализовать graceful stop/restart собственного service без автоматического replay и без потери unknown mutation outcomes; tests: pending work, timeout, чужой port/process и recovery records.

## 4. Scoped bootstrap authority and relay boundary

- [x] 4.1 После gate 1.2 реализовать private durable invitation/enrollment registry: 256-bit random invitation, максимум 15 минут, install binding, digest-only credential storage, replace/cancel/revoke и corruption fail-closed.
- [x] 4.2 Реализовать atomic one-identity redemption и authenticated enrollment status; unit/race tests: concurrent claimants, истечение TTL, cancelled/consumed invitations, lost response, flush failure и relay restart.
- [x] 4.3 Подключить owner-authenticated invitation/admin/status endpoints и exact-origin bounded POST bootstrap endpoint с method/body/rate/concurrency limits и redacted no-store errors; negative tests: absent/foreign/malformed Origin, dev origins, invalid credentials и unauthenticated secret discovery.
- [x] 4.4 Разделить Add-in transport/recovery и owner MCP/control/admin validators, сохранив legacy manual pairing; contract tests должны отвергать Add-in credentials во всех control/admin endpoints и не менять public tool registry.
- [x] 4.5 Связать enrolled credential identity с active Add-in streams/sessions и реализовать немедленный durable revoke; tests: уже открытый SSE, reconnect, зависимые workbooks disconnected и сохранение operation status без replay.

## 5. Add-in no-copy pairing and managed manifest

- [x] 5.1 Реализовать early fragment parse/removal и distinct scoped credential/pending storage с Web Crypto/read-back verification; tests: malformed/expired invitation, blocked storage, redaction и отсутствие workbook settings/compiled secrets.
- [x] 5.2 Реализовать enrollment/status/reconnect state machine с pending credential до POST и saved credential до stale invitation; tests: lost success, network retry, revoked credential, relay restart и clear profile.
- [x] 5.3 Добавить managed taskpane statuses и wizard re-pair action без normal-path manual key entry; сохранить advanced legacy form и `pairing show` behavior, не обещать persistence при denied storage.
- [x] 5.4 Реализовать personalised WEF manifest generation/install/update с stable owned Add-in ID, exact runtime origin, invitation fragment, owner-only file и ownership collision checks; tests: unrelated manifests, XML escaping, повторная установка, expired invite refresh и no permanent key.
- [x] 5.5 Добавить taskpane/bootstrap regression tests, сборку без diagnostic/integration flags и security checks на invitation/credential в логах, assets, manifest вне временного invite и workbook settings.

## 6. Client adapters and preservation

- [x] 6.1 Реализовать общую managed stdio command модель с absolute bundle/config paths и distinct informational client label; tests: spaces/non-ASCII, no shell/secret args, independent connections и no initial workbook selection.
- [x] 6.2 Реализовать Codex user-profile adapter с полной TOML validation и region-preserving edit; fixture tests: quoted/dotted/nested keys, multiline strings, comments, duplicates, unmanaged same-name entry и unsupported safe-edit shape.
- [x] 6.3 Реализовать Claude Desktop strict JSON user-config adapter с duplicate-key/type checks и preservation других серверов/полей; fixtures: missing config, valid config, malformed config и unmanaged collisions.
- [x] 6.4 Реализовать Claude Code user-scope adapter с confirmed profile override discovery и сохранением project/local settings, disabled choices и approvals; fixtures: проекты, unknown fields, ambiguous homes и managed restrictions.
- [x] 6.5 Реализовать private backup, owner/type checks, content/identity conflict validation и atomic apply/remove для adapters; tests: change between plan/write, symlink target, изменённая managed entry при uninstall и untouched unselected clients.
- [x] 6.6 Реализовать add-client-later flow без повторного cert/pairing и без removal существующих клиентов при снятии checkbox; tests: любые сочетания трёх клиентов и unchanged healthy installation resources.

## 7. Setup CLI and evidence-based diagnostics

- [x] 7.1 Подключить `setup plan/apply/status/repair/pair/uninstall` к Go engine с versioned bounded JSON boundary, explicit effect/trust approvals и allowlisted actions; tests: untrusted/tampered/stale plan, unsupported platform, no arbitrary execution и read-only status.
- [x] 7.2 Реализовать workflow steps из design с journal checkpoints, dependency failures, cancellation и retry; subprocess tests: partial setup, race port conflict, clean rerun и preserved auth/recovery state.

7.1 и 7.2 закрыты 2026-10-07: [typed maintenance/CLI coverage](../../../docs/mac-setup-maintenance-ipc-coverage.md), [ordered workflow/continuation coverage](../../../docs/mac-setup-workflow-coverage.md), [source-order verification](../../../docs/mac-setup-verification.md#approved-71-bug1-maintenance-boundary-checkpoint--2026-10-07). Отдельно согласованный 7.1-BUG1 исправлен; current default/production CLI и все группы исходной affected production race ×2/×3 выборки PASS. Неуспешный объединённый прогон во время сна Mac сохранён отдельно, не объявлен PASS. Неподтверждённые/изменённые effects остаются exact resource reconciliation/manual-review, не replay. Прогресс — **38/48**, GUI/live/signing и full change acceptance не закрыты.

- [x] 7.3 Выделить переиспользуемые structured doctor checks с per-component evidence/next action и без sensitive payload; tests: imported-but-untrusted cert, relay health без book и configured client без actual connection.
- [x] 7.4 Добавить bounded wizard-owned stdio initialization/tools-list probe и backward-compatible relay metadata/status для labeled connections; tests: setup-probe не выдаётся за выбранный клиент, label не даёт authority, legacy client registration и независимый target session.
- [x] 7.5 Реализовать repair/uninstall resource-level reconciliation, graceful service handling, exact trust removal consent и default recovery retention с отдельно подтверждаемым erase; tests: unknown/edited resources, missing targets, partial uninstall и отсутствие очистки Office container/cache.

### Постоянный реестр остатка 7.5 — 2026-10-06

Это согласованный реестр последних пяти блоков остатка, а не пять новых OpenSpec-задач и не оценка количества коротких шагов. **2026-10-07 все R1–R5 закрыты на финальном source checkpoint; checkbox 7.5 отмечен выполненным. Общий прогресс — 36/48, 12 задач открыты.** Закрыта программная resource-level задача, а не весь установщик, GUI или живые Mac-гейты. Реализация внутренних механизмов не равна завершению пользовательского сценария.

Номера `7.5-R1`–`7.5-R5` и их границы сохраняются в последующих отчётах. Детализация идёт внутри существующего номера; завершённый блок не исчезает и не заменяется новым. Каждый отчёт показывает изменения относительно этого реестра. Новая находка получает отдельный постоянный ID, связь с затронутым блоком и статус согласования; она не включается в остаток молча. Изменение критериев закрытия требует явного согласования.

Уже реализованная база, не новая работа: упорядоченный maintenance/uninstall backend и CLI, закрытие bootstrap/revoke, owner-authenticated graceful остановка собственной службы, сверка recorded removal outcomes/ownership, quarantine собственных файлов и точечное удаление клиентских записей, отдельное SSL removal consent, default recovery retention и отдельно подтверждаемый logical erase. Это не доказывает полный repair или uninstall после всех вариантов CA replacement. Подробная история — в [verification](../../../docs/mac-setup-verification.md).

| Постоянный ID | Блок остатка | Статус на дату сверки |
| --- | --- | --- |
| 7.5-R1 | Удаление доверия к прежней CA после замены | Закрыт 2026-10-07; exact separate removal/classification, оба старых корня, actual exits/no replay и terminal historical report проверены |
| 7.5-R2 | Полный жизненный цикл замены CA и её истории | Закрыт 2026-10-07; sequential replacement/renewal, protected history, damaged-provenance review и current/historical uninstall проверены |
| 7.5-R3 | Продолжение прерванных install/service/client effects | Закрыт 2026-10-07; typed outcomes, original ownership, owned cold-start и early enrollment/manifest continuation проверены |
| 7.5-R4 | Общий пользовательский resource-level `setup repair` | Закрыт 2026-10-07; public single/sequence CLI, bounded discovery/next-actions, independent choices и partial outcomes проверены |
| 7.5-R5 | Совместные регрессионные проверки repair/uninstall | Закрыт 2026-10-07; final-source полный production PASS, new-scope race ×2 и combined CA/maintenance race PASS |

#### 7.5-R1 — Удаление доверия к прежней CA после замены

- **Готово:** read-only review, отдельное согласие на exact fingerprint, one-shot native removal с durable ACK/receipt и свежая classification без replay. Публичный selector выбирает отдельное ребро защищённой истории; после второго replacement и renewal проверено независимое удаление обоих старых корней с текущим replacement SSL/owner HTTPS/PID. ACK нельзя восстановить из одной лишь native absence; исходный deadline не обновляется классификацией.
- **Осталось:** нет в рамках R1. Final-source production/race подтверждают actual child exits до native write, после ответа без ACK и после durable ACK, с независимо согласованной fresh-process classification без replay. Terminal uninstall отражает каждый неподтверждённый старый trust target (BUG3). Полная история относится к R2, пользовательская интеграция — к R4; отдельные механизмы не считаем повторно.
- **Критерий закрытия:** удаляется только доказанная прежняя собственная запись после проверки replacement и отдельного решения; изменённая/чужая запись сохраняется для review. Cancel/crash/lost response не приводят к повторному удалению, потере истории или ложному успеху; есть регрессионные тесты этих исходов.
- **Evidence:** [final R1–R5 source checkpoint](../../../docs/mac-setup-verification.md#final-r1r5-source-checkpoint--2026-10-07). Более ранняя observation-only секция описывает исторический source, а не отсутствие нынешнего removal.

#### 7.5-R2 — Полный жизненный цикл замены CA и её истории

- **Готово:** initial и второй replacement с distinct immutable bundles/SSL/selection/staging, exact native source lineage и retained old proofs; consumer/recovery readers, ordinary renewal и оба historical-removal receipts. Согласованный BUG2 исправляет выбор active SSL target в общем uninstall после второй замены и renewal.
- **Осталось:** нет в рамках R2. Final-source concrete review/next-action для missing/byte-identical substituted provenance и retained истории при repair/uninstall, включая пропущенное старое trust removal, проходят production/race. Service continuation относится к R3, removal — к R1; повторно их здесь не считаем.
- **Критерий закрытия:** поддерживаемые последовательные replacement проходят с fresh exact SSL consent, сохранением endpoint/owner/Add-in/recovery state и старых native proofs. Недостаточные/повреждённые доказательства дают конкретный repair-required/manual-review без усыновления файлов, TLS bypass или регенерации auth/recovery keys; эти пути покрыты тестами.
- **Evidence:** [final lifecycle/regression checkpoint](../../../docs/mac-setup-verification.md#final-r1r5-source-checkpoint--2026-10-07), [approved sequence](../../../docs/mac-setup-resource-repair-plan.md#approved-sequence-and-current-implementation). Первый replacement сам по себе не подтверждает весь lifecycle.

#### 7.5-R3 — Продолжение прерванных install/service/client effects

- **Готово:** original file classification/ownership, отдельная early service-file ownership до bootstrap initialization; service outcome classifier и read-only классификация trust/client-directory/WEF-directory. Fresh owned cold-start поддерживает initial root до bootstrap, later root и renewed leaf, с durable attempt/consume и actual owner HTTPS/PID без нового first-install approval. Lost ACK сохраняет unknown без bootstrap/mkdir/trust replay.
- **Осталось:** нет в рамках R3. Fresh native `continue-early-manifest`, metadata-only `classify-enrollment` и отдельно согласованный exact NotApplied `continue-enrollment` прошли final-source production/race, включая actual intent/prepared/authority exits, здоровую Add-in identity и native no-replace/conflict. Отсутствие staging/unknown/hash-only остаётся review; это предусмотренный безопасный исход, а не общий retry неизвестного native действия.
- **Критерий закрытия:** для поддерживаемых pending effects новая сессия выводит точный исход/допустимое продолжение из native receipts и journal. Unknown/edited/неподтверждённые состояния сохраняются для review, а не replay; cancel/crash/restart не меняют здоровые ключи, endpoint и operation outcomes. Проверки ресурсов и будущих journal effects выполняются до соответствующего native действия.
- **Evidence:** [final continuation checkpoint](../../../docs/mac-setup-verification.md#final-r1r5-source-checkpoint--2026-10-07), [resource repair foundations](../../../docs/mac-setup-resource-repair-plan.md#approved-sequence-and-current-implementation). Полный workflow установки отдельно остаётся задачей 7.2.

#### 7.5-R4 — Общий пользовательский resource-level `setup repair`

- **Готово:** allowlisted single-resource preview/typed choice/outcome, CLI и bounded ordered sequence с fresh child approval на каждом шаге и неизменяемым parent deadline. Подключены missing files/directories, original/repair ownership, typed classification, CA publication/SSL/selection, owned cold-start и historical trust removal. Legacy repair без selector по-прежнему имеет отдельный `recorded-uninstall-metadata-only` scope; частичный resource result никогда не означает client/Excel readiness.
- **Осталось:** нет в рамках R4. Public early continuation/enrollment, bounded read-only discovery с ID и concrete review/next-action, зависимости/cancellation/partial outcomes прошли final-source production и actual bounded-stdio CLI race ×2. Legacy metadata-first repair для pending private pair сохранён. Этот блок не закрывает всю задачу 7.1.
- **Критерий закрытия:** пользовательский repair восстанавливает поддерживаемые отсутствующие собственные ресурсы и сохраняет unknown/edited/unsafe ресурсы, чужие настройки и активные credentials; не возвращает целый старый config. Manifest получает свежий ограниченный invite без revoke здоровых Add-in identities. Terminal uninstall не переоткрывается; partial repair не объявляется service/client/workbook ready.
- **Evidence:** [final public/CLI checkpoint](../../../docs/mac-setup-verification.md#final-r1r5-source-checkpoint--2026-10-07), [public resource contract](../../../docs/mac-setup-engine.md#public-resource-repair-contract--2026-10-07). Неподключённый internal API сам по себе не закрывает этот блок.

#### 7.5-R5 — Совместные регрессионные проверки repair/uninstall

- **Готово:** final-source полный production всех Go packages PASS (setup 1603.829s, CLI 25.691s); новые R1/R3/R4/report/actual CLI production race ×2 PASS (setup 608.801s, CLI 14.342s); combined R1/R2/R4/R5 production race PASS (510.787s). Покрыты повреждения/missing targets/parents/cancel, actual child exits, fresh-process continuation, две CA/renewal, retention/explicit erase и unrelated Office/config сохранение. Default/production vets, four-platform CGO-free production build, Add-in typecheck/540 tests, formatting/strict OpenSpec/whitespace PASS. Source-order результаты, неуспешные fixture/assertion и прерванные попытки записаны отдельно в verification.
- **Осталось:** нет в рамках R5. Все финальные процессы завершены; программная приёмка не выдаётся за live/GUI или полную приёмку change.
- **Критерий закрытия:** совокупные resource-level сценарии проходят на финальном source checkpoint; подтверждены сохранение unrelated resources/Office container/cache, отсутствие blind replay и стабильность auth/recovery/operation outcomes. Failures и корректирующие повторные прогоны записаны отдельно; compilation и тесты предыдущего source не выдаются за execution полного текущего сценария.
- **Evidence:** [verification checkpoints](../../../docs/mac-setup-verification.md), [acceptance matrix](../../../docs/mac-setup-resource-repair-plan.md#acceptance-matrix-for-the-new-logic). Общая приёмка change (9.1) и живые Mac tests (9.2–9.5) остаются отдельными задачами, а не новым остатком R5.

#### Отдельная находка 7.5-BUG1 — Старый service restart preflight

Статус: **отдельно согласован, исправлен и регрессионно проверен** (ответ владельца «Да, исправь BUG1 и проверь», 2026-10-06). `RestartJournalledLaunchAgent` использует полный `effectCount()` и общий набор ID всех шести типов записей. Конфликты trust/client-directory/manifest-directory ID и недостаток двух мест проверяются до bootout/bootstrap, plist и журнал остаются неизменными. Default restart PASS (2.429s), race x10 PASS (34.800s); последующие объединённые race x5/x3 и final-source production прошли. Это отдельная находка, не шестой блок плановой разработки; её отдельный фикс сам по себе не закрывал R3/R4.

#### Отдельная находка 7.5-BUG2 — Active SSL target общего uninstall после CA replacement

Статус: **отдельно согласован, исправлен и регрессионно проверен** (ответ владельца «Да, исправь BUG2 и проверь», 2026-10-06; итоговая сверка 2026-10-07). Общий uninstall больше не ищет current replacement CA только в initial generic journal: для selected root target выводится из подтверждённой native selection/source lineage и committed SSL receipt, с exact current private-pair matching. Старое доверие не усыновляется и не удаляется этим выбором; отдельное exact SSL removal consent остаётся обязательным. После второй замены и leaf renewal проверены retention и explicit erase (PASS 40.326s), current/predecessor receipt substitution и stale snapshot (объединённый default PASS 53.857s). Native adapter не вызывается при подмене. Production/race x2 PASS (396.012s); real fixture exit/fresh-process continuation PASS (23.527s) и race x2 PASS (134.124s); fixed production factory/negative lineage race x2 PASS (93.940s). Pre-acceptance combined production maintenance/public sequence PASS (setup 90.759s, CLI 6.789s), four-platform crossbuild и strict OpenSpec PASS. Итоговые full production и combined CA/maintenance race R5 также PASS. Это находка внутри R2/R5, не новый шестой блок; отдельный фикс сам по себе не закрывал 7.5. Реальный Keychain/службы не менялись.

#### Отдельная находка 7.5-BUG3 — Неотображённое историческое доверие при uninstall

Статус: **отдельно согласован, исправлен и final-source регрессионно проверен** (ответ владельца «да» на запрос исправить отчёт без автоматического удаления старых CA, 2026-10-07). Общий uninstall выводит каждый protected historical target, если отсутствует exact committed removal receipt с native ACK. Pending/unknown/not-applied/conflict не скрываются; один digest не доказывает отсутствие native trust. Итог `historical-trust-review-required`/`HISTORICAL_TRUST_REMOVAL_UNCONFIRMED` остаётся partial и после отдельно согласованного erase. Исторические display items не создают лишних CLI SSL prompts. Report-only/default PASS 16.046s; combined production maintenance/BUG2/report PASS 105.442s; итоговые full production и оба race-прогона R5 PASS. Это дефект внутри прежних R1/R2/R4, не шестой блок; реальные Keychain/службы не менялись.

#### Границы закрытия и дальнейшая отчётность

7.5 закрыт после выполнения неизменных критериев R1–R5 и сохранения регрессионного покрытия уже реализованной базы; известные влияющие дефекты не объявлялись допустимыми исключениями. Закрытие внутреннего подэтапа само по себе не закрывало целый блок. Итоговый source-order отчёт сохраняет и неуспешные попытки.

Минимальная интеграция пользовательского repair, необходимая для 7.5, учитывается один раз в R4; общая CLI/JSON boundary всех setup-команд остаётся 7.1. Resource-level continuation учитывается один раз в R3; полный ordered install workflow/cancellation/retry остаётся 7.2. GUI относится к 8.2–8.4, full change acceptance — к 9.x. Порядок работы сохраняется: **завершить 7.5, затем 7.1/7.2**. Этот реестр не меняет разрешения на реальные Keychain/service/WEF/client/workbook mutations, signing или публикацию.

## 8. Native wizard and Mac packaging

- [x] 8.1 Создать тонкий Swift/AppKit launcher и bounded Go subprocess IPC с cancel/progress/error rendering без secret argv/logging; UI/bridge tests и compile check на declared deployment target.
- [x] 8.2 Реализовать выбор Codex/Claude Desktop/Claude Code, prerequisite/profile detection, stable-location instruction, preview changes и separate trust consent; UI проверки: отсутствующие клиенты, отмена, отказ и отсутствие request пользовательского пароля внутри приложения.

8.2 закрыт 2026-10-07 после реализации согласованного варианта «Список этапов» и final-source GUI/interoperability проверок: [GUI coverage](../../../docs/mac-setup-gui-coverage.md), [source-order verification](../../../docs/mac-setup-verification.md#approved-gui-82-checkpoint--2026-10-07). Все восемь сочетаний клиентов, missing/ambiguous prerequisites, конкретный preview, отдельное SSL-согласие/отказ и отмена собственного child проходят; 14 точных Go-writer envelopes и native UI проверены ×3. Оба production Swift launcher компилируются для macOS 13 arm64/x86_64. Это программная проверка без реальной настройки/живого подключения; 8.3/8.4/9.x не закрыты. Общий прогресс — **39/48**, осталось **9**.

- [x] 8.3 Реализовать install progress, save-before-restart instructions, Home → Add-ins activation guidance, invitation expiry/re-pair и truthful waiting/verified statuses; GUI не закрывает книги или клиентские приложения принудительно.
- [x] 8.4 Подключить повторный запуск, add-client, diagnostics, repair и uninstall к тому же Go engine с resource plan и separate recovery erase warning; проверить keyboard navigation/accessibility и отсутствие дублирования mutation logic.

8.3/8.4 закрыты 2026-10-08 по явному запросу владельца после software проверок: [GUI coverage](../../../docs/mac-setup-gui-coverage.md#approved-83-84-software-checkpoint--2026-10-08), [source-order verification](../../../docs/mac-setup-verification.md#approved-gui-83-84-checkpoint--2026-10-08). Opt-in прогресс/фактический expiry, раздельные evidence-статусы, fresh resource steps, default recovery retention и отдельные SSL/erase решения проходят 41 точный Go-writer frame / 29 resource types / 19 native UI flows ×3; старый setup UI ×3, wire/bridge/presentation, affected Go production/race, builds/vet/packaging PASS. Mutation logic остаётся только в Go. Tab-cycle/accessible labels/help/no-default-destructive-button проверены в AppKit; actual keyboard/VoiceOver и реальные установки остаются 9.x. Keychain, службы, WEF, клиентские конфиги и книги не менялись. Текущий прогресс — **41/48**, осталось **7**; исторический checkpoint 8.2 выше сохраняет свой прежний счёт.
- [x] 8.5 Добавить reproducible Mac packaging для arm64/amd64 app bundles, Info.plist, included production Go executable, checksums/notices и явно local-test artifact status; убедиться, что пользователю не нужны toolchains и что существующий Go crossbuild не сломан.

Согласованное исправление 8.5-BUG1 от 2026-11-01: сохранены UUID Swift/Go, обязательная проверка `LC_UUID` всех шести payloads, 16 package/workspace/signing tests PASS; две независимые сборки дают одинаковые manifest/file/ZIP hashes. Native arm64 первое окно открывается с ожидаемым запретом настройки из build-каталога, без apply; установленное приложение не заменялось. [Evidence и новый архив](../../../docs/mac-setup-verification.md#approved-85-bug1-build-uuid-correction--2026-11-01). Отдельный прежний дефект standalone CLI crossbuild 8.5-BUG2 записан для согласования, не исправлялся и не относится к новым ZIP. Это не закрывает 8.6/9.2–9.5 и не добавляет новых checkbox-задач.

- [ ] 8.6 Добавить opt-in Developer ID signing/notarization/stapling pipeline и verification/report без автоматической публикации; выполнить проверку public artifact только при предоставленных credentials и разрешении, иначе оставить этот gate открытым.

## 9. Integrated acceptance and handoff

- [x] 9.1 Выполнить full unit/contract/subprocess suites, race tests затронутых auth/setup/relay модулей, Add-in lint/typecheck/tests/default build, Go crossbuild и strict OpenSpec validation; записать результаты без отметки live acceptance по unit tests.
- [ ] 9.2 На согласованном isolated clean Mac user/VM пройти first install без preexisting state/cert, trust decline/approve и abort/retry; подтвердить actual Excel HTTPS, manifest activation и отсутствие ручного ввода ключей.
- [ ] 9.3 Проверить две disposable книги и пять реальных выбранных клиентов, включая Gemini CLI/Antigravity: list/switch по exact session, independent selection, ordinary client approvals, client restart и observed labeled connections; записать версии и раздельные probe/client evidence.
- [ ] 9.4 Проверить subsequent user login, reopened taskpanes/profile reuse, leaf renewal без trust prompts, expired invitation, cleared profile re-pair и client-added-later без повторного pairing; gates подтверждать только живым evidence там, где зависит от host.
- [ ] 9.5 Проверить repair/uninstall с добавленными unrelated settings/manifests/trust entries и изменённой managed entry; убедиться в default recovery retention, отсутствии broad cleanup и восстановить согласованную test environment.
- [x] 9.6 Обновить user setup/repair/uninstall guide и compatibility/release report: не смешивать Mac setup acceptance с открытыми MVP/chart/Windows/legal gates, документировать local-test и public artifacts и оставшиеся неподтверждённые проверки.

Исторический checkpoint 9.6, до исправления и повторной проверки 9.1:

9.6 закрыт 2026-10-08 по запросу «сделай все что ты можешь сам»: обновлён [local-test user guide](../../../docs/mac-user-setup-draft.md), добавлен [compatibility/release report](../../../docs/mac-setup-release-status.md), README и исторический MVP report явно разделяют software/live/public gates. [Automatic acceptance](../../../docs/mac-setup-verification.md#integrated-automatic-acceptance--2026-10-08) сохраняет все результаты завершённых default/production/race прогонов, включая FAIL и найденные 9.1-BUG1/BUG2; фиксы требуют отдельного согласия. Текущий прогресс — **42/48**, осталось **6**: 8.6 и 9.1–9.5. 9.1 не закрывается по неполному/неуспешному прогону, 9.2–9.5 — по fixture tests, 8.6 — по mock signing/readonly plan.

Ответом «исправляй» оба test-only фикса 9.1-BUG1/BUG2 отдельно согласованы, исправлены и [проверены](../../../docs/mac-setup-verification.md#approved-91-fixture-corrections--2026-10-08). **9.1 закрыта 2026-10-08**: failed-binding default/production/production-race каждый ×100 PASS, affected selection production ×3 PASS; concurrent full default/production PASS (setup 2286.763/2286.729s), полный internal production race PASS (setup 4391.618s), без exclusions или race detector findings. Add-in lint/typecheck/default build и 540/540 tests, 14 workspace/package/signing mocks, полные default/production vets, crossbuild, formatting/links/strict OpenSpec PASS. Все процессы завершены. Production logic и реальные настройки не менялись; прежние FAIL сохранены отдельно. **Текущий прогресс — 43/48, осталось 5: 8.6 и 9.2–9.5**. Программная приёмка не закрывает live/public gates; signing/publication/commit/archive не выполнялись.

## 10. Approved system-path fix and Google clients — 2026-11-01

Ответом «давай» согласованы исправление false-positive `/Applications` и два новых клиента. Это пять новых задач согласованного расширения, не переименование прежнего остатка; исторические результаты выше сохраняют исходный scope. На старте расширения **43/53, осталось 10**. Реальные client configs/Keychain/service/WEF/books, установленный app и signing/publication этим программным блоком не меняются.

- [x] 10.1 Исправить нативный package preflight для точного root:admin `/Applications` `0775`, не меняя каталог и не разрешая symlink/world-writable/unknown parents; сохранить bundle/child identity checks и добавить positive/negative регрессии.
- [x] 10.2 Добавить Gemini CLI discovery/profile/policy и безопасный user-scope adapter с отдельным label, сохранением чужих JSON/JSONC settings, ownership/backup/conflict/add/remove и fixture tests.
- [x] 10.3 Добавить Antigravity discovery и adapter для current/legacy user profiles с явной ambiguity/confirmed choice, сохранением чужих настроек, distinct label и fixture tests без миграции/секретов.
- [x] 10.4 Провести оба клиента через CLI/Go workflow, native typed IPC/GUI, add-client/diagnostics/repair/uninstall и probe; проверить все 32 сочетания и совместимость существующих трёх клиентов без расширения workbook tools.
- [x] 10.5 Выполнить затронутые default/production/race и Swift fixture tests, production build/UUID/packaging, read-only startup smoke без установки; обновить user guide/release evidence, не выдавая software tests за 8.6/9.2–9.5.

10.5 завершена: финальные default/production-race integration, Swift fixtures для 32 сочетаний пяти клиентов, две воспроизводимые сборки обеих архитектур, UUID/ZIP/signing-plan и документация PASS. После ручной разблокировки Mac и ответа «готово» проверено настоящее первое окно финального arm64 bundle: все пять клиентов и ожидаемый запрет настройки из build-каталога видны, apply не выполнялся. Тестовый процесс завершён обычным Quit, существующий установленный app остался запущен и не заменялся. **48/53 выполнено, осталось 5: 8.6 и 9.2–9.5**. [Финальные результаты и архивы](../../../docs/mac-setup-verification.md#approved-applications-policy-and-google-clients--2026-11-01).

## 11. Approved desktop discovery, layout and icon build — 2026-11-01

После конкретного предложения четырёх исправлений пользователь ответил «Давай пока возьмем 3 иконку и собирай». В сборку включаются обсуждённые исправления и выбранная иконка; последующим изображением пользователь уточнил «Лист и мост» (`02-sheet-bridge.png`), светлый вариант с зелёным листом и цепочкой, без замены установленного приложения и применения реальных настроек. Это шесть новых задач после завершённого блока 10; исходный остаток 8.6/9.2–9.5 не меняется. Начало блока: **48/59, осталось 11**.

- [x] 11.1 Распознавать ChatGPT Desktop с Codex по известному alias и проверенной bundle identity; сохранить один Codex profile/internal ID, ambiguity/refusal и regression coverage.
- [x] 11.2 Распознавать Gemini Desktop с Antigravity по известному alias и проверенной bundle identity; уточнить UI-имя, сохранить независимый Gemini CLI и profile/conflict проверки.
- [x] 11.3 Исправить обнаружение штатной native installer-ссылки Claude Code с bounded path/owner/permission/identity проверками без запуска CLI и ослабления config/directory guards; positive/negative regression tests.
- [x] 11.4 Исправить top alignment, padding, status rows и focus clipping первого экрана; проверить длинные описания, маленькое/большое окно и достижимость содержимого прокруткой в Swift fixtures.
- [x] 11.5 Включить выбранную по приложенному изображению иконку «Лист и мост» в native PNG/ICNS resources, Info.plist, обе архитектуры, checksums/signing-source contract и документацию; не менять дизайн других ресурсов.
- [x] 11.6 Выполнить затронутые проверки Go/Swift/packaging, собрать и сверить новые local-test архивы, проверить read-only первое окно/обнаружение доступных клиентов и записать evidence без setup apply или замены установленного app.

Блок 11 завершён: исправлены четыре обсуждённых проблемы, включена уточнённая по изображению светлая иконка «Лист и мост». Read-only discovery на реальном Mac находит все четыре установленных клиента; final first-window/geometry, Go production integration/race, Swift fixtures, 17 package/workspace/signing mocks и две воспроизводимые сборки PASS. **54/59 выполнено; осталось 5: 8.6 и 9.2–9.5**. Старые тёмные/промежуточные ZIP не являются итоговой поставкой. [Итоговый архив и evidence](../../../docs/mac-setup-verification.md#desktop-discovery-layout-and-selected-icon--2026-11-01). Установленный app и реальные настройки не менялись.

## 12. Approved linear user flow and SSL verification correction — 2026-11-01

Пользователь согласовал четырёхшаговый сценарий, исправление SSL и уточнил: «Начать настройку», акцентная «Разрешить», «Запретить и прервать настройку», затем «Погнали». Это шесть новых задач после блока 11; начало **54/65**, исходные live/public gates 8.6/9.2–9.5 остаются открытыми. Новый программный блок не меняет текущую частичную установку, Keychain, книги или настройки клиентов и не усыновляет unknown trust outcome.

- [x] 12.1 Согласовать в OpenSpec линейные четыре шага, точные кнопки, разрешения, понятные состояния ожидания/ошибки, скрытые технические подробности и границы безопасного восстановления.
- [x] 12.2 Исправить классификацию точной native metadata `sslServer`, добавить positive/negative Swift regression vectors и проверить наблюдение без записи доверия.
- [x] 12.3 Реализовать линейный старт с одноразовым matching preview consent, отдельным SSL-действием, точными кнопками/акцентом, остановкой спиннера и корректным отказом; проверить неавторизованные/чужие preview и maintenance.
- [x] 12.4 Реализовать компактные progress/status, скрытые technical/maintenance controls, конкретный Excel activation шаг и bounded read-only проверку подключения с правдивым итогом; сохранить accessibility/layout.
- [x] 12.5 Добавить bounded redacted локальные события и пользовательский диагностический экспорт с этапами/исходами, без raw pipe data/secrets/config/workbook contents; проверить redaction и границы размера.
- [x] 12.6 Выполнить затронутые native/Go/packaging проверки, собрать новые local-test архивы с выбранной светлой иконкой, проверить окно и записать результаты; без установки, подписи, публикации и replay текущего trust intent.

Блок 12 завершён: линейные четыре шага, точные согласованные кнопки, отдельное
SSL-разрешение, компактное состояние/Details, ожидание Excel и ограниченная
диагностика реализованы. Исправлена классификация native `sslServer`; наблюдение
существующего правила проверено без записи. Native fixtures, финальные Go
production/затронутые race, vet, архивы обеих архитектур и настоящее первое окно
PASS. Отдельно согласованная правка дат старой restart-фикстуры прошла 20
повторов; ранние FAIL и восьмиминутный timeout более широкой race-выборки
сохранены в отчёте и не объявляются полной race-приёмкой. **60/65 выполнено;
остались прежние 8.6 и 9.2–9.5**. Текущая частичная установка не изменена и
не восстановлена автоматически. [Новая сборка и границы проверки](../../../docs/mac-setup-verification.md#linear-user-flow-and-native-ssl-metadata--2026-11-01).

## 13. Approved read-only status SSL observer — 2026-11-02 Moscow

После успешной реальной установки status не подключает системный SSL observer
и показывает общий отказ. Пользователь согласовал исправление и regression
fixtures без повторной установки/записи доверия; ограничение 5% снято только
для этого исправления. Начало блока **60/67**, прежние 8.6/9.2–9.5 открыты.

- [x] 13.1 Подключить default read-only native SSL observer к диагностике точной текущей установки; сохранять проверки snapshot/CA/helper/policy, отказ при смене состояния и отсутствие write/replay/ownership adoption; добавить positive/negative regression fixtures.
- [x] 13.2 Проверить затронутые Go/race/ветки CLI и новый local-test пакет, выполнить read-only наблюдение текущей установки, исследовать прежний отказ манифеста без ослабления guards; записать результаты и ограничения без замены установленного app или изменения настроек.

Блок 13 завершён: default native SSL observer подключён только для чтения,
17 negative/positive сценариев, default/production-race диагностика и CLI, vet
и Windows compile PASS. На реальной установке SSL/relay проверены, манифест
корректен, ожидается книга Excel; 26 защищённых/собственных файлов неизменны.
Native presentation корректно показывает подключение Excel. Два независимых
пакета обеих архитектур воспроизводимы. **62/67 выполнено**, прежние пять gates
остаются открытыми. [Сборка и evidence](../../../docs/mac-setup-verification.md#default-native-ssl-status-observation--2026-11-02-moscow).

Отдельно согласована ещё одна обнаруженная причина отказа status: EINTR при
read-only open/openat. Это одна новая задача, а не изменение прежних live gates;
начало расширения **62/68**.

- [x] 13.3 Добавить ограниченный EINTR retry только для открытия каталогов и файлов для чтения, сохранив no-follow/owner/mode/identity/content guards; проверить детерминированные errno vectors, существующие guard fixtures, повторные чтения реального манифеста и итоговые пакеты без записей/переустановки.

13.3 завершена после отдельного согласия: максимум восемь read-only openat
попыток только при EINTR, без retry записей/удаления и без ослабления guards.
20 errno/flag vectors, прежние client/manifest guards, default/production-race,
vet и Windows/Linux compile PASS. На реальном манифесте **3000/3000 чтений**
успешны при сохраняющихся прерываниях сырых syscall; **20/20** полных GUI status
успешны, native presentation показывает ожидание Excel. Все 26 защищённых
файлов неизменны. Две независимые итоговые сборки обеих архитектур совпадают.
**63/68 выполнено; остались прежние 8.6 и 9.2–9.5**. Установленный app не
заменялся, реальная настройка не повторялась. [Итоговый пакет и проверки](../../../docs/mac-setup-verification.md#interrupted-read-open-correction--2026-11-02-moscow).

## 14. Approved Excel WebKit bootstrap Origin correction — 2026-11-02 Moscow

Пользователь отдельно согласовал исправление двух запросов, регрессионные
проверки и новую сборку после наблюдения настоящего `Origin: null` / 403 в Excel.
Это одна новая задача; исходные пять live/public gates не меняются.

- [x] 14.1 Исправить режим bootstrap enrollment/status POST для передачи точного browser Origin при no-referrer в Excel WebKit; сохранить HTTPS/numeric-origin, no-store/omit, redirect/body/timeout и серверные authority/Origin guards; проверить регрессии и собрать обновлённые local-test пакеты без замены установленного app, изменения службы/сертификатов/клиентов или реальных ключей.

14.1 завершена: оба bootstrap POST используют CORS mode с прежним no-referrer;
точные адреса и все серверные guards сохранены. Обновлённый request-contract,
540/540 Add-in tests, lint/typecheck, production enrollment HTTP race ×3,
17 package/workspace/signing mocks и default production assets PASS. Две
независимые сборки обеих архитектур совпадают целиком; изменился только Go
payload со встроенными assets. **64/69 выполнено; прежние пять gates открыты**.
Исправленный пакет не установлен, текущая служба не перезапущена; успешное
enrollment новой сборки ещё не подтверждено. [Пакеты и evidence](../../../docs/mac-setup-verification.md#excel-webkit-bootstrap-origin-correction--2026-11-02-moscow).

Последующая отдельно согласованная живая проверка 2026-11-02: штатный
journalled перезапуск только собственной службы загрузил новые assets, свежая
пустая «Книга1» успешно прошла pairing; durable credential/session binding,
authenticated-workbook status и native «Готово» подтверждены. Owner/TLS/recovery
и client файлы сохранены. Это smoke существующей developer-установки, не чистый
профиль, две книги или фактические подключения выбранных клиентов; **64/69 и
прежние пять gates без изменений**. [Живое evidence](../../../docs/mac-setup-verification.md#approved-live-restart-and-corrected-bootstrap-smoke--2026-11-02-moscow).

## 15. Approved Add-in name and icon — 2026-11-02 Moscow

Пользователь согласовал название «Excel MCP» для надстройки/панели и ту же
светлую иконку с листом и цепочкой. Это одна новая программная задача;
существующие пять live/public gates не меняются.

- [x] 15.1 Обновить название в generic/managed manifests и taskpane, добавить локальные PNG icons 32/64 из выбранного app asset; сохранить ID/origin/storage/credentials и точное распознавание прежнего owned manifest без записи при status/no-op; проверить явное обновление, negative ownership/URL cases, embedded assets и собрать новые воспроизводимые local-test пакеты. Реальную установку/службу/профиль этим программным блоком не менять.

15.1 завершена: manifests/title/heading используют «Excel MCP», включены
локальные 32/64 PNG выбранного app icon. Точное распознавание legacy XML,
no-op и явное обновление с прежним ID, отрицательные URL/ownership cases,
default и production race ×3, bounded fuzz, 541/541 Add-in tests, lint/typecheck,
embedded PNG и 17 packaging mocks PASS. Два независимых пакета обеих архитектур
совпадают. Новая CLI только чтением проверила текущие old manifest и активную
книгу; все 15 защищённых файлов неизменны. **65/70 выполнено; пять прежних
gates открыты**. Реальное оформление ещё не обновлено и новая сборка не
установлена. [Архивы и evidence](../../../docs/mac-setup-verification.md#excel-mcp-add-in-name-and-icon--2026-11-02-moscow).

## 16. Approved warm graphite connection design — 2026-11-02 Moscow

После просмотра и уточнения макета `excel-mcp-quiet-connect.html` пользователь
дал команду «реализуй». Согласованы тёплый графит, светлые акценты шампанского,
иконка Excel, два конца одного подключения, спокойная анимация и единые маркеры
шагов. Начало **65/73**; исходные пять live/public gates сохраняются.

- [x] 16.1 Перенести оформление в нативный мастер: палитра, типографика, четыре маркера шагов, connection view по реальному состоянию; сохранить отдельное разрешение, обслуживание, доступность и bounded read-only polling.
- [x] 16.2 Перенести оформление в taskpane: локальные иконки, анимация подключения и подтверждённая transport-ready индикация, безопасное отображение имени уже обнаруженной книги; pairing-ready не считать подключением книги, сохранить credentials/bootstrap и advanced controls.
- [x] 16.3 Выполнить затронутые Add-in/native проверки и packaging, записать evidence и подготовить local-test сборку; не заменять установленное приложение/службу и не применять настройки без отдельного действия владельца.

Блок 16 завершён: **68/73**, прежние пять gates остаются открытыми. Add-in
542/542, lint/typecheck/build, native presentation/setup UI/maintenance fixtures,
14 package/signing mocks, production embedded assets и обе архитектуры PASS.
Успех не зависит от анимации; после подключения мастер продолжает проверять
связь раз в 10 секунд. Живой визуальный smoke новой версии ещё не выполнен;
сборка не установлена, служба и реальные настройки не менялись.
[Архивы и evidence](../../../docs/mac-setup-verification.md#warm-graphite-connection-design--2026-11-02-moscow).

## 17. Approved missing-Add-in continuation and native fidelity correction

Владелец согласовал исправление и сборку, отказался от реального восстановления
и перезапуска службы и уточнил единый путь «Продолжить настройку». Ограничение
5% временно снято только для завершения этого исправления и сборки. Начало
**68/76**; прежние пять live/public gates не меняются.

- [x] 17.1 Отличать точное отсутствие собственного WEF-файла от конфликта/небезопасного пути/отмены, провести узкую классификацию через Go и native IPC; добавить read-only negative/positive регрессии.
- [x] 17.2 Реализовать единое явное «Продолжить настройку» с согласованием только свежего installation-bound missing-manifest preview, без отдельного раздела восстановления; затем read-only recheck. Доработать нативные размеры/отступы/акцентную кнопку и проверить изображение настоящего AppKit view в фикстуре.
- [x] 17.3 Выполнить затронутые Go/native/packaging проверки, собрать новый local-test пакет и записать evidence; не устанавливать его, не восстанавливать реальный WEF и не перезапускать службу.

Блок 17 завершён **2026-11-03: 71/76**, остались прежние пять live/public
gates. Новые Go diagnostic/model regressions, нативные presentation/setup/
maintenance/continuation fixtures и изображения AppKit, vet, production assets,
обе архитектуры и signing-source plan PASS. Отдельно согласованная правка старого
SSL status test проверена default (0.717s); полная затронутая production-race
выборка setup (38.010s) и CLI (1.631s) PASS. Предыдущий отказ сохранён в отчёте.
Архивы v2 не изменились: финальная правка затронула только `_test.go`.
[Архивы и evidence](../../../docs/mac-setup-verification.md#missing-add-in-continuation-and-native-fidelity--2026-11-03-moscow).

## 18. Approved iterative visual fidelity — 2026-11-03 Moscow

Пользователь указал расхождения между утверждённым макетом и нативным снимком
и поручил исправлять итерациями до устранения. Это оформление и визуальная
проверка текущего приложения; функциональные согласия и реальная установка
сохраняются. Исходный HTML-макет не меняется. Начало **71/79**.

- [x] 18.1 Сопоставить утверждённый макет и нативные состояния одного смысла; перенести геометрию колонок, типографику, двухстрочный заголовок, полную ширину основной кнопки, подписи, маркеры шагов и поверхности.
- [x] 18.2 Выполнить несколько циклов нативного render/inspect/correct для waiting/connected/missing; сохранить изображения и размеры каждого цикла, проверить layout/accessibility/consent/continuation regressions.
- [x] 18.3 Собрать обе архитектуры, проверить артефакты и зафиксировать итог сравнения с макетом; не устанавливать приложение и не менять службу, книги или настройки.

Блок 18 завершён: **74/79**, прежние пять gates открыты. Четыре нативные
итерации исправили размеры/иерархию, центрирование текста со стрелкой, скрытые
интервалы, точные круглые маркеры, градиент и значок цепочки. Финальные три
AppKit изображения просмотрены; presentation/setup/maintenance/continuation
fixtures, 14 packaging/signing mocks, embedded production assets, обе
архитектуры, ZIP и read-only signing-source plan PASS. Пакеты v3 подготовлены,
реальные установка/служба/Excel не менялись. Это визуальная проверка AppKit
на фикстурах и сравнение с размерами исходного макета, не новая живая приёмка.
[Изображения, размеры и пакеты](../../../docs/mac-setup-verification.md#iterative-native-visual-fidelity--2026-11-03-moscow).

## 19. Approved current service and guided Excel activation — 2026-11-03

Владелец согласовал проверку актуальности панели/иконок, обновление только своей
службы и последовательное сопровождение перезапуска/открытия Excel. Начало
74/83; прежние пять live/public gates не меняются. Первое открытие надстройки
остаётся явным действием пользователя; книги не закрываются автоматически.

- [x] 19.1 Сравнить отдаваемые службой HTML/локальные assets с текущей embedded сборкой через bounded CA-verified read-only observation; различать устаревшие/отсутствующие ресурсы и недоступную проверку, не объявлять старую панель готовой.
- [x] 19.2 Подключить узкое installation-bound обновление собственной работающей службы через fresh typed consent и существующие journalled stop/start, сохранив unknown outcomes и все guards; после успеха повторить read-only проверку.
- [x] 19.3 Провести пользователя через сохранение книг, самостоятельное закрытие Excel, его открытие и явный выбор Excel MCP; не считать запуск приложения подключением, сохранить простой интерфейс и проверить переходы нативными фикстурами.
- [x] 19.4 Выполнить затронутые Go/Swift/production/packaging проверки, собрать local-test пакет и записать evidence; реальные служба/Excel/книги не меняются при программной проверке.

Блок 19 завершён: **78/83**, прежние пять live/public gates открыты. Проверка
актуальности assets, отдельное fresh restart согласие и guided Excel flow
проверены Go production/race и native fixtures; обе архитектуры, embedded
assets, ZIP, typecheck/vet/Windows compile и strict OpenSpec PASS. На реальной
установке только прочитан outdated status и получен/отклонён restart preview.
Финальный app не установлен, служба не перезапущена, книги не менялись.
[Архивы и evidence](../../../docs/mac-setup-verification.md#guided-service-update-and-excel-activation--2026-11-03-moscow).

## 20. Clear user paths — 2026-12-27

Владелец попросил исправить основные пути пользователя целиком.

- [x] 20.1 Отделить первую настройку от главного экрана с состоянием Excel, книги и помощников; не показывать готовность без работающего помощника.
- [x] 20.2 Свести починку связи к одной кнопке «Починить подключение», выбирающей действие только по свежей диагностике; SSL-доверие и удаление остаются отдельными решениями.
- [x] 20.3 Убрать тупики и противоречия: истёкшее приглашение, частичное удаление, отмена, добавление приложения без перезапуска Excel.
- [x] 20.4 Панель: последнее действие помощника, подтверждение отключения, понятные сообщения.
- [x] 20.5 MCP: `details.reason`, следующий шаг в тексте ошибки и server instructions без изменения кодов.

Проверено только программно, на фикстурах. Установленное приложение, служба и
Excel не менялись; живые gates остаются открытыми.

## 21. Fixes after the path review — 2026-12-27

Владелец согласовал исправления по итогам повторного прохода («Начинай исправления»).

- [x] 21.1 Отказ в окне macOS без изменения сертификата закрывается как «не применено»; настройку можно продолжить. Неясный исход остаётся для ручного разбора.
- [x] 21.2 Незаконченная настройка показывается как незаконченная, а не как неработающая служба; истёкшее приглашение не показывается при подключённой книге.
- [x] 21.3 Панель: «Подключить заново» заменяет отклонённый ключ только по нажатию и только при новом приглашении.
- [x] 21.4 Панель предупреждает о прежних значениях на скрытом листе и удаляет их после отдельного подтверждения; указан срок отмены.
- [x] 21.5 Тексты: доступ помощника к книге, пароль и сертификат, запрос подтверждения без обещания защиты.
- [x] 21.6 Последний шаг копирует вопрос для помощника; удаление оформлено как опасное; фоновая проверка не трогает кнопки и фокус.

Проверено программно и на снимках экранов. Живой Excel, окно macOS, установленное
приложение и служба не затрагивались; живые gates остаются открытыми.

## 22. Перенос согласованного прототипа — 2026-12-27

Владелец утвердил `docs/design/flow-prototype/index.html` («Переносим»).

- [x] 22.1 Отчёт для окна владельца содержит ограниченный список открытых книг; имена не попадают в журналы.
- [x] 22.2 Панель Excel: светлая и тёмная тема, только нужные человеку сообщения, служебное под кнопкой с жуком.
- [x] 22.3 Мастер: без «Подробностей», инструменты внизу окна, книги и помощники построчно, «Показать ещё N», тема следует macOS.
- [x] 22.4 Последний шаг показывает пример сообщения для любого подключённого помощника; кнопка копирования второстепенная.
- [x] 22.5 Журнал сохраняется текстовым `.log` без имён книг, ключей и содержимого настроек.

Проверено программно и на снимках экранов. Живой Excel, окно macOS, установленное
приложение и служба не затрагивались; живые gates остаются открытыми.

## 23. Исправления после живого запуска — 2026-12-27

Владелец установил сборку и сообщил о проблемах.

- [x] 23.1 «Отключить эту книгу» отключает только текущую книгу и не удаляет общий ключ; возврат одним нажатием.
- [x] 23.2 Удаление общего ключа перенесено под кнопку с жуком; вопрос закрывается после ответа, последствия названы.
- [x] 23.3 Сообщения о новом приглашении говорят, что Excel нужно полностью перезапустить.
- [x] 23.4 Итог проверки стоит под строками состояния; окно 900 точек вмещает нижние кнопки в одну строку.
- [x] 23.5 Пробный запуск команды не регистрируется в службе и не будит её.
- [x] 23.6 Мастер видит, что открытая панель получила отказ, и предлагает починку или перезапуск Excel; срок приглашения показан; остальные панели сами подхватывают сохранённый ключ.

## 24. Подключение по коду — 2026-12-27

Владелец согласовал: «Сделай с кодом».

- [x] 24.1 Служба: просьба панели в памяти, код, одобрение только владельцем и только для точной пары «отпечаток и код».
- [x] 24.2 Панель: крупный код вместо тупика, сама подключается после одобрения; удалённый ключ возвращается тем же путём.
- [x] 24.3 Мастер: «Excel просит подключиться», код и одна кнопка «Подключить»; перезапуск Excel не нужен.
- [ ] 24.4 Проверка владельцем в живом Excel.

## 25. Быстрое возвращение связи — 2026-12-28

Владелец согласовал: «Делай все четыре».

- [x] 25.1 Открытие приложения не перезапускает службу, если она отвечает и это та же программа.
- [x] 25.2 Панель первую минуту после обрыва проверяет службу не реже чем раз в 1,5 секунды, без мигания текста.
- [x] 25.3 Окно мастера в первую минуту после запуска и при обрыве обновляется каждые 2 секунды.
- [x] 25.4 После замены приложения остановленная служба регистрируется заново, без отказа macOS и паузы 30 секунд.
- [ ] 25.5 Проверка владельцем: обновление приложения при открытом Excel.
