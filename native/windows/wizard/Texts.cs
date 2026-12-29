using System.Collections.Generic;

namespace ExcelMcp.Setup
{
    // Every code of the engine has its words here; a test compares both lists.
    internal static class Texts
    {
        private static readonly Dictionary<string, string> Problems = new Dictionary<string, string>
        {
            { "BUSY", "Другая настройка Excel MCP ещё не закончилась. Подождите немного и повторите." },
            { "CERTIFICATE_CONSENT", "Без сертификата Excel не откроет панель. Отметьте согласие и повторите." },
            { "CERTIFICATE_DECLINED", "Вы отказались от изменения сертификата. Повторите и выберите «Да» в окне Windows." },
            { "CERTIFICATE_EXPIRED", "Срок сертификата закончился. Удалите Excel MCP в параметрах Windows и установите снова." },
            { "CERTIFICATE_EXPIRES_SOON", "Срок сертификата скоро закончится. Удалите Excel MCP в параметрах Windows и установите снова." },
            { "CERTIFICATE_STORE", "Windows не дала изменить список сертификатов. На рабочем компьютере это может запрещать администратор." },
            { "CERTIFICATE_UNTRUSTED", "Windows не доверяет сертификату Excel MCP, поэтому панель не откроется." },
            { "CLIENT_CHOICE", "Найдено несколько файлов настроек. Выберите тот, которым вы пользуетесь." },
            { "CLIENT_ENTRY_FOREIGN", "Запись excel-live-mcp в настройках создана не этой установкой или изменена вручную. Мы её не трогали: проверьте или удалите её сами." },
            { "CLIENT_ENTRY_MISSING", "Запись Excel MCP пропала из настроек." },
            { "CLIENT_FILE", "Не удалось прочитать или записать файл настроек. Проверьте доступ к нему." },
            { "CLIENT_FILE_CHANGED", "Приложение изменило свои настройки во время записи. Закройте его и повторите." },
            { "CLIENT_FILE_UNREADABLE", "В файле настроек есть ошибка, поэтому мы его не меняли. Исправьте файл и повторите." },
            { "CLIENT_MISSING", "Приложение не найдено на этом компьютере." },
            { "CLIENT_RESTRICTED", "Настройки приложения запрещают добавлять серверы MCP." },
            { "COMMAND_CHECK", "Команда для ассистентов не запустилась. Возможно, её остановила защита Windows или антивирус." },
            { "EXCEL_MISSING", "Не найден настольный Excel. Установите Excel из Microsoft 365." },
            { "EXCEL_OLD", "Эта версия Excel слишком старая. Обновите Microsoft 365." },
            { "INVALID_REQUEST", "Список приложений изменился. Обновите окно и повторите." },
            { "MANAGED_BY_COMPANY", "Списком серверов MCP управляет ваша организация." },
            { "PANEL_CHANGED", "Панель запросила новый код. Сверьте его ещё раз." },
            { "PANEL_CONNECT", "Не удалось подключить панель. Нажмите «Починить подключение»." },
            { "PANEL_FILE", "Не удалось записать файл надстройки." },
            { "PANEL_INVITATION", "Служба не выдала приглашение для панели. Повторите через минуту." },
            { "PANEL_REGISTER", "Надстройка не подключена к Excel." },
            { "PORT_UNAVAILABLE", "Не нашлось свободного локального порта." },
            { "PROFILE_REVIEW", "Папка настроек приложения указана в сети или с ошибкой. Такое расположение не поддерживается." },
            { "PROGRAM_MISSING", "Не хватает файлов программы. Запустите установщик ещё раз." },
            { "SERVICE_AUTOSTART", "Служба Excel MCP не запускается вместе с Windows." },
            { "SERVICE_NOT_READY", "Служба Excel MCP не отвечает." },
            { "SERVICE_PORT_BUSY", "Локальный порт Excel MCP заняла другая программа. Закройте её и повторите." },
            { "SERVICE_START", "Windows не запустила службу Excel MCP. Возможно, её остановила защита Windows или антивирус." },
            { "SERVICE_STOP", "Не удалось остановить службу Excel MCP. Перезагрузите компьютер и повторите." },
            { "STATE_CREATE", "Не удалось создать папку с данными Excel MCP." },
            { "STATE_ERASE", "Папка с данными занята. Закройте ассистентов и Excel, затем повторите." },
            { "STATE_REVIEW", "Данные установки повреждены или доступны другим пользователям. Мы их не меняли. Скопируйте сведения для поддержки." },
            { "UNKNOWN", "Что-то пошло не так. Повторите; если не поможет, скопируйте сведения для поддержки." },
            { "WEBVIEW_MISSING", "Нет компонента Microsoft Edge WebView2. Без него панель может не открыться." }
        };

        private static readonly Dictionary<string, string> Steps = new Dictionary<string, string>
        {
            { "check", "Проверяем Excel и приложения" },
            { "private", "Готовим данные" },
            { "certificate", "Добавляем сертификат: Windows спросит разрешение, выберите «Да»" },
            { "service", "Запускаем службу" },
            { "panel", "Подключаем надстройку к Excel" },
            { "clients", "Подключаем приложения" },
            { "verify", "Проверяем" }
        };

        private static readonly Dictionary<string, string> Names = new Dictionary<string, string>
        {
            { "claude-desktop", "Claude Desktop" },
            { "claude-code", "Claude Code" },
            { "codex", "Codex" },
            { "gemini-cli", "Gemini CLI" },
            { "antigravity", "Antigravity" }
        };

        private static string Find(Dictionary<string, string> source, string key, string other)
        {
            string text;
            return source.TryGetValue(key, out text) ? text : other;
        }

        public static string Problem(string code)
        {
            return Find(Problems, code, Problems["UNKNOWN"]);
        }

        public static string Step(string step)
        {
            return Find(Steps, step, "Работаем");
        }

        public static string Name(string client)
        {
            return Find(Names, client, client);
        }
    }
}
