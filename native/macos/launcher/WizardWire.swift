import Foundation
import CoreFoundation

// The native view's wire model has no executor, filesystem, credential or
// trust capability. The Go child owns discovery/consent/workflow authority.
enum WizardAction: String, CaseIterable, Sendable, Codable {
    case plan, status, apply, repair, pair, connect, uninstall
    // The press on «Подключить» with a compared code is the whole approval.
    var needsApproval: Bool { ![.plan, .status, .connect].contains(self) }
}

enum WizardWireError: Error { case invalid, oversized, incomplete, tooManyFrames }
enum WizardDisplayState: String, Sendable {
    case reviewed, configured, waitingForExcel, cancelled, reviewRequired
}

enum WizardClient: String, CaseIterable, Sendable {
    case codex, claudeDesktop = "claude-desktop", claudeCode = "claude-code", geminiCLI = "gemini-cli", antigravity
    var title: String {
        switch self { case .codex: "ChatGPT / Codex"; case .claudeDesktop: "Claude Desktop"; case .claudeCode: "Claude Code"; case .geminiCLI: "Gemini CLI"; case .antigravity: "Gemini Desktop / Antigravity" }
    }
}

// Only bounded public metadata reaches the view. Config bytes, arbitrary
// diagnostic text and private snapshots are not retained in these projections.
struct WizardPackageProjection: Sendable {
    let path: String?
    let present: Bool
    let issue: String?
    var available: Bool { present && issue == nil }
    static func decode(_ raw: Any?) throws -> Self {
        guard let object = raw as? [String: Any], Set(object.keys).isSubset(of: ["path", "present", "issue"]),
              let present = WizardProjection.bool(object["present"]) else { throw WizardWireError.invalid }
        let path = try WizardProjection.optionalPath(object["path"])
        let issue = try WizardProjection.issue(object["issue"], allowed: ["move-application", "invalid-location", "unsafe-location", "ambiguous-location", "invalid-package", "not-installed", "confirm-executable"])
        guard !present || path != nil, present || issue != nil else { throw WizardWireError.invalid }
        return Self(path: path, present: present, issue: issue)
    }
}

struct WizardClientProjection: Sendable {
    let client: WizardClient
    let application: WizardPackageProjection
    let configPath: String?
    let configPresent: Bool
    let needsDirectory: Bool
    let directories: [String]
    let issue: String?
    var available: Bool { application.available && issue == nil && configPath != nil }
    static func decode(_ raw: Any) throws -> Self {
        guard let object = raw as? [String: Any],
              Set(object.keys).isSubset(of: ["client", "application", "config_path", "config_present", "needs_directory", "create_directories", "issue"]),
              let name = object["client"] as? String, let client = WizardClient(rawValue: name),
              let present = WizardProjection.bool(object["config_present"]), let needs = WizardProjection.bool(object["needs_directory"]) else { throw WizardWireError.invalid }
        let application = try WizardPackageProjection.decode(object["application"])
        let path = try WizardProjection.optionalPath(object["config_path"])
        let issue = try WizardProjection.issue(object["issue"], allowed: ["profile-review", "client-config-review"])
        let directories = try WizardProjection.paths(object["create_directories"], maximum: 32)
        guard issue != nil || path != nil, needs || directories.isEmpty else { throw WizardWireError.invalid }
        return Self(client: client, application: application, configPath: path, configPresent: present, needsDirectory: needs, directories: directories, issue: issue)
    }
}

struct WizardDiscoveryProjection: Sendable {
    let application: WizardPackageProjection
    let excel: WizardPackageProjection
    let clients: [WizardClientProjection]
    let privateIssue: String?
    var prerequisitesAvailable: Bool { application.available && excel.available && privateIssue == nil }
    var ready: Bool { prerequisitesAvailable && clients.allSatisfy(\.available) }
    static func decode(_ object: [String: Any]) throws -> Self {
        guard Set(object.keys).isSubset(of: ["application", "excel", "clients", "private_issue"]) else { throw WizardWireError.invalid }
        let application = try WizardPackageProjection.decode(object["application"])
        let excel = try WizardPackageProjection.decode(object["excel"])
        let rawClients = try WizardProjection.array(object["clients"], maximum: WizardClient.allCases.count)
        let clients = try rawClients.map(WizardClientProjection.decode)
        guard Set(clients.map(\.client)).count == clients.count else { throw WizardWireError.invalid }
        let issue = try WizardProjection.issue(object["private_issue"], allowed: ["reconcile-effects", "private-state-conflict", "application-location-conflict"])
        return Self(application: application, excel: excel, clients: clients, privateIssue: issue)
    }
}

struct WizardEffectProjection: Sendable {
    let kind: String
    let client: WizardClient?
    let existingTarget: Bool
}

