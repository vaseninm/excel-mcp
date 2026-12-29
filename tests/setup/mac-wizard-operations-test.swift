import Foundation
import AppKit
import Darwin

@main struct WizardOperationsFixture {
    static let id = "install-v1." + String(repeating: "a", count: 32)
    static let hash = String(repeating: "b", count: 64)
    static let installation = "install-v1." + String(repeating: "c", count: 32)
    static let time = "2026-10-08T00:00:00Z"
    static let expiry = "2026-10-08T00:15:00Z"
    static func data(_ o: [String: Any]) throws -> Data { try JSONSerialization.data(withJSONObject: o, options: [.sortedKeys]) }
    static func emit(_ o: [String: Any]) throws { var d = try data(o); d.append(10); try FileHandle.standardOutput.write(contentsOf: d) }
    static func decode(_ o: [String: Any], _ action: WizardAction) throws -> WizardFrame { try WizardFrame.decode(data(o), expected: action) }
    static func reject(_ f: () throws -> Void) { do { try f(); preconditionFailure("unsafe operation accepted") } catch {} }
    static func read() throws -> [String: Any] {
        var d = Data()
        while d.count < WizardFramer.maxBytes {
            let byte = FileHandle.standardInput.readData(ofLength: 1)
            guard !byte.isEmpty else { throw OperationError.invalid }
            if byte == Data([10]) { return try JSONSerialization.jsonObject(with: d) as! [String: Any] }; d.append(byte)
        }
        throw OperationError.invalid
    }
    static func base(_ stage: String, _ action: String = "uninstall") -> [String: Any] { ["version": 1, "action": action, "stage": stage, "recovery_retained": true, "complete": false] }
    static func metadata(_ id: String = id) -> [String: Any] { ["version": 1, "plan_id": id, "installation_id": installation, "generation": 4, "created_at": time, "expires_at": expiry] }
    static func metadataReviewPreview() -> [String: Any] {
        var o = base("preview", "repair"), p = metadata()
        p["scope"] = "recorded-uninstall-metadata-only"; p["action"] = "repair"; p["recovery_policy"] = "retain"
        p["items"] = [["kind": "ssl-trust", "path": "/Users/Fixture/Owned/ca.pem", "state": "owned-resource-review"]]
        o["plan_id"] = id; o["preview_sha256"] = hash; o["preview"] = p
        o["resource_review"] = ["reason": "recorded-uninstall-is-terminal-or-pending", "next_action": "DO-NOT-DISPLAY", "preserve_recorded_state": true, "suggested_selectors": []] as [String: Any]
        return o
    }
    static func preview(_ erase: Bool, _ trust: Bool = true) -> [String: Any] {
        var o = base("preview"), p = metadata()
        p["scope"] = "installation-owned-uninstall"; p["action"] = "uninstall"; p["recovery_policy"] = erase ? "request-erase" : "retain"
        p["items"] = trust ? [["kind": "ssl-trust", "path": "/Users/Fixture/Owned/ca.pem", "state": "owned-resource-review"]] : []
        o["plan_id"] = id; o["preview_sha256"] = hash; o["preview"] = p; return o
    }
    static func ssl() -> [String: Any] {
        var o = base("ssl-removal-approval"), p = metadata("install-v1." + String(repeating: "d", count: 32))
        for (key, value) in ["scope": "remove-owned-user-ssl-record-only", "fingerprint": hash, "record_sha256": hash, "domain": "user", "purpose": "ssl", "hostname": "127.0.0.1", "ca_not_after": "2027-10-08T00:00:00Z"] { p[key] = value }
        p["no_atomic_trust_cas"] = true; o["plan_id"] = p["plan_id"]; o["preview_sha256"] = hash; o["ssl_removal_preview"] = p; return o
    }
    static func erase() -> [String: Any] {
        var o = base("recovery-erase-approval"), p = metadata("install-v1." + String(repeating: "e", count: 32)); p.removeValue(forKey: "generation")
        p["scope"] = "owned-recovery-data-only"; p["files"] = 8; p["bytes"] = 1234
        p["warnings"] = ["restore-signing-and-verification-will-be-lost", "operation-status-results-and-resume-identities-will-be-lost", "workbook-snapshots-and-backups-are-not-erased", "no-forensic-wipe-guarantee", "empty-private-file-shells-and-installation-metadata-remain"]
        o["plan_id"] = p["plan_id"]; o["preview_sha256"] = hash; o["recovery_erase_preview"] = p; return o
    }
    static func status(_ home: String, clients: [String]) -> [String: Any] {
        let found = clients.map { ["client": $0, "application": ["path": home + "/Applications/Client.app", "present": true], "config_path": home + "/Profile/config.toml", "config_present": true, "needs_directory": false] as [String: Any] }
        let d: [String: Any] = ["application": ["path": home + "/Applications/Excel MCP.app", "present": true], "excel": ["path": "/Applications/Microsoft Excel.app", "present": true], "clients": found]
        let checks: [[String: Any]] = [["component": "relay", "state": "verified", "evidence": "authenticated-relay", "observed_at": time, "next_action": "none"], ["component": "workbook", "state": "waiting-for-workbook", "evidence": "none", "next_action": "open-addin", "code": "NO_WORKBOOK"]]
        return ["version": 1, "action": "status", "ready_to_plan": true, "discovery": d, "report": ["version": 1, "installation_id": installation, "generation": 4, "generated_at": time, "checks": checks]]
    }
    static func review() -> [String: Any] {
        var o = base("failed", "repair"); o["error_code"] = "MAINTENANCE_REVIEW_REQUIRED"
        o["resource_review"] = ["reason": "resource-selectors-require-fresh-native-preview", "next_action": "DO-NOT-DISPLAY", "preserve_recorded_state": true, "suggested_selectors": [["operation": "missing-manifest"]]]
        return o
    }
    static func resource() -> [String: Any] {
        var o = base("resource-preview", "repair"), p = metadata(), d = metadata()
        let scope = "missing-owned-manifest-only"; d["scope"] = scope; d["manifest_path"] = "/Users/Fixture/Owned/excel.xml"; d["origin"] = "https://127.0.0.1:33017"; d["revision"] = 2; d["invitation_lifetime_seconds"] = 900; d["preserve_active_credentials"] = true
        p["scope"] = scope; p["operation"] = "missing-manifest"; p["choice_kind"] = "effects"; p["details"] = d
        o["plan_id"] = id; o["preview_sha256"] = hash; o["resource_preview"] = p; return o
    }
    static func partial() -> [String: Any] {
        var o = base("ssl-removal"); o["error_code"] = "MAINTENANCE_REVIEW_REQUIRED"; o["completed_steps"] = ["bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed"]
        o["retained_items"] = [["kind": "client-config", "client": "codex", "path": "/Users/Fixture/Profile/config.toml", "state": "conflict"]]; return o
    }

