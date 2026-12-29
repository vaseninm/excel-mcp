# Карта экранов мастера Excel MCP

Выгружено **125 состояний** текущего интерфейса. На каждом обычный вид и «Подробности»; отдельно сохранена полная высота. Данные тестовые.

## Основной путь

1. Открытие → проверка приложения → поиск Excel и клиентов → выбор приложений.
2. «Начать настройку» → свежий план → подготовка → отдельное разрешение macOS → выполнение шагов.
3. Подключение Excel: закрыть Excel → открыть Excel → открыть панель в нужной книге → получить свежие подтверждения.
4. Готовность: показывается после проверки локального состояния, HTTPS, системного SSL-доверия, службы, ресурсов панели, манифеста и книги.
5. «Подробнее» открывает диагностику и обслуживание. Можно добавить клиентов, обновить приглашение, восстановить один ресурс или удалить установку.

## Независимые ветви

- Нет Excel / клиента / подтверждённого профиля → уточнение или повторная проверка.
- Существующая установка → свежая диагностика; при отсутствии манифеста — добавление надстройки; при старых ресурсах панели — обновление службы.
- Истёкшее приглашение → отдельный план обновления приглашения; настройки работающего клиента автоматически не меняются.
- Ошибка / отмена → проверка сохранившихся шагов, без автоматического повтора.
- Восстановление → новый план одного ресурса → отдельное подтверждение → результат → повторная диагностика.
- Удаление → план → отдельное удаление SSL-доверия при необходимости → отдельное решение о recovery → полный или частичный результат.

## Где находится логика

- `source/WizardPresentation.swift`: состояния, переходы, готовность Excel, обработка ошибок и согласий.
- `source/WizardWindow.swift`: отображение, кнопки, выбор клиентов, дополнительные условия и запуск действий.
- `source/WizardWire.swift`: допустимые состояния и причины диагностики, разбор сообщений.
- `source/WizardMaintenance.swift`: планы обслуживания, 29 ресурсных операций и подтверждения удаления.
- `source/WizardProcessBridge.swift`: порядок сообщений, согласования, завершение процесса, отмена.

## Наблюдения для обсуждения рефакторинга

- Пять внутренних страниц (`clients`, `changes`, `setup`, `activation`, `status`) отображаются как четыре пользовательских шага. Несколько разных ветвей используют один шаг.
- Проверка состояния при обычном запуске сначала переводит модель на страницу выбора приложений; фоновая проверка обрабатывается иначе.
- Заголовок сначала определяется моделью представления, затем может заменяться внутри `render()`. Получается несколько мест, задающих смысл одного экрана.
- `render()` вызывает наблюдение процессов Excel, которое меняет модель. Отображение и переходы состояния связаны.
- Общий экран «Готово» определяется готовностью Excel. Ошибки диагностики клиента могут сосуществовать с ним и быть видимы только в подробностях; это отдельно показано в диагностических вариантах.
- Планы, результаты и согласия обслуживания используют одну страницу с разными наборами кнопок и подтверждений.
- Эти пункты — материал для согласования. Продуктовая логика при выгрузке не менялась.

## Границы выгрузки

Изображения получены из реального AppKit-рендерера с синтетическими сообщениями. Временная экспортная копия имитирует флаги занятости и ожидания согласия, чтобы показать кнопки без запуска дочерних процессов. Исходники приложения сохранены отдельно без этих изменений. Планы первой установки в обычном потоке могут быть кратковременными; в ручном/расширенном потоке они доступны для просмотра.

Не воспроизводились системные окна пароля/Keychain, выбора путей, сохранения файла и рабочие окна Excel. Они не являются экранами самого мастера. Комбинации клиентов, не меняющие структуру экрана, представлены типовыми вариантами.

## Каталог

