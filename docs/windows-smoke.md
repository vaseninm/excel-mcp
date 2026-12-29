# Windows smoke test (требуется Windows test host)

Ручной путь без установщика. Проверка установщика и мастера описана в [windows-setup.md](windows-setup.md).

Это процедура будущей проверки, а не свидетельство её прохождения. Cross-build `windows/amd64` выполнен на Mac; реальная Windows-среда, Excel, WebView, TLS trust и filesystem ACL ещё не проверены. Работайте только с временной тестовой книгой без пользовательских данных.

## Подготовка

1. Зафиксируйте Windows build, версию Excel, Office.js и версию WebView2. Перенесите `.build/release/windows-amd64/excel-live-mcp.exe`, `addin/manifest.xml` и `NOTICE`. Сверьте SHA-256 бинарника с `.build/release/manifest.json` на Windows.
2. Подготовьте доверенный для текущего пользователя Windows сертификат `localhost` и private key. Не импортируйте CA/сертификат в trust store без явного решения владельца машины. Запишите, как был установлен trust и как его удалить после теста.
3. Убедитесь, что `127.0.0.1:3000` свободен. Не меняйте manifest на HTTP. Для sideload манифеста в Excel for Windows используйте тестовый trusted shared-folder catalog по [инструкции Microsoft](https://learn.microsoft.com/en-us/office/dev/add-ins/testing/create-a-network-shared-folder-catalog-for-task-pane-and-content-add-ins). Этот способ предназначен для тестирования, не для production deployment.

## Проверка

1. Запустите `excel-live-mcp.exe help`, затем `excel-live-mcp.exe init --state-dir <private-state>` и `excel-live-mcp.exe serve --tls-cert <cert> --tls-key <key> --state-dir <private-state>`; проверьте, что бинарник не требует Node/Python или каталога `addin/dist`, а HTTPS `https://localhost:3000/health` отвечает.
2. Выполните `excel-live-mcp.exe pairing show --state-dir <private-state>` вручную, введите secret в Add-in. Не сохраняйте secret в отчёте. Проверьте, что повторная команда показывает тот же secret и что доступ к state ограничен текущим пользователем.
3. Откройте временную книгу, sideload Add-in и дождитесь connected state. Запустите `excel-live-mcp.exe doctor --manifest <manifest> --state-dir <private-state>` (при частной CA также `--tls-ca <ca.pem>`). Все проверки должны получить `PASS`.
4. Подключите отдельный MCP stdio client через `excel-live-mcp.exe mcp --state-dir <private-state>`; проверьте `list_workbooks`, `switch_workbook`, `get_workbook_context`, `get_selection` и `get_range`. Убедитесь, что отсутствующие в CLI инструменты не показаны в `tools/list`.
5. В тестовой книге запишите одну константу через `set_range` с новым `operation_id`, прочитайте её через `get_range`, проверьте `get_operation_status` и, **только если ответ дал `restore_supported: true`**, попробуйте `restore_operation`. Сверьте Excel глазами. При `unknown` не повторяйте mutation.
6. Откройте вторую временную книгу и Add-in отдельно; проверьте различающиеся session ids и отсутствие переадресации после `switch_workbook`. Перезапустите только `mcp` subprocess: выбор должен сброситься. После закрытия тестов штатно остановите `serve` и удалите тестовые данные/регистрацию Add-in по правилам тестовой машины.

Отчёт должен содержать версии, SHA-256, результат каждого шага, ошибки/скриншоты **без** секретов и данных не-тестовой книги, отклонения capability и способ cleanup. Непройденный шаг оставляет Windows platform status неподтверждённым; успешный smoke test не заменяет полный Mac acceptance suite.
