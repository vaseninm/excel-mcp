import Foundation
import Darwin

// The copied Mach-O test executable acts as the fixed, owned child. No shell,
// real setup command, Keychain, Excel, client profile or launchd is involved.
@main struct WizardBridgeFixtureTests {
    static let id = "install-v1." + String(repeating: "a", count: 32)
    static let digest = String(repeating: "b", count: 64)

    @MainActor static func main() async throws {
        if CommandLine.arguments.dropFirst().first == "setup" { try child(); return }
        for action in [WizardAction.plan, .status, .apply, .pair] {
            try await run(mode: "normal", action: action, approve: true, expected: nil)
        }
        try await run(mode: "normal", action: .apply, approve: false, expected: nil)
        try await run(mode: "chunked", action: .pair, approve: true, expected: nil)
        for mode in ["extra-frame", "duplicate-key", "wrong-action", "wrong-terminal-id", "bad-utf8", "incomplete", "oversized", "stderr-overflow", "unexpected-success"] {
            try await run(mode: mode, action: .apply, approve: true, expected: .protocolViolation)
        }
        try await run(mode: "nonzero", action: .status, approve: false, expected: .childFailed)
        try await run(mode: "empty", action: .status, approve: false, expected: .protocolViolation)
        try await run(mode: "stall", action: .apply, approve: true, expected: nil, cancel: true)
        try await run(mode: "first-normal", action: .apply, approve: true, expected: nil)
        for mode in ["first-resume", "first-resume-trust", "first-resume-plist"] {
            try await run(mode: mode, action: .apply, approve: true, expected: nil)
        }
        try await run(mode: "first-resume-wrong-ssl-scope", action: .apply, approve: true, expected: .protocolViolation)
        try await run(mode: "first-decline-effects", action: .apply, approve: false, expected: nil)
        try await run(mode: "first-decline-ssl", action: .apply, approve: true, expected: .childFailed)
        try await run(mode: "first-partial-failure", action: .apply, approve: true, expected: .childFailed)
        for mode in ["first-ssl-before-effects", "first-wrong-ssl-id", "first-duplicate-effects", "first-unapproved-terminal", "first-success-after-decline", "first-second-ssl-preview"] {
            try await run(mode: mode, action: .apply, approve: true, expected: .protocolViolation)
        }
        try executableRefusals()
        print("PASS: native executable proofs, fixed child argv/env, bounded pipes, correlated approval, EOF, cancellation, stderr redaction")
    }

    @MainActor static func run(mode: String, action: WizardAction, approve: Bool, expected: WizardBridgeFailure?, cancel: Bool = false) async throws {
        try FileHandle.standardOutput.write(contentsOf: Data(("RUN bridge fixture: " + mode + " / " + action.rawValue + "\n").utf8))
        let fixture = try Fixture(mode: mode)
        defer { fixture.remove() }
        var frames: [WizardFrame] = []
        var failures: [WizardBridgeFailure] = []
        var finished = false
        var cancellation = false
        let bridge = WizardProcessBridge(executable: try fixture.executable()) { event in
            switch event {
            case .frame(let frame): frames.append(frame)
            case .failed(let error): failures.append(error)
            case .cancellationNeedsReview: cancellation = true
            case .finished: finished = true
            }
        }
        try bridge.start(action: action, clients: action == .pair ? [] : [.codex, .claudeDesktop, .claudeCode])
        expectFailure { try bridge.start(action: .status, clients: []) }
        var choicesMade = 0
        let deadline = Date().addingTimeInterval(8)
        while !finished && Date() < deadline {
            if cancel && !cancellation { bridge.cancel() }
            if bridge.awaitingApproval {
                let ssl = choicesMade == 1 && mode.hasPrefix("first-")
                choicesMade += 1
                if ssl {
                    expectFailure { try bridge.approve() } // Mandatory acknowledgement is never defaulted.
                    if mode == "first-decline-ssl" || mode == "first-success-after-decline" { try bridge.decline() }
                    else { try bridge.approve(noConcurrentTrustEdits: true) }
                } else if approve { try bridge.approve() } else { try bridge.decline() }
                expectFailure { try bridge.approve() }
            }
            try await Task.sleep(nanoseconds: 10_000_000)
        }
        guard finished, !bridge.isRunning else {
            bridge.cancel()
            throw FixtureFailure.assertion("owned child did not drain: " + mode)
        }
        if let expected {
            guard failures.contains(where: { String(describing: $0) == String(describing: expected) }) else {
                throw FixtureFailure.assertion("wrong fixed failure: " + mode)
            }
        } else if cancel {
            guard cancellation else { throw FixtureFailure.assertion("cancellation was hidden") }
        } else {
            let first = mode == "first-normal" || mode.hasPrefix("first-resume")
            guard failures.isEmpty, frames.count == (first ? 3 : action.needsApproval ? 2 : 1) else {
                throw FixtureFailure.assertion("valid run rejected: " + mode + " " + action.rawValue)
            }
            let display: WizardDisplayState = first || action == .pair ? .waitingForExcel : action == .apply ? (approve ? .configured : .cancelled) : .reviewed
            guard frames.last?.display == display else { throw FixtureFailure.assertion("readiness overclaim") }
        }
        // The only event errors are native enums; raw child stderr never crosses
        // the bridge, including the deliberately secret-looking fixture marker.
        guard !String(describing: failures).contains("DO-NOT-DISPLAY") else { throw FixtureFailure.assertion("stderr leaked") }
        if mode == "normal" && action == .status {
            try bridge.start(action: .status, clients: [])
            finished = false
            let nextDeadline = Date().addingTimeInterval(5)
            while !finished && Date() < nextDeadline { try await Task.sleep(nanoseconds: 10_000_000) }
            guard finished, failures.isEmpty else { throw FixtureFailure.assertion("new read-only run unavailable after drain") }
        }
        print("PASS bridge fixture: " + mode + " / " + action.rawValue)
    }

