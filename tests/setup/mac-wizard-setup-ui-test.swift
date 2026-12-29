import Foundation
import AppKit
import Darwin

// Every subprocess is a copied copy of this test Mach-O. No real engine,
// Keychain, client configuration, Excel, launchd or workbook is touched.
@main struct WizardSetupUIFixtureTests {
    @MainActor static func main() async throws {
        if CommandLine.arguments.dropFirst().first == "setup" { try child(); return }
        let incoming = FileHandle.standardInput.readDataToEndOfFile()
        if !incoming.isEmpty {
            var framer = WizardFramer()
            let frames = try framer.append(incoming); try framer.finish()
            precondition(frames.count == 14)
            for (index, raw) in frames.enumerated() {
                let frame = try WizardFrame.decode(raw, expected: index < 6 ? .status : .apply)
                if index < 6 { precondition(frame.discovery != nil) }
                else { precondition(frame.setupPreview != nil && frame.isPreview) }
            }
            print("PASS: 14 exact Go-writer metadata envelopes, first/resume/add-client/renewed/replacement/null slices/noop/existing config")
        }
        try projectionNegatives()
        try requestOptions()
        _ = NSApplication.shared
        for mode in ["normal", "missing-code", "missing-clients", "missing-excel", "profile-review", "private-review", "app-review", "first", "client-mismatch", "noop", "existing-config"] {
            try await window(mode: mode)
        }
        for mask in 0..<(1 << WizardClient.allCases.count) { try await selection(mask: mask) }
        for mask in 1..<(1 << WizardClient.allCases.count) { try await linearSelection(mask: mask) }
        try await linearPermission(allow: true)
        try await linearPermission(allow: false)
        try diagnosticHistory()
        try await cancellation()
        print("PASS: setup UI fixtures, prerequisite/selection/profile gates, concrete preview, separate trust, decline, no password")
    }

