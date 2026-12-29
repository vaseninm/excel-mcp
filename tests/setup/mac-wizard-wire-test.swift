import Foundation

@main struct WizardWireFixtureTests {
    static func main() throws {
        let id = "install-v1." + String(repeating: "a", count: 32)
        let hash = String(repeating: "b", count: 64)
        let preview = "{\"version\":1,\"action\":\"pair\",\"stage\":\"preview\",\"plan_id\":\"\(id)\",\"preview_sha256\":\"\(hash)\",\"preview\":{\"note\":\"файл \\\"тест\\\"\"}}"
        let frame = try WizardFrame.decode(Data(preview.utf8), expected: .pair)
        precondition(frame.display == .reviewed && frame.isPreview)
        let approved = try JSONSerialization.jsonObject(with: frame.approval(approve: true)) as! [String: Any]
        precondition(approved["plan_id"] as? String == id && approved["approve_effects"] as? Bool == true)
        let cancelled = try JSONSerialization.jsonObject(with: frame.approval(approve: false)) as! [String: Any]
        precondition(cancelled["action"] as? String == "cancel" && cancelled["approve_effects"] as? Bool == false)

        let rejected = [
            preview.replacingOccurrences(of: "\"version\":1", with: "\"version\":true"),
            preview.replacingOccurrences(of: "\"version\":1", with: "\"version\":1.0"),
            preview.replacingOccurrences(of: "\"version\":1", with: "\"version\":2"),
            preview.replacingOccurrences(of: "\"version\":1", with: "\"version\":1,\"version\":1"),
            preview.replacingOccurrences(of: "\"version\":1", with: "\"version\":1,\"vers\\u0069on\":1"),
            preview.replacingOccurrences(of: "\"version\":1", with: "\"version\":1,\"secret\":\"DO-NOT-DISPLAY\""),
            preview.replacingOccurrences(of: "\"preview\":{", with: "\"preview\":{\"x\":1,\"x\":2,"),
            preview.replacingOccurrences(of: "\"stage\":\"preview\"", with: "\"stage\":\"verified\""),
            preview.replacingOccurrences(of: hash, with: "DO-NOT-DISPLAY"),
            preview + "{}",
            String(repeating: "[", count: 65) + "0" + String(repeating: "]", count: 65),
            String(repeating: "x", count: WizardFramer.maxBytes + 1),
        ]
        for (index, value) in rejected.enumerated() { expectFailure(label: "negative-\(index)") { _ = try WizardFrame.decode(Data(value.utf8), expected: .pair) } }
        expectFailure { _ = try WizardFrame.decode(Data(preview.utf8), expected: .apply) }
        expectFailure { _ = try WizardFrame.decode(Data([0xff, 0xfe]), expected: .pair) }

        var framer = WizardFramer()
        var frames: [Data] = []
        for byte in (preview + "\n" + preview + "\n").utf8 { frames += try framer.append(Data([byte])) }
        try framer.finish()
        precondition(frames.count == 2 && frames[0] == Data(preview.utf8))
        var incomplete = WizardFramer()
        _ = try incomplete.append(Data(preview.utf8))
        expectFailure { try incomplete.finish() }
        var overflow = WizardFramer()
        expectFailure { _ = try overflow.append(Data(repeating: 120, count: WizardFramer.maxBytes)) }
        expectFailure { _ = try overflow.append(Data("{}\n".utf8)) }
        var tooMany = WizardFramer()
        expectFailure { _ = try tooMany.append(Data(String(repeating: "{}\n", count: 33).utf8)) }
        let status = "{\"version\":1,\"action\":\"status\",\"ready_to_plan\":false,\"discovery\":{},\"report\":{\"checks\":[{\"payload\":\"DO-NOT-DISPLAY\"}]}}"
        let observed = try WizardFrame.decode(Data(status.utf8), expected: .status)
        precondition(observed.display == .reviewed && !observed.isPreview)
        expectFailure { _ = try observed.approval(approve: true) }
        let paired = "{\"version\":1,\"action\":\"pair\",\"stage\":\"invitation-configured\",\"plan_id\":\"\(id)\",\"invitation_issued\":true,\"invitation_expires_at\":\"2026-10-04T12:00:00Z\",\"next_action\":\"save-and-reload-excel-addin\"}"
        let pairedFrame = try WizardFrame.decode(Data(paired.utf8), expected: .pair)
        precondition(pairedFrame.display == .waitingForExcel)
        expectFailure { _ = try WizardFrame.decode(Data(paired.replacingOccurrences(of: "true", with: "1").utf8), expected: .pair) }
        expectFailure { _ = try WizardFrame.decode(Data(paired.replacingOccurrences(of: "\"version\":1", with: "\"version\":1,\"ownership_pending\":true").utf8), expected: .pair) }

        try testDiagnosticReadiness(id: id)
        try testFirstInstallSSLTrustWire(planID: id)
        print("PASS: bounded wizard wire, strict envelopes, first-install SSL consent, duplicate/depth/UTF-8 rejection, metadata-only projection, correlated approval")
    }