    static func child() throws {
        guard CommandLine.arguments.count == 3, ["plan", "status", "apply", "pair"].contains(CommandLine.arguments[2]),
              let home = ProcessInfo.processInfo.environment["HOME"],
              FileManager.default.currentDirectoryPath == home,
              ProcessInfo.processInfo.environment["PATH"] == "/usr/bin:/bin:/usr/sbin:/sbin",
              ProcessInfo.processInfo.environment["EXCEL_MCP_PAIRING_SECRET"] == nil,
              ProcessInfo.processInfo.environment["DYLD_INSERT_LIBRARIES"] == nil else { throw FixtureFailure.assertion("unsafe child launch") }
        let mode = try String(contentsOfFile: home + "/bridge-fixture-mode", encoding: .utf8)
        let action = CommandLine.arguments[2]
        if mode == "stall" {
            // Default signal dispositions let cancellation interrupt this owned
            // child without touching any relay or unrelated application.
            while true { pause() }
        }
        let request = try readFrame()
        guard request["version"] as? Int == 1, Set(request.keys) == (action == "status" ? ["version", "discovery", "probe_managed_command"] : ["version", "discovery"]),
              let discovery = request["discovery"] as? [String: Any], Set(discovery.keys) == ["clients"],
              let clients = discovery["clients"] as? [String], clients.count <= 3,
              clients.allSatisfy({ ["codex", "claude-desktop", "claude-code"].contains($0) }) else { throw FixtureFailure.assertion("unsafe discovery request") }
        if action == "status" { precondition(request["probe_managed_command"] as? Bool == true) }
        if mode == "empty" { return }
        if mode == "stderr-overflow" {
            try FileHandle.standardError.write(contentsOf: Data(String(repeating: "DO-NOT-DISPLAY", count: 1400).utf8))
            return
        }
        try FileHandle.standardError.write(contentsOf: Data("DO-NOT-DISPLAY\n".utf8))
        if mode.hasPrefix("first-") { try firstChild(mode: mode); return }
        let readOnly = action == "plan" || action == "status"
        let terminal = readOnly
            ? (action == "plan" ? "{\"version\":1,\"action\":\"plan\",\"ready_to_plan\":true,\"preview\":{}}" : "{\"version\":1,\"action\":\"status\",\"ready_to_plan\":false,\"discovery\":{},\"report\":{}}")
            : (action == "apply" ? "{\"version\":1,\"action\":\"apply\",\"stage\":\"clients-configured\",\"plan_id\":\"\(id)\",\"report\":{}}" : "{\"version\":1,\"action\":\"pair\",\"stage\":\"invitation-configured\",\"plan_id\":\"\(id)\",\"invitation_issued\":true,\"invitation_expires_at\":\"2026-10-04T12:00:00Z\",\"next_action\":\"save-and-reload-excel-addin\"}")
        if mode == "unexpected-success" { try emit(terminal); return }
        if mode == "bad-utf8" { try FileHandle.standardOutput.write(contentsOf: Data([0xff, 10])); return }
        if mode == "oversized" { try FileHandle.standardOutput.write(contentsOf: Data(repeating: 120, count: 65536)); return }
        if mode == "incomplete" { try FileHandle.standardOutput.write(contentsOf: Data("{".utf8)); return }
        if mode == "wrong-action" { try emit("{\"version\":1,\"action\":\"pair\",\"stage\":\"failed\",\"error_code\":\"PAIR_REVIEW_REQUIRED\"}"); return }
        if mode == "duplicate-key" { try emit("{\"version\":1,\"version\":1,\"action\":\"apply\",\"stage\":\"failed\",\"error_code\":\"SETUP_REVIEW_REQUIRED\"}"); return }
        if readOnly {
            guard FileHandle.standardInput.readDataToEndOfFile().isEmpty else { throw FixtureFailure.assertion("extra read-only input") }
            try emit(terminal)
            if mode == "nonzero" { Darwin.exit(7) }
            return
        }
        let preview = "{\"version\":1,\"action\":\"\(action)\",\"stage\":\"preview\",\"plan_id\":\"\(id)\",\"preview_sha256\":\"\(digest)\",\"preview\":{}}"
        try emit(preview, chunked: mode == "chunked")
        let choice = try readFrame()
        guard Set(choice.keys) == ["version", "action", "plan_id", "preview_sha256", "approve_effects"],
              choice["version"] as? Int == 1, choice["plan_id"] as? String == id,
              choice["preview_sha256"] as? String == digest, let approved = choice["approve_effects"] as? Bool,
              choice["action"] as? String == (approved ? "approve-effects" : "cancel"),
              FileHandle.standardInput.readDataToEndOfFile().isEmpty else { throw FixtureFailure.assertion("uncorrelated or extra approval") }
        let result = mode == "wrong-terminal-id" ? terminal.replacingOccurrences(of: id, with: "install-v1." + String(repeating: "c", count: 32)) : terminal
        try emit(approved ? result : "{\"version\":1,\"action\":\"\(action)\",\"stage\":\"cancelled\",\"plan_id\":\"\(id)\"}", chunked: mode == "chunked")
        if mode == "extra-frame" { try emit(terminal) }
    }