struct WizardPlanProjection: Sendable {
    let discovery: WizardDiscoveryProjection
    let clients: [WizardClient]
    let effects: [WizardEffectProjection]
    let applicationPath: String
    let statePath: String
    let origin: String
    let expiresAt: String
    let noop: Bool
    static func decode(_ object: [String: Any], expectedPlanID: String?) throws -> Self {
        guard Set(object.keys).isSubset(of: ["plan", "discovery", "noop", "resume_prepared"]),
              let plan = object["plan"] as? [String: Any],
              Set(plan.keys) == Set(["version", "plan_id", "based_on_generation", "created_at", "expires_at", "runtime", "clients", "effects"]),
              WizardProjection.integer(plan["version"]) == 1,
              let id = plan["plan_id"] as? String, WizardProjection.hex(id, prefix: "install-v1.", count: 32),
              expectedPlanID == nil || id == expectedPlanID,
              let created = WizardSSLTrust.date(plan["created_at"] as Any), let expiryText = plan["expires_at"] as? String,
              let expiry = WizardSSLTrust.date(expiryText), expiry > created, expiry.timeIntervalSince(created) <= 900,
              let based = WizardProjection.integer(plan["based_on_generation"]), based < UInt64.max,
              let runtime = plan["runtime"] as? [String: Any],
              Set(runtime.keys) == Set(["version", "installation_id", "generation", "app_bundle", "executable", "state_dir", "listen", "origin", "tls"]),
              WizardProjection.integer(runtime["version"]) == 1, WizardProjection.integer(runtime["generation"]) == based + 1,
              let installation = runtime["installation_id"] as? String, WizardProjection.hex(installation, prefix: "install-v1.", count: 32),
              let app = try WizardProjection.optionalPath(runtime["app_bundle"]), app.hasSuffix("/Excel MCP.app"),
              let executable = try WizardProjection.optionalPath(runtime["executable"]), executable == app + "/Contents/MacOS/excel-live-mcp",
              let state = try WizardProjection.optionalPath(runtime["state_dir"]), state.hasSuffix("/excel-live-mcp"),
              let listen = runtime["listen"] as? String, listen.hasPrefix("127.0.0.1:"),
              let port = Int(listen.dropFirst(10)), (1024...65535).contains(port), listen == "127.0.0.1:\(port)",
              runtime["origin"] as? String == "https://" + listen,
              let tls = runtime["tls"] as? [String: Any], Set(tls.keys).isSubset(of: ["ca", "certificate", "private_key", "leaf_generation", "anchor_generation"]),
              let discoveryRaw = object["discovery"] as? [String: Any], let noop = WizardProjection.bool(object["noop"]) else { throw WizardWireError.invalid }
        if let resume = object["resume_prepared"] { guard WizardProjection.bool(resume) == true else { throw WizardWireError.invalid } }
        for key in ["leaf_generation", "anchor_generation"] where tls[key] != nil {
            guard let value = WizardProjection.integer(tls[key]), value >= 2, value <= based + 1 else { throw WizardWireError.invalid }
        }
        let anchor = WizardProjection.integer(tls["anchor_generation"]) ?? 0
        let leaf = WizardProjection.integer(tls["leaf_generation"]) ?? 0
        guard leaf == 0 || leaf > anchor else { throw WizardWireError.invalid }
        let anchorPath = state + (anchor == 0 ? "/tls" : "/tls-anchor-\(anchor)")
        let leafPath = leaf == 0 ? anchorPath : state + "/tls-leaf-\(leaf)"
        for (key, expected) in [("ca", anchorPath + "/ca.pem"), ("certificate", leafPath + "/server-chain.pem"), ("private_key", leafPath + "/server-key.pem")] {
            guard try WizardProjection.optionalPath(tls[key]) == expected else { throw WizardWireError.invalid }
        }
        let discovery = try WizardDiscoveryProjection.decode(discoveryRaw)
        guard discovery.ready, discovery.application.path == app else { throw WizardWireError.invalid }
        let rawClients = try WizardProjection.array(plan["clients"], maximum: WizardClient.allCases.count)
        let clients = try rawClients.map { value -> WizardClient in
            guard let name = value as? String, let client = WizardClient(rawValue: name) else { throw WizardWireError.invalid }; return client
        }
        guard Set(clients).count == clients.count, Set(clients) == Set(discovery.clients.map(\.client)) else { throw WizardWireError.invalid }
        let rawEffects = try WizardProjection.array(plan["effects"], maximum: 5 + WizardClient.allCases.count)
        var seen = Set<String>()
        let effects = try rawEffects.map { value -> WizardEffectProjection in
            guard let item = value as? [String: Any], Set(item.keys).isSubset(of: ["kind", "client", "before"]),
                  let kind = item["kind"] as? String,
                  ["publish-private-state", "prepare-tls", "trust-ssl", "start-service", "install-manifest", "configure-client"].contains(kind) else { throw WizardWireError.invalid }
            let client: WizardClient?
            if kind == "configure-client" {
                guard let name = item["client"] as? String, let selected = WizardClient(rawValue: name), clients.contains(selected) else { throw WizardWireError.invalid }; client = selected
            } else { guard item["client"] == nil else { throw WizardWireError.invalid }; client = nil }
            guard seen.insert(kind + ":" + (client?.rawValue ?? "")).inserted else { throw WizardWireError.invalid }
            if let before = item["before"] {
                guard kind == "configure-client", let before = before as? [String: Any], Set(before.keys) == Set(["path", "identity", "sha256"]),
                      let path = try WizardProjection.optionalPath(before["path"]), path == discovery.clients.first(where: { $0.client == client })?.configPath,
                      let identity = before["identity"] as? String, !identity.isEmpty, identity.utf8.count <= 4096,
                      let hash = before["sha256"] as? String, WizardProjection.hex(hash, prefix: "", count: 64) else { throw WizardWireError.invalid }
            }
            return WizardEffectProjection(kind: kind, client: client, existingTarget: item["before"] != nil)
        }
        guard !effects.isEmpty, effects.first?.kind == "publish-private-state", !noop || effects.count == 1 else { throw WizardWireError.invalid }
        return Self(discovery: discovery, clients: clients, effects: effects, applicationPath: app, statePath: state,
                    origin: "https://" + listen, expiresAt: expiryText, noop: noop)
    }
}

enum WizardProjection {
    static func bool(_ value: Any?) -> Bool? {
        guard let value = value as? NSNumber, CFGetTypeID(value) == CFBooleanGetTypeID() else { return nil }; return value.boolValue
    }
    static func integer(_ value: Any?) -> UInt64? {
        guard let value = value as? NSNumber, CFGetTypeID(value) != CFBooleanGetTypeID(),
              let parsed = UInt64(value.stringValue), String(parsed) == value.stringValue else { return nil }; return parsed
    }
    static func hex(_ value: String, prefix: String, count: Int) -> Bool {
        value.hasPrefix(prefix) && value.dropFirst(prefix.count).utf8.count == count && value.dropFirst(prefix.count).utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }
    static func optionalPath(_ raw: Any?) throws -> String? {
        guard let raw else { return nil }
        guard let path = raw as? String, path.hasPrefix("/"), path != "/", path.utf8.count <= 4096,
              path.unicodeScalars.allSatisfy({ !CharacterSet.controlCharacters.contains($0) && $0.properties.generalCategory != .format }),
              URL(fileURLWithPath: path).standardizedFileURL.path == path,
              path.split(separator: "/").count <= 64, !path.contains("//"), !path.hasSuffix("/") else { throw WizardWireError.invalid }
        return path
    }
    static func issue(_ raw: Any?, allowed: Set<String>) throws -> String? {
        guard let raw else { return nil }; guard let issue = raw as? String, allowed.contains(issue) else { throw WizardWireError.invalid }; return issue
    }
    static func array(_ raw: Any?, maximum: Int) throws -> [Any] {
        if raw is NSNull { return [] } // Go's empty exported slices may be null.
        guard let array = raw as? [Any], array.count <= maximum else { throw WizardWireError.invalid }; return array
    }
    static func paths(_ raw: Any?, maximum: Int) throws -> [String] {
        guard let raw else { return [] }; return try array(raw, maximum: maximum).map { value in
            guard let path = try optionalPath(value) else { throw WizardWireError.invalid }; return path
        }
    }
}

enum WizardConnectIssue: String, Sendable {
    case changed = "PANEL_REQUEST_CHANGED", limit = "PANEL_LIMIT_REACHED", review = "CONNECT_REVIEW_REQUIRED", failed = "CONNECT_FAILED"
}

/// One open panel that waits for its code to be confirmed. The identity is a
/// digest and is sent back unchanged; only the code is ever shown.
struct WizardPanelRequest: Equatable, Sendable {
    let identity: String
    let code: String
    var wire: [String: String] { ["identity": identity, "code": code] }
    static func decode(_ raw: Any) throws -> Self {
        guard let object = raw as? [String: Any], Set(object.keys) == ["identity", "code"],
              let identity = object["identity"] as? String, WizardProjection.hex(identity, prefix: "", count: 64),
              let code = object["code"] as? String, code.utf8.count == 4, code.utf8.allSatisfy({ (48...57).contains($0) }) else { throw WizardWireError.invalid }
        return Self(identity: identity, code: code)
    }
}