| ID | Экран | Внутренняя страница | Шаг | Условие |
|---|---|---|---|---|
| [discovery-busy](screens/discovery-busy.png) | Поиск приложений | `clients` | 1 | Открытие мастера → setup status |
| [setup-preparing](screens/setup-preparing.png) | Подготовка настройки | `setup` | 2 | Начать настройку → получение плана |
| [setup-00](screens/setup-00.png) | Выбор приложений | `clients` | 1 | setup status, fixture 0 |
| [setup-01](screens/setup-01.png) | Клиент не найден | `clients` | 1 | setup status, fixture 1 |
| [setup-02](screens/setup-02.png) | Excel не найден | `clients` | 1 | setup status, fixture 2 |
| [setup-03](screens/setup-03.png) | Неоднозначный профиль | `clients` | 1 | setup status, fixture 3 |
| [setup-04](screens/setup-04.png) | Незавершённая настройка | `status` | 2 | setup status, fixture 4 |
| [setup-05](screens/setup-05.png) | Неподходящее расположение | `clients` | 1 | setup status, fixture 5 |
| [setup-06](screens/setup-06.png) | План первой установки | `changes` | 2 | setup apply, fixture 6 |
| [setup-07](screens/setup-07.png) | План продолжения | `changes` | 2 | setup apply, fixture 7 |
| [setup-08](screens/setup-08.png) | Добавление клиентов | `changes` | 2 | setup apply, fixture 8 |
| [setup-09](screens/setup-09.png) | План с обновлённым TLS | `changes` | 2 | setup apply, fixture 9 |
| [setup-10](screens/setup-10.png) | План с заменённым CA | `changes` | 2 | setup apply, fixture 10 |
| [setup-11](screens/setup-11.png) | Без выбранных клиентов | `changes` | 2 | setup apply, fixture 11 |
| [setup-12](screens/setup-12.png) | Изменений не требуется | `changes` | 2 | setup apply, fixture 12 |
| [setup-13](screens/setup-13.png) | Существующие настройки | `changes` | 2 | setup apply, fixture 13 |
| [advanced-profiles](screens/advanced-profiles.png) | Выбор профилей и путей | `clients` | 1 | Подробнее → дополнительные настройки |
| [activation-waiting](screens/activation-waiting.png) | Открыть панель Excel MCP | `activation` | 3 | Свежий отчёт состояния / наблюдение процесса Excel |
| [activation-connected](screens/activation-connected.png) | Книга на связи | `status` | 4 | Свежий отчёт состояния / наблюдение процесса Excel |
| [activation-missing](screens/activation-missing.png) | Добавление отсутствующей надстройки | `status` | 2 | Свежий отчёт состояния / наблюдение процесса Excel |
| [activation-update](screens/activation-update.png) | Обновление панели | `activation` | 3 | Свежий отчёт состояния / наблюдение процесса Excel |
| [activation-restart](screens/activation-restart.png) | Закрыть Excel | `activation` | 3 | Свежий отчёт состояния / наблюдение процесса Excel |
| [activation-open-excel](screens/activation-open-excel.png) | Открыть Excel заново | `activation` | 3 | Свежий отчёт состояния / наблюдение процесса Excel |
| [codex-configured](screens/codex-configured.png) | Codex: configured | `status` | 4 | Проверка конфигурации / сведений о подключениях |
| [codex-conflict](screens/codex-conflict.png) | Codex: conflict | `status` | 4 | Проверка конфигурации / сведений о подключениях |
| [codex-not-tested](screens/codex-not-tested.png) | Codex: not-tested | `status` | 4 | Проверка конфигурации / сведений о подключениях |
| [codex-failed](screens/codex-failed.png) | Codex: failed | `status` | 4 | Проверка конфигурации / сведений о подключениях |
| [diagnostic-application-location](screens/diagnostic-application-location.png) | APPLICATION_LOCATION | `status` | 2 | Диагностическая причина: APPLICATION_LOCATION |
| [diagnostic-args-conflict](screens/diagnostic-args-conflict.png) | ARGS_CONFLICT | `status` | 4 | Диагностическая причина: ARGS_CONFLICT |
| [diagnostic-assets-outdated](screens/diagnostic-assets-outdated.png) | ASSETS_OUTDATED | `activation` | 3 | Диагностическая причина: ASSETS_OUTDATED |
| [diagnostic-binary-unavailable](screens/diagnostic-binary-unavailable.png) | BINARY_UNAVAILABLE | `status` | 4 | Диагностическая причина: BINARY_UNAVAILABLE |
| [diagnostic-certificate-imported-only](screens/diagnostic-certificate-imported-only.png) | CERTIFICATE_IMPORTED_ONLY | `activation` | 3 | Диагностическая причина: CERTIFICATE_IMPORTED_ONLY |
| [diagnostic-check-failed](screens/diagnostic-check-failed.png) | CHECK_FAILED | `status` | 2 | Диагностическая причина: CHECK_FAILED |
| [diagnostic-check-unavailable](screens/diagnostic-check-unavailable.png) | CHECK_UNAVAILABLE | `status` | 4 | Диагностическая причина: CHECK_UNAVAILABLE |
| [diagnostic-client-disabled](screens/diagnostic-client-disabled.png) | CLIENT_DISABLED | `status` | 4 | Диагностическая причина: CLIENT_DISABLED |
| [diagnostic-client-status-invalid](screens/diagnostic-client-status-invalid.png) | CLIENT_STATUS_INVALID | `status` | 4 | Диагностическая причина: CLIENT_STATUS_INVALID |
| [diagnostic-client-status-unavailable](screens/diagnostic-client-status-unavailable.png) | CLIENT_STATUS_UNAVAILABLE | `status` | 4 | Диагностическая причина: CLIENT_STATUS_UNAVAILABLE |
| [diagnostic-command-conflict](screens/diagnostic-command-conflict.png) | COMMAND_CONFLICT | `status` | 4 | Диагностическая причина: COMMAND_CONFLICT |
| [diagnostic-config-invalid](screens/diagnostic-config-invalid.png) | CONFIG_INVALID | `status` | 4 | Диагностическая причина: CONFIG_INVALID |
| [diagnostic-config-unavailable](screens/diagnostic-config-unavailable.png) | CONFIG_UNAVAILABLE | `status` | 4 | Диагностическая причина: CONFIG_UNAVAILABLE |
| [diagnostic-effects-pending](screens/diagnostic-effects-pending.png) | EFFECTS_PENDING | `status` | 2 | Диагностическая причина: EFFECTS_PENDING |
| [diagnostic-identity-conflict](screens/diagnostic-identity-conflict.png) | IDENTITY_CONFLICT | `status` | 2 | Диагностическая причина: IDENTITY_CONFLICT |
| [diagnostic-manifest-missing](screens/diagnostic-manifest-missing.png) | MANIFEST_MISSING | `status` | 2 | Диагностическая причина: MANIFEST_MISSING |
| [diagnostic-no-client-observation](screens/diagnostic-no-client-observation.png) | NO_CLIENT_OBSERVATION | `status` | 4 | Диагностическая причина: NO_CLIENT_OBSERVATION |
| [diagnostic-no-workbook](screens/diagnostic-no-workbook.png) | NO_WORKBOOK | `activation` | 3 | Диагностическая причина: NO_WORKBOOK |
| [diagnostic-runtime-invalid](screens/diagnostic-runtime-invalid.png) | RUNTIME_INVALID | `status` | 2 | Диагностическая причина: RUNTIME_INVALID |
| [diagnostic-runtime-missing](screens/diagnostic-runtime-missing.png) | RUNTIME_MISSING | `status` | 2 | Диагностическая причина: RUNTIME_MISSING |
| [diagnostic-runtime-unavailable](screens/diagnostic-runtime-unavailable.png) | RUNTIME_UNAVAILABLE | `status` | 4 | Диагностическая причина: RUNTIME_UNAVAILABLE |
| [diagnostic-state-access](screens/diagnostic-state-access.png) | STATE_ACCESS | `status` | 2 | Диагностическая причина: STATE_ACCESS |
| [diagnostic-state-busy](screens/diagnostic-state-busy.png) | STATE_BUSY | `status` | 2 | Диагностическая причина: STATE_BUSY |
| [diagnostic-state-changed](screens/diagnostic-state-changed.png) | STATE_CHANGED | `status` | 2 | Диагностическая причина: STATE_CHANGED |
| [diagnostic-state-invalid](screens/diagnostic-state-invalid.png) | STATE_INVALID | `status` | 2 | Диагностическая причина: STATE_INVALID |
| [diagnostic-state-unavailable](screens/diagnostic-state-unavailable.png) | STATE_UNAVAILABLE | `status` | 2 | Диагностическая причина: STATE_UNAVAILABLE |
| [diagnostic-transport-conflict](screens/diagnostic-transport-conflict.png) | TRANSPORT_CONFLICT | `status` | 4 | Диагностическая причина: TRANSPORT_CONFLICT |
| [ssl-permission](screens/ssl-permission.png) | Разрешение macOS | `setup` | 2 | Согласие / отказ в отдельном SSL-разрешении |
| [ssl-allow](screens/ssl-allow.png) | Выполнение после разрешения | `setup` | 2 | Согласие / отказ в отдельном SSL-разрешении |
| [ssl-deny](screens/ssl-deny.png) | Прерывание после запрета | `setup` | 2 | Согласие / отказ в отдельном SSL-разрешении |
| [ssl-denied-result](screens/ssl-denied-result.png) | Настройка прервана пользователем | `status` | 2 | Согласие / отказ в отдельном SSL-разрешении |
| [invitation-issued](screens/invitation-issued.png) | Приглашение выдано | `activation` | 3 | Обновить подключение Excel → завершение / истечение срока |
| [invitation-expired](screens/invitation-expired.png) | Приглашение истекло | `activation` | 3 | Обновить подключение Excel → завершение / истечение срока |
| [add-clients](screens/add-clients.png) | Добавить приложения к существующей установке | `clients` | 1 | Готово → Подробнее → Добавить клиентов |
| [pair-preview](screens/pair-preview.png) | План обновления приглашения Excel | `changes` | 2 | Обновить подключение Excel → свежий предпросмотр |
| [uninstalled-retained](screens/uninstalled-retained.png) | Удаление завершено: recovery сохранены | `status` | 2 | Подтверждённый итог удаления |
| [uninstalled-erased](screens/uninstalled-erased.png) | Удаление завершено: recovery удалены | `status` | 2 | Подтверждённый итог удаления |
| [result-metadata-reconciled](screens/result-metadata-reconciled.png) | metadata-reconciled | `status` | 2 | Итог отдельного шага обслуживания |
| [result-cancelled](screens/result-cancelled.png) | cancelled | `status` | 2 | Итог отдельного шага обслуживания |
| [result-resource-step-completed-reevaluate](screens/result-resource-step-completed-reevaluate.png) | resource-step-completed-reevaluate | `status` | 2 | Итог отдельного шага обслуживания |
| [operation-00](screens/operation-00.png) | status | `activation` | 3 | setup status → status |
| [operation-01](screens/operation-01.png) | Этап: Защищённое состояние и HTTPS | `setup` | 2 | setup apply → progress |
| [operation-02](screens/operation-02.png) | Этап: Отдельное согласие SSL | `setup` | 2 | setup apply → progress |
| [operation-03](screens/operation-03.png) | Этап: SSL-доверие | `setup` | 2 | setup apply → progress |
| [operation-04](screens/operation-04.png) | Этап: Файлы автозапуска | `setup` | 2 | setup apply → progress |
| [operation-05](screens/operation-05.png) | Этап: Запуск relay | `setup` | 2 | setup apply → progress |
| [operation-06](screens/operation-06.png) | Этап: Надстройка и приглашение | `setup` | 2 | setup apply → progress |
| [operation-07](screens/operation-07.png) | Этап: Настройки клиентов | `setup` | 2 | setup apply → progress |
| [operation-08](screens/operation-08.png) | Этап: Ожидание активации | `activation` | 3 | setup apply → configured-waiting-for-activation |
| [operation-09](screens/operation-09.png) | Подтвердить точный план | `changes` | 2 | setup uninstall → preview |
| [operation-10](screens/operation-10.png) | Удалить точное SSL-доверие | `changes` | 2 | setup uninstall → ssl-removal-approval |
| [operation-11](screens/operation-11.png) | Удалить recovery-данные | `changes` | 2 | setup uninstall → recovery-erase-approval |
| [operation-12](screens/operation-12.png) | Восстановить собственный plist | `changes` | 2 | setup repair → resource-preview / missing-plist |
| [operation-13](screens/operation-13.png) | Завершить подтверждённое владение ресурсом | `changes` | 2 | setup repair → resource-preview / complete-plist-ownership |
| [operation-14](screens/operation-14.png) | Восстановить запись клиента | `changes` | 2 | setup repair → resource-preview / missing-client-entry |
| [operation-15](screens/operation-15.png) | Завершить подтверждённое владение ресурсом | `changes` | 2 | setup repair → resource-preview / complete-client-ownership |
| [operation-16](screens/operation-16.png) | Восстановить надстройку | `changes` | 2 | setup repair → resource-preview / missing-manifest |
| [operation-17](screens/operation-17.png) | Завершить подтверждённое владение ресурсом | `changes` | 2 | setup repair → resource-preview / complete-manifest-ownership |
| [operation-18](screens/operation-18.png) | Продолжить записанный этап надстройки | `changes` | 2 | setup repair → resource-preview / continue-early-manifest |
| [operation-19](screens/operation-19.png) | Восстановить точную отсутствующую папку | `changes` | 2 | setup repair → resource-preview / missing-launchagents-directory |
| [operation-20](screens/operation-20.png) | Восстановить точную отсутствующую папку | `changes` | 2 | setup repair → resource-preview / missing-client-directory |
| [operation-21](screens/operation-21.png) | Восстановить точную отсутствующую папку | `changes` | 2 | setup repair → resource-preview / missing-wef-directory |
| [operation-22](screens/operation-22.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-file |
| [operation-23](screens/operation-23.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-repair-file |
| [operation-24](screens/operation-24.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-trust |
| [operation-25](screens/operation-25.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-client-directory |
| [operation-26](screens/operation-26.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-wef-directory |
| [operation-27](screens/operation-27.png) | Завершить подтверждённое владение ресурсом | `changes` | 2 | setup repair → resource-preview / complete-recorded-file |
| [operation-28](screens/operation-28.png) | Завершить подтверждённое владение ресурсом | `changes` | 2 | setup repair → resource-preview / complete-early-service-file |
| [operation-29](screens/operation-29.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-service |
| [operation-30](screens/operation-30.png) | Подготовить замену просроченного CA | `changes` | 2 | setup repair → resource-preview / prepare-anchor |
| [operation-31](screens/operation-31.png) | Завершить подготовку CA | `changes` | 2 | setup repair → resource-preview / continue-anchor-bundle |
| [operation-32](screens/operation-32.png) | Отдельное SSL-согласие | `changes` | 2 | setup repair → resource-preview / approve-anchor-ssl |
| [operation-33](screens/operation-33.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-anchor-ssl |
| [operation-34](screens/operation-34.png) | Выбрать подготовленный CA | `changes` | 2 | setup repair → resource-preview / select-anchor |
| [operation-35](screens/operation-35.png) | Сверить выбор CA | `changes` | 2 | setup repair → resource-preview / continue-anchor-selection |
| [operation-36](screens/operation-36.png) | Запустить собственный relay | `changes` | 2 | setup repair → resource-preview / start-owned-anchor |
| [operation-37](screens/operation-37.png) | Удалить точное старое SSL-доверие | `changes` | 2 | setup repair → resource-preview / remove-historical-trust |
| [operation-38](screens/operation-38.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-historical-trust |
| [operation-39](screens/operation-39.png) | Классифицировать записанный исход | `changes` | 2 | setup repair → resource-preview / classify-enrollment |
| [operation-40](screens/operation-40.png) | Завершить подтверждённую публикацию приглашения | `changes` | 2 | setup repair → resource-preview / continue-enrollment |
| [partial](screens/partial.png) | Частичное удаление | `status` | 2 | Частичный результат обслуживания |
| [resource-review](screens/resource-review.png) | Проверка ресурсов перед восстановлением | `status` | 2 | Частичный результат обслуживания |
| [error-unsafeApplication](screens/error-unsafeApplication.png) | unsafeApplication | `status` | 2 | Ошибка встроенного процесса: unsafeApplication |
| [error-invalidRequest](screens/error-invalidRequest.png) | invalidRequest | `status` | 2 | Ошибка встроенного процесса: invalidRequest |
| [error-launch](screens/error-launch.png) | launch | `status` | 2 | Ошибка встроенного процесса: launch |
| [error-protocolViolation](screens/error-protocolViolation.png) | protocolViolation | `status` | 2 | Ошибка встроенного процесса: protocolViolation |
| [error-input](screens/error-input.png) | input | `status` | 2 | Ошибка встроенного процесса: input |
| [error-timeout](screens/error-timeout.png) | timeout | `status` | 2 | Ошибка встроенного процесса: timeout |
| [error-childFailed](screens/error-childFailed.png) | childFailed | `status` | 2 | Ошибка встроенного процесса: childFailed |
| [error-timeout-stopping](screens/error-timeout-stopping.png) | Тайм-аут: процесс ещё останавливается | `status` | 2 | Ошибка уже показана; завершение собственного процесса ещё не получено |
| [terminal-checking](screens/terminal-checking.png) | Завершение проверки | `clients` | 1 | Получен итоговый отчёт; ожидается завершение процесса |
| [cancelled-result](screens/cancelled-result.png) | Настройка отменена: процесс завершён | `clients` | 1 | Подтверждённая отмена без автоматического отката |
| [ssl-removal-acknowledged](screens/ssl-removal-acknowledged.png) | Удаление SSL-доверия: подтверждение отмечено | `changes` | 2 | Отметки подтверждения → доступность окончательной кнопки |
| [erase-acknowledged](screens/erase-acknowledged.png) | Удаление recovery: все подтверждения отмечены | `changes` | 2 | Отметки подтверждения → доступность окончательной кнопки |
| [cancellation](screens/cancellation.png) | Отмена с проверкой оставшихся изменений | `status` | 2 | Отмена собственного setup-процесса |
| [move-application](screens/move-application.png) | move-application | `clients` | 1 | Проверка пакета до запуска процесса |
| [unsafe-package](screens/unsafe-package.png) | unsafe-package | `clients` | 1 | Проверка пакета до запуска процесса |