    @MainActor static func main() async throws {
        if CommandLine.arguments.dropFirst().first == "setup" { try child(); return }
        let incoming = FileHandle.standardInput.readDataToEndOfFile()
        if !incoming.isEmpty {
            let lines = incoming.split(separator: 10); precondition(lines.count == 41)
            for (index, line) in lines.enumerated() {
                let action: WizardAction = index == 0 ? .status : index < 9 ? .apply : index < 12 ? .uninstall : .repair
                let frame = try WizardFrame.decode(Data(line), expected: action)
                if index >= 12 {
                    precondition(frame.maintenance?.operation != nil)
                    if frame.maintenance!.needsTrustAcknowledgement { reject { _ = try frame.approval(approve: true) } }
                    let choice = try JSONSerialization.jsonObject(with: frame.approval(approve: true, noConcurrentTrustEdits: true)) as! [String: Any]
                    precondition(choice["kind"] as? String == frame.maintenance?.kind)
                }
            }
            print("PASS: 41 exact Go-writer frames, evidence/progress, three uninstall consents, all 29 resource operations")
        }
        try projections()
        _ = NSApplication.shared
        NSApplication.shared.applicationIconImage = NSImage(contentsOfFile: FileManager.default.currentDirectoryPath + "/native/macos/assets/ExcelMCP.png")
        for mode in ["retain", "retain-no-trust", "erase", "erase-no-trust", "decline-ssl", "decline-erase", "decline-plan", "partial", "metadata", "resource", "prior-erasure", "wrong-installation", "unexpected-erase", "unapproved-success", "reused-id", "extra-frame", "progress", "progress-regression", "progress-before-approval"] { try await window(mode) }
        for mode in ["continue-normal", "continue-wrong-installation", "continue-conflict"] { try await continuation(mode) }
        for mode in ["addin-current", "addin-update", "addin-update-failed"] { try await addinUpdate(mode) }
        for mode in ["addin-code", "addin-code-changed"] { try await connectByCode(mode) }
        try await backgroundCheck()
        print("PASS: operation UI/bridge routes, retention/erase separation, partial outcomes, add-client/rerun, keyboard/accessibility, progress/correlation negatives")
    }
    static func projections() throws {
        let f = try decode(erase(), .uninstall)
        reject { _ = try f.approval(approve: true) }
        _ = try f.approval(approve: false)
        let choice = try JSONSerialization.jsonObject(with: f.approval(approve: true, recoveryLossAcknowledged: true)) as! [String: Any]
        precondition(choice["accept_restore_loss"] as? Bool == true && choice["accept_operation_status_loss"] as? Bool == true && choice["accept_no_forensic_wipe"] as? Bool == true)
        for mode in ["unknown", "numeric", "wrong-scope", "missing-warning", "bad-expiry", "bad-bytes", "mixed-preview"] {
            var o = erase(), p = o["recovery_erase_preview"] as! [String: Any]
            switch mode {
            case "unknown": p["secret"] = "DO-NOT-DISPLAY"
            case "numeric": o["complete"] = 1
            case "wrong-scope": p["scope"] = "all-files"
            case "missing-warning": p["warnings"] = []
            case "bad-expiry": p["expires_at"] = "tomorrow"
            case "bad-bytes": p["bytes"] = -1
            default: o["ssl_removal_preview"] = ssl()["ssl_removal_preview"]
            }
            o["recovery_erase_preview"] = p; reject { _ = try decode(o, .uninstall) }
        }
        var raw = status("/Users/Fixture", clients: []), report = raw["report"] as! [String: Any]
        var checks = report["checks"] as! [[String: Any]]; checks[0]["evidence"] = "configuration"; report["checks"] = checks; raw["report"] = report
        reject { _ = try decode(raw, .status) }
        for selector in [["operation": "run-command"], ["operation": "missing-client-entry"], ["operation": "missing-manifest", "effect_id": "effect-v1." + String(repeating: "a", count: 32)], ["operation": "classify-file", "effect_id": "bad"]] { reject { _ = try WizardResourceSelector.decode(selector) } }
        var presentation = WizardPresentation(); presentation.begin(.status); presentation.consume(.frame(try decode(status("/Users/Fixture", clients: []), .status)))
        precondition(presentation.report == nil); presentation.consume(.finished(0)); precondition(presentation.page == .activation && presentation.report?.checks.count == 2)
        let paired = try decode(["version": 1, "action": "pair", "stage": "invitation-configured", "plan_id": id, "invitation_issued": true, "invitation_expires_at": expiry, "next_action": "save-and-reload-excel-addin"], .pair)
        presentation.begin(.pair); presentation.consume(.frame(paired)); precondition(presentation.invitationExpiry == nil); presentation.consume(.finished(0))
        let deadline = presentation.invitationExpiry!; presentation.tick(now: deadline.addingTimeInterval(-1)); precondition(!presentation.invitationExpired); presentation.tick(now: deadline); precondition(presentation.invitationExpired && presentation.invitationText!.contains("не отзывает") && presentation.title.contains("истекло") && presentation.requiredRepair == .reconnect && presentation.refreshesInBackground)
        presentation.begin(.status); precondition(presentation.report == nil); presentation.consume(.frame(try decode(status("/Users/Fixture", clients: []), .status))); precondition(presentation.report == nil); presentation.consume(.finished(0)); precondition(presentation.invitationExpiry == deadline)
        let reviewFrame = try decode(review(), .repair); precondition(!reviewFrame.maintenance!.summary.contains("DO-NOT-DISPLAY") && reviewFrame.maintenance!.selectors.count == 1)
        let metadataFrame = try decode(metadataReviewPreview(), .repair)
        precondition(metadataFrame.isPreview && metadataFrame.maintenance?.selectors.isEmpty == true)
        precondition(metadataFrame.maintenance?.mayAskSSL == false)
        let uninstallFrame = try decode(preview(false), .uninstall)
        precondition(uninstallFrame.maintenance?.mayAskSSL == true)
        precondition(metadataFrame.maintenance?.summary.contains("добавление клиентов") == true && !metadataFrame.maintenance!.summary.contains("DO-NOT-DISPLAY"))
        var mixed = resource(); mixed["resource_review"] = metadataReviewPreview()["resource_review"]
        reject { _ = try decode(mixed, .repair) }
        mixed = preview(false); mixed["resource_review"] = metadataReviewPreview()["resource_review"]
        reject { _ = try decode(mixed, .uninstall) }
        print("PASS: typed diagnostics and negative shapes, deadline preserved across checks, no secret/raw next-action rendering")
    }
    @MainActor static func picture(_ controller: WizardWindowController, _ name: String) throws {
        precondition(controller.fixtureClipped.isEmpty, name + ": " + controller.fixtureClipped.joined(separator: "; "))
        try controller.fixtureImage(FileManager.default.currentDirectoryPath + "/.cache/operation-" + name + ".png")
    }
    @MainActor static func wait(_ predicate: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(8)
        while !predicate() && Date() < deadline { try await Task.sleep(nanoseconds: 10_000_000) }
        guard predicate() else { throw OperationError.timeout }
    }
    @MainActor static func continuation(_ mode: String) async throws {
        let fixture = try OperationExecutable(mode); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        precondition(controller.fixtureCopy.contains("Надстройка Excel отсутствует"))
        precondition(controller.fixturePrimaryTitle == "Починить подключение" && !controller.fixtureCanApprove)
        let marker = fixture.home.appendingPathComponent("restored-fixture")
        precondition(!FileManager.default.fileExists(atPath: marker.path)) // Startup/status never restore.
        if mode == "continue-normal" {
            try controller.fixtureImage(FileManager.default.currentDirectoryPath + "/.cache/continuation-missing.png")
        }
        controller.fixturePrimary()
        try await wait { !controller.fixtureRunning }
        if mode == "continue-normal" {
            precondition(FileManager.default.fileExists(atPath: marker.path))
            precondition(controller.fixtureVisibleButtons.contains("Ждём закрытия Excel"))
            controller.fixtureObserveExcelProcesses([])
            controller.fixtureObserveExcelProcesses(["reopened-excel"])
            precondition(controller.fixturePage == .activation && controller.fixtureCopy.contains("Главная → Надстройки"))
            precondition(!controller.fixtureCanApprove && controller.fixtureKeyboardCycle)
            try controller.fixtureImage(FileManager.default.currentDirectoryPath + "/.cache/continuation-waiting.png")
        } else {
            precondition(!FileManager.default.fileExists(atPath: marker.path) && !controller.fixtureCanApprove)
            precondition(!controller.fixtureCopy.contains("Ваша книга на связи"))
        }
        controller.close(); print("PASS unified continuation: " + mode)
    }
    // The ten-second check is ours, not the user's: it must not take the button
    // or the keyboard away, and a click during it is kept, not lost.
    @MainActor static func backgroundCheck() async throws {
        let fixture = try OperationExecutable("background"); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        try Data().write(to: fixture.home.appendingPathComponent("slow-status"))
        let buttons = controller.fixtureVisibleButtons, focus = controller.fixtureFocusTitle, enabled = controller.fixtureEnabledButtons
        controller.fixtureBackgroundStatus()
        precondition(controller.fixtureRunning && controller.fixtureVisibleButtons == buttons && controller.fixtureEnabledButtons == enabled && controller.fixtureCancelTitle.isEmpty && controller.fixtureFocusTitle == focus)
        controller.fixtureUninstall(erase: false)
        precondition(controller.fixtureCancelTitle.isEmpty && controller.fixtureCopy.contains("Заканчиваем проверку"))
        try await wait { controller.fixtureCanApprove }
        precondition(controller.fixtureCopy.contains("Удалить Excel MCP?"))
        controller.fixtureCancel(); try await wait { !controller.fixtureRunning }
        controller.close(); print("PASS background check keeps buttons, focus and clicks")
    }
    // An add-in registered by an earlier version is updated without a click, at
    // most once per launch, and a refused update must not look like a failure.
    @MainActor static func addinUpdate(_ mode: String) async throws {
        let fixture = try OperationExecutable(mode); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        let log = fixture.home.appendingPathComponent("pair-runs")
        func runs() -> Int { (try? Data(contentsOf: log))?.count ?? 0 }
        try await wait { !controller.fixtureRunning }
        precondition(runs() == (mode == "addin-current" ? 0 : 1))
        switch mode {
        case "addin-current":
            precondition(controller.fixtureCopy.contains("Excel готов к работе") && controller.fixtureHome && !controller.fixtureStepsVisible && controller.fixturePairVisible)
            precondition(controller.fixturePrimaryTitle.isEmpty) // Everything works: nothing to press.
            for name in ["Починить подключение", "Проверить всё", "Проверить записи установки…", "Сообщить о проблеме"] { precondition(controller.fixtureVisibleButtons.contains(name), name) }
            precondition(!controller.fixtureVisibleButtons.contains("Подробности"))
            controller.fixtureCopyExample(); precondition(controller.fixtureCopiedExample == WizardPresentation.firstTask)
            controller.fixtureVerify(); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureSaid.contains("Проверено, проблем нет") && controller.fixtureHome, controller.fixtureSaid)
            precondition(controller.fixtureVisibleButtons.contains("Добавить приложение…") && controller.fixtureVisibleButtons.contains("Удалить Excel MCP…"))
        case "addin-update":
            precondition(controller.fixtureCopy.contains("Надстройка обновлена") && controller.fixtureCopy.contains("⌘Q"))
            precondition(!controller.fixtureInvitationExpires) // The saved key still works; no countdown applies.
            controller.fixtureObserveExcelProcesses([])
            controller.fixtureObserveExcelProcesses(["reopened-excel"])
            controller.fixtureCheckStatus(); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureCopy.contains("Книга | Открытая книга | на связи"))
        default:
            precondition(controller.fixtureCopy.contains("Книга | Открытая книга | на связи") && !controller.fixtureCopy.contains("Не удалось завершить"))
            precondition(controller.fixtureStatusText.contains("Текущая версия продолжает работать") && controller.fixturePairVisible)
            controller.fixtureCheckStatus(); try await wait { !controller.fixtureRunning }
            precondition(runs() == 1) // Never a loop.
            controller.fixturePair(); try await wait { !controller.fixtureRunning }
            precondition(runs() == 2 && controller.fixtureCopy.contains("Книга | Открытая книга | на связи"))
        }
        controller.close(); print("PASS add-in update: " + mode)
    }
    // The person compares the code and presses once: nothing connects by itself.
    @MainActor static func connectByCode(_ mode: String) async throws {
        let fixture = try OperationExecutable(mode); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        let connected = fixture.home.appendingPathComponent("panel-connected")
        precondition(controller.fixtureCopy.contains("Excel просит подключиться") && controller.fixtureCode == "0421" && controller.fixturePrimaryTitle == "Подключить", controller.fixtureCopy)
        precondition(!controller.fixtureVisibleButtons.contains("Показать Excel") && !FileManager.default.fileExists(atPath: connected.path) && controller.fixtureKeyboardCycle)
        controller.fixtureBackgroundStatus(); controller.fixturePrimary() // A press during a quiet check is not lost.
        try await wait { FileManager.default.fileExists(atPath: connected.path) }
        try await wait { !controller.fixtureRunning && controller.fixtureCode.isEmpty }
        if mode == "addin-code" {
            try await wait { controller.fixtureCopy.contains("Книга | Открытая книга | на связи") }
            precondition(!controller.fixtureCopy.contains("⌘Q"))
        } else {
            precondition(controller.fixtureCopy.contains("Не удалось подключить") && controller.fixturePrimaryTitle == "Проверить снова", controller.fixturePrimaryTitle)
        }
        controller.close(); print("PASS connect by code: " + mode)
    }
    @MainActor static func window(_ mode: String) async throws {
        let fixture = try OperationExecutable(mode); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }; precondition(controller.fixturePage == .activation && controller.fixtureStatusText.contains("Ждём открытия панели Excel MCP") && controller.fixtureKeyboardCycle)
        if mode.hasPrefix("progress") {
            controller.fixtureShowClients(); controller.fixtureReviewPlan()
            if mode == "progress-before-approval" { try await wait { !controller.fixtureRunning } }
            else {
                try await wait { controller.fixtureCanApprove }; controller.fixtureApprove()
                if mode == "progress-regression" { try await wait { !controller.fixtureRunning } }
                else {
                    try await wait { controller.fixtureCanDecline }; precondition(controller.fixtureStatusText.contains("Подготовка подключения")); controller.fixtureAcknowledgeTrust(true); controller.fixtureApprove()
                    try await wait { !controller.fixtureRunning }
                    precondition(controller.fixtureVisibleButtons.contains("Ждём закрытия Excel"))
                    controller.fixtureObserveExcelProcesses([])
                    controller.fixtureObserveExcelProcesses(["reopened-excel"])
                    precondition(controller.fixturePage == .activation && controller.fixtureCopy.contains("Главная → Надстройки"))
                    controller.fixtureReviewPair(); try await wait { controller.fixtureCanApprove }; controller.fixtureDecline(); try await wait { !controller.fixtureRunning }
                }
            }
        } else if mode == "metadata" {
            controller.fixtureRepair(); try await wait { controller.fixtureCanApprove }; precondition(controller.fixtureCopy.contains("Сверить записи установки?") && controller.fixtureTechnicalCopy.contains("Только сверка") && controller.fixtureTechnicalCopy.contains("добавление клиентов")); controller.fixtureApprove(); try await wait { !controller.fixtureRunning }; precondition(controller.fixtureCopy.contains("Записи сверены"))
        } else if mode == "resource" {
            controller.fixtureRepair(); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureResourceCount == 1 && !controller.fixtureTechnicalCopy.contains("DO-NOT-DISPLAY") && !controller.fixtureStatusText.contains("DO-NOT-DISPLAY"))
            try picture(controller, "steps")
            controller.fixtureRepairResource(0); try await wait { controller.fixtureCanApprove }
            precondition(controller.fixtureCopy.contains("Разрешите починку") && controller.fixtureTechnicalCopy.contains("excel.xml")); controller.fixtureApprove(); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureCopy.contains("Шаг починки выполнен"))
        } else if mode == "prior-erasure" {
            controller.fixtureUninstall(erase: false); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureTechnicalCopy.contains("Recovery не сохранён полностью") && !controller.fixtureCanApprove)
        } else {
            controller.fixtureUninstall(erase: ["erase", "erase-no-trust", "decline-erase"].contains(mode))
            try await wait { controller.fixtureCanApprove }; precondition(controller.fixtureKeyboardCycle && controller.fixtureCanDecline && !controller.fixtureStepsVisible)
            precondition(controller.fixtureCopy.contains("Останется в книгах: скрытый лист") && controller.fixtureDestructiveApproval)
            precondition(controller.fixtureCopy.contains("Удалить Excel MCP?") && controller.fixturePermissionButtons == ["Удалить Excel MCP", "Отмена"])
            if mode == "retain" { try picture(controller, "uninstall") }
            if mode == "retain" { // Changing the answer asks for a new plan and agrees to nothing.
                for requested in [true, false] {
                    controller.fixtureToggleErase(); precondition(!controller.fixtureCanApprove)
                    try await wait { controller.fixtureCanApprove && controller.fixtureEraseRequested == requested }
                }
            }
            if mode == "unapproved-success" || mode == "decline-plan" { controller.fixtureDecline() } else { controller.fixtureApprove() }
            if ["unexpected-erase", "reused-id", "wrong-installation"].contains(mode) { try await wait { !controller.fixtureRunning } }
            else if mode == "unapproved-success" { try await wait { !controller.fixtureRunning } }
            else if mode == "decline-plan" || mode == "retain-no-trust" { try await wait { !controller.fixtureRunning } }
            else {
                if mode != "erase-no-trust" {
                    try await wait { controller.fixtureCanDecline }; precondition(!controller.fixtureCanApprove && controller.fixtureTechnicalCopy.contains("127.0.0.1") && controller.fixturePermissionButtons[0] == "Удалить сертификат")
                    if mode == "retain" { try picture(controller, "certificate") }
                    if mode == "decline-ssl" { controller.fixtureDecline() }
                    else { controller.fixtureAcknowledgeTrust(true); controller.fixtureApprove() }
                }
                if mode == "erase" || mode == "erase-no-trust" || mode == "decline-erase" {
                    try await wait { controller.fixtureCanDecline }; precondition(controller.fixtureEraseAcknowledgementsVisible && !controller.fixtureCanApprove)
                    if mode == "erase" { try picture(controller, "erase") }
                    if mode == "decline-erase" { controller.fixtureDecline() }
                    else { for index in 0..<3 { controller.fixtureAcknowledgeErase(index); precondition(controller.fixtureCanApprove == (index == 2)) }; controller.fixtureApprove() }
                }
                try await wait { !controller.fixtureRunning }
            }
            if ["retain", "retain-no-trust", "erase", "erase-no-trust"].contains(mode) { precondition(controller.fixtureCopy.contains("Excel MCP удалён") && !controller.fixtureStatusText.contains("Ждём") && controller.fixturePrimaryTitle == "Готово") }
            if mode == "decline-plan" { precondition(controller.fixtureCopy.contains("Ничего не изменено")) }
            if mode == "partial" || mode == "decline-ssl" { precondition(controller.fixtureCopy.contains("Удалено не всё") && controller.fixtureTechnicalCopy.contains("conflict") && controller.fixtureTechnicalCopy.contains("Recovery-данные сохранены")) }
            if ["wrong-installation", "unexpected-erase", "reused-id", "extra-frame", "unapproved-success"].contains(mode) { precondition(controller.fixtureCopy.contains("Не удалось завершить удаление") && !controller.fixtureCopy.contains("Excel MCP удалён")) }
        }
        precondition(!controller.fixtureHasPasswordField && !controller.fixtureCopy.contains("DO-NOT-DISPLAY"))
        controller.fixtureResize(); precondition(controller.fixtureLayoutIsBounded)
        controller.fixtureSetOptions(.init()); try await wait { !controller.fixtureRunning }; precondition(controller.fixturePage == .activation)
        precondition(controller.fixtureVisibleButtons.filter { $0 == "Починить подключение" }.count == 1, controller.fixtureVisibleButtons.joined(separator: "; ")) // The name the pane sends people to.
        controller.fixtureShowClients(); precondition(controller.fixturePage == .clients && !controller.fixtureContinueEnabled && controller.fixtureVisibleButtons.contains("Назад"))
        controller.fixtureSelect(.codex, selected: true); precondition(controller.fixtureContinueEnabled)
        controller.close(); print("PASS operation fixture: " + mode)
    }
    static func child() throws {
        guard CommandLine.arguments.count == 3, let home = ProcessInfo.processInfo.environment["HOME"], FileManager.default.currentDirectoryPath == home,
              ProcessInfo.processInfo.environment["PATH"] == "/usr/bin:/bin:/usr/sbin:/sbin", ProcessInfo.processInfo.environment["EXCEL_MCP_PAIRING_SECRET"] == nil else { throw OperationError.invalid }
        let mode = try String(contentsOfFile: home + "/operation-mode", encoding: .utf8), request = try read(), action = CommandLine.arguments[2]
        let clients = (request["discovery"] as! [String: Any])["clients"] as! [String]
        if action == "status" {
            if FileManager.default.fileExists(atPath: home + "/slow-status") { Thread.sleep(forTimeInterval: 1) }
            var result = status(home, clients: clients)
            if mode.hasPrefix("addin-") {
                var report = result["report"] as! [String: Any]
                var checks: [[String: Any]] = ["private-state", "tls", "manifest"].map { ["component": $0, "state": "configured", "evidence": "configuration", "observed_at": time, "next_action": "none"] }
                checks += [("trust", "system-ssl-trust"), ("relay", "authenticated-relay"), ("addin-assets", "authenticated-relay"), ("workbook", "authenticated-workbook")].map { ["component": $0.0, "state": "verified", "evidence": $0.1, "observed_at": time, "next_action": "none"] }
                if mode != "addin-current" && !FileManager.default.fileExists(atPath: home + "/addin-updated") {
                    checks[2]["code"] = "MANIFEST_OUTDATED"; checks[2]["next_action"] = "repeat-connection"
                }
                if mode.hasPrefix("addin-code") {
                    checks[2]["code"] = nil; checks[2]["next_action"] = "none"
                    if !FileManager.default.fileExists(atPath: home + "/panel-connected") {
                        checks.removeAll { $0["component"] as? String == "workbook" }
                        checks.append(["component": "workbook", "state": "waiting-for-workbook", "evidence": "none", "next_action": "open-addin", "code": "NO_WORKBOOK"])
                        report["panel_request"] = ["identity": hash, "code": "0421"]
                    }
                }
                report["checks"] = checks; result["report"] = report
            }
            if mode.hasPrefix("continue-") {
                var report = result["report"] as! [String: Any]
                var checks = report["checks"] as! [[String: Any]]
                if !FileManager.default.fileExists(atPath: home + "/restored-fixture") {
                    checks.append(["component": "manifest", "state": "repair-required", "evidence": "none", "next_action": "repair", "code": "MANIFEST_MISSING"])
                }
                report["checks"] = checks; result["report"] = report
            }
            try emit(result); return
        }
        if action == "connect" {
            precondition(clients.isEmpty && request["panel_request"] as? [String: String] == ["identity": hash, "code": "0421"] && Set(request.keys) == ["version", "discovery", "panel_request"])
            precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
            try Data().write(to: URL(fileURLWithPath: home + "/panel-connected"))
            if mode == "addin-code-changed" { try emit(["version": 1, "action": "connect", "stage": "failed", "error_code": "PANEL_REQUEST_CHANGED"]); Darwin.exit(1) }
            try emit(["version": 1, "action": "connect", "stage": "connected"]); return
        }
        if action == "pair" && mode.hasPrefix("addin-") {
            let log = home + "/pair-runs", before = (try? Data(contentsOf: URL(fileURLWithPath: log))) ?? Data()
            try (before + Data([1])).write(to: URL(fileURLWithPath: log))
            try emit(["version": 1, "action": "pair", "stage": "preview", "plan_id": id, "preview_sha256": hash, "preview": [:]])
            let choice = try read(); precondition(choice["action"] as? String != "cancel"); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
            if mode == "addin-update-failed" { Darwin.exit(1) }
            try Data().write(to: URL(fileURLWithPath: home + "/addin-updated"))
            try emit(["version": 1, "action": "pair", "stage": "invitation-configured", "plan_id": id, "invitation_issued": true, "invitation_expires_at": expiry, "next_action": "save-and-reload-excel-addin"]); return
        }
        if action == "pair" {
            try emit(["version": 1, "action": "pair", "stage": "preview", "plan_id": id, "preview_sha256": hash, "preview": [:]])
            let choice = try read(); precondition(choice["action"] as? String == "cancel"); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
            try emit(["version": 1, "action": "pair", "stage": "cancelled", "plan_id": id]); return
        }
        if action == "apply" { precondition(request["stream_progress"] as? Bool == true); try progressChild(home, mode); return }
        if action == "repair" {
            if mode == "metadata" {
                try emit(metadataReviewPreview()); let choice = try read(); precondition(choice["approve_effects"] as? Bool == true); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
                var result = base("metadata-reconciled", "repair"); result["complete"] = true; result["completed_steps"] = ["recorded-metadata-reconciled"]; try emit(result); return
            }
            if request["resource_repair"] == nil { try emit(review()); Darwin.exit(1) }
            precondition((request["resource_repair"] as! [String: Any])["operation"] as? String == "missing-manifest")
            if mode == "continue-conflict" { try emit(review()); Darwin.exit(1) }
            if mode == "continue-wrong-installation" {
                var frame = resource(), p = resource()["resource_preview"] as! [String: Any]
                var details = p["details"] as! [String: Any]
                let other = "install-v1." + String(repeating: "e", count: 32)
                p["installation_id"] = other; details["installation_id"] = other; p["details"] = details; frame["resource_preview"] = p
                try emit(frame); while true { pause() }
            }
            try emit(resource()); let choice = try read(); precondition(choice["kind"] as? String == "effects" && choice["approve_effects"] as? Bool == true); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
            if mode == "continue-normal" { try Data("only fixture effect".utf8).write(to: URL(fileURLWithPath: home + "/restored-fixture")) }
            var o = base("resource-step-completed-reevaluate", "repair"); o["completed_steps"] = ["missing-manifest"]; o["resource_outcome"] = ["operation": "missing-manifest", "step_complete": true, "file_committed": true, "invitation_issued": true]; try emit(o); return
        }
        precondition(action == "uninstall" && clients.isEmpty)
        if mode == "prior-erasure" {
            var o = base("recovery-erasure-recorded"); o["recovery_retained"] = false; o["error_code"] = "RECOVERY_ERASURE_REVIEW_REQUIRED"
            o["recovery_erase_result"] = ["files_erased": 8, "committed": true, "pending": false, "cancelled": false]
            try emit(o); Darwin.exit(1)
        }
        let wantsErase = request["recovery_policy"] as? String == "request-erase"
        let wantsSSL = !mode.hasSuffix("no-trust")
        try emit(preview(wantsErase, wantsSSL)); let general = try read()
        if mode == "decline-plan" { precondition(general["approve_effects"] as? Bool == false); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty); try emit(base("cancelled")); return }
        if mode == "unapproved-success" {
            precondition(general["approve_effects"] as? Bool == false)
            var o = base("uninstalled-recovery-retained"); o["complete"] = true
            o["completed_steps"] = ["bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed"]
            o["owned_files_result"] = ["quarantined_items": [], "retained_items": [], "effect_pending": false, "ownership_pending": false, "cancelled": false]
            try emit(o); return
        }
        if mode == "retain", general["approve_effects"] as? Bool == false { try emit(base("cancelled")); return }
        precondition(general["approve_effects"] as? Bool == true)
        if mode == "unexpected-erase" { try emit(erase()); return }
        var target = ssl()
        if mode == "wrong-installation" { var p = target["ssl_removal_preview"] as! [String: Any]; p["installation_id"] = id; target["ssl_removal_preview"] = p }
        if mode == "reused-id" { var p = target["ssl_removal_preview"] as! [String: Any]; p["plan_id"] = id; target["ssl_removal_preview"] = p; target["plan_id"] = id }
        if wantsSSL {
            try emit(target)
            if mode == "wrong-installation" || mode == "reused-id" { while true { pause() } }
            let sslChoice = try read(); precondition(sslChoice["approve_ssl_removal"] != nil && sslChoice["fingerprint"] == nil)
            if mode == "decline-ssl" || mode == "partial" { precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty); try emit(partial()); Darwin.exit(1) }
            precondition(sslChoice["approve_ssl_removal"] as? Bool == true && sslChoice["no_concurrent_trust_edits"] as? Bool == true)
        }
        var erased = false
        if wantsErase {
            try emit(erase()); let loss = try read(); erased = loss["approve_recovery_erase"] as? Bool == true
            precondition(!erased || loss["accept_restore_loss"] as? Bool == true && loss["accept_operation_status_loss"] as? Bool == true && loss["accept_no_forensic_wipe"] as? Bool == true)
        }
        precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
        var o = base(erased ? "uninstalled-recovery-erased" : "uninstalled-recovery-retained"); o["complete"] = true; o["recovery_retained"] = !erased
        o["completed_steps"] = ["bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed"] + (wantsSSL ? ["ssl-trust-removed"] : []) + (erased ? ["recovery-data-erased"] : [])
        o["owned_files_result"] = ["quarantined_items": [], "retained_items": [], "effect_pending": false, "ownership_pending": false, "cancelled": false]
        if erased || wantsErase { o["recovery_erase_result"] = ["files_erased": erased ? 8 : 0, "committed": erased, "pending": false, "cancelled": !erased] }
        try emit(o); if mode == "extra-frame" { try emit(o) }
    }
    static func progressChild(_ home: String, _ mode: String) throws {
        let state = home + "/Library/Application Support/excel-live-mcp", app = home + "/Applications/Excel MCP.app"
        let runtime: [String: Any] = ["version": 1, "installation_id": installation, "generation": 1, "app_bundle": app, "executable": app + "/Contents/MacOS/excel-live-mcp", "state_dir": state, "listen": "127.0.0.1:33017", "origin": "https://127.0.0.1:33017", "tls": ["ca": state + "/tls/ca.pem", "certificate": state + "/tls/server-chain.pem", "private_key": state + "/tls/server-key.pem"]]
        let d = status(home, clients: [])["discovery"]!
        let plan: [String: Any] = ["version": 1, "plan_id": id, "based_on_generation": 0, "created_at": time, "expires_at": expiry, "runtime": runtime, "clients": [], "effects": [["kind": "publish-private-state"]]]
        var p: [String: Any] = ["step": "private-preparation"]
        let fresh = ISO8601DateFormatter().string(from: Date().addingTimeInterval(600))
        func progress() throws { try emit(["version": 1, "action": "apply", "stage": "progress", "plan_id": id, "first_install": true, "first_progress": p]) }
        if mode == "progress-before-approval" { try progress(); return }
        try emit(["version": 1, "action": "apply", "stage": "preview", "plan_id": id, "preview_sha256": hash, "first_install": true, "preview": ["plan": plan, "discovery": d, "noop": false]])
        _ = try read(); try progress()
        if mode == "progress-regression" { try progress(); return }
        p["step"] = "trust-consent"; for flag in ["private_state_prepared", "tls_prepared", "owner_prepared", "recovery_prepared"] { p[flag] = true }; try progress()
        try emit(["version": 1, "action": "apply", "stage": "ssl-trust-preview", "plan_id": id, "preview_sha256": String(repeating: "f", count: 64), "first_install": true, "ssl_trust_preview": ["fingerprint": hash, "domain": "user", "purpose": "ssl", "hostname": "127.0.0.1", "not_before": time, "not_after": "2027-10-08T00:00:00Z", "original_expiry": expiry, "no_atomic_trust_cas": true]])
        let choice = try read(); precondition(choice["approve_ssl"] as? Bool == true); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
        for step in ["ssl-trust", "service-files", "service-start", "manifest", "clients"] {
            p["step"] = step
            if step == "service-files" { p["ssl_verified"] = true }; if step == "service-start" { p["service_files_committed"] = true }; if step == "manifest" { p["service_started"] = true }; if step == "clients" { p["manifest_committed"] = true; p["invitation_issued"] = true; p["invitation_expires_at"] = fresh }; try progress()
        }
        p["step"] = "configured-waiting-for-activation"; p["clients_configured"] = true
        try emit(["version": 1, "action": "apply", "stage": "configured-waiting-for-activation", "plan_id": id, "first_install": true, "first_progress": p])
    }
}
private enum OperationError: Error { case invalid, timeout }
private struct OperationExecutable {
    let root: URL, home: URL, bundle: URL
    init(_ mode: String) throws {
        root = URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent(".cache/swift-operation-" + UUID().uuidString)
        home = root.appendingPathComponent("Home"); bundle = home.appendingPathComponent("Applications/Excel MCP.app")
        try FileManager.default.createDirectory(at: bundle.appendingPathComponent("Contents/MacOS"), withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let binary = bundle.appendingPathComponent("Contents/MacOS/excel-live-mcp")
        try FileManager.default.copyItem(at: URL(fileURLWithPath: CommandLine.arguments[0]).standardizedFileURL, to: binary); try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: binary.path)
        let info = try PropertyListSerialization.data(fromPropertyList: ["CFBundleIdentifier": "local.excel-live-mcp", "CFBundleExecutable": "ExcelMCP"], format: .xml, options: 0)
        try info.write(to: bundle.appendingPathComponent("Contents/Info.plist")); try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: bundle.appendingPathComponent("Contents/Info.plist").path)
        try Data(mode.utf8).write(to: home.appendingPathComponent("operation-mode"))
    }
    func executable() throws -> WizardExecutable { try WizardExecutable.fixture(bundle: bundle, home: home) }
    func remove() { try? FileManager.default.removeItem(at: root) }
}