struct WizardFrame: Sendable {
    let action: WizardAction
    let display: WizardDisplayState
    let isPreview: Bool
    private let planID: String?
    private let digest: String?
    let firstInstall: Bool
    let resumePrepared: Bool
    let sslTrust: WizardSSLTrust?
    let discovery: WizardDiscoveryProjection?
    let setupPreview: WizardPlanProjection?
    let report: WizardReportProjection?
    let firstProgress: WizardProgressProjection?
    let isProgress: Bool
    let invitationExpiry: Date?
    let maintenance: WizardMaintenanceProjection?
    let connectIssue: WizardConnectIssue?
    var approvalIdentity: String? { planID }

    init(action: WizardAction, display: WizardDisplayState, isPreview: Bool, planID: String?, digest: String?,
         firstInstall: Bool = false, resumePrepared: Bool = false, sslTrust: WizardSSLTrust? = nil,
         discovery: WizardDiscoveryProjection? = nil, setupPreview: WizardPlanProjection? = nil,
         report: WizardReportProjection? = nil, firstProgress: WizardProgressProjection? = nil,
         isProgress: Bool = false, invitationExpiry: Date? = nil, maintenance: WizardMaintenanceProjection? = nil, connectIssue: WizardConnectIssue? = nil) {
        self.connectIssue = connectIssue
        self.action = action; self.display = display; self.isPreview = isPreview
        self.planID = planID; self.digest = digest; self.firstInstall = firstInstall; self.sslTrust = sslTrust
        self.resumePrepared = resumePrepared
        self.discovery = discovery; self.setupPreview = setupPreview
        self.report = report; self.firstProgress = firstProgress; self.isProgress = isProgress
        self.invitationExpiry = invitationExpiry
        self.maintenance = maintenance
    }

    static func decode(_ raw: Data, expected: WizardAction) throws -> WizardFrame {
        guard !raw.isEmpty, raw.count <= WizardFramer.maxBytes,
              String(data: raw, encoding: .utf8) != nil else { throw WizardWireError.invalid }
        // Foundation accepts duplicate JSON keys; reject them before decoding,
        // including escaped aliases and duplicates hidden in nested previews.
        var scan = WizardJSONScan(bytes: Array(raw))
        try scan.validate()
        guard scan.versionOne else { throw WizardWireError.invalid }
        guard let object = try JSONSerialization.jsonObject(with: raw) as? [String: Any],
              let version = object["version"] as? NSNumber,
              CFGetTypeID(version) != CFBooleanGetTypeID(), version == 1, version.stringValue == "1",
              object["action"] as? String == expected.rawValue else { throw WizardWireError.invalid }
        if expected == .plan || expected == .status {
            let keys: Set<String> = ["version", "action", "ready_to_plan", "error_code", "discovery", "preview", "report"]
            guard Set(object.keys).isSubset(of: keys),
                  let ready = object["ready_to_plan"] as? NSNumber,
                  CFGetTypeID(ready) == CFBooleanGetTypeID() else { throw WizardWireError.invalid }
            let failed = object["error_code"] != nil
            if failed {
                guard let error = object["error_code"] as? String,
                      ["PLAN_REVIEW_REQUIRED", "DISCOVERY_UNAVAILABLE"].contains(error),
                      !ready.boolValue, object["preview"] == nil, object["report"] == nil else { throw WizardWireError.invalid }
            } else if expected == .plan {
                guard ready.boolValue, object["preview"] is [String: Any], object["report"] == nil,
                      object["discovery"] == nil else { throw WizardWireError.invalid }
            } else {
                guard object["report"] is [String: Any], object["discovery"] is [String: Any],
                      object["preview"] == nil else { throw WizardWireError.invalid }
            }
            let discoveryRaw = object["discovery"] as? [String: Any]
            let discovery = try discoveryRaw.flatMap { $0.isEmpty ? nil : try WizardDiscoveryProjection.decode($0) }
            let previewRaw = object["preview"] as? [String: Any]
            let preview = try previewRaw.flatMap { $0["discovery"] == nil ? nil : try WizardPlanProjection.decode($0, expectedPlanID: nil) }
            if let discovery, !failed { guard ready.boolValue == discovery.ready else { throw WizardWireError.invalid } }
            let report = try WizardReportProjection.optional(object["report"])
            return WizardFrame(action: expected, display: failed ? .reviewRequired : .reviewed,
                               isPreview: false, planID: nil, digest: nil, discovery: discovery ?? preview?.discovery, setupPreview: preview, report: report)
        }
        if expected == .repair || expected == .uninstall {
            let maintenance = try WizardMaintenanceProjection.decode(object, action: expected)
            return WizardFrame(action: expected, display: maintenance.stage == "cancelled" ? .cancelled : maintenance.complete || maintenance.stage == "resource-step-completed-reevaluate" ? .configured : .reviewRequired,
                               isPreview: maintenance.kind != nil, planID: object["plan_id"] as? String, digest: object["preview_sha256"] as? String, maintenance: maintenance)
        }
        if expected == .connect {
            if object["stage"] as? String == "connected" {
                guard Set(object.keys) == ["version", "action", "stage"] else { throw WizardWireError.invalid }
                return WizardFrame(action: expected, display: .configured, isPreview: false, planID: nil, digest: nil)
            }
            guard object["stage"] as? String == "failed", Set(object.keys) == ["version", "action", "stage", "error_code"],
                  let issue = (object["error_code"] as? String).flatMap(WizardConnectIssue.init) else { throw WizardWireError.invalid }
            return WizardFrame(action: expected, display: .reviewRequired, isPreview: false, planID: nil, digest: nil, connectIssue: issue)
        }
        guard expected == .apply || expected == .pair else { throw WizardWireError.invalid }
        if object["first_install"] != nil {
            guard expected == .apply, trueBoolean(object["first_install"]) else { throw WizardWireError.invalid }
            return try decodeFirst(object)
        }
        let common: Set<String> = ["version", "action", "stage", "plan_id", "preview_sha256", "preview", "error_code", "ownership_pending"]
        let extra: Set<String> = expected == .apply
            ? ["report", "changed_clients", "prepared_directories", "directory_pending"]
            : ["invitation_issued", "pairing_pending", "manifest_pending", "invitation_expires_at", "next_action"]
        guard Set(object.keys).isSubset(of: common.union(extra)), let stage = object["stage"] as? String else { throw WizardWireError.invalid }
        let id = object["plan_id"] as? String
        let hash = object["preview_sha256"] as? String
        if stage == "preview" {
            guard let id, validHex(id, prefix: "install-v1.", count: 32), let hash,
                  validHex(hash, prefix: "", count: 64), object["preview"] is [String: Any],
                  Set(object.keys) == Set(["version", "action", "stage", "plan_id", "preview_sha256", "preview"]) else { throw WizardWireError.invalid }
            let rawPreview = object["preview"] as! [String: Any]
            if expected == .apply { guard rawPreview["resume_prepared"] == nil else { throw WizardWireError.invalid } }
            let projection = expected == .apply && rawPreview["discovery"] != nil ? try WizardPlanProjection.decode(rawPreview, expectedPlanID: id) : nil
            return WizardFrame(action: expected, display: .reviewed, isPreview: true, planID: id, digest: hash,
                               discovery: projection?.discovery, setupPreview: projection)
        }
        guard object["preview"] == nil, hash == nil else { throw WizardWireError.invalid }
        let display: WizardDisplayState
        switch stage {
        case "cancelled":
            guard let id, validHex(id, prefix: "install-v1.", count: 32),
                  Set(object.keys) == Set(["version", "action", "stage", "plan_id"]) else { throw WizardWireError.invalid }
            display = .cancelled
        case "failed":
            let allowed = expected == .apply
                ? ["SETUP_REVIEW_REQUIRED", "SETUP_WORKFLOW_REQUIRED", "SETUP_APPROVAL_REQUIRED", "SETUP_RECONCILE_REQUIRED"]
                : ["PAIR_REVIEW_REQUIRED", "PAIR_APPROVAL_REQUIRED", "PAIR_RECONCILE_REQUIRED"]
            guard let error = object["error_code"] as? String, allowed.contains(error) else { throw WizardWireError.invalid }
            guard id == nil || validHex(id!, prefix: "install-v1.", count: 32) else { throw WizardWireError.invalid }
            display = .reviewRequired
        case "clients-configured":
            guard expected == .apply, let id, validHex(id, prefix: "install-v1.", count: 32),
                  object["report"] is [String: Any], object["error_code"] == nil,
                  object["ownership_pending"] == nil, object["directory_pending"] == nil else { throw WizardWireError.invalid }
            display = .configured
        case "invitation-configured":
            guard expected == .pair, let id, validHex(id, prefix: "install-v1.", count: 32),
                  let issued = object["invitation_issued"] as? NSNumber, CFGetTypeID(issued) == CFBooleanGetTypeID(), issued.boolValue,
                  WizardSSLTrust.date(object["invitation_expires_at"] as Any) != nil,
                  object["next_action"] as? String == "save-and-reload-excel-addin", object["error_code"] == nil,
                  object["ownership_pending"] == nil, object["pairing_pending"] == nil, object["manifest_pending"] == nil else { throw WizardWireError.invalid }
            display = .waitingForExcel
        default: throw WizardWireError.invalid
        }
        return WizardFrame(action: expected, display: display, isPreview: false, planID: id, digest: nil,
                           report: try WizardReportProjection.optional(object["report"]),
                           invitationExpiry: WizardSSLTrust.date(object["invitation_expires_at"] as Any))
    }