    static func testDiagnosticReadiness(id: String) throws {
        let stamp = "2026-11-08T12:00:00Z"
        var checks: [[String: Any]] = [
            ["component": "client-config", "client": "codex", "state": "configured", "evidence": "configuration", "observed_at": stamp, "next_action": "none"],
            ["component": "client-connection", "client": "codex", "state": "not-tested", "evidence": "none", "next_action": "none", "code": "CHECK_UNAVAILABLE"],
            ["component": "client-config", "client": "claude-desktop", "state": "not-configured", "evidence": "none", "next_action": "approve-setup"],
            ["component": "client-connection", "client": "claude-desktop", "state": "not-tested", "evidence": "none", "next_action": "none", "code": "CHECK_UNAVAILABLE"]
        ]
        func report(_ values: [[String: Any]]) throws -> WizardReportProjection {
            try WizardReportProjection.optional(["version": 1, "installation_id": id, "generation": 1, "generated_at": stamp, "checks": values])!
        }
        let configured = try report(checks)
        precondition(configured.checksForDisplay(selected: []).count == 2)
        precondition(configured.checksForDisplay(selected: [.claudeDesktop]).count == 4)
        precondition(configured.checks[0].text.contains("конфигурация готова"))
        precondition(configured.checks[1].text.contains("не проверено") && !configured.checks[1].text.contains("перезапустите"))
        checks[0] = ["component": "client-config", "client": "codex", "state": "conflict", "evidence": "none", "next_action": "review-conflict", "code": "ARGS_CONFLICT"]
        let conflict = try report(checks)
        precondition(conflict.checks[0].text.contains("Ошибка.") && conflict.checks[0].text.contains("args"))
        precondition(!conflict.checks[0].text.contains("Проверьте конфликт"))
        checks[0]["code"] = "DO-NOT-DISPLAY"
        expectFailure(label: "diagnostic codes cannot carry arbitrary text") { _ = try report(checks) }
        // Book names are for one screen: bounded, one line, no direction tricks.
        func books(_ value: Any) throws -> [WizardWorkbookProjection] {
            try WizardReportProjection.optional(["version": 1, "installation_id": id, "generation": 1, "generated_at": stamp, "checks": checks.map { var c = $0; c["code"] = nil; return c }, "workbooks": value])!.workbooks
        }
        let good: [String: Any] = ["name": "Семья 👨‍👩‍👧.xlsx", "sheet": "Лист1", "connected": true]
        precondition(try! books([good]).first?.name == "Семья 👨‍👩‍👧.xlsx")
        for (key, value) in [("name", ""), ("name", String(repeating: "я", count: 121)), ("name", "a\nb"), ("sheet", "a\u{202e}b"), ("connected", 1), ("session_id", "x")] as [(String, Any)] {
            var bad = good; bad[key] = value
            expectFailure(label: "unsafe workbook " + key) { _ = try books([bad]) }
        }
        expectFailure(label: "too many workbooks") { _ = try books(Array(repeating: good, count: 65)) }
        // The native allowlist must understand every new Go diagnostic classification.
        for code in ["CLIENT_STATUS_INVALID", "CLIENT_STATUS_UNAVAILABLE", "CONFIG_INVALID", "CONFIG_UNAVAILABLE", "CLIENT_DISABLED", "TRANSPORT_CONFLICT", "RUNTIME_UNAVAILABLE", "COMMAND_CONFLICT", "ARGS_CONFLICT", "BINARY_UNAVAILABLE", "RUNTIME_MISSING", "RUNTIME_INVALID", "STATE_BUSY", "STATE_ACCESS", "STATE_INVALID", "STATE_CHANGED", "STATE_UNAVAILABLE", "APPLICATION_LOCATION", "EFFECTS_PENDING"] {
            checks[0]["code"] = code
            _ = try report(checks)
        }
    }