    static func firstChild(mode: String) throws {
        let sslDigest = String(repeating: "c", count: 64)
        let fingerprint = String(repeating: "d", count: 64)
        let resume = mode.hasPrefix("first-resume")
        let generation = mode == "first-resume-plist" ? 3 : mode == "first-resume-trust" ? 2 : resume ? 1 : 0
        let tag = resume ? ",\"resume_prepared\":true" : ""
        let common = "\"version\":1,\"action\":\"apply\",\"first_install\":true,\"plan_id\":\"\(id)\"\(tag)"
        let effects = "{\(common),\"stage\":\"preview\",\"preview_sha256\":\"\(digest)\",\"preview\":{\"plan\":{\"based_on_generation\":\(generation),\"runtime\":{\"generation\":\(generation + 1)}}\(tag)}}"
        let ssl = "{\(common),\"stage\":\"ssl-trust-preview\",\"preview_sha256\":\"\(sslDigest)\",\"ssl_trust_preview\":{\"fingerprint\":\"\(fingerprint)\",\"domain\":\"user\",\"purpose\":\"ssl\",\"hostname\":\"127.0.0.1\",\"not_before\":\"2026-10-05T00:00:00Z\",\"not_after\":\"2027-10-05T00:00:00Z\",\"original_expiry\":\"2026-10-05T00:15:00Z\",\"no_atomic_trust_cas\":true}}"
        let partial = "{\(common),\"stage\":\"failed\",\"error_code\":\"SETUP_RECONCILE_REQUIRED\",\"first_progress\":{\"step\":\"trust-consent\",\"private_state_prepared\":true,\"tls_prepared\":true,\"owner_prepared\":true,\"recovery_prepared\":true}}"
        let completed = "{\(common),\"stage\":\"configured-waiting-for-activation\",\"first_progress\":{\"step\":\"configured-waiting-for-activation\",\"private_state_prepared\":true,\"tls_prepared\":true,\"owner_prepared\":true,\"recovery_prepared\":true,\"ssl_verified\":true,\"service_files_committed\":true,\"service_started\":true,\"manifest_committed\":true,\"invitation_issued\":true,\"invitation_expires_at\":\"2026-10-05T00:15:00Z\",\"clients_configured\":true}}"
        try emit(effects, chunked: true)
        if mode == "first-ssl-before-effects" { try emit(ssl); return }
        let first = try readFrame()
        guard first["plan_id"] as? String == id, first["preview_sha256"] as? String == digest,
              first["approve_effects"] is Bool, first["approve_ssl"] == nil else { throw FixtureFailure.assertion("first effects correlation") }
        if first["approve_effects"] as? Bool != true {
            guard FileHandle.standardInput.readDataToEndOfFile().isEmpty else { throw FixtureFailure.assertion("first decline extra input") }
            try emit("{\(common),\"stage\":\"cancelled\"}"); return
        }
        if mode == "first-duplicate-effects" { try emit(effects); return }
        if mode == "first-unapproved-terminal" { try emit(completed); return }
        if mode == "first-partial-failure" { try emit(partial); Darwin.exit(1) }
        if mode == "first-resume-wrong-ssl-scope" { try emit(ssl.replacingOccurrences(of: tag, with: "")); return }
        try emit(mode == "first-wrong-ssl-id" ? ssl.replacingOccurrences(of: id, with: "install-v1." + String(repeating: "e", count: 32)) : ssl, chunked: true)
        if mode == "first-wrong-ssl-id" { return }
        let choice = try readFrame()
        guard Set(choice.keys) == Set(["version", "action", "plan_id", "preview_sha256", "fingerprint", "approve_ssl", "no_concurrent_trust_edits"]),
              choice["plan_id"] as? String == id, choice["preview_sha256"] as? String == sslDigest,
              choice["fingerprint"] as? String == fingerprint, let approved = choice["approve_ssl"] as? Bool,
              choice["no_concurrent_trust_edits"] as? Bool == approved,
              choice["action"] as? String == (approved ? "approve-ssl" : "cancel"),
              FileHandle.standardInput.readDataToEndOfFile().isEmpty else { throw FixtureFailure.assertion("separate SSL decision/EOF") }
        if mode == "first-second-ssl-preview" { try emit(ssl); return }
        if mode == "first-success-after-decline" { try emit(completed); return }
        if approved { try emit(completed) } else { try emit(partial); Darwin.exit(1) }
    }