    func approval(approve: Bool, noConcurrentTrustEdits: Bool = false, recoveryLossAcknowledged: Bool = false) throws -> Data {
        guard isPreview, let planID, let digest else { throw WizardWireError.invalid }
        let choice: [String: Any]
        if let m = maintenance {
            guard !approve || !m.needsTrustAcknowledgement || noConcurrentTrustEdits,
                  !approve || !m.isErase || recoveryLossAcknowledged else { throw WizardWireError.invalid }
            var value: [String: Any] = ["version": 1, "plan_id": planID, "preview_sha256": digest]
            if m.isErase {
                value["action"] = approve ? "approve-recovery-erase" : "cancel"
                for flag in ["approve_recovery_erase", "accept_restore_loss", "accept_operation_status_loss", "accept_no_forensic_wipe"] { value[flag] = approve }
            } else {
                let kind = m.kind!
                let verbs = ["effects": "approve-effects", "ssl-removal": "approve-ssl-removal", "ssl": "approve-ssl", "anchor-selection": "select-anchor", "service": "start-service", "service-restart": "restart-service"]
                let flags = ["effects": "approve_effects", "ssl-removal": "approve_ssl_removal", "ssl": "approve_ssl", "anchor-selection": "approve_selection", "service": "approve_start", "service-restart": "approve_restart"]
                value["action"] = approve ? verbs[kind]! : "cancel"
                value[flags[kind]!] = approve
                if m.operation != nil { value["kind"] = kind }
                if ["ssl", "anchor-selection", "service"].contains(kind) { guard let fingerprint = m.fingerprint else { throw WizardWireError.invalid }; value["fingerprint"] = fingerprint }
                if m.needsTrustAcknowledgement { value["no_concurrent_trust_edits"] = approve && noConcurrentTrustEdits }
            }
            choice = value
        } else if let sslTrust {
            guard !approve || noConcurrentTrustEdits else { throw WizardWireError.invalid }
            choice = ["version": 1, "action": approve ? "approve-ssl" : "cancel", "plan_id": planID,
                      "preview_sha256": digest, "fingerprint": sslTrust.fingerprint, "approve_ssl": approve,
                      "no_concurrent_trust_edits": approve && noConcurrentTrustEdits]
        } else {
            choice = ["version": 1, "action": approve ? "approve-effects" : "cancel",
                      "plan_id": planID, "preview_sha256": digest, "approve_effects": approve]
        }
        var data = try JSONSerialization.data(withJSONObject: choice, options: [.sortedKeys])
        data.append(10)
        return data
    }

    func corresponds(to preview: WizardFrame) -> Bool {
        guard preview.isPreview, !isPreview, action == preview.action, firstInstall == preview.firstInstall,
              resumePrepared == preview.resumePrepared else { return false }
        if maintenance != nil && preview.maintenance != nil { return !isPreview && planID == nil }
        // A bounded approval/read error can lack correlation. It cannot claim
        // any success; every success/cancelled result must match this preview.
        return display == .reviewRequired && planID == nil || planID == preview.planID
    }

    func followsEffects(_ preview: WizardFrame) -> Bool {
        firstInstall && sslTrust != nil && preview.firstInstall && preview.sslTrust == nil && preview.isPreview &&
            resumePrepared == preview.resumePrepared && planID == preview.planID && digest != preview.digest &&
            (preview.setupPreview == nil || sslTrust?.originalExpiry == preview.setupPreview?.expiresAt)
    }