    static func package(_ path: String) -> [String: Any] { ["path": path, "present": true] }
    static func discovery(home: String, selected: [String], mode: String) -> [String: Any] {
        let clients = selected.map { name -> [String: Any] in
            var value: [String: Any] = ["client": name, "application": package(home + "/Applications/Client.app"),
                "config_path": home + (name == "codex" ? "/.codex/config.toml" : name == "claude-code" ? "/.claude.json" : name == "gemini-cli" ? "/.gemini/settings.json" : name == "antigravity" ? "/.gemini/config/mcp_config.json" : "/Library/Application Support/Claude/claude_desktop_config.json"),
                "config_present": false, "needs_directory": true, "create_directories": [home + "/Pending"]]
            if name == "claude-code" && mode == "missing-code" || mode == "missing-clients" { value["application"] = ["present": false, "issue": name == "claude-code" ? "confirm-executable" : "not-installed"] }
            if name == "codex" && mode == "profile-review" { value.removeValue(forKey: "config_path"); value["issue"] = "profile-review" }
            return value
        }
        var value: [String: Any] = ["application": package(home + "/Applications/Excel MCP.app"),
                "excel": mode == "missing-excel" ? ["present": false, "issue": "not-installed"] : package("/Applications/Microsoft Excel.app"), "clients": clients]
        if mode == "private-review" { value["private_issue"] = "reconcile-effects" }
        if mode == "app-review" { value["application"] = ["present": false, "issue": "move-application"] }
        return value
    }
    static func effects(home: String, selected: [String], first: Bool) -> [String: Any] {
        let state = home + "/Library/Application Support/excel-live-mcp", app = home + "/Applications/Excel MCP.app"
        let runtime: [String: Any] = ["version": 1, "installation_id": id, "generation": first ? 1 : 4, "app_bundle": app,
            "executable": app + "/Contents/MacOS/excel-live-mcp", "state_dir": state, "listen": "127.0.0.1:33017", "origin": "https://127.0.0.1:33017",
            "tls": ["ca": state + "/tls/ca.pem", "certificate": state + "/tls/server-chain.pem", "private_key": state + "/tls/server-key.pem"]]
        var effects: [[String: Any]] = [["kind": "publish-private-state"]]
        if first { effects += ["prepare-tls", "trust-ssl", "start-service", "install-manifest"].map { ["kind": $0] } }
        effects += selected.map { ["kind": "configure-client", "client": $0] }
        let plan: [String: Any] = ["version": 1, "plan_id": id, "based_on_generation": first ? 0 : 3, "created_at": "2026-10-07T00:00:00Z", "expires_at": "2026-10-07T00:15:00Z", "runtime": runtime, "clients": selected, "effects": effects]
        var object: [String: Any] = ["version": 1, "action": "apply", "stage": "preview", "plan_id": id, "preview_sha256": hash,
            "preview": ["plan": plan, "discovery": discovery(home: home, selected: selected, mode: "normal"), "noop": false]]
        if first { object["first_install"] = true }
        return object
    }
    static let id = "install-v1." + String(repeating: "a", count: 32)
    static let hash = String(repeating: "b", count: 64)
    static func data(_ object: [String: Any]) throws -> Data { try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys]) }
    static func rejected(_ body: () throws -> Void) { do { try body(); preconditionFailure("unsafe metadata accepted") } catch {} }

    static func projectionNegatives() throws {
        let original = effects(home: "/Users/Fixture", selected: ["codex"], first: false)
        let decoded = try WizardFrame.decode(data(original), expected: .apply)
        precondition(decoded.setupPreview?.clients == [.codex])
        for mutation in ["unknown", "bidi-path", "wrong-client", "unknown-effect", "wrong-origin", "wrong-plan", "extra-secret", "wrong-kind", "mismatched-discovery", "untagged-resume", "numeric-resume"] {
            var object = original
            var preview = object["preview"] as! [String: Any], plan = preview["plan"] as! [String: Any]
            var d = preview["discovery"] as! [String: Any], runtime = plan["runtime"] as! [String: Any]
            switch mutation {
            case "unknown": d["private_issue"] = "DO-NOT-DISPLAY"
            case "bidi-path": runtime["state_dir"] = "/Users/Fixture/\u{202e}secret/excel-live-mcp"
            case "wrong-client": plan["clients"] = ["other"]
            case "unknown-effect": plan["effects"] = [["kind": "run-command"]]
            case "wrong-origin": runtime["origin"] = "https://example.com"
            case "wrong-plan": plan["plan_id"] = "install-v1." + String(repeating: "c", count: 32)
            case "extra-secret": d["secret"] = "DO-NOT-DISPLAY"
            case "wrong-kind": var clients = d["clients"] as! [[String: Any]]; clients[0]["config_present"] = 1; d["clients"] = clients
            case "untagged-resume": preview["resume_prepared"] = true
            case "numeric-resume": preview["resume_prepared"] = 1
            default: d["clients"] = []
            }
            plan["runtime"] = runtime; preview["plan"] = plan; preview["discovery"] = d; object["preview"] = preview
            rejected { _ = try WizardFrame.decode(data(object), expected: .apply) }
        }
        var empty = original
        empty["preview"] = [:]
        var presentation = WizardPresentation()
        presentation.begin(.apply); presentation.consume(.frame(try WizardFrame.decode(data(empty), expected: .apply)))
        precondition(!presentation.canApprove)
    }

    static func requestOptions() throws {
        let home = URL(fileURLWithPath: "/Users/Fixture")
        var options = WizardDiscoveryOptions.observed(home: home, environment: ["CODEX_HOME": "/Users/Fixture/Other Codex", "CLAUDE_CONFIG_DIR": "/Users/Fixture/Other Claude"], exists: { $0 == "/Users/Fixture/.local/bin/claude" })
        let request = try options.discovery(clients: [.codex, .claudeCode])
        precondition((request["codex"] as? [String: Any])?["override_home"] as? String == "/Users/Fixture/Other Codex")
        precondition((request["claude_code"] as? [String: Any])?["confirmed_config_file"] == nil)
        precondition(request["claude_code_executable"] as? String == "/Users/Fixture/.local/bin/claude")
        let unselected = try options.discovery(clients: [.claudeDesktop])
        precondition(unselected.keys.sorted() == ["clients"])
        options.codexConfig = "/Users/Fixture/Other Codex/config.toml"
        let confirmed = try options.discovery(clients: [.codex])
        precondition((confirmed["codex"] as? [String: Any])?["confirmed_config_file"] as? String == options.codexConfig)
        let invalid = WizardDiscoveryOptions.observed(home: home, environment: ["CODEX_HOME": "relative-secret"], exists: { _ in false })
        rejected { _ = try invalid.discovery(clients: [.codex]) }
        let unaffected = try invalid.discovery(clients: [.claudeDesktop])
        precondition(unaffected.keys.sorted() == ["clients"])
        let ambiguous = WizardDiscoveryOptions.observed(home: home, environment: [:], exists: { $0.hasSuffix("/bin/claude") })
        precondition(ambiguous.claudeExecutable == nil)
        options.claudeExecutable = "/Users/Fixture/run-anything"
        rejected { _ = try options.discovery(clients: [.claudeCode]) }
        var google = WizardDiscoveryOptions.observed(home: home, environment: ["GEMINI_CLI_HOME": "/Users/Fixture/Other Google", "GEMINI_CLI_SYSTEM_SETTINGS_PATH": "/Users/Fixture/Policies/settings.json"], exists: { $0 == "/opt/homebrew/bin/gemini" })
        google.geminiConfig = "/Users/Fixture/Other Google/.gemini/settings.json"
        google.antigravityConfig = "/Users/Fixture/.gemini/config/mcp_config.json"
        let googleRequest = try google.discovery(clients: [.geminiCLI, .antigravity])
        let gemini = googleRequest["gemini_cli"] as! [String: Any]
        precondition(gemini["override_home"] as? String == "/Users/Fixture/Other Google")
        precondition(gemini["confirmed_config_file"] as? String == google.geminiConfig)
        precondition(gemini["system_settings_path"] as? String == google.geminiSystemSettings)
        precondition(googleRequest["gemini_executable"] as? String == "/opt/homebrew/bin/gemini")
        precondition((googleRequest["antigravity"] as? [String: Any])?["confirmed_config_file"] as? String == google.antigravityConfig)
        let noGoogle = try google.discovery(clients: [.codex])
        precondition(noGoogle.keys.sorted() == ["clients"])
        let badGoogle = WizardDiscoveryOptions.observed(home: home, environment: ["GEMINI_CLI_HOME": "relative"], exists: { _ in false })
        rejected { _ = try badGoogle.discovery(clients: [.geminiCLI]) }
        let unaffectedGoogle = try badGoogle.discovery(clients: [.antigravity])
        precondition(unaffectedGoogle.keys.sorted() == ["clients"])
        let emptyGoogle = WizardDiscoveryOptions.observed(home: home, environment: ["GEMINI_CLI_HOME": "", "GEMINI_CLI_SYSTEM_SETTINGS_PATH": "", "GEMINI_CLI_SYSTEM_DEFAULTS_PATH": ""], exists: { _ in false })
        let defaultsGoogle = try emptyGoogle.discovery(clients: [.geminiCLI])
        precondition(defaultsGoogle.keys.sorted() == ["clients"] && !emptyGoogle.invalidGeminiOverride)
        print("PASS: explicit override/confirmation snapshot, no unselected profile, invalid paths and ambiguous CLI fail closed")
    }

    @MainActor static func wait(_ condition: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(8)
        while !condition() && Date() < deadline { try await Task.sleep(nanoseconds: 10_000_000) }
        precondition(condition(), "owned fixture child did not reach expected state")
    }
    @MainActor static func linearSelection(mask: Int) async throws {
        let fixture = try UIExecutableFixture(mode: "linear-add"); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        for (index, client) in WizardClient.allCases.enumerated() where mask & (1 << index) != 0 { controller.fixtureSelect(client, selected: true) }
        precondition(controller.fixtureButtonTitles.contains("Начать настройку"))
        controller.fixtureContinue(); try await wait { !controller.fixtureRunning }
        precondition(controller.fixturePage == .activation && !controller.fixtureAutoConsentAvailable && !controller.fixtureCanApprove, controller.fixtureCopy)
        let log = String(decoding: controller.fixtureDiagnosticData, as: UTF8.self)
        precondition(log.components(separatedBy: " submitted ").count == 2 && !log.contains(" permission "), log)
        controller.close()
        print("PASS linear explicit-start selection: \(mask)")
    }
    @MainActor static func linearPermission(allow: Bool) async throws {
        let fixture = try UIExecutableFixture(mode: allow ? "linear-allow" : "linear-deny"); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        controller.fixtureSelect(.codex, selected: true)
        controller.fixtureContinue(); try await wait { controller.fixtureCanApprove && controller.fixtureCopy.contains("Нужно ваше разрешение") }
        precondition(controller.fixtureVisibleButtons.contains("О сертификате…") && !controller.fixtureVisibleButtons.contains("Удалить Excel MCP…"))
        precondition(!controller.fixtureAutoConsentAvailable && controller.fixtureNormalTrustBoxHidden && !controller.fixtureSpinnerRunning && controller.fixturePermissionAccent)
        precondition(controller.fixturePermissionButtons == ["Разрешить", "Не сейчас"])
        precondition(!controller.fixtureCopy.contains("SHA-256") && controller.fixtureTechnicalCopy.contains("SHA-256"))
        if allow { try controller.fixtureImage(FileManager.default.currentDirectoryPath + "/.cache/setup-permission.png") }
        if allow { controller.fixtureApprove() } else { controller.fixtureDecline() }
        try await wait { !controller.fixtureRunning }
        precondition(allow ? controller.fixturePage == .activation : controller.fixtureCopy.contains("Настройка прервана") && controller.fixturePrimaryTitle == "Продолжить настройку", controller.fixtureCopy)
        controller.close()
        print("PASS linear separate permission allow=\(allow)")
    }
    @MainActor static func diagnosticHistory() throws {
        let history = WizardDiagnosticLog()
        for _ in 0..<200 { history.record(.permission, action: .apply, step: 2) }
        history.record(.failed, action: .apply, failure: .childFailed)
        let data = try history.export(), text = String(decoding: data, as: UTF8.self)
        precondition(history.entries.count == 128 && data.count < 65536 && text.contains("failed action=apply code=childFailed"))
        for forbidden in ["DO-NOT-DISPLAY", "ca_der", "private_key", "invitation", "config.toml", "127.0.0.1", "preview_sha256"] { precondition(!text.contains(forbidden)) }
        print("PASS bounded redacted history/export; only enum actions, stages and exit/error codes")
    }
    @MainActor static func window(mode: String) async throws {
        let fixture = try UIExecutableFixture(mode: mode); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        if mode == "first" { precondition(controller.fixtureCopy.contains("ИИ-сервису"), controller.fixtureCopy); try controller.fixtureImage(FileManager.default.currentDirectoryPath + "/.cache/setup-apps.png") }
        precondition(!controller.fixtureHasPasswordField && !controller.fixtureCopy.contains("DO-NOT-DISPLAY"))
        controller.fixtureResize(); precondition(controller.fixtureLayoutIsBounded, controller.fixtureLayoutGeometry)
        precondition(controller.fixtureTopAndFocusClearance, "small window top/focus clearance: " + controller.fixtureLayoutGeometry)
        precondition(controller.fixtureClientRowsKeepNaturalHeight, "small window stretched client row")
        precondition(controller.fixtureScrollReachesEnd, "small window cannot scroll to all content")
        controller.fixtureResizeLarge()
        precondition(controller.fixtureTopAndFocusClearance, "large window top/focus clearance: " + controller.fixtureLayoutGeometry)
        precondition(controller.fixtureClientRowsKeepNaturalHeight, "large window stretched client row")
        precondition(controller.fixtureScrollReachesEnd)
        controller.fixtureResize()
        if mode == "missing-excel" || mode == "private-review" { precondition(!controller.fixtureContinueEnabled); controller.close(); return }
        if mode == "app-review" { precondition(!controller.fixtureContinueEnabled && controller.fixturePrerequisitesText.contains("Переместите Excel MCP.app в Applications")); controller.close(); return }
        if mode == "missing-clients" {
            precondition(controller.fixtureClientEnabled == Array(repeating: false, count: WizardClient.allCases.count) && !controller.fixtureContinueEnabled)
            controller.fixtureReviewPlan(); try await wait { controller.fixtureCanApprove }
            precondition(controller.fixturePreviewText.contains("локальное состояние") && !controller.fixturePreviewText.contains("Добавить запись"))
            controller.fixtureDecline(); try await wait { !controller.fixtureRunning }
            controller.close(); return
        }
        if mode == "missing-code" { precondition(controller.fixtureClientEnabled == [true, true, false, true, true]) }
        if mode == "profile-review" { precondition(controller.fixtureClientEnabled == [false, true, true, true, true] && controller.fixtureClientText.contains("Нужно проверить настройки") && controller.fixtureVisibleButtons.contains("Указать, где настройки…")) }
        if mode == "client-mismatch" { precondition(!controller.fixtureContinueEnabled); controller.close(); return }
        controller.fixtureSelect(.claudeDesktop, selected: true)
        precondition(controller.fixtureContinueEnabled)
        controller.fixtureReviewPlan()
        try await wait { controller.fixtureCanApprove }
        precondition(controller.fixtureLayoutIsBounded)
        precondition(controller.fixturePage == .changes)
        if mode == "noop" { precondition(controller.fixturePreviewText.contains("Изменений не требуется") && !controller.fixturePreviewText.contains("Добавить запись")) }
        else { precondition(controller.fixturePreviewText.contains("Claude Desktop") && controller.fixturePreviewText.contains("claude_desktop_config.json")) }
        if mode == "existing-config" { precondition(controller.fixturePreviewText.contains("Обновить конфигурацию Claude Desktop") && !controller.fixturePreviewText.contains("Изменить собственную запись")) }
        precondition(!controller.fixtureContinueEnabled)
        if mode == "first" {
            controller.fixtureApprove()
            try await wait { controller.fixtureCanDecline && controller.fixtureTechnicalCopy.contains("SHA-256") }
            precondition(controller.fixtureLayoutIsBounded)
            precondition(controller.fixtureCanApprove && controller.fixtureCanDecline && !controller.fixtureHasPasswordField && controller.fixtureNormalTrustBoxHidden && !controller.fixtureSpinnerRunning && controller.fixturePermissionAccent)
            precondition(controller.fixturePermissionButtons == ["Разрешить", "Не сейчас"])
            controller.fixtureAcknowledgeTrust(true); precondition(controller.fixtureCanApprove)
            controller.fixtureAcknowledgeTrust(false); precondition(controller.fixtureCanApprove && controller.fixtureCanDecline)
            controller.fixtureDecline()
            try await wait { !controller.fixtureRunning }
            precondition(controller.fixturePage == .status && controller.fixtureCopy.contains("Настройка прервана") && !controller.fixtureCopy.contains("Настройки клиентов применены"))
        } else {
            controller.fixtureDecline()
            try await wait { !controller.fixtureRunning }
            precondition(controller.fixturePage == .clients && controller.fixtureCopy.contains("не запускалось"))
        }
        controller.close()
        print("PASS UI fixture: " + mode)
    }

    @MainActor static func selection(mask: Int) async throws {
        let fixture = try UIExecutableFixture(mode: "normal"); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        let chosen = WizardClient.allCases.enumerated().compactMap { mask & (1 << $0.offset) != 0 ? $0.element : nil }
        for client in chosen { controller.fixtureSelect(client, selected: true) }
        precondition(controller.fixtureContinueEnabled == !chosen.isEmpty) // Setup without an assistant is not a setup.
        precondition(controller.fixtureCopy.contains("Выберите хотя бы одно приложение") == chosen.isEmpty)
        controller.fixtureReviewPlan(); try await wait { controller.fixtureCanApprove }
        for client in WizardClient.allCases {
            precondition(controller.fixturePreviewText.contains("Добавить запись " + client.title + ":") == chosen.contains(client))
        }
        controller.fixtureDecline(); try await wait { !controller.fixtureRunning }
        precondition(controller.fixturePage == .clients && controller.fixtureContinueEnabled == !chosen.isEmpty)
        controller.close()
        print("PASS UI client selection: " + String(mask))
    }

    @MainActor static func cancellation() async throws {
        let fixture = try UIExecutableFixture(mode: "normal"); defer { fixture.remove() }
        let controller = WizardWindowController(executable: .success(try fixture.executable()), discoveryOptions: .init())
        try await wait { !controller.fixtureRunning }
        controller.fixtureSelect(.codex, selected: true)
        controller.fixtureReviewPlan(); try await wait { controller.fixtureCanApprove }
        controller.fixtureCancel(); try await wait { !controller.fixtureRunning }
        precondition(!controller.fixtureCanApprove && controller.fixturePage == .status && controller.fixtureCopy.contains("проверьте оставшиеся изменения"))
        controller.fixtureSetOptions(.init()); try await wait { !controller.fixtureRunning }
        precondition(controller.fixturePage == .clients && controller.fixtureContinueEnabled)
        controller.close()
        print("PASS UI cancel: only owned fixture child, fresh read-only inventory after drain")
    }

    static func readLine() throws -> [String: Any] {
        var raw = Data()
        while raw.count < 65536 {
            let byte = FileHandle.standardInput.readData(ofLength: 1)
            if byte.isEmpty { throw UIError.invalid }
            if byte == Data([10]) { return try JSONSerialization.jsonObject(with: raw) as! [String: Any] }
            raw.append(byte)
        }
        throw UIError.invalid
    }
    static func emit(_ object: [String: Any]) throws { var raw = try data(object); raw.append(10); try FileHandle.standardOutput.write(contentsOf: raw) }
    static func child() throws {
        guard CommandLine.arguments.count == 3, let home = ProcessInfo.processInfo.environment["HOME"],
              ProcessInfo.processInfo.environment["CODEX_HOME"] == nil, ProcessInfo.processInfo.environment["CLAUDE_CONFIG_DIR"] == nil else { throw UIError.invalid }
        let mode = try String(contentsOfFile: home + "/gui-fixture-mode", encoding: .utf8)
        let request = try readLine(), input = request["discovery"] as! [String: Any]
        guard Set(input.keys) == ["clients"], let selected = input["clients"] as? [String] else { throw UIError.invalid }
        if CommandLine.arguments[2] == "status" {
            let d = discovery(home: home, selected: mode == "client-mismatch" ? [] : selected, mode: mode)
            let ready = !["missing-code", "missing-clients", "missing-excel", "profile-review", "private-review", "app-review"].contains(mode)
            try emit(["version": 1, "action": "status", "ready_to_plan": ready, "discovery": d, "report": [:]])
            return
        }
        guard CommandLine.arguments[2] == "apply" else { throw UIError.invalid }
        if mode.hasPrefix("linear-") {
            let first = mode != "linear-add"
            try emit(effects(home: home, selected: selected, first: first))
            let general = try readLine()
            precondition(general["approve_effects"] as? Bool == true && general["plan_id"] as? String == id && general["preview_sha256"] as? String == hash)
            if !first { try emit(["version": 1, "action": "apply", "stage": "clients-configured", "plan_id": id, "report": [:]]); return }
            try emit(["version": 1, "action": "apply", "stage": "ssl-trust-preview", "first_install": true, "plan_id": id, "preview_sha256": String(repeating: "d", count: 64),
                "ssl_trust_preview": ["fingerprint": String(repeating: "c", count: 64), "domain": "user", "purpose": "ssl", "hostname": "127.0.0.1", "not_before": "2026-10-07T00:00:00Z", "not_after": "2027-10-07T00:00:00Z", "original_expiry": "2026-10-07T00:15:00Z", "no_atomic_trust_cas": true]])
            let consent = try readLine(), granted = consent["approve_ssl"] as? Bool == true
            precondition(granted == (mode == "linear-allow") && consent["no_concurrent_trust_edits"] as? Bool == granted)
            if !granted { try emit(["version": 1, "action": "apply", "stage": "failed", "first_install": true, "plan_id": id, "error_code": "SETUP_REVIEW_REQUIRED"]); Darwin.exit(1) }
            var progress: [String: Any] = ["step": "configured-waiting-for-activation", "invitation_expires_at": ISO8601DateFormatter().string(from: Date().addingTimeInterval(600))]
            for flag in ["private_state_prepared", "tls_prepared", "owner_prepared", "recovery_prepared", "ssl_verified", "service_files_committed", "service_started", "manifest_committed", "invitation_issued", "clients_configured"] { progress[flag] = true }
            try emit(["version": 1, "action": "apply", "stage": "configured-waiting-for-activation", "first_install": true, "plan_id": id, "first_progress": progress]); return
        }
        var effectFrame = effects(home: home, selected: selected, first: mode == "first")
        if mode == "noop" || mode == "existing-config" {
            var preview = effectFrame["preview"] as! [String: Any], plan = preview["plan"] as! [String: Any]
            if mode == "noop" { plan["effects"] = [["kind": "publish-private-state"]]; preview["noop"] = true }
            else {
                let clients = (preview["discovery"] as! [String: Any])["clients"] as! [[String: Any]]
                var list = plan["effects"] as! [[String: Any]]
                for index in list.indices where list[index]["kind"] as? String == "configure-client" {
                    let path = clients.first { $0["client"] as? String == list[index]["client"] as? String }!["config_path"] as! String
                    list[index]["before"] = ["path": path, "identity": "fixture-identity", "sha256": hash]
                }
                plan["effects"] = list
            }
            preview["plan"] = plan; effectFrame["preview"] = preview
        }
        try emit(effectFrame)
        let choice = try readLine()
        guard choice["plan_id"] as? String == id, choice["preview_sha256"] as? String == hash else { throw UIError.invalid }
        if mode != "first" || choice["approve_effects"] as? Bool == false {
            precondition(choice["approve_effects"] as? Bool == false)
            try emit(["version": 1, "action": "apply", "stage": "cancelled", "plan_id": id]); return
        }
        let fingerprint = String(repeating: "c", count: 64)
        try emit(["version": 1, "action": "apply", "stage": "ssl-trust-preview", "first_install": true, "plan_id": id, "preview_sha256": String(repeating: "d", count: 64),
            "ssl_trust_preview": ["fingerprint": fingerprint, "domain": "user", "purpose": "ssl", "hostname": "127.0.0.1", "not_before": "2026-10-07T00:00:00Z", "not_after": "2027-10-07T00:00:00Z", "original_expiry": "2026-10-07T00:15:00Z", "no_atomic_trust_cas": true]])
        let ssl = try readLine(); precondition(ssl["approve_ssl"] as? Bool == false && ssl["no_concurrent_trust_edits"] as? Bool == false)
        try emit(["version": 1, "action": "apply", "stage": "failed", "first_install": true, "plan_id": id, "error_code": "SETUP_REVIEW_REQUIRED"])
        Darwin.exit(1)
    }
}