    static func testFirstInstallSSLTrustWire(planID: String) throws {
        let hash = String(repeating: "d", count: 64)
        let trustHash = String(repeating: "f", count: 64)
        let fingerprint = String(repeating: "e", count: 64)
        let firstPreviewObject: [String: Any] = [
            "version": 1, "action": "apply", "stage": "preview", "plan_id": planID,
            "first_install": true, "preview_sha256": hash,
            "preview": ["plan": ["based_on_generation": 0, "runtime": ["generation": 1]]],
        ]
        let firstPreview = try WizardFrame.decode(jsonData(firstPreviewObject), expected: .apply)
        precondition(firstPreview.firstInstall && firstPreview.isPreview && firstPreview.display == .reviewed)

        let trustObject: [String: Any] = [
            "fingerprint": fingerprint, "domain": "user", "purpose": "ssl", "hostname": "127.0.0.1",
            "not_before": "2026-10-05T10:00:00Z", "not_after": "2026-11-05T10:00:00Z",
            "original_expiry": "2026-10-05T10:15:00Z", "no_atomic_trust_cas": true,
        ]
        let trustPreviewObject: [String: Any] = [
            "version": 1, "action": "apply", "stage": "ssl-trust-preview", "plan_id": planID,
            "first_install": true, "preview_sha256": trustHash, "ssl_trust_preview": trustObject,
        ]
        let trustPreview = try WizardFrame.decode(jsonData(trustPreviewObject), expected: .apply)
        precondition(trustPreview.firstInstall && trustPreview.isPreview && trustPreview.sslTrust?.fingerprint == fingerprint)
        precondition(trustPreview.sslTrust?.notBefore == "2026-10-05T10:00:00Z")
        precondition(trustPreview.sslTrust?.notAfter == "2026-11-05T10:00:00Z")
        precondition(trustPreview.sslTrust?.originalExpiry == "2026-10-05T10:15:00Z")
        precondition(trustPreview.followsEffects(firstPreview))

        var resumeObject = firstPreviewObject
        resumeObject["resume_prepared"] = true
        resumeObject["preview"] = ["resume_prepared": true, "plan": ["based_on_generation": 1, "runtime": ["generation": 2]]]
        let resume = try WizardFrame.decode(jsonData(resumeObject), expected: .apply)
        precondition(resume.firstInstall && resume.resumePrepared && resume.isPreview)
        var resumedSSLObject = trustPreviewObject
        resumedSSLObject["resume_prepared"] = true
        let resumedSSL = try WizardFrame.decode(jsonData(resumedSSLObject), expected: .apply)
        precondition(resumedSSL.followsEffects(resume) && !trustPreview.followsEffects(resume) && !resumedSSL.followsEffects(firstPreview))
        var resumedFinalObject = firstConfiguredObject(planID: planID)
        resumedFinalObject["resume_prepared"] = true
        let resumedFinal = try WizardFrame.decode(jsonData(resumedFinalObject), expected: .apply)
        precondition(resumedFinal.corresponds(to: resume) && !resumedFinal.corresponds(to: firstPreview))
        var invalidResume = resumeObject
        invalidResume["resume_prepared"] = 1
        expectFailure(label: "resume tag is a strict boolean") { _ = try WizardFrame.decode(jsonData(invalidResume), expected: .apply) }
        invalidResume = firstPreviewObject
        invalidResume["resume_prepared"] = true
        expectFailure(label: "resume cannot reuse fresh-install generation") { _ = try WizardFrame.decode(jsonData(invalidResume), expected: .apply) }
        invalidResume = resumeObject
        invalidResume["preview"] = ["plan": ["based_on_generation": 1, "runtime": ["generation": 2]]]
        expectFailure(label: "resume preview and envelope must agree") { _ = try WizardFrame.decode(jsonData(invalidResume), expected: .apply) }

        expectFailure(label: "SSL approval requires concurrent-edit acknowledgement") {
            _ = try trustPreview.approval(approve: true)
        }
        let approval = try JSONSerialization.jsonObject(with: trustPreview.approval(approve: true, noConcurrentTrustEdits: true)) as! [String: Any]
        precondition(approval["action"] as? String == "approve-ssl")
        precondition(approval["fingerprint"] as? String == fingerprint)
        precondition(approval["approve_ssl"] as? Bool == true)
        precondition(approval["no_concurrent_trust_edits"] as? Bool == true)
        let decline = try JSONSerialization.jsonObject(with: trustPreview.approval(approve: false)) as! [String: Any]
        precondition(decline["action"] as? String == "cancel")
        precondition(decline["approve_ssl"] as? Bool == false)
        precondition(decline["no_concurrent_trust_edits"] as? Bool == false)

        let configured = firstConfiguredObject(planID: planID)
        let configuredFrame = try WizardFrame.decode(jsonData(configured), expected: .apply)
        precondition(configuredFrame.display == .waitingForExcel && configuredFrame.corresponds(to: firstPreview))
        precondition(configuredFrame.corresponds(to: trustPreview))
        let cancelled: [String: Any] = ["version": 1, "action": "apply", "stage": "cancelled", "plan_id": planID, "first_install": true]
        let cancelledFrame = try WizardFrame.decode(jsonData(cancelled), expected: .apply)
        precondition(cancelledFrame.display == .cancelled && cancelledFrame.corresponds(to: firstPreview))

        var negative = trustPreviewObject
        var trust = trustObject
        trust["domain"] = "system"
        negative["ssl_trust_preview"] = trust
        expectFailure(label: "foreign SSL scope") { _ = try WizardFrame.decode(jsonData(negative), expected: .apply) }

        trust = trustObject
        trust["fingerprint"] = "not-a-fingerprint"
        negative["ssl_trust_preview"] = trust
        expectFailure(label: "malformed certificate fingerprint") { _ = try WizardFrame.decode(jsonData(negative), expected: .apply) }

        trust = trustObject
        trust["not_after"] = "not-a-date"
        negative["ssl_trust_preview"] = trust
        expectFailure(label: "malformed certificate date") { _ = try WizardFrame.decode(jsonData(negative), expected: .apply) }

        trust = trustObject
        trust["secret"] = "DO-NOT-DISPLAY"
        negative["ssl_trust_preview"] = trust
        expectFailure(label: "secret or unknown SSL metadata") { _ = try WizardFrame.decode(jsonData(negative), expected: .apply) }

        negative = trustPreviewObject
        negative["first_install"] = 1
        expectFailure(label: "first_install must be a JSON boolean") { _ = try WizardFrame.decode(jsonData(negative), expected: .apply) }
        expectFailure(label: "first install cannot use pair action") { _ = try WizardFrame.decode(jsonData(firstPreviewObject), expected: .pair) }

        var incomplete = firstConfiguredObject(planID: planID)
        var progress = incomplete["first_progress"] as! [String: Any]
        progress["clients_configured"] = false
        incomplete["first_progress"] = progress
        expectFailure(label: "final response requires complete progress") { _ = try WizardFrame.decode(jsonData(incomplete), expected: .apply) }

        incomplete = firstConfiguredObject(planID: planID)
        incomplete["first_progress"] = "configured"
        expectFailure(label: "first progress must be an object") { _ = try WizardFrame.decode(jsonData(incomplete), expected: .apply) }
    }

    static func firstConfiguredObject(planID: String) -> [String: Any] {
        let progress: [String: Any] = [
            "step": "configured-waiting-for-activation",
            "private_state_prepared": true, "tls_prepared": true, "owner_prepared": true,
            "recovery_prepared": true, "ssl_verified": true, "service_files_committed": true,
            "service_started": true, "manifest_committed": true, "invitation_issued": true,
            "invitation_expires_at": "2026-10-05T10:15:00Z", "clients_configured": true,
        ]
        return ["version": 1, "action": "apply", "stage": "configured-waiting-for-activation",
                "plan_id": planID, "first_install": true, "first_progress": progress]
    }

    static func jsonData(_ object: [String: Any]) throws -> Data {
        try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
    }

    static func expectFailure(label: String = "negative", _ body: () throws -> Void) {
        do { try body(); preconditionFailure("invalid fixture accepted: \(label)") } catch { }
    }
}