    private static func decodeFirst(_ object: [String: Any]) throws -> WizardFrame {
        var common: Set<String> = ["version", "action", "stage", "plan_id", "first_install"]
        let resume = object["resume_prepared"] != nil
        if resume {
            guard trueBoolean(object["resume_prepared"]) else { throw WizardWireError.invalid }
            common.insert("resume_prepared")
        }
        guard let stage = object["stage"] as? String else { throw WizardWireError.invalid }
        let id = object["plan_id"] as? String
        let hash = object["preview_sha256"] as? String
        guard id == nil || validHex(id!, prefix: "install-v1.", count: 32) else { throw WizardWireError.invalid }
        if stage == "preview" {
            guard id != nil, let hash, validHex(hash, prefix: "", count: 64),
                  Set(object.keys) == common.union(["preview_sha256", "preview"]),
                  let preview = object["preview"] as? [String: Any], let plan = preview["plan"] as? [String: Any],
                  (preview["resume_prepared"] == nil && !resume || resume && trueBoolean(preview["resume_prepared"])),
                  let runtime = plan["runtime"] as? [String: Any],
                  (resume ? (1...3).contains(where: { integer(plan["based_on_generation"], equals: $0) && integer(runtime["generation"], equals: $0 + 1) })
                          : integer(plan["based_on_generation"], equals: 0) && integer(runtime["generation"], equals: 1)) else { throw WizardWireError.invalid }
            let projection = preview["discovery"] != nil ? try WizardPlanProjection.decode(preview, expectedPlanID: id) : nil
            return WizardFrame(action: .apply, display: .reviewed, isPreview: true, planID: id, digest: hash, firstInstall: true, resumePrepared: resume,
                               discovery: projection?.discovery, setupPreview: projection)
        }
        if stage == "ssl-trust-preview" {
            guard id != nil, let hash, validHex(hash, prefix: "", count: 64),
                  Set(object.keys) == common.union(["preview_sha256", "ssl_trust_preview"]),
                  let target = object["ssl_trust_preview"] as? [String: Any] else { throw WizardWireError.invalid }
            let trust = try WizardSSLTrust.decode(target)
            return WizardFrame(action: .apply, display: .reviewed, isPreview: true, planID: id, digest: hash, firstInstall: true, resumePrepared: resume, sslTrust: trust)
        }
        guard hash == nil, object["preview"] == nil, object["ssl_trust_preview"] == nil else { throw WizardWireError.invalid }
        if stage == "cancelled" {
            guard id != nil, Set(object.keys) == common else { throw WizardWireError.invalid }
            return WizardFrame(action: .apply, display: .cancelled, isPreview: false, planID: id, digest: nil, firstInstall: true, resumePrepared: resume)
        }
        let extra: Set<String> = ["error_code", "first_progress", "changed_clients", "prepared_directories", "ownership_pending", "directory_pending"]
        guard Set(object.keys).isSubset(of: common.union(extra)),
              object["ownership_pending"] == nil || boolean(object["ownership_pending"]) != nil,
              object["directory_pending"] == nil || boolean(object["directory_pending"]) != nil else { throw WizardWireError.invalid }
        if let clients = object["changed_clients"] {
            guard let clients = clients as? [String], clients.count <= WizardClient.allCases.count, Set(clients).count == clients.count,
                  Set(clients).isSubset(of: WizardClient.allCases.map(\.rawValue)) else { throw WizardWireError.invalid }
        }
        if let directories = object["prepared_directories"] {
            guard let count = directories as? NSNumber, CFGetTypeID(count) != CFBooleanGetTypeID(),
                  count.intValue >= 0, count.intValue <= 32, count.doubleValue == Double(count.intValue) else { throw WizardWireError.invalid }
        }
        let progress = object["first_progress"] as? [String: Any]
        if object["first_progress"] != nil {
            guard let progress else { throw WizardWireError.invalid }
            try validateFirstProgress(progress, complete: stage == "configured-waiting-for-activation")
            guard (boolean(object["ownership_pending"]) ?? false) == (boolean(progress["ownership_pending"]) ?? false),
                  (boolean(object["directory_pending"]) ?? false) == (boolean(progress["directory_pending"]) ?? false) else { throw WizardWireError.invalid }
        }
        if stage == "configured-waiting-for-activation" {
            guard id != nil, progress != nil, object["error_code"] == nil else { throw WizardWireError.invalid }
            return WizardFrame(action: .apply, display: .waitingForExcel, isPreview: false, planID: id, digest: nil, firstInstall: true, resumePrepared: resume,
                               firstProgress: WizardProgressProjection(progress!), invitationExpiry: WizardSSLTrust.date(progress!["invitation_expires_at"] as Any))
        }
        if stage == "progress" {
            guard id != nil, let progress, object["error_code"] == nil, object["changed_clients"] == nil,
                  object["prepared_directories"] == nil, progress["step"] as? String != "configured-waiting-for-activation" else { throw WizardWireError.invalid }
            return WizardFrame(action: .apply, display: .reviewed, isPreview: false, planID: id, digest: nil, firstInstall: true, resumePrepared: resume,
                               firstProgress: WizardProgressProjection(progress), isProgress: true)
        }
        guard stage == "failed", let error = object["error_code"] as? String,
              ["SETUP_REVIEW_REQUIRED", "SETUP_WORKFLOW_REQUIRED", "SETUP_APPROVAL_REQUIRED", "SETUP_RECONCILE_REQUIRED"].contains(error) else { throw WizardWireError.invalid }
        return WizardFrame(action: .apply, display: .reviewRequired, isPreview: false, planID: id, digest: nil, firstInstall: true, resumePrepared: resume,
                           firstProgress: progress.map(WizardProgressProjection.init))
    }

    private static func validateFirstProgress(_ p: [String: Any], complete: Bool) throws {
        let flags: Set<String> = ["private_state_prepared", "tls_prepared", "owner_prepared", "recovery_prepared", "ssl_verified", "trust_pending",
                                 "service_files_committed", "service_started", "service_pending", "handoff_pending", "manifest_committed", "manifest_pending",
                                 "invitation_issued", "invitation_pending", "enrollment_pending", "ownership_pending", "directory_pending", "clients_configured"]
        let steps = ["approval", "private-preparation", "trust-consent", "ssl-trust", "service-files", "service-start", "manifest", "clients", "configured-waiting-for-activation"]
        guard Set(p.keys).isSubset(of: flags.union(["step", "invitation_expires_at"])),
              let step = p["step"] as? String, steps.contains(step) else { throw WizardWireError.invalid }
        for key in flags where p[key] != nil { guard boolean(p[key]) != nil else { throw WizardWireError.invalid } }
        if let expiry = p["invitation_expires_at"] { guard WizardSSLTrust.date(expiry) != nil else { throw WizardWireError.invalid } }
        let dependencies: [(String, [String])] = [("tls_prepared", ["private_state_prepared"]), ("owner_prepared", ["tls_prepared"]),
            ("recovery_prepared", ["tls_prepared"]), ("ssl_verified", ["owner_prepared", "recovery_prepared"]),
            ("service_files_committed", ["ssl_verified"]), ("service_started", ["service_files_committed"]),
            ("manifest_committed", ["service_started", "invitation_issued"]), ("clients_configured", ["manifest_committed"])]
        for (key, required) in dependencies where trueBoolean(p[key]) {
            guard required.allSatisfy({ trueBoolean(p[$0]) }) else { throw WizardWireError.invalid }
        }
        if trueBoolean(p["invitation_issued"]) { guard p["invitation_expires_at"] != nil else { throw WizardWireError.invalid } }
        if complete {
            let required = ["private_state_prepared", "tls_prepared", "owner_prepared", "recovery_prepared", "ssl_verified", "service_files_committed",
                            "service_started", "manifest_committed", "invitation_issued", "clients_configured"]
            let pending = ["trust_pending", "service_pending", "handoff_pending", "manifest_pending", "invitation_pending", "enrollment_pending", "ownership_pending", "directory_pending"]
            guard step == "configured-waiting-for-activation", required.allSatisfy({ trueBoolean(p[$0]) }),
                  pending.allSatisfy({ !trueBoolean(p[$0]) }) else { throw WizardWireError.invalid }
        }
    }

