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
        let deadline = presentation.invitationExpiry!; presentation.tick(now: deadline.addingTimeInterval(-1)); precondition(!presentation.invitationExpired); presentation.tick(now: deadline); precondition(presentation.invitationExpired && presentation.invitationText!.contains("не отзывает") && presentation.title.contains("истекло"))
        presentation.begin(.status); precondition(presentation.report == nil); presentation.consume(.frame(try decode(status("/Users/Fixture", clients: []), .status))); precondition(presentation.report == nil); presentation.consume(.finished(0)); precondition(presentation.invitationExpiry == deadline)
        let reviewFrame = try decode(review(), .repair); precondition(!reviewFrame.maintenance!.summary.contains("DO-NOT-DISPLAY") && reviewFrame.maintenance!.selectors.count == 1)
        print("PASS: typed diagnostics and negative shapes, deadline preserved across checks, no secret/raw next-action rendering")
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
        precondition(controller.fixturePrimaryTitle == "Продолжить настройку" && !controller.fixtureCanApprove)
        let marker = fixture.home.appendingPathComponent("restored-fixture")
        precondition(!FileManager.default.fileExists(atPath: marker.path)) // Startup/status never restore.
        if mode == "continue-normal" {
            try controller.fixtureImage(FileManager.default.currentDirectoryPath + "/.cache/continuation-missing.png")
        }
        controller.fixturePrimary()
        try await wait { !controller.fixtureRunning }
        if mode == "continue-normal" {
            precondition(FileManager.default.fileExists(atPath: marker.path))
            precondition(controller.fixtureStatusText.contains("Ждём закрытия Excel"))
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
                    precondition(controller.fixtureStatusText.contains("Ждём закрытия Excel"))
                    controller.fixtureObserveExcelProcesses([])
                    controller.fixtureObserveExcelProcesses(["reopened-excel"])
                    precondition(controller.fixturePage == .activation && controller.fixtureCopy.contains("Главная → Надстройки"))
                    controller.fixtureReviewPair(); try await wait { controller.fixtureCanApprove }; controller.fixtureDecline(); try await wait { !controller.fixtureRunning }
                }
            }
        } else if mode == "metadata" {
            controller.fixtureRepair(); try await wait { controller.fixtureCanApprove }; precondition(controller.fixtureCopy.contains("Только сверка")); controller.fixtureApprove(); try await wait { !controller.fixtureRunning }; precondition(controller.fixtureCopy.contains("Обслуживание завершено"))
        } else if mode == "resource" {
            controller.fixtureRepair(); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureResourceCount == 1 && !controller.fixtureStatusText.contains("DO-NOT-DISPLAY"))
            controller.fixtureRepairResource(0); try await wait { controller.fixtureCanApprove }
            precondition(controller.fixtureCopy.contains("excel.xml")); controller.fixtureApprove(); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureCopy.contains("Ресурсный шаг завершён"))
        } else if mode == "prior-erasure" {
            controller.fixtureUninstall(erase: false); try await wait { !controller.fixtureRunning }
            precondition(controller.fixtureStatusText.contains("Recovery не сохранён полностью") && !controller.fixtureCanApprove)
        } else {
            controller.fixtureUninstall(erase: ["erase", "erase-no-trust", "decline-erase"].contains(mode))
            try await wait { controller.fixtureCanApprove }; precondition(controller.fixtureKeyboardCycle && controller.fixtureCanDecline)
            if mode == "unapproved-success" || mode == "decline-plan" { controller.fixtureDecline() } else { controller.fixtureApprove() }
            if ["unexpected-erase", "reused-id", "wrong-installation"].contains(mode) { try await wait { !controller.fixtureRunning } }
            else if mode == "unapproved-success" { try await wait { !controller.fixtureRunning } }
            else if mode == "decline-plan" || mode == "retain-no-trust" { try await wait { !controller.fixtureRunning } }
            else {
                if mode != "erase-no-trust" {
                    try await wait { controller.fixtureCanDecline }; precondition(!controller.fixtureCanApprove && controller.fixtureCopy.contains("127.0.0.1"))
                    if mode == "decline-ssl" { controller.fixtureDecline() }
                    else { controller.fixtureAcknowledgeTrust(true); controller.fixtureApprove() }
                }
                if mode == "erase" || mode == "erase-no-trust" || mode == "decline-erase" {
                    try await wait { controller.fixtureCanDecline }; precondition(controller.fixtureEraseAcknowledgementsVisible && !controller.fixtureCanApprove)
                    if mode == "decline-erase" { controller.fixtureDecline() }
                    else { for index in 0..<3 { controller.fixtureAcknowledgeErase(index); precondition(controller.fixtureCanApprove == (index == 2)) }; controller.fixtureApprove() }
                }
                try await wait { !controller.fixtureRunning }
            }
            if ["retain", "retain-no-trust", "erase", "erase-no-trust"].contains(mode) { precondition(controller.fixtureCopy.contains("Обслуживание завершено")) }
            if mode == "decline-plan" { precondition(controller.fixtureCopy.contains("План обслуживания отклонён")) }
            if mode == "partial" || mode == "decline-ssl" { precondition(controller.fixtureStatusText.contains("conflict") && controller.fixtureStatusText.contains("Recovery-данные сохранены")) }
            if ["wrong-installation", "unexpected-erase", "reused-id", "extra-frame", "unapproved-success"].contains(mode) { precondition(controller.fixtureCopy.contains("Не удалось завершить настройку") && !controller.fixtureCopy.contains("Обслуживание завершено")) }
        }
        precondition(!controller.fixtureHasPasswordField && !controller.fixtureCopy.contains("DO-NOT-DISPLAY"))
        controller.fixtureResize(); precondition(controller.fixtureLayoutIsBounded)
        controller.fixtureSetOptions(.init()); try await wait { !controller.fixtureRunning }; precondition(controller.fixturePage == .activation)
        controller.fixtureShowClients(); precondition(controller.fixturePage == .clients && controller.fixtureContinueEnabled)
        controller.close(); print("PASS operation fixture: " + mode)
    }
    static func child() throws {
        guard CommandLine.arguments.count == 3, let home = ProcessInfo.processInfo.environment["HOME"], FileManager.default.currentDirectoryPath == home,
              ProcessInfo.processInfo.environment["PATH"] == "/usr/bin:/bin:/usr/sbin:/sbin", ProcessInfo.processInfo.environment["EXCEL_MCP_PAIRING_SECRET"] == nil else { throw OperationError.invalid }
        let mode = try String(contentsOfFile: home + "/operation-mode", encoding: .utf8), request = try read(), action = CommandLine.arguments[2]
        let clients = (request["discovery"] as! [String: Any])["clients"] as! [String]
        if action == "status" {
            var result = status(home, clients: clients)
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
        if action == "pair" {
            try emit(["version": 1, "action": "pair", "stage": "preview", "plan_id": id, "preview_sha256": hash, "preview": [:]])
            let choice = try read(); precondition(choice["action"] as? String == "cancel"); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
            try emit(["version": 1, "action": "pair", "stage": "cancelled", "plan_id": id]); return
        }
        if action == "apply" { precondition(request["stream_progress"] as? Bool == true); try progressChild(home, mode); return }
        if action == "repair" {
            if mode == "metadata" {
                var p = metadata(), o = base("preview", "repair"); p["scope"] = "recorded-uninstall-metadata-only"; p["action"] = "repair"; p["recovery_policy"] = "retain"; p["items"] = []
                o["plan_id"] = id; o["preview_sha256"] = hash; o["preview"] = p; try emit(o); let choice = try read(); precondition(choice["approve_effects"] as? Bool == true); precondition(FileHandle.standardInput.readDataToEndOfFile().isEmpty)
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
            if step == "service-files" { p["ssl_verified"] = true }; if step == "service-start" { p["service_files_committed"] = true }; if step == "manifest" { p["service_started"] = true }; if step == "clients" { p["manifest_committed"] = true; p["invitation_issued"] = true; p["invitation_expires_at"] = expiry }; try progress()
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
