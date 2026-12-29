import Foundation
import AppKit

@main struct ExportScreens {
    static let id = "install-v1." + String(repeating: "a", count: 32)
    static let hash = String(repeating: "b", count: 64)
    static let date = "2026-11-08T12:00:00Z"
    @MainActor static func main() throws {
        _ = NSApplication.shared
        NSApplication.shared.applicationIconImage = NSImage(contentsOfFile: FileManager.default.currentDirectoryPath + "/native/macos/assets/ExcelMCP.png")
        let out = URL(fileURLWithPath: CommandLine.arguments[1])
        let temp = URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent(".cache/export-home-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: temp) }
        let home = temp.appendingPathComponent("Home"), bundle = home.appendingPathComponent("Applications/Excel MCP.app")
        try FileManager.default.createDirectory(at: bundle.appendingPathComponent("Contents/MacOS"), withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let binary = bundle.appendingPathComponent("Contents/MacOS/excel-live-mcp")
        try FileManager.default.copyItem(at: URL(fileURLWithPath: CommandLine.arguments[0]), to: binary)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: binary.path)
        let plist = try PropertyListSerialization.data(fromPropertyList: ["CFBundleIdentifier": "local.excel-live-mcp", "CFBundleExecutable": "ExcelMCP"], format: .xml, options: 0)
        let info = bundle.appendingPathComponent("Contents/Info.plist")
        try plist.write(to: info); try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: info.path)
        let executable = try WizardExecutable.fixture(bundle: bundle, home: home)
        var records: [[String: Any]] = []
        func decode(_ object: [String: Any], _ action: WizardAction) throws -> WizardFrame {
            try WizardFrame.decode(JSONSerialization.data(withJSONObject: object), expected: action)
        }
        func frameLines(_ name: String) throws -> [[String: Any]] {
            try Data(contentsOf: out.appendingPathComponent("source/" + name)).split(separator: 10).map { try JSONSerialization.jsonObject(with: Data($0)) as! [String: Any] }
        }
        func capture(_ key: String, _ group: String, _ label: String, _ trigger: String, _ configure: (WizardWindowController) throws -> Void) throws {
            try autoreleasepool {
                let controller = WizardWindowController(executable: .success(executable), startDiscovery: false, discoveryOptions: .init())
                defer { controller.close() }
                try configure(controller)
                var variants: [[String: Any]] = []
                for details in [false, true] {
                    controller.exportOptions(details: details, advanced: key == "advanced-profiles")
                    let suffix = key + (details ? "-details" : "")
                    var data = try controller.exportCapture(out.appendingPathComponent("screens/" + suffix).path)
                    data["image"] = "screens/" + suffix + ".png"
                    data["fullImage"] = "screens/" + suffix + "-full.png"
                    data["details"] = details
                    variants.append(data)
                }
                records.append(["id": key, "group": group, "label": label, "trigger": trigger, "variants": variants])
                print("Exported \(key): \(label)")
            }
        }
        try capture("discovery-busy", "01. Приложения и условия", "Поиск приложений", "Открытие мастера → setup status") { c in c.exportBegin(.status) }
        try capture("setup-preparing", "03. Настройка и разрешение macOS", "Подготовка настройки", "Начать настройку → получение плана") { c in c.exportBegin(.apply) }
        let setupNames = ["Выбор приложений", "Клиент не найден", "Excel не найден", "Неоднозначный профиль", "Незавершённая настройка", "Неподходящее расположение", "План первой установки", "План продолжения", "Добавление клиентов", "План с обновлённым TLS", "План с заменённым CA", "Без выбранных клиентов", "Изменений не требуется", "Существующие настройки"]
        let setup = try frameLines("setup-frames.jsonl")
        for (index, object) in setup.enumerated() {
            let action: WizardAction = index < 6 ? .status : .apply
            let frame = try decode(object, action)
            try capture(String(format: "setup-%02d", index), index < 6 ? "01. Приложения и условия" : "02. Планы настройки", setupNames[index], "setup \(action.rawValue), fixture \(index)") { c in
                c.exportBegin(action); c.exportEvent(.frame(frame))
                if index < 6 { c.exportEvent(.finished(0)) }
                if index == 0 { c.fixtureSelect(.codex, selected: true) }
            }
        }
        let inventoryFrame = try decode(setup[0], .status)
        try capture("advanced-profiles", "01. Приложения и условия", "Выбор профилей и путей", "Подробнее → дополнительные настройки") { c in
            c.exportBegin(.status); c.exportEvent(.frame(inventoryFrame)); c.exportEvent(.finished(0))
        }
        for phase in ["waiting", "connected", "missing", "update", "restart", "open-excel"] {
            try capture("activation-" + phase, "04. Подключение и готовность", ["waiting":"Открыть панель Excel MCP", "connected":"Книга на связи", "missing":"Добавление отсутствующей надстройки", "update":"Обновление панели", "restart":"Закрыть Excel", "open-excel":"Открыть Excel заново"][phase]!, "Свежий отчёт состояния / наблюдение процесса Excel") { c in
                c.fixtureStatus(try WizardVisualFixture.report(phase, bundle: bundle))
                if phase == "restart" || phase == "open-excel" { c.fixtureRequireExcelRestart() }
                if phase == "open-excel" { c.fixtureObserveExcelProcesses([]) }
            }
        }
        for state in ["configured", "conflict", "not-tested", "failed"] {
            try capture("codex-" + state, "05. Диагностика клиентов", "Codex: " + state, "Проверка конфигурации / сведений о подключениях") { c in
                var object = try JSONSerialization.jsonObject(with: JSONSerialization.data(withJSONObject: setup[0])) as! [String: Any]
                var base = try JSONSerialization.jsonObject(with: JSONSerialization.data(withJSONObject: try reportObject(bundle))) as! [String: Any]
                var report = base["report"] as! [String: Any]
                var checks = report["checks"] as! [[String: Any]]
                let config: [String: Any] = state == "conflict" ? ["component":"client-config","client":"codex","state":"conflict","evidence":"none","next_action":"review-conflict","code":"ARGS_CONFLICT"] : ["component":"client-config","client":"codex","state":"configured","evidence":"configuration","observed_at":date,"next_action":"none"]
                checks.append(config)
                checks.append(["component":"client-connection","client":"codex","state":state == "failed" ? "failed" : "not-tested","evidence":"none","next_action":"none","code":state == "failed" ? "CLIENT_STATUS_INVALID" : "CHECK_UNAVAILABLE"])
                report["checks"] = checks; report["generated_at"] = date; base["report"] = report
                object = base
                c.fixtureStatus(try decode(object, .status))
            }
        }
        for code in WizardCheckProjection.reasons.keys.sorted() {
            var component = "private-state", state = "repair-required", action = "review-conflict"
            if ["CONFIG_INVALID","CONFIG_UNAVAILABLE","BINARY_UNAVAILABLE"].contains(code) { component = "client-config"; state = "failed" }
            if ["COMMAND_CONFLICT","ARGS_CONFLICT","TRANSPORT_CONFLICT","CLIENT_DISABLED"].contains(code) { component = "client-config"; state = "conflict" }
            if code == "RUNTIME_UNAVAILABLE" { component = "client-config"; state = "not-tested"; action = "none" }
            if code == "CLIENT_STATUS_INVALID" || code == "CLIENT_STATUS_UNAVAILABLE" { component = "client-connection"; state = "failed"; action = "none" }
            if code == "CHECK_UNAVAILABLE" { component = "client-connection"; state = "not-tested"; action = "none" }
            if code == "CHECK_FAILED" { component = "relay"; state = "failed" }
            if code == "IDENTITY_CONFLICT" { component = "relay" }
            if code == "CERTIFICATE_IMPORTED_ONLY" { component = "trust"; state = "configured"; action = "approve-ssl-trust" }
            if code == "NO_WORKBOOK" { component = "workbook"; state = "waiting-for-workbook"; action = "open-addin" }
            if code == "NO_CLIENT_OBSERVATION" { component = "client-connection"; state = "waiting-for-connection"; action = "restart-client" }
            if code == "MANIFEST_MISSING" { component = "manifest"; action = "repair" }
            if code == "ASSETS_OUTDATED" { component = "addin-assets"; state = "waiting-for-restart"; action = "repair" }
            try capture("diagnostic-" + code.lowercased().replacingOccurrences(of:"_",with:"-"), "05. Диагностика клиентов", code, "Диагностическая причина: " + code) { c in
                var object = try reportObject(bundle)
                var report = object["report"] as! [String:Any]
                var checks = (report["checks"] as! [[String:Any]]).filter { $0["component"] as? String != component }
                var check: [String:Any] = ["component":component,"state":state,"evidence":"none","next_action":action,"code":code]
                if component.hasPrefix("client-") {
                    check["client"] = "codex"
                    if component == "client-connection" { checks.append(["component":"client-config","client":"codex","state":"configured","evidence":"configuration","observed_at":date,"next_action":"none"]) }
                }
                checks.append(check); report["checks"] = checks; object["report"] = report
                c.fixtureStatus(try decode(object,.status))
            }
        }
        let first = try decode(setup[6], .apply)
        let ssl: [String: Any] = ["version":1,"action":"apply","stage":"ssl-trust-preview","first_install":true,"plan_id":id,"preview_sha256":hash,"ssl_trust_preview":["fingerprint":hash,"domain":"user","purpose":"ssl","hostname":"127.0.0.1","not_before":"2026-10-01T00:00:00Z","not_after":"2027-10-01T00:00:00Z","original_expiry":"2026-11-08T12:15:00Z","no_atomic_trust_cas":true]]
        let sslFrame = try decode(ssl, .apply)
        for mode in ["permission", "allow", "deny", "denied-result"] {
            try capture("ssl-" + mode, "03. Настройка и разрешение macOS", ["permission":"Разрешение macOS", "allow":"Выполнение после разрешения", "deny":"Прерывание после запрета", "denied-result":"Настройка прервана пользователем"][mode]!, "Согласие / отказ в отдельном SSL-разрешении") { c in
                c.exportBegin(.apply); c.exportEvent(.frame(first)); c.exportApproval(true); c.exportEvent(.frame(sslFrame))
                if mode != "permission" { c.exportApproval(mode == "allow") }
                if mode == "denied-result" { c.exportEvent(.failed(.childFailed)); c.exportEvent(.finished(1)) }
            }
        }
        let pair: [String: Any] = ["version":1,"action":"pair","stage":"invitation-configured","plan_id":id,"invitation_issued":true,"invitation_expires_at":"2027-10-04T12:00:00Z","next_action":"save-and-reload-excel-addin"]
        for expired in [false, true] {
            try capture(expired ? "invitation-expired" : "invitation-issued", "04. Подключение и готовность", expired ? "Приглашение истекло" : "Приглашение выдано", "Обновить подключение Excel → завершение / истечение срока") { c in
                c.fixtureStatus(try WizardVisualFixture.report("waiting", bundle: bundle)); c.exportBegin(.pair); c.exportEvent(.frame(try decode(pair, .pair))); c.exportEvent(.finished(0)); if expired { c.exportExpired() }
            }
        }
        try capture("add-clients", "01. Приложения и условия", "Добавить приложения к существующей установке", "Готово → Подробнее → Добавить клиентов") { c in
            c.fixtureStatus(try WizardVisualFixture.report("connected", bundle: bundle)); c.fixtureShowClients()
        }
        try capture("pair-preview", "04. Подключение и готовность", "План обновления приглашения Excel", "Обновить подключение Excel → свежий предпросмотр") { c in
            c.exportBegin(.pair)
            c.exportEvent(.frame(try decode(["version":1,"action":"pair","stage":"preview","plan_id":id,"preview_sha256":hash,"preview":[:]], .pair)))
        }
        for erased in [false, true] {
            var result = WizardOperationsFixture.base(erased ? "uninstalled-recovery-erased" : "uninstalled-recovery-retained")
            result["complete"] = true; result["recovery_retained"] = !erased
            result["completed_steps"] = ["bootstrap-closed","owned-service-unloaded","owned-files-processed","client-entries-processed"] + (erased ? ["recovery-data-erased"] : [])
            result["owned_files_result"] = ["quarantined_items":[],"retained_items":[],"effect_pending":false,"ownership_pending":false,"cancelled":false] as [String:Any]
            if erased { result["recovery_erase_result"] = ["files_erased":8,"committed":true,"pending":false,"cancelled":false] as [String:Any] }
            try capture(erased ? "uninstalled-erased" : "uninstalled-retained", "07. Удаление", erased ? "Удаление завершено: recovery удалены" : "Удаление завершено: recovery сохранены", "Подтверждённый итог удаления") { c in
                c.exportBegin(.uninstall); c.exportEvent(.frame(try decode(result, .uninstall))); c.exportEvent(.finished(0))
            }
        }
        for stage in ["metadata-reconciled", "cancelled", "resource-step-completed-reevaluate"] {
            let action: WizardAction = stage == "cancelled" ? .uninstall : .repair
            var result = WizardOperationsFixture.base(stage, action.rawValue)
            if stage == "metadata-reconciled" { result["complete"] = true; result["completed_steps"] = ["recorded-metadata-reconciled"] }
            if stage == "resource-step-completed-reevaluate" { result["completed_steps"] = ["missing-manifest"]; result["resource_outcome"] = ["operation":"missing-manifest","step_complete":true,"file_committed":true,"invitation_issued":true] as [String:Any] }
            try capture("result-" + stage, "06. Восстановление отдельных ресурсов", stage, "Итог отдельного шага обслуживания") { c in
                c.exportBegin(action); c.exportEvent(.frame(try decode(result, action))); c.exportEvent(.finished(0))
            }
        }
        let operations = try frameLines("operation-frames.jsonl")
        for (index, object) in operations.enumerated() {
            let action: WizardAction = index == 0 ? .status : index < 9 ? .apply : index < 12 ? .uninstall : .repair
            let frame = try decode(object, action)
            let operation = frame.maintenance?.operation
            let stage = object["stage"] as? String ?? "status"
            let label = operation.map { WizardResourceSelector(operation: $0, client: nil, effectID: nil, historicalGeneration: nil).title } ?? frame.maintenance?.approvalTitle ?? frame.firstProgress?.text.components(separatedBy: "\n").first ?? stage
            try capture(String(format:"operation-%02d", index), index < 9 ? "03. Настройка и разрешение macOS" : index < 12 ? "07. Удаление" : "06. Восстановление отдельных ресурсов", label, "setup \(action.rawValue) → \(stage)" + (operation.map { " / " + $0 } ?? "")) { c in
                c.fixtureStatus(try WizardVisualFixture.report("waiting", bundle: bundle))
                c.exportBegin(action); c.exportEvent(.frame(frame))
                if !frame.isPreview && !frame.isProgress { c.exportEvent(.finished(0)) }
            }
        }
        for (name, object, action) in [("partial", WizardOperationsFixture.partial(), WizardAction.uninstall), ("resource-review", WizardOperationsFixture.review(), .repair)] {
            try capture(name, "08. Ошибки и незавершённые действия", name == "partial" ? "Частичное удаление" : "Проверка ресурсов перед восстановлением", "Частичный результат обслуживания") { c in
                c.exportBegin(action); c.exportEvent(.frame(try decode(object, action))); c.exportEvent(.finished(0))
            }
        }
        for failure in [WizardBridgeFailure.unsafeApplication, .invalidRequest, .launch, .protocolViolation, .input, .timeout, .childFailed] {
            let name = String(describing: failure)
            try capture("error-" + name, "08. Ошибки и незавершённые действия", name, "Ошибка встроенного процесса: " + name) { c in c.exportBegin(.apply); c.exportEvent(.failed(failure)); c.exportEvent(.finished(1)) }
        }
        try capture("error-timeout-stopping", "08. Ошибки и незавершённые действия", "Тайм-аут: процесс ещё останавливается", "Ошибка уже показана; завершение собственного процесса ещё не получено") { c in c.exportBegin(.apply); c.exportEvent(.failed(.timeout)) }
        try capture("terminal-checking", "03. Настройка и разрешение macOS", "Завершение проверки", "Получен итоговый отчёт; ожидается завершение процесса") { c in c.exportBegin(.status); c.exportEvent(.frame(inventoryFrame)) }
        try capture("cancelled-result", "08. Ошибки и незавершённые действия", "Настройка отменена: процесс завершён", "Подтверждённая отмена без автоматического отката") { c in
            c.exportBegin(.pair); c.exportEvent(.frame(try decode(["version":1,"action":"pair","stage":"cancelled","plan_id":id], .pair))); c.exportEvent(.finished(0))
        }
        for erase in [false, true] {
            try capture(erase ? "erase-acknowledged" : "ssl-removal-acknowledged", "07. Удаление", erase ? "Удаление recovery: все подтверждения отмечены" : "Удаление SSL-доверия: подтверждение отмечено", "Отметки подтверждения → доступность окончательной кнопки") { c in
                c.exportBegin(.uninstall); c.exportEvent(.frame(try decode(erase ? WizardOperationsFixture.erase() : WizardOperationsFixture.ssl(), .uninstall)))
                if erase { for index in 0..<3 { c.fixtureAcknowledgeErase(index) } } else { c.fixtureAcknowledgeTrust(true) }
            }
        }
        try capture("cancellation", "08. Ошибки и незавершённые действия", "Отмена с проверкой оставшихся изменений", "Отмена собственного setup-процесса") { c in c.exportBegin(.apply); c.exportEvent(.cancellationNeedsReview) }
        for (key, failure) in [("move-application", WizardExecutableError.moveApplication), ("unsafe-package", .unsafePackage)] {
            try autoreleasepool {
                let c = WizardWindowController(executable: .failure(failure), startDiscovery:false)
                defer { c.close() }
                let data = try c.exportCapture(out.appendingPathComponent("screens/" + key).path)
                var variant = data; variant["image"] = "screens/" + key + ".png"; variant["fullImage"] = "screens/" + key + "-full.png"; variant["details"] = false
                records.append(["id":key,"group":"01. Приложения и условия","label":key,"trigger":"Проверка пакета до запуска процесса","variants":[variant]])
            }
        }
        let data = try JSONSerialization.data(withJSONObject: ["generatedAt":ISO8601DateFormatter().string(from:Date()),"synthetic":true,"screens":records], options:[.prettyPrinted,.sortedKeys])
        try data.write(to:out.appendingPathComponent("manifest.json"))
        print("EXPORTED \(records.count) screen states")
    }
    static func reportObject(_ bundle: URL) throws -> [String: Any] {
        let checks: [[String: Any]] = ["private-state","tls","manifest"].map { ["component":$0,"state":"configured","evidence":"configuration","observed_at":date,"next_action":"none"] } + [("trust","system-ssl-trust"),("relay","authenticated-relay"),("addin-assets","authenticated-relay"),("workbook","authenticated-workbook")].map { ["component":$0.0,"state":"verified","evidence":$0.1,"observed_at":date,"next_action":"none"] }
        return ["version":1,"action":"status","ready_to_plan":true,"discovery":["application":["path":bundle.path,"present":true],"excel":["path":"/Applications/Microsoft Excel.app","present":true],"clients":[]],"report":["version":1,"installation_id":id,"generation":1,"generated_at":date,"checks":checks]]
    }
}