    private static func boolean(_ object: Any?) -> Bool? {
        guard let value = object as? NSNumber, CFGetTypeID(value) == CFBooleanGetTypeID() else { return nil }
        return value.boolValue
    }
    private static func trueBoolean(_ object: Any?) -> Bool { boolean(object) == true }
    private static func integer(_ object: Any?, equals: Int) -> Bool {
        guard let value = object as? NSNumber, CFGetTypeID(value) != CFBooleanGetTypeID() else { return false }
        return value.stringValue == String(equals)
    }

    private static func validHex(_ value: String, prefix: String, count: Int) -> Bool {
        guard value.hasPrefix(prefix) else { return false }
        let suffix = value.dropFirst(prefix.count)
        return suffix.utf8.count == count && suffix.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }
}

struct WizardProgressProjection: Sendable {
    static let steps = ["approval", "private-preparation", "trust-consent", "ssl-trust", "service-files", "service-start", "manifest", "clients", "configured-waiting-for-activation"]
    static let titles = ["Согласие", "Защищённое состояние и HTTPS", "Отдельное согласие SSL", "SSL-доверие", "Файлы автозапуска", "Запуск relay", "Надстройка и приглашение", "Настройки клиентов", "Ожидание активации"]
    let step: Int
    let confirmed: Set<String>
    let pending: Set<String>
    var simpleText: String {
        let items = [(confirmed.contains("private_state_prepared") && confirmed.contains("tls_prepared"), "Подготовка подключения"),
                     (confirmed.contains("ssl_verified"), "Разрешение macOS"),
                     (confirmed.contains("service_started") && confirmed.contains("manifest_committed"), "Надстройка Excel"),
                     (confirmed.contains("clients_configured"), "Выбранные приложения")]
        return items.map { ($0.0 ? "✓ " : "○ ") + $0.1 }.joined(separator: "\n")
    }
    init(_ object: [String: Any]) {
        step = Self.steps.firstIndex(of: object["step"] as! String)!
        confirmed = Set(object.keys.filter { !$0.hasSuffix("_pending") && WizardProjection.bool(object[$0]) == true })
        pending = Set(object.keys.filter { $0.hasSuffix("_pending") && WizardProjection.bool(object[$0]) == true })
    }
    var text: String {
        let receipts = [("private_state_prepared", "Локальное состояние"), ("tls_prepared", "HTTPS-ключи"), ("ssl_verified", "SSL-доверие"),
                        ("service_files_committed", "Автозапуск"), ("service_started", "Relay запущен"), ("manifest_committed", "Манифест"), ("clients_configured", "Конфигурации клиентов")]
        return "Этап: " + Self.titles[step] + "\n" + receipts.map { (confirmed.contains($0.0) ? "✓ " : "— ") + $0.1 }.joined(separator: "\n") +
            (pending.isEmpty ? "" : "\nЕсть незавершённые эффекты: нужна свежая проверка, не автоматический повтор.") + "\nЭто результаты шагов настройки, не доказательство живых подключений."
    }
}

struct WizardCheckProjection: Sendable {
    static let reasons: [String: String] = [
        "CLIENT_STATUS_INVALID": "Служба вернула сведения о клиентах, которые мастер не может проверить: неподдерживаемый формат или время наблюдения. Это ошибка проверки, а не доказательство сбоя MCP. Сохраните журнал и сверьте версии мастера и службы.",
        "CLIENT_STATUS_UNAVAILABLE": "Не удалось получить от службы сведения о подключениях клиентов. Повторите проверку; если ошибка сохраняется, сохраните журнал. Работоспособность MCP этой проверкой не определена.",
        "CONFIG_INVALID": "Файл настроек клиента имеет неверный формат. Проверьте его синтаксис; настройки не изменены.",
        "CONFIG_UNAVAILABLE": "Не удалось безопасно прочитать настройки клиента или определить профиль. Проверьте выбранный профиль и доступ к файлу.",
        "CLIENT_DISABLED": "Excel MCP отключён в настройках клиента. Включите его, если хотите использовать это подключение.",
        "TRANSPORT_CONFLICT": "В этой записи указан другой тип подключения. Сравните её с настройками Excel MCP; автоматической замены нет.",
        "RUNTIME_UNAVAILABLE": "Команда найдена, но локальные параметры Excel MCP недоступны для сравнения. Проверьте строку «Локальное состояние».",
        "COMMAND_CONFLICT": "В записи Excel MCP указана другая команда запуска. Проверьте поле command; настройки не изменены.",
        "ARGS_CONFLICT": "В записи Excel MCP указаны другие аргументы запуска. Проверьте args, путь после --config и метку --client-name; настройки не изменены.",
        "BINARY_UNAVAILABLE": "Файл запуска Excel MCP отсутствует или недоступен для выполнения. Проверьте расположение приложения и права доступа.",
        "RUNTIME_MISSING": "Файл runtime.json отсутствует. Проверьте расположение локальных файлов Excel MCP; существующие настройки не заменяйте.",
        "RUNTIME_INVALID": "Файл runtime.json имеет неверную структуру или несовместимые параметры. Проверьте локальные параметры; настройки не изменены.",
        "STATE_BUSY": "Локальное состояние занято другим процессом настройки. Дождитесь его завершения и повторите проверку.",
        "STATE_ACCESS": "Не удалось безопасно открыть локальные файлы: проверьте права доступа, владельца и отсутствие символических ссылок.",
        "STATE_INVALID": "Локальные файлы установки неполны или не согласованы между собой. Сохраните журнал для проверки; автоматического восстановления нет.",
        "STATE_CHANGED": "Локальные файлы изменились во время проверки. Повторите проверку после завершения других операций настройки.",
        "STATE_UNAVAILABLE": "Не удалось прочитать или проверить локальное состояние установки. Сохраните журнал; это не подтверждает неисправность работающего MCP.",
        "APPLICATION_LOCATION": "Расположение приложения отличается от записанного при настройке. Проверьте, какую копию Excel MCP вы открыли.",
        "EFFECTS_PENDING": "В журнале есть незавершённый шаг настройки. Сохраните журнал и проверьте его результат перед повтором.",
        "CHECK_UNAVAILABLE": "Проверка недоступна или ещё не выполнялась. Повторите проверку после устранения причин в предыдущих строках.",
        "CHECK_FAILED": "Проверка завершилась ошибкой. Повторите проверку; если ошибка сохраняется, сохраните журнал.",
        "IDENTITY_CONFLICT": "Ответ или файл не соответствует ожидаемой установке. Проверьте, какая копия Excel MCP используется.",
        "CERTIFICATE_IMPORTED_ONLY": "Сертификат добавлен, но системное SSL-доверие не подтверждено. Проверьте отдельный шаг разрешения macOS.",
        "NO_WORKBOOK": "Подключённая книга не обнаружена. Откройте панель Excel MCP в нужной книге.",
        "PANEL_REFUSED": "Панель в Excel открыта, но её приглашение истекло или уже использовано. Нажмите «Починить подключение».",
        "PANEL_RESTART": "Новое приглашение готово. Excel увидит его после полного перезапуска (⌘Q).",
        "NO_CLIENT_OBSERVATION": "Проверка выполнена, но соединение с меткой этого клиента не обнаружено. Если клиент закрыт, откройте его и повторите проверку.",
        "MANIFEST_MISSING": "Файл надстройки отсутствует. Нажмите «Починить подключение», чтобы вернуть его.",
        "MANIFEST_OUTDATED": "В Excel установлена предыдущая версия надстройки. Она работает; мастер обновит её сам.",
        "ASSETS_OUTDATED": "Служба отдаёт предыдущую версию панели. Нажмите «Починить подключение», чтобы обновить её."
    ]

