import Foundation
import AppKit
import Darwin

// Renders production AppKit views from bounded synthetic reports. No child is
// started and no real installation, Excel book, service or trust store is used.
@main struct WizardVisualFixture {
    @MainActor static func main() throws {
        _ = NSApplication.shared
        NSApplication.shared.applicationIconImage = NSImage(contentsOfFile: FileManager.default.currentDirectoryPath + "/native/macos/assets/ExcelMCP.png")
        let folder = URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent(".cache/visual-home-" + UUID().uuidString)
        let home = folder.appendingPathComponent("Home"), bundle = folder.appendingPathComponent("Home/Applications/Excel MCP.app")
        defer { try? FileManager.default.removeItem(at: folder) }
        try FileManager.default.createDirectory(at: bundle.appendingPathComponent("Contents/MacOS"), withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let executable = bundle.appendingPathComponent("Contents/MacOS/excel-live-mcp")
        try FileManager.default.copyItem(at: URL(fileURLWithPath: CommandLine.arguments[0]).standardizedFileURL, to: executable)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: executable.path)
        let info = try PropertyListSerialization.data(fromPropertyList: ["CFBundleIdentifier": "local.excel-live-mcp", "CFBundleExecutable": "ExcelMCP"], format: .xml, options: 0)
        let infoPath = bundle.appendingPathComponent("Contents/Info.plist")
        try info.write(to: infoPath); try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: infoPath.path)
        let prefix = CommandLine.arguments.dropFirst().first ?? ".cache/fidelity"
        for (theme, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            for phase in ["waiting", "connected", "missing", "update", "restart", "refused", "relaunch", "code", "code-books", "books", "many", "broken", "add", "done"] {
                let controller = WizardWindowController(executable: .success(try WizardExecutable.fixture(bundle: bundle, home: home)), startDiscovery: false, discoveryOptions: .init())
                controller.window?.appearance = NSAppearance(named: appearance)
                if phase == "done" { controller.fixtureFirstSetup() }
                controller.fixtureStatus(try report(phase, bundle: bundle))
                if phase == "connected" { controller.fixtureSayChecked() }
                if phase == "restart" { controller.fixtureRequireExcelRestart() }
                if phase == "add" { controller.fixtureShowClients() }
                let path = prefix + "-" + theme + "-" + phase
                try controller.fixtureImage(path + ".png")
                precondition(controller.fixtureToolRows <= 1, phase + ": the tools must fit in one row")
                if phase == "connected" { precondition(controller.fixtureSaidUnderRows, "the check result is away from its rows") }
                precondition(controller.fixtureClipped.isEmpty, phase + ": " + controller.fixtureClipped.joined(separator: "; "))
                if phase == "many" { controller.fixtureExpand(); try controller.fixtureImage(path + "-expanded.png") }
                if phase == "broken" { try controller.fixtureSaveSheets(path) }
                controller.close()
            }
        }
        print("PASS: native view images in light and dark; no child or live effects")
    }

    static func report(_ phase: String, bundle: URL) throws -> WizardFrame {
        let now = ISO8601DateFormatter().string(from: Date())
        var checks: [[String: Any]] = ["private-state", "tls"].map { ["component": $0, "state": "configured", "evidence": "configuration", "observed_at": now, "next_action": "none"] }
        checks += [("trust", "system-ssl-trust"), ("relay", "authenticated-relay"), ("addin-assets", "authenticated-relay")].map { ["component": $0.0, "state": "verified", "evidence": $0.1, "observed_at": now, "next_action": "none"] }
        checks.append(phase == "missing" ? ["component": "manifest", "state": "repair-required", "evidence": "none", "next_action": "repair", "code": "MANIFEST_MISSING"] : ["component": "manifest", "state": "configured", "evidence": "configuration", "observed_at": now, "next_action": "none"])
        let connected = ["connected", "books", "many", "broken", "add", "done", "code-books"].contains(phase)
        checks.append(connected ? ["component": "workbook", "state": "verified", "evidence": "authenticated-workbook", "observed_at": now, "next_action": "none"] : ["component": "workbook", "state": "waiting-for-workbook", "evidence": "none", "next_action": phase == "refused" ? "repeat-connection" : phase == "relaunch" ? "save-and-restart-excel" : "open-addin", "code": phase == "refused" ? "PANEL_REFUSED" : phase == "relaunch" ? "PANEL_RESTART" : "NO_WORKBOOK"])
        if phase == "update" { checks.removeAll { $0["component"] as? String == "addin-assets" }; checks.append(["component": "addin-assets", "state": "waiting-for-restart", "evidence": "none", "code": "ASSETS_OUTDATED", "next_action": "repair"]) }
        let names = phase == "many" ? WizardClient.allCases : [.codex, .claudeDesktop]
        for client in names {
            let broken = phase == "broken" && client == .codex
            var check: [String: Any] = ["component": "client-config", "client": client.rawValue, "state": broken ? "conflict" : "configured", "evidence": broken ? "none" : "configuration", "next_action": broken ? "review-conflict" : "none"]
            if broken { check["code"] = "ARGS_CONFLICT" } else { check["observed_at"] = now }
            checks.append(check)
        }
        func book(_ name: String, _ sheet: String, _ on: Bool = true) -> [String: Any] { ["name": name, "sheet": sheet, "connected": on] }
        let books = phase == "many" ? ["Бюджет 2027", "Продажи", "Склад", "Зарплаты", "Поставщики", "План закупок"].map { book($0 + ".xlsx", "Лист1") }
            : ["books", "code-books"].contains(phase) ? [book("Бюджет 2027.xlsx", "Март"), book("Бюджет 2027.xlsx", "Черновик"), book("Продажи.xlsx", "Декабрь", false)]
            : connected ? [book("План развития компании и бюджет следующего года согласованный.xlsx", "Лист1")] : []
        let clients = WizardClient.allCases.map { client -> [String: Any] in
            var value: [String: Any] = ["client": client.rawValue, "application": (client == .geminiCLI ? ["present": false, "issue": "not-installed"] : ["path": bundle.path, "present": true]) as [String: Any], "config_present": false, "needs_directory": false]
            if client == .claudeCode { value["issue"] = "profile-review" } else { value["config_path"] = client == .codex ? "/Users/Fixture/.codex/config.toml" : client == .geminiCLI ? "/Users/Fixture/.gemini/settings.json" : client == .antigravity ? "/Users/Fixture/.gemini/config/mcp_config.json" : "/Users/Fixture/Library/Application Support/Claude/claude_desktop_config.json" }
            return value
        }
        let found: [String: Any] = ["application": ["path": bundle.path, "present": true], "excel": ["path": "/Applications/Microsoft Excel.app", "present": true], "clients": clients]
        var shown: [String: Any] = ["version": 1, "installation_id": "install-v1." + String(repeating: "a", count: 32), "generation": 1, "generated_at": now, "checks": checks, "workbooks": books]
        if phase.hasPrefix("code") { shown["panel_request"] = ["identity": String(repeating: "a", count: 64), "code": "4821"] }
        let value: [String: Any] = ["version": 1, "action": "status", "ready_to_plan": false, "discovery": found, "report": shown]
        return try WizardFrame.decode(JSONSerialization.data(withJSONObject: value), expected: .status)
    }
}