private enum UIError: Error { case invalid }
private struct UIExecutableFixture {
    let root: URL
    let home: URL
    let bundle: URL
    init(mode: String) throws {
        root = URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent(".cache/swift-setup-ui-" + UUID().uuidString)
        home = root.appendingPathComponent("Home"); bundle = home.appendingPathComponent("Applications/Excel MCP.app")
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        for path in ["Home", "Home/Applications", "Home/Applications/Excel MCP.app", "Home/Applications/Excel MCP.app/Contents", "Home/Applications/Excel MCP.app/Contents/MacOS"] {
            try FileManager.default.createDirectory(at: root.appendingPathComponent(path), withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        }
        let binary = bundle.appendingPathComponent("Contents/MacOS/excel-live-mcp")
        try FileManager.default.copyItem(at: URL(fileURLWithPath: CommandLine.arguments[0]).standardizedFileURL, to: binary)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: binary.path)
        let info = try PropertyListSerialization.data(fromPropertyList: ["CFBundleIdentifier": "local.excel-live-mcp", "CFBundleExecutable": "ExcelMCP"], format: .xml, options: 0)
        try info.write(to: bundle.appendingPathComponent("Contents/Info.plist"))
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: bundle.appendingPathComponent("Contents/Info.plist").path)
        try Data(mode.utf8).write(to: home.appendingPathComponent("gui-fixture-mode"))
    }
    func executable() throws -> WizardExecutable { try WizardExecutable.fixture(bundle: bundle, home: home) }
    func remove() { try? FileManager.default.removeItem(at: root) } // Only this fixture's new UUID directory.
}
