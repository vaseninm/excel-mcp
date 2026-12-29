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
        for phase in ["waiting", "connected", "missing", "update", "restart"] {
            let controller = WizardWindowController(executable: .success(try WizardExecutable.fixture(bundle: bundle, home: home)), startDiscovery: false, discoveryOptions: .init())
            controller.fixtureStatus(try report(phase, bundle: bundle))
            if phase == "restart" { controller.fixtureRequireExcelRestart() }
            try controller.fixtureImage(prefix + "-" + phase + ".png")
            let data = try JSONSerialization.data(withJSONObject: controller.fixtureVisualMetrics, options: [.prettyPrinted, .sortedKeys])
            try data.write(to: URL(fileURLWithPath: prefix + "-" + phase + ".json"))
            controller.close()
        }
        print("PASS: waiting, connected and missing native view images; no child or live effects")
    }

    static func report(_ phase: String, bundle: URL) throws -> WizardFrame {
        let now = ISO8601DateFormatter().string(from: Date())
        var checks: [[String: Any]] = ["private-state", "tls"].map { ["component": $0, "state": "configured", "evidence": "configuration", "observed_at": now, "next_action": "none"] }
        checks += [("trust", "system-ssl-trust"), ("relay", "authenticated-relay"), ("addin-assets", "authenticated-relay")].map { ["component": $0.0, "state": "verified", "evidence": $0.1, "observed_at": now, "next_action": "none"] }
        checks.append(phase == "missing" ? ["component": "manifest", "state": "repair-required", "evidence": "none", "next_action": "repair", "code": "MANIFEST_MISSING"] : ["component": "manifest", "state": "configured", "evidence": "configuration", "observed_at": now, "next_action": "none"])
        checks.append(phase == "connected" ? ["component": "workbook", "state": "verified", "evidence": "authenticated-workbook", "observed_at": now, "next_action": "none"] : ["component": "workbook", "state": "waiting-for-workbook", "evidence": "none", "next_action": "open-addin", "code": "NO_WORKBOOK"])
        if phase == "update" { checks.removeAll { $0["component"] as? String == "addin-assets" }; checks.append(["component": "addin-assets", "state": "waiting-for-restart", "evidence": "none", "code": "ASSETS_OUTDATED", "next_action": "repair"]) }
        let found: [String: Any] = ["application": ["path": bundle.path, "present": true], "excel": ["path": "/Applications/Microsoft Excel.app", "present": true], "clients": []]
        let value: [String: Any] = ["version": 1, "action": "status", "ready_to_plan": true, "discovery": found, "report": ["version": 1, "installation_id": "install-v1." + String(repeating: "a", count: 32), "generation": 1, "generated_at": now, "checks": checks]]
        return try WizardFrame.decode(JSONSerialization.data(withJSONObject: value), expected: .status)
    }
}