    var code: String? = nil
    let component: String
    let client: WizardClient?
    let state: String
    let evidence: String
    let observedAt: String?
    let nextAction: String
    var text: String {
        let names = ["private-state": "Локальное состояние", "tls": "HTTPS", "trust": "SSL-доверие", "relay": "Relay", "manifest": "Надстройка", "addin-assets": "Версия панели и иконки",
                     "workbook": "Excel / книга", "client-config": "Конфигурация", "client-command": "Проверка команды MCP", "client-connection": "Подключение"]
        let states = ["not-tested": "не проверено", "conflict": "конфликт настроек", "not-configured": "не настроено", "configured": "конфигурация готова", "waiting-for-restart": "ожидается перезапуск", "waiting-for-workbook": "ожидается книга", "waiting-for-connection": "ожидается подключение", "verified": "проверено", "repair-required": "требует внимания", "failed": "ошибка проверки"]
        let sources = ["none": "нет подтверждения", "configuration": "конфигурация", "system-ssl-trust": "системное SSL-доверие", "authenticated-relay": "авторизованный ответ relay", "authenticated-workbook": "авторизованная сессия книги", "wizard-stdio-probe": "команда MCP (не клиент)", "labeled-client-connection": "соединение с меткой клиента (не идентификация приложения)"]
        let actions = ["none": "", "approve-setup": "Подтвердите настройку", "approve-ssl-trust": "Подтвердите точное SSL-доверие", "move-application": "Переместите приложение в Applications", "save-and-restart-excel": "Сохраните книги и перезапустите Excel", "open-addin": "Откройте Home → Add-ins в нужной книге", "restart-client": "Сохраните работу и перезапустите клиент", "repeat-connection": "Повторите подключение Excel", "repair": "Проверьте план восстановления", "review-conflict": "Настройки не изменены; проверьте указанную причину"]
        let severity = ["failed", "conflict"].contains(state) ? "Ошибка. " : state == "repair-required" ? "Требует внимания. " : ""
        let reason = code.flatMap { Self.reasons[$0] }.map { "\n" + severity + $0 } ?? ""
        return (client.map { $0.title + " — " } ?? "") + names[component]! + ": " + states[state]! + "\nИсточник: " + sources[evidence]! +
            (observedAt.map { "; UTC " + $0 } ?? "") + reason + (code != nil || nextAction == "none" ? "" : "\n" + actions[nextAction]!)
    }
}

/// One open book, only for the owner's own window. Names never reach a log.
struct WizardWorkbookProjection: Equatable, Sendable {
    let name: String
    let sheet: String
    let connected: Bool
    static func decode(_ raw: Any) throws -> Self {
        guard let o = raw as? [String: Any], Set(o.keys) == ["name", "sheet", "connected"],
              let connected = WizardProjection.bool(o["connected"]) else { throw WizardWireError.invalid }
        func text(_ value: Any?) throws -> String {
            guard let value = value as? String, !value.isEmpty, value.unicodeScalars.count <= 120,
                  !value.unicodeScalars.contains(where: { [.control, .lineSeparator, .paragraphSeparator].contains($0.properties.generalCategory) || $0.properties.isBidiControl }) else { throw WizardWireError.invalid }
            return value
        }
        return Self(name: try text(o["name"]), sheet: try text(o["sheet"]), connected: connected)
    }
}

struct WizardReportProjection: Sendable {
    var installationID: String? = nil
    let generation: UInt64
    let checks: [WizardCheckProjection]
    var workbooks: [WizardWorkbookProjection] = []
    var panelRequest: WizardPanelRequest? = nil
    func checksForDisplay(selected: [WizardClient]) -> [WizardCheckProjection] {
        let relevant = Set(selected).union(checks.compactMap { check in
            check.component == "client-config" && check.state != "not-configured" ? check.client : nil
        })
        return checks.filter { $0.client.map { relevant.contains($0) } ?? true }
    }
    static func optional(_ raw: Any?) throws -> Self? {
        guard let object = raw as? [String: Any], object["version"] != nil else { return nil } // Old fixture envelopes have no display authority.
        guard Set(object.keys).isSubset(of: ["version", "installation_id", "generation", "generated_at", "checks", "workbooks", "panel_request"]),
              WizardProjection.integer(object["version"]) == 1, let generation = WizardProjection.integer(object["generation"]),
              let generated = WizardSSLTrust.date(object["generated_at"] as Any) else { throw WizardWireError.invalid }
        if generation == 0 { guard object["installation_id"] == nil else { throw WizardWireError.invalid } }
        else { guard let id = object["installation_id"] as? String, WizardProjection.hex(id, prefix: "install-v1.", count: 32) else { throw WizardWireError.invalid } }
        let rawChecks = try WizardProjection.array(object["checks"], maximum: 32)
        guard !rawChecks.isEmpty else { throw WizardWireError.invalid }
        let sources = ["private-state": "configuration", "tls": "configuration", "trust": "system-ssl-trust", "relay": "authenticated-relay", "manifest": "configuration", "addin-assets": "authenticated-relay", "workbook": "authenticated-workbook", "client-config": "configuration", "client-command": "wizard-stdio-probe", "client-connection": "labeled-client-connection"]
        var seen = Set<String>()
        let checks = try rawChecks.map { raw -> WizardCheckProjection in
            guard let c = raw as? [String: Any], Set(c.keys).isSubset(of: ["component", "client", "state", "evidence", "observed_at", "next_action", "code"]),
                  let component = c["component"] as? String, let expected = sources[component],
                  let state = c["state"] as? String, ["not-tested", "conflict", "not-configured", "configured", "waiting-for-restart", "waiting-for-workbook", "waiting-for-connection", "verified", "repair-required", "failed"].contains(state),
                  let evidence = c["evidence"] as? String, evidence == "none" || evidence == expected,
                  state != "verified" || evidence == expected,
                  let next = c["next_action"] as? String, ["none", "approve-setup", "approve-ssl-trust", "move-application", "save-and-restart-excel", "open-addin", "restart-client", "repeat-connection", "repair", "review-conflict"].contains(next) else { throw WizardWireError.invalid }
            let client: WizardClient?
            if component.hasPrefix("client-") { guard let name = c["client"] as? String, let value = WizardClient(rawValue: name) else { throw WizardWireError.invalid }; client = value }
            else { guard c["client"] == nil else { throw WizardWireError.invalid }; client = nil }
            guard seen.insert(component + ":" + (client?.rawValue ?? "")).inserted else { throw WizardWireError.invalid }
            let observed = c["observed_at"] as? String
            if evidence == "none" { guard c["observed_at"] == nil else { throw WizardWireError.invalid } }
            else { guard let date = WizardSSLTrust.date(c["observed_at"] as Any), date <= generated else { throw WizardWireError.invalid } }
            if let code = c["code"] { guard let code = code as? String, WizardCheckProjection.reasons[code] != nil else { throw WizardWireError.invalid } }
            if c["code"] as? String == "MANIFEST_MISSING" {
                guard component == "manifest", state == "repair-required", evidence == "none", next == "repair" else { throw WizardWireError.invalid }
            }
            if c["code"] as? String == "MANIFEST_OUTDATED" {
                guard component == "manifest", state == "configured", evidence == "configuration", next == "repeat-connection" else { throw WizardWireError.invalid }
            }
            if let code = c["code"] as? String, let panelNext = ["PANEL_REFUSED": "repeat-connection", "PANEL_RESTART": "save-and-restart-excel"][code] {
                guard component == "workbook", state == "waiting-for-workbook", evidence == "none", next == panelNext else { throw WizardWireError.invalid }
            }
            if c["code"] as? String == "ASSETS_OUTDATED" {
                guard component == "addin-assets", state == "waiting-for-restart", evidence == "none", next == "repair" else { throw WizardWireError.invalid }
            }
            return WizardCheckProjection(code: c["code"] as? String, component: component, client: client, state: state, evidence: evidence, observedAt: observed, nextAction: next)
        }
        let workbooks = try object["workbooks"].map { try WizardProjection.array($0, maximum: 64).map(WizardWorkbookProjection.decode) } ?? []
        return Self(installationID: object["installation_id"] as? String, generation: generation, checks: checks, workbooks: workbooks, panelRequest: try object["panel_request"].map(WizardPanelRequest.decode))
    }
}

