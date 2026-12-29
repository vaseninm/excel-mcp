import Foundation
import AppKit

@main struct WizardPresentationFixtureTests {
    @MainActor static func main() throws {
        let id = "install-v1." + String(repeating: "a", count: 32)
        let preview = try effectsPreview(id: id, first: false, resume: false)
        let configured = try WizardFrame.decode(Data("{\"version\":1,\"action\":\"apply\",\"stage\":\"clients-configured\",\"plan_id\":\"\(id)\",\"report\":{}}".utf8), expected: .apply)
        var view = WizardPresentation()
        view.begin(.apply); view.consume(.frame(preview))
        precondition(view.busy && view.canApprove && view.technicalDetail.contains("снятие флажка не удаляет клиент"))
        view.approvalSent(); view.consume(.frame(configured))
        precondition(view.title == "Завершаем проверку" && !view.canApprove)
        view.consume(.finished(0))
        precondition(!view.busy && view.page == .activation && view.title == "Откройте Excel MCP в книге" && !view.excelConnected)
        for failure in [WizardBridgeFailure.protocolViolation, .input, .timeout, .childFailed] {
            view.begin(.apply); view.consume(.frame(configured)); view.consume(.failed(failure)); view.consume(.finished(0))
            precondition(view.title == "Не удалось завершить настройку" && !view.canApprove && !view.busy)
        }
        view.begin(.apply); view.consume(.cancellationNeedsReview); view.consume(.frame(configured)); view.consume(.finished(0))
        precondition(view.title.contains("проверьте оставшиеся изменения") && !view.busy)
        view.begin(.status); view.consume(.frame(configured)); view.consume(.finished(0))
        precondition(view.title == "Не удалось проверить состояние") // Wrong action cannot create a result.
        view.unavailable(.moveApplication); precondition(view.detail.contains("Applications"))
        view.unavailable(.unsafePackage); precondition(view.detail.contains("не ослабляйте"))

        let pairPreview = try WizardFrame.decode(Data("{\"version\":1,\"action\":\"pair\",\"stage\":\"preview\",\"plan_id\":\"\(id)\",\"preview_sha256\":\"\(String(repeating: "b", count: 64))\",\"preview\":{}}".utf8), expected: .pair)
        let freshExpiry = ISO8601DateFormatter().string(from: Date().addingTimeInterval(600))
        let paired = try WizardFrame.decode(Data("{\"version\":1,\"action\":\"pair\",\"stage\":\"invitation-configured\",\"plan_id\":\"\(id)\",\"invitation_issued\":true,\"invitation_expires_at\":\"\(freshExpiry)\",\"next_action\":\"save-and-reload-excel-addin\"}".utf8), expected: .pair)
        view.begin(.pair); view.consume(.frame(pairPreview))
        precondition(view.canApprove && view.technicalDetail.contains("recovery-ключи не меняются"))
        view.approvalSent(); view.consume(.frame(paired))
        precondition(view.title == "Завершаем проверку")
        view.consume(.finished(0))
        precondition(view.page == .activation && view.detail.contains("Главная → Надстройки") && view.invitationExpiry != nil && !view.excelConnected)

        // Build the real AppKit view without showing a window, acquiring trust,
        // running setup, inspecting workbooks or controlling other applications.
        _ = NSApplication.shared
        let controller = WizardWindowController(executable: .failure(.moveApplication))
        precondition(controller.fixtureButtonTitles.prefix(3) == ["ChatGPT / Codex", "Claude Desktop", "Claude Code"])
        precondition(controller.fixtureMutationButtonsDisabled && controller.fixtureCopy.contains("Переместите Excel MCP") && controller.fixtureHasNativePairRoute)
        precondition(controller.fixtureStepTitles == ["Приложения", "Настройка", "Подключение Excel", "Готово"] && !controller.fixtureHasPasswordField)
        precondition(!controller.fixtureCopy.contains("DO-NOT-DISPLAY"))
        precondition(String(decoding: controller.fixtureDiagnosticData, as: UTF8.self).contains("locationRequired"))
        controller.close()

        let first = try effectsPreview(id: id, first: true, resume: false)
        let fingerprint = String(repeating: "d", count: 64)
        let ssl = try WizardFrame.decode(Data("{\"version\":1,\"action\":\"apply\",\"stage\":\"ssl-trust-preview\",\"first_install\":true,\"plan_id\":\"\(id)\",\"preview_sha256\":\"\(String(repeating: "c", count: 64))\",\"ssl_trust_preview\":{\"fingerprint\":\"\(fingerprint)\",\"domain\":\"user\",\"purpose\":\"ssl\",\"hostname\":\"127.0.0.1\",\"not_before\":\"2026-10-05T00:00:00Z\",\"not_after\":\"2027-10-05T00:00:00Z\",\"original_expiry\":\"2026-10-05T00:15:00Z\",\"no_atomic_trust_cas\":true}}".utf8), expected: .apply)
        view.begin(.apply); view.consume(.frame(first))
        precondition(view.canApprove && !view.needsTrustAcknowledgement && view.technicalDetail.contains("SSL-доверие будет отдельным решением"))
        let resume = try effectsPreview(id: id, first: true, resume: true)
        view.begin(.apply); view.consume(.frame(resume))
        precondition(view.canApprove && view.technicalDetail.contains("сохранив адрес, сертификаты, owner/recovery-ключи") &&
                     view.technicalDetail.contains("сверяются, а не повторяются") && view.technicalDetail.contains("отдельного согласия на точный сертификат"))
        view.begin(.apply); view.consume(.frame(first))
        view.approvalSent(); view.consume(.frame(ssl))
        precondition(view.canApprove && view.needsTrustAcknowledgement && view.technicalDetail.contains(fingerprint) && view.technicalDetail.contains("127.0.0.1") &&
                     view.technicalDetail.contains("закрытый ключ чувствительны") && view.detail.contains("пароль, которым вы входите в этот Mac") && view.detail.contains("Excel MCP его не видит") &&
                     view.technicalDetail.contains("нет атомарного compare-and-set") && view.detail.contains("не меняйте его") && !view.detail.contains(fingerprint))
        view.approvalSent(); precondition(!view.canApprove && !view.needsTrustAcknowledgement)
        view.failure(.childFailed); view.consume(.finished(1))
        precondition(!view.busy && !view.canApprove && view.detail.contains("Готовые шаги сохранены") && !view.detail.contains(fingerprint))
        let incomplete = WizardFrame(action: .apply, display: .reviewed, isPreview: true, planID: id, digest: String(repeating: "b", count: 64))
        view.begin(.apply); view.consume(.frame(incomplete))
        precondition(!view.canApprove && view.title == "Не удалось завершить настройку")
        let now = ISO8601DateFormatter().string(from: Date())
        var checks: [[String: Any]] = ["private-state", "tls", "manifest"].map { ["component": $0, "state": "configured", "evidence": "configuration", "observed_at": now, "next_action": "none"] }
        checks += [("trust", "system-ssl-trust"), ("relay", "authenticated-relay"), ("addin-assets", "authenticated-relay")].map { ["component": $0.0, "state": "verified", "evidence": $0.1, "observed_at": now, "next_action": "none"] }
        let discovery: [String: Any] = ["application": ["path": "/Applications/Excel MCP.app", "present": true], "excel": ["path": "/Applications/Microsoft Excel.app", "present": true], "clients": []]
        func status(_ workbook: Bool, books: [[String: Any]]? = nil, panel: (String, String)? = nil, request: Any? = nil) throws -> WizardFrame {
            var workbookCheck: [String: Any] = workbook ? ["component": "workbook", "state": "verified", "evidence": "authenticated-workbook", "observed_at": now, "next_action": "none"] : ["component": "workbook", "state": "waiting-for-workbook", "evidence": "none", "next_action": "open-addin"]
            if let panel { workbookCheck["code"] = panel.0; workbookCheck["next_action"] = panel.1 }
            var report: [String: Any] = ["version": 1, "installation_id": id, "generation": 1, "generated_at": now, "checks": checks + [workbookCheck]]
            if let books { report["workbooks"] = books }
            if let request { report["panel_request"] = request }
            let object: [String: Any] = ["version": 1, "action": "status", "ready_to_plan": true, "discovery": discovery, "report": report]
            return try WizardFrame.decode(JSONSerialization.data(withJSONObject: object), expected: .status)
        }
        view.begin(.status); view.consume(.frame(try status(false))); view.consume(.finished(0))
        precondition(view.page == .activation && !view.excelConnected)
        let waitingTitle = view.title
        view.begin(.status, background: true); view.consume(.frame(try status(true)))
        precondition(view.title == waitingTitle && !view.excelConnected)
        view.consume(.finished(0)); precondition(view.excelConnected && view.title == "Ваша книга на связи")
        // The invitation did its job: closing Excel later must not call it expired.
        view.tick(now: Date().addingTimeInterval(3600)); precondition(!view.invitationExpired && view.invitationText == nil && view.hasInstallation)
        view.begin(.status, background: true); view.consume(.frame(try status(false)))
        view.consume(.finished(0))
        precondition(!view.excelConnected && view.page == .activation && view.userStep == 2)
        // A status read that dies (for example while the Mac briefly wakes at
        // night) changed nothing, so it is repeated instead of staying on screen.
        for lost in [WizardBridgeFailure.protocolViolation, .timeout, .childFailed, .input, .launch] {
            view.begin(.status, background: true); view.consume(.failed(lost))
            precondition(!view.excelConnected && !view.refreshesInBackground) // Child not drained yet.
            view.consume(.finished(1))
            precondition(view.title == "Возвращаем связь" && view.refreshesInBackground)
            view.begin(.status, background: true); view.consume(.frame(try status(true))); view.consume(.finished(0))
            precondition(view.excelConnected && view.title == "Ваша книга на связи")
        }
        // A replaced application, a cancelled read and any changing action wait for the user.
        view.begin(.status, background: true); view.consume(.failed(.unsafeApplication)); view.consume(.finished(1))
        precondition(!view.refreshesInBackground)
        view.begin(.status); view.consume(.cancellationNeedsReview); view.consume(.finished(1))
        precondition(!view.refreshesInBackground)
        view.begin(.repair); view.consume(.failed(.childFailed)); view.consume(.finished(1))
        precondition(!view.excelConnected && !view.refreshesInBackground)

        // A restarting relay is a lost connection, not a failed setup. These are
        // the exact checks reported while its port refuses connections.
        view = WizardPresentation() // A later launch, not the first setup.
        let healthy = try status(false)
        let normal = checks
        func fail(_ component: String, _ state: String, _ code: String) {
            let next: [String: Any] = ["component": component, "state": state, "evidence": "none", "next_action": "repair", "code": code]
            if let index = checks.firstIndex(where: { $0["component"] as? String == component }) { checks[index] = next } else { checks.append(next) }
        }
        fail("tls", "failed", "CHECK_FAILED")
        for component in ["relay", "addin-assets"] { fail(component, "repair-required", "CHECK_UNAVAILABLE") }
        let down = try status(false)
        view.begin(.status); view.consume(.frame(down)); view.consume(.finished(0))
        precondition(view.page == .status && view.needsReview && view.title == "Возвращаем связь" && view.reconnecting && view.refreshesInBackground && view.userStep == 2)
        view.fixtureSettled(); precondition(view.pollInterval == 2)
        view.fixtureAgeOutage()
        view.begin(.status, background: true); view.consume(.frame(down)); view.consume(.finished(0))
        precondition(view.requiredRepair == .restartRelay && view.homeRows.first?.tone == .problem)
        precondition(view.title == "Служба Excel MCP не отвечает" && !view.reconnecting && view.refreshesInBackground && view.pollInterval == 10)
        view.relayRestarting(); precondition(view.pollInterval == 2)
        view.fixtureSettled(); view.begin(.status, background: true); view.consume(.frame(healthy)); view.consume(.finished(0))
        precondition(!view.needsReview && view.page == .activation && view.outageSince == nil)
        // Anything else wrong at the same time still needs review.
        fail("trust", "repair-required", "CHECK_FAILED")
        view.begin(.status); view.consume(.frame(try status(false))); view.consume(.finished(0))
        precondition(view.title == "Excel MCP требует внимания" && !view.reconnecting && view.refreshesInBackground && view.requiredRepair == nil)
        checks = normal
        view.begin(.status, background: true); view.consume(.frame(healthy)); view.consume(.finished(0))
        precondition(view.page == .activation)
        // Declining macOS trust stops before the service exists. That is an
        // unfinished setup to continue, not a broken service to restart.
        let untouched = checks
        fail("tls", "failed", "CHECK_FAILED")
        for component in ["relay", "addin-assets"] { fail(component, "repair-required", "CHECK_UNAVAILABLE") }
        for component in ["trust", "manifest"] { checks.removeAll { $0["component"] as? String == component }; checks.append(["component": component, "state": "not-configured", "evidence": "none", "next_action": "approve-setup"]) }
        var stopped = WizardPresentation()
        stopped.begin(.status); stopped.consume(.frame(try status(false))); stopped.consume(.finished(0))
        precondition(stopped.setupUnfinished && stopped.page == .clients && stopped.title == "Настройка не закончена" && stopped.requiredRepair == nil && stopped.outageSince == nil)
        precondition(stopped.showsSetupSteps && !stopped.isHome && !stopped.refreshesInBackground)
        checks = untouched
        // Before anything is chosen, say who will read the workbook.
        view.showClients(); precondition(view.detail.contains("скрытые листы") && view.detail.contains("ИИ-сервису"))
        // Everyday screen: one row per part, and Excel alone is not success.
        func client(_ name: String, _ state: String) -> [String: Any] {
            let ok = state == "configured"
            var value: [String: Any] = ["component": "client-config", "client": name, "state": state, "evidence": ok ? "configuration" : "none", "next_action": ok ? "none" : state == "conflict" ? "review-conflict" : "approve-setup"]
            if ok { value["observed_at"] = now }
            if state == "conflict" { value["code"] = "ARGS_CONFLICT" }
            return value
        }
        for (clients, problem, needs) in [([client("codex", "configured")], false, false), ([client("codex", "conflict")], true, true),
                                          ([client("codex", "not-configured")], true, true), ([client("codex", "conflict"), client("claude-code", "configured")], true, false)] {
            checks = normal + clients
            view.begin(.status, background: true); view.consume(.frame(try status(true))); view.consume(.finished(0))
            precondition(view.excelConnected && view.isHome && !view.showsSetupSteps && view.homeRows.count == clients.count + 2)
            precondition((view.assistantProblem != nil) == problem && view.needsAssistant == needs && (view.homeRows[2].tone == .problem) == problem)
            precondition(!view.detail.contains("Подробност") && view.hasReason == !view.brokenClients.isEmpty)
        }
        precondition(view.exampleIntro.contains("Откройте Claude Code") && view.example == WizardPresentation.firstTask)
        // Every open book and every assistant has its own line and its own state.
        checks = normal + [client("codex", "configured"), client("claude-desktop", "configured")]
        func show(_ books: [(String, String, Bool)], connected: Bool = true) throws {
            view.begin(.status, background: true)
            view.consume(.frame(try status(connected, books: books.map { ["name": $0.0, "sheet": $0.1, "connected": $0.2] }))); view.consume(.finished(0))
        }
        try show([("Бюджет.xlsx", "Лист1", true)])
        precondition(view.title == "Excel готов к работе" && view.homeRows[1] == .init(group: .books, title: "Книга", text: "Бюджет.xlsx", state: "на связи", tone: .ok))
        precondition(view.homeRows[2].title == "Помощники" && view.homeRows[3].title.isEmpty && view.homeRows[3].text == "Claude Desktop" && view.homeRows[3].state == "подключён")
        precondition(view.exampleIntro.contains("ChatGPT / Codex, Claude Desktop") && view.detail.contains("помощники"))
        try show([("Бюджет.xlsx", "Лист1", true), ("Продажи.xlsx", "Декабрь", false), ("Склад.xlsx", "Остатки", true)])
        precondition(view.title == "На связи 2 книги из 3" && view.homeRows[2].state == "не на связи" && view.homeRows[2].tone == .waiting)
        precondition(view.example == "Что в книге „Бюджет.xlsx“?" && view.exampleIntro.contains("Называйте книгу"))
        try show([("Бюджет.xlsx", "Март", true), ("Бюджет.xlsx", "Черновик", true)])
        precondition(view.title == "На связи 2 книги" && view.homeRows[1].note == "лист «Март»" && view.example.contains("где открыт лист „Март“"))
        // The panel is open but refused: "open the panel" would be a dead end.
        view.begin(.status, background: true); view.consume(.frame(try status(false, panel: ("PANEL_REFUSED", "repeat-connection")))); view.consume(.finished(0))
        precondition(view.isHome && view.requiredRepair == .reconnect && view.title == "Панели нужно новое приглашение" && view.homeRows[1].tone == .problem)
        view.begin(.status, background: true); view.consume(.frame(try status(false, panel: ("PANEL_RESTART", "save-and-restart-excel")))); view.consume(.finished(0))
        precondition(view.requiredRepair == nil && view.title == "Перезапустите Excel" && view.detail.contains("⌘Q") && view.homeRows[1].text == "Ждём перезапуска Excel")
        do { _ = try status(false, panel: ("PANEL_REFUSED", "open-addin")); preconditionFailure("mismatched panel action accepted") } catch is WizardWireError {}
        // A panel asks by a code: that question comes first, whatever else is open.
        let key = String(repeating: "a", count: 64), asking = ["identity": key, "code": "0421"]
        for (connected, panel) in [(false, nil), (true, nil), (false, ("PANEL_REFUSED", "repeat-connection"))] as [(Bool, (String, String)?)] {
            view.begin(.status, background: true); view.consume(.frame(try status(connected, panel: panel, request: asking))); view.consume(.finished(0))
            precondition(view.panelRequest == .init(identity: key, code: "0421") && view.title == "Excel просит подключиться" && view.requiredRepair == nil && view.isHome)
            precondition(view.detail.contains("Сверьте") && view.detail.contains("не подключайте") && !view.detail.contains("⌘Q"))
            precondition(connected || view.homeRows[1].text == "Ждёт подтверждения кода")
        }
        for bad in [["identity": key, "code": "421"], ["identity": "x", "code": "0421"], ["identity": key], ["identity": key, "code": "0421", "name": "x"], ["identity": key, "code": "٠٤٢١"]] {
            do { _ = try status(false, request: bad); preconditionFailure("invalid panel request accepted") } catch is WizardWireError {}
        }
        func connectFrame(_ stage: String, _ code: String? = nil) throws -> WizardFrame {
            var object: [String: Any] = ["version": 1, "action": "connect", "stage": stage]; if let code { object["error_code"] = code }
            return try WizardFrame.decode(JSONSerialization.data(withJSONObject: object), expected: .connect)
        }
        view.requireExcelRestart(processes: ["running"]) // The code makes this restart unnecessary.
        view.begin(.status, background: true); view.consume(.frame(try status(false, request: asking))); view.consume(.finished(0))
        precondition(view.panelRequest != nil)
        view.begin(.connect); precondition(view.title == "Подключаем книгу" && view.busy && view.panelRequest == nil)
        view.consume(.frame(try connectFrame("connected"))); view.consume(.finished(0))
        precondition(view.title == "Подключаем книгу" && view.detail.contains("сама") && view.panelRequest == nil && view.panelJustApproved)
        view.begin(.status, background: true); view.consume(.frame(try status(false))); view.consume(.finished(0))
        precondition(view.title == "Подключаем книгу" && view.excelActivationStep == .openAddin)
        view.observeExcelProcesses(["running"]); precondition(view.excelActivationStep == .openAddin)
        view.begin(.status, background: true); view.consume(.frame(try status(true))); view.consume(.finished(0))
        precondition(view.excelConnected && !view.panelJustApproved)
        for (code, word) in [("PANEL_REQUEST_CHANGED", "новый код"), ("PANEL_LIMIT_REACHED", "журнал"), ("CONNECT_FAILED", "снова"), ("CONNECT_REVIEW_REQUIRED", "снова")] {
            view.begin(.connect); view.consume(.frame(try connectFrame("failed", code))); view.consume(.finished(1))
            precondition(view.title == "Не удалось подключить" && view.detail.contains(word) && !view.excelConnected, view.detail)
        }
        for (stage, code) in [("connected", "CONNECT_FAILED"), ("failed", nil), ("failed", "DO-NOT-DISPLAY"), ("preview", nil)] as [(String, String?)] {
            do { _ = try connectFrame(stage, code); preconditionFailure("invalid connect frame accepted") } catch is WizardWireError {}
        }
        // A name is never proof of a connection, and a closed Excel has no books.
        try show([("Бюджет.xlsx", "Лист1", false)], connected: false)
        precondition(!view.excelConnected && view.homeRows[1].text == "Ждём открытия панели Excel MCP")
        try show([("Бюджет.xlsx", "Лист1", true)])
        view.observeExcelProcesses(["one"]); view.observeExcelProcesses([])
        precondition(view.books.isEmpty && !view.excelConnected)
        view.observeExcelProcesses(["two"])
        precondition([1, 21].allSatisfy { WizardPresentation.plural($0) == "книга" } && WizardPresentation.plural(11) == "книг" && WizardPresentation.plural(5) == "книг")
        // The journal has states and codes, never names.
        let journal = String(decoding: try WizardDiagnosticLog().export(report: WizardReportProjection(generation: 1, checks: view.report!.checks, workbooks: [.init(name: "Секрет.xlsx", sheet: "Лист", connected: true)])), as: UTF8.self)
        precondition(journal.contains("client-config codex configured") && journal.contains("books connected=1 total=1") && !journal.contains("Секрет") && !journal.contains("127.0.0.1"))
        precondition(WizardDiagnosticLog.fileName(Date(timeIntervalSince1970: 1_800_000_000)).range(of: #"^Excel-MCP-2027-01-1\d\.log$"#, options: .regularExpression) != nil)
        // The first setup ends with a first message; «Готово» leads to the everyday screen.
        var ending = WizardPresentation(); ending.begin(.apply); ending.approvalSent(); ending.consume(.frame(configured)); ending.consume(.finished(0))
        ending.begin(.status, background: true); ending.consume(.frame(try status(true, books: [["name": "Бюджет.xlsx", "sheet": "Лист1", "connected": true]]))); ending.consume(.finished(0))
        precondition(ending.title == "Ваша книга на связи" && ending.showsSetupSteps && !ending.isHome && ending.firstBookName == "Бюджет.xlsx" && ending.userStep == 3)
        ending.finishSetup(); precondition(ending.isHome && !ending.showsSetupSteps && ending.title == "Excel готов к работе")
        checks = normal
        view.begin(.status, background: true); view.consume(.frame(healthy)); view.consume(.finished(0))
        precondition(view.isHome && view.homeRows.map(\.tone) == [.ok, .waiting] && view.requiredRepair == nil)
        view.begin(.uninstall); precondition(!view.showsSetupSteps && view.cancelTitle == "Прервать удаление" && view.title == "Готовим удаление")
        view.consume(.failed(.timeout)); view.consume(.finished(1)); precondition(view.title == "Не удалось завершить удаление" && !view.isHome)
        view.begin(.apply); precondition(!view.firstSetup && view.cancelTitle == "Прервать настройку")
        var fresh = WizardPresentation(); fresh.begin(.apply); precondition(fresh.firstSetup && fresh.showsSetupSteps)
        print("PASS: native presentation, delayed outcome, redacted errors/cancel, unavailable AppKit view without opening a window")
    }

    static func effectsPreview(id: String, first: Bool, resume: Bool) throws -> WizardFrame {
        let state = "/Users/Fixture/Library/Application Support/excel-live-mcp"
        let app = "/Users/Fixture/Applications/Excel MCP.app"
        let generation = first && !resume ? 0 : 1
        let package: [String: Any] = ["path": app, "present": true]
        let discovery: [String: Any] = ["application": package, "excel": ["path": "/Applications/Microsoft Excel.app", "present": true], "clients": []]
        let runtime: [String: Any] = ["version": 1, "installation_id": id, "generation": generation + 1, "app_bundle": app,
            "executable": app + "/Contents/MacOS/excel-live-mcp", "state_dir": state, "listen": "127.0.0.1:33017", "origin": "https://127.0.0.1:33017",
            "tls": ["ca": state + "/tls/ca.pem", "certificate": state + "/tls/server-chain.pem", "private_key": state + "/tls/server-key.pem"]]
        let plan: [String: Any] = ["version": 1, "plan_id": id, "based_on_generation": generation, "created_at": "2026-10-07T00:00:00Z", "expires_at": "2026-10-07T00:15:00Z", "runtime": runtime, "clients": [], "effects": [["kind": "publish-private-state"]]]
        var preview: [String: Any] = ["plan": plan, "discovery": discovery, "noop": false]
        var object: [String: Any] = ["version": 1, "action": "apply", "stage": "preview", "plan_id": id, "preview_sha256": String(repeating: "b", count: 64)]
        if first { object["first_install"] = true }
        if resume { object["resume_prepared"] = true; preview["resume_prepared"] = true }
        object["preview"] = preview
        return try WizardFrame.decode(JSONSerialization.data(withJSONObject: object), expected: .apply)
    }
}