    static func readFrame() throws -> [String: Any] {
        var bytes = Data()
        while bytes.count < WizardFramer.maxBytes {
            guard let next = try FileHandle.standardInput.read(upToCount: 1), !next.isEmpty else { throw FixtureFailure.assertion("missing child input") }
            if next[0] == 10 { break }
            bytes.append(next)
        }
        guard let object = try JSONSerialization.jsonObject(with: bytes) as? [String: Any] else { throw FixtureFailure.assertion("invalid child input") }
        return object
    }

    static func emit(_ value: String, chunked: Bool = false) throws {
        let bytes = Data((value + "\n").utf8)
        if chunked { for byte in bytes { try FileHandle.standardOutput.write(contentsOf: Data([byte])) } }
        else { try FileHandle.standardOutput.write(contentsOf: bytes) }
    }

    static func executableRefusals() throws {
        let fixture = try Fixture(mode: "normal")
        defer { fixture.remove() }
        expectFailure { _ = try WizardExecutable.fixture(bundle: fixture.home.appendingPathComponent("Downloads/Excel MCP.app"), home: fixture.home) }
        let initial = try fixture.executable()
        let binary = fixture.bundle.appendingPathComponent("Contents/MacOS/excel-live-mcp")
        try FileManager.default.setAttributes([.posixPermissions: 0o777], ofItemAtPath: binary.path)
        expectFailure { try initial.validate() }
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: binary.path)
        let replacementProof = try fixture.executable()
        try FileManager.default.removeItem(at: binary)
        try FileManager.default.copyItem(at: URL(fileURLWithPath: CommandLine.arguments[0]).standardizedFileURL, to: binary)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: binary.path)
        expectFailure { try replacementProof.validate() }
        try FileManager.default.removeItem(at: binary)
        try FileManager.default.createSymbolicLink(at: binary, withDestinationURL: URL(fileURLWithPath: CommandLine.arguments[0]).standardizedFileURL)
        expectFailure { _ = try fixture.executable() }
        try FileManager.default.removeItem(at: binary)
        try Data("#!/bin/sh\nexit 0\n".utf8).write(to: binary)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: binary.path)
        expectFailure { _ = try fixture.executable() }
    }

    static func expectFailure(_ body: () throws -> Void) {
        do { try body(); preconditionFailure("invalid fixture accepted") } catch { }
    }
}

private enum FixtureFailure: Error { case assertion(String) }
private struct Fixture {
    let root: URL
    let home: URL
    let bundle: URL
    init(mode: String) throws {
        // macOS Foundation rewrites existing /private/tmp URLs to the symlink
        // /tmp when standardizing. Use the repository's native cache fixture
        // root; do not relax production's no-symlink path requirements for it.
        root = URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
            .appendingPathComponent(".cache/swift-bridge-" + UUID().uuidString)
        home = root.appendingPathComponent("Home")
        bundle = home.appendingPathComponent("Applications/Excel MCP.app")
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
        try Data(mode.utf8).write(to: home.appendingPathComponent("bridge-fixture-mode"))
    }
    func executable() throws -> WizardExecutable {
        do { return try WizardExecutable.fixture(bundle: bundle, home: home) }
        catch { throw FixtureFailure.assertion("fixture executable proof: " + String(describing: error) + " " + bundle.path + " " + bundle.standardizedFileURL.path) }
    }
    func remove() {
        // Only this exact UUID-named fixture directory was created by the test.
        try? FileManager.default.removeItem(at: root)
    }
}
