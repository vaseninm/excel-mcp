import Foundation

@main struct ServiceUpdateFixture {
    @MainActor static func main() throws {
        var gate = WizardExcelActivation()
        gate.requireRestart(processes: ["old-process"])
        precondition(gate.observe(processes: ["old-process"]) == .closeExcel)
        precondition(gate.observe(processes: ["old-process", "new-process"]) == .closeExcel)
        precondition(gate.observe(processes: ["new-process"]) == .openAddin)
        precondition(gate.observe(processes: []) == .openExcel)

        let id = "install-v1." + String(repeating: "a", count: 32)
        let stamp = ISO8601DateFormatter().string(from: Date())
        func status(_ asset: String?) throws -> WizardFrame {
            var checks: [[String: Any]] = ["private-state", "tls", "manifest"].map {
                ["component": $0, "state": "configured", "evidence": "configuration", "observed_at": stamp, "next_action": "none"]
            }
            checks += [("trust", "system-ssl-trust"), ("relay", "authenticated-relay"), ("workbook", "authenticated-workbook")].map {
                ["component": $0.0, "state": "verified", "evidence": $0.1, "observed_at": stamp, "next_action": "none"]
            }
            if asset == "current" { checks.append(["component": "addin-assets", "state": "verified", "evidence": "authenticated-relay", "observed_at": stamp, "next_action": "none"]) }
            if asset == "old" { checks.append(["component": "addin-assets", "state": "waiting-for-restart", "evidence": "none", "code": "ASSETS_OUTDATED", "next_action": "repair"]) }
            let object: [String: Any] = ["version": 1, "action": "status", "ready_to_plan": true,
                "discovery": ["application": ["path": "/Applications/Excel MCP.app", "present": true], "excel": ["path": "/Applications/Microsoft Excel.app", "present": true], "clients": []],
                "report": ["version": 1, "installation_id": id, "generation": 1, "generated_at": stamp, "checks": checks]]
            return try WizardFrame.decode(JSONSerialization.data(withJSONObject: object), expected: .status)
        }
        var view = WizardPresentation()
        view.begin(.status); view.consume(.frame(try status("old"))); view.consume(.finished(0))
        precondition(view.serviceUpdateRequired && !view.excelConnected && view.page == .activation)
        view.begin(.status); view.consume(.frame(try status(nil))); view.consume(.finished(0))
        precondition(!view.excelConnected)
        view.begin(.status); view.consume(.frame(try status("current"))); view.consume(.finished(0))
        precondition(view.excelConnected)
        view.requireExcelRestart(processes: ["old-process"])
        precondition(!view.excelConnected && view.excelActivationStep == .closeExcel)
        view.observeExcelProcesses([])
        precondition(view.excelActivationStep == .openExcel)
        precondition(!view.excelConnected)
        view.observeExcelProcesses(["new-process"])
        precondition(!view.excelConnected) // Old workbook evidence was discarded.
        view.begin(.status); view.consume(.frame(try status("current"))); view.consume(.finished(0))
        precondition(view.excelConnected) // Only a fresh report restores readiness.
        view.begin(.pair); view.consume(.cancellationNeedsReview)
        let cancellationTitle = view.title
        view.observeExcelProcesses(["new-process"])
        precondition(view.title == cancellationTitle) // Polling must preserve cancellation review.

        let start = Date(), end = start.addingTimeInterval(900)
        let details: [String: Any] = ["version": 1, "scope": "owned-service-restart-only", "plan_id": id, "installation_id": id, "generation": 1,
            "origin": "https://127.0.0.1:3000", "created_at": ISO8601DateFormatter().string(from: start), "expires_at": ISO8601DateFormatter().string(from: end)]
        var preview = details; preview.removeValue(forKey: "origin"); preview["operation"] = "restart-service"; preview["choice_kind"] = "service-restart"; preview["details"] = details
        let frame: [String: Any] = ["version": 1, "action": "repair", "stage": "resource-preview", "plan_id": id, "preview_sha256": String(repeating: "b", count: 64), "recovery_retained": true, "complete": false, "resource_preview": preview]
        let decoded = try WizardFrame.decode(JSONSerialization.data(withJSONObject: frame), expected: .repair)
        let approval = try JSONSerialization.jsonObject(with: decoded.approval(approve: true)) as! [String: Any]
        precondition(approval["action"] as? String == "restart-service" && approval["approve_restart"] as? Bool == true && approval["approve_effects"] == nil)
        preview["choice_kind"] = "effects"
        var bad = frame; bad["resource_preview"] = preview
        do { _ = try WizardFrame.decode(JSONSerialization.data(withJSONObject: bad), expected: .repair); preconditionFailure("mixed consent accepted") } catch {}
        print("PASS: current assets, distinct restart consent, save/close/open guidance and real workbook readiness")
    }
}