// The only child-controlled strings displayed by SSL consent have strict
// hexadecimal/UTC-time shapes; host, purpose and domain use fixed native copy.
struct WizardSSLTrust: Sendable {
    let fingerprint: String
    let notBefore: String
    let notAfter: String
    let originalExpiry: String
    static func decode(_ target: [String: Any]) throws -> WizardSSLTrust {
        guard Set(target.keys) == Set(["fingerprint", "domain", "purpose", "hostname", "not_before", "not_after", "original_expiry", "no_atomic_trust_cas"]),
              let fingerprint = target["fingerprint"] as? String, fingerprint.utf8.count == 64,
              fingerprint.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) }),
              target["domain"] as? String == "user", target["purpose"] as? String == "ssl", target["hostname"] as? String == "127.0.0.1",
              let cas = target["no_atomic_trust_cas"] as? NSNumber, CFGetTypeID(cas) == CFBooleanGetTypeID(), cas.boolValue,
              let start = target["not_before"] as? String, let startDate = date(start),
              let end = target["not_after"] as? String, let endDate = date(end), endDate > startDate,
              let expiry = target["original_expiry"] as? String, date(expiry) != nil else { throw WizardWireError.invalid }
        return WizardSSLTrust(fingerprint: fingerprint, notBefore: start, notAfter: end, originalExpiry: expiry)
    }
    static func date(_ value: Any) -> Date? {
        guard let value = value as? String, value.utf8.count <= 40,
              value.range(of: #"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$"#, options: .regularExpression) != nil else { return nil }
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = formatter.date(from: value) { return date }
        formatter.formatOptions = [.withInternetDateTime]
        return formatter.date(from: value)
    }
}

struct WizardFramer {
    static let maxBytes = 64 * 1024
    private var pending = Data()
    private var frames = 0
    private var failed = false

    mutating func append(_ bytes: Data) throws -> [Data] {
        guard !failed else { throw WizardWireError.invalid }
        var result: [Data] = []
        do {
            for byte in bytes {
                if byte == 10 {
                    guard !pending.isEmpty, pending.count + 1 <= Self.maxBytes else { throw WizardWireError.invalid }
                    frames += 1
                    guard frames <= 32 else { throw WizardWireError.tooManyFrames }
                    result.append(pending)
                    pending.removeAll(keepingCapacity: true)
                } else {
                    guard pending.count + 1 < Self.maxBytes else { throw WizardWireError.oversized }
                    pending.append(byte)
                }
            }
            return result
        } catch {
            pending.removeAll()
            failed = true
            throw error
        }
    }

    mutating func finish() throws {
        guard !failed, pending.isEmpty, frames > 0 else {
            pending.removeAll()
            failed = true
            throw WizardWireError.incomplete
        }
    }
}

// Structural duplicate-key guard only. JSONSerialization independently checks
// number/string/Unicode syntax; recursion and all allocations are bounded by
// the 64 KiB document and a conservative 64-level nesting limit.
private struct WizardJSONScan {
    let bytes: [UInt8]
    var offset = 0
    var versionOne = false
    mutating func validate() throws {
        try value(depth: 0)
        whitespace()
        guard offset == bytes.count else { throw WizardWireError.invalid }
    }
    mutating func whitespace() {
        while offset < bytes.count && [9, 10, 13, 32].contains(bytes[offset]) { offset += 1 }
    }
    mutating func take(_ expected: UInt8) throws {
        whitespace()
        guard offset < bytes.count, bytes[offset] == expected else { throw WizardWireError.invalid }
        offset += 1
    }
    mutating func string() throws -> String {
        whitespace()
        let start = offset
        try take(34)
        while offset < bytes.count {
            let byte = bytes[offset]
            offset += 1
            if byte == 34 {
                guard let key = try JSONSerialization.jsonObject(with: Data(bytes[start..<offset]), options: [.fragmentsAllowed]) as? String else { throw WizardWireError.invalid }
                return key
            }
            if byte == 92 {
                guard offset < bytes.count else { throw WizardWireError.invalid }
                offset += 1
            }
        }
        throw WizardWireError.invalid
    }
    mutating func value(depth: Int) throws {
        whitespace()
        guard depth < 64, offset < bytes.count else { throw WizardWireError.invalid }
        if bytes[offset] == 34 { _ = try string(); return }
        if bytes[offset] == 123 {
            offset += 1
            whitespace()
            if offset < bytes.count, bytes[offset] == 125 { offset += 1; return }
            var keys = Set<String>()
            while true {
                let key = try string()
                guard keys.insert(key).inserted else { throw WizardWireError.invalid }
                try take(58)
                whitespace()
                let start = offset
                try value(depth: depth + 1)
                if depth == 0 && key == "version" {
                    versionOne = Array(bytes[start..<offset]) == [49]
                }
                whitespace()
                guard offset < bytes.count else { throw WizardWireError.invalid }
                if bytes[offset] == 125 { offset += 1; return }
                try take(44)
            }
        }
        if bytes[offset] == 91 {
            offset += 1
            whitespace()
            if offset < bytes.count, bytes[offset] == 93 { offset += 1; return }
            while true {
                try value(depth: depth + 1)
                whitespace()
                guard offset < bytes.count else { throw WizardWireError.invalid }
                if bytes[offset] == 93 { offset += 1; return }
                try take(44)
            }
        }
        let start = offset
        while offset < bytes.count && ![9, 10, 13, 32, 44, 93, 125].contains(bytes[offset]) { offset += 1 }
        guard offset > start else { throw WizardWireError.invalid }
    }
}
