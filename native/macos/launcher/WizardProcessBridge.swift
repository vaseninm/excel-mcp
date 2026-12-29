import Foundation
import Darwin

// Observed/explicitly chosen paths are discovery inputs, not executables to
// launch. The bundled Go child revalidates the profiles and CLI metadata.
struct WizardDiscoveryOptions: Sendable {
    var codexHome: String?
    var codexConfig: String?
    var codexOtherHomes: [String] = []
    var claudeHome: String?
    var claudeConfig: String?
    var claudeOtherHomes: [String] = []
    var claudeExecutable: String?
    var invalidCodexOverride = false
    var invalidClaudeOverride = false
    var geminiHome: String?
    var geminiConfig: String?
    var geminiOtherHomes: [String] = []
    var geminiExecutable: String?
    var geminiSystemSettings: String?
    var geminiSystemDefaults: String?
    var invalidGeminiOverride = false
    var antigravityConfig: String?
    var antigravityBundle: String?

    static func observed(home: URL, environment: [String: String], exists: (String) -> Bool) -> Self {
        var options = Self()
        for (key, client) in [("CODEX_HOME", WizardClient.codex), ("CLAUDE_CONFIG_DIR", .claudeCode)] {
            guard let raw = environment[key] else { continue }
            if let path = try? WizardProjection.optionalPath(raw) {
                if client == .codex { options.codexHome = path } else { options.claudeHome = path }
            } else if client == .codex { options.invalidCodexOverride = true } else { options.invalidClaudeOverride = true }
        }
        let candidates = [home.path + "/.local/bin/claude", home.path + "/.claude/local/claude", "/opt/homebrew/bin/claude", "/usr/local/bin/claude"].filter(exists)
        if candidates.count == 1 { options.claudeExecutable = candidates[0] }
        if let raw = environment["GEMINI_CLI_HOME"], !raw.isEmpty {
            if let path = try? WizardProjection.optionalPath(raw) { options.geminiHome = path }
            else { options.invalidGeminiOverride = true }
        }
        for key in ["GEMINI_CLI_SYSTEM_SETTINGS_PATH", "GEMINI_CLI_SYSTEM_DEFAULTS_PATH"] {
            if let raw = environment[key], !raw.isEmpty {
                if let path = try? WizardProjection.optionalPath(raw) {
                    if key == "GEMINI_CLI_SYSTEM_SETTINGS_PATH" { options.geminiSystemSettings = path } else { options.geminiSystemDefaults = path }
                } else { options.invalidGeminiOverride = true }
            }
        }
        let gemini = [home.path + "/.local/bin/gemini", home.path + "/.npm-global/bin/gemini", "/opt/homebrew/bin/gemini", "/usr/local/bin/gemini"].filter(exists)
        if gemini.count == 1 { options.geminiExecutable = gemini[0] }
        // Multiple observed locations stay unconfirmed; never run a shell or
        // resolve a symlink to choose an active CLI behind the user's back.
        return options
    }

    func invalid(_ client: WizardClient) -> Bool {
        client == .codex && invalidCodexOverride || client == .claudeCode && invalidClaudeOverride || client == .geminiCLI && invalidGeminiOverride
    }

    func discovery(clients: [WizardClient]) throws -> [String: Any] {
        guard clients.count <= WizardClient.allCases.count, Set(clients).count == clients.count, !clients.contains(where: invalid) else { throw WizardBridgeFailure.invalidRequest }
        var result: [String: Any] = ["clients": clients.map(\.rawValue)]
        for (client, key, home, config, others) in [(WizardClient.codex, "codex", codexHome, codexConfig, codexOtherHomes), (.claudeCode, "claude_code", claudeHome, claudeConfig, claudeOtherHomes)] where clients.contains(client) {
            var profile: [String: Any] = [:]
            if let home { guard try WizardProjection.optionalPath(home) != nil else { throw WizardBridgeFailure.invalidRequest }; profile["override_home"] = home }
            if let config {
                guard try WizardProjection.optionalPath(config) != nil, URL(fileURLWithPath: config).lastPathComponent == (client == .codex ? "config.toml" : ".claude.json") else { throw WizardBridgeFailure.invalidRequest }
                profile["confirmed_config_file"] = config
            }
            guard others.count <= 8, Set(others).count == others.count else { throw WizardBridgeFailure.invalidRequest }
            for path in others { guard try WizardProjection.optionalPath(path) != nil else { throw WizardBridgeFailure.invalidRequest } }
            if !others.isEmpty { profile["observed_other_homes"] = others }
            if !profile.isEmpty { result[key] = profile }
        }
        if clients.contains(.claudeCode), let claudeExecutable {
            guard try WizardProjection.optionalPath(claudeExecutable) != nil, URL(fileURLWithPath: claudeExecutable).lastPathComponent == "claude" else { throw WizardBridgeFailure.invalidRequest }
            result["claude_code_executable"] = claudeExecutable
        }
        if clients.contains(.geminiCLI) {
            var profile: [String: Any] = [:]
            for (key, value) in [("override_home", geminiHome), ("confirmed_config_file", geminiConfig), ("system_settings_path", geminiSystemSettings), ("system_defaults_path", geminiSystemDefaults)] {
                if let value { guard try WizardProjection.optionalPath(value) != nil else { throw WizardBridgeFailure.invalidRequest }; profile[key] = value }
            }
            guard geminiOtherHomes.count <= 8, Set(geminiOtherHomes).count == geminiOtherHomes.count else { throw WizardBridgeFailure.invalidRequest }
            for home in geminiOtherHomes { guard try WizardProjection.optionalPath(home) != nil else { throw WizardBridgeFailure.invalidRequest } }
            if !geminiOtherHomes.isEmpty { profile["observed_other_homes"] = geminiOtherHomes }
            if !profile.isEmpty { result["gemini_cli"] = profile }
            if let geminiExecutable { guard try WizardProjection.optionalPath(geminiExecutable) != nil else { throw WizardBridgeFailure.invalidRequest }; result["gemini_executable"] = geminiExecutable }
        }
        if clients.contains(.antigravity) {
            if let antigravityConfig { guard try WizardProjection.optionalPath(antigravityConfig) != nil else { throw WizardBridgeFailure.invalidRequest }; result["antigravity"] = ["confirmed_config_file": antigravityConfig] }
            if let antigravityBundle { guard try WizardProjection.optionalPath(antigravityBundle) != nil else { throw WizardBridgeFailure.invalidRequest }; result["antigravity_bundle"] = antigravityBundle }
        }
        return result
    }
}
enum WizardBridgeFailure: Sendable { case unsafeApplication, invalidRequest, launch, protocolViolation, input, timeout, childFailed }
enum WizardBridgeEvent: Sendable {
    case frame(WizardFrame)
    case failed(WizardBridgeFailure)
    case cancellationNeedsReview
    case finished(Int32)
}

// This class's only shared state is the locked cumulative byte count. Data
// payloads leave it once, are capped before enqueuing, and stderr is discarded.
private final class WizardPipeBudget: @unchecked Sendable {
    private let lock = NSLock()
    private var bytes = 0
    private var failed = false
    private let maximum: Int
    init(maximum: Int) { self.maximum = maximum }
    func accept(_ count: Int) -> Bool {
        lock.lock(); defer { lock.unlock() }
        guard !failed, count >= 0, count <= maximum - bytes else { failed = true; return false }
        bytes += count
        return true
    }
}

private enum WizardPipeRead { case bytes(Data), retry, failed }
private func readWizardPipe(_ handle: FileHandle) -> WizardPipeRead {
    var bytes = [UInt8](repeating: 0, count: 4096)
    let count = bytes.withUnsafeMutableBytes { Darwin.read(handle.fileDescriptor, $0.baseAddress, $0.count) }
    if count >= 0 { return .bytes(Data(bytes.prefix(count))) }
    if errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR { return .retry }
    return .failed
}

// All view/state and owned stdin writes are main-actor serialized. Pipes use
// bounded readiness reads and nonblocking POSIX writes: a stuck child cannot
// block the UI thread or build an unbounded queue of raw response/stderr data.
@MainActor final class WizardProcessBridge {
    private let executable: WizardExecutable
    private let event: @MainActor (WizardBridgeEvent) -> Void
    private var child: Process?
    private var input: FileHandle?
    private var output: FileHandle?
    private var errors: FileHandle?
    private var pending = Data()
    private var closeAfterWrite = false
    private var framer = WizardFramer()
    private var action: WizardAction?
    private var requestedClients: [WizardClient] = []
    private var preview: WizardFrame?
    private var choiceSent = false
    private var chosenPreview: WizardFrame?
    private var sslChoiceSent = false
    private var sslApproved = false
    private var streamsProgress = false
    private var lastProgress: WizardProgressProjection?
    private var maintenanceRoot: WizardMaintenanceProjection?
    private var maintenanceChoices: [String] = []
    private var requestedResource: WizardResourceSelector?
    private var requestedErase = false
    private var approvedMaintenance = Set<String>()
    private var maintenanceIDs = Set<String>()
    private var terminalFrame = false
    private var stdoutEOF = false
    private var stderrEOF = false
    private var exitStatus: Int32?
    private var failed = false
    private var cancelled = false
    private var writeTask: Task<Void, Never>?
    private var deadlineTask: Task<Void, Never>?
    private var cancellationTask: Task<Void, Never>?
    private var runIdentity = UUID()

    init(executable: WizardExecutable, event: @escaping @MainActor (WizardBridgeEvent) -> Void) {
        self.executable = executable; self.event = event
    }

    var isRunning: Bool { child != nil }
    var awaitingApproval: Bool { preview != nil && !failed && !cancelled }

    func start(action: WizardAction, clients: [WizardClient], options: WizardDiscoveryOptions = .init(), streamProgress: Bool = false,
               resource: WizardResourceSelector? = nil, requestErase: Bool = false, probeManagedCommand: Bool = true, panel: WizardPanelRequest? = nil) throws {
        guard child == nil, clients.count <= WizardClient.allCases.count,
              Set(clients).count == clients.count, action != .pair || clients.isEmpty else { throw WizardBridgeFailure.invalidRequest }
        guard (panel != nil) == (action == .connect), action != .connect || clients.isEmpty else { throw WizardBridgeFailure.invalidRequest }
        guard resource == nil || action == .repair, !requestErase || action == .uninstall else { throw WizardBridgeFailure.invalidRequest }
        do { try executable.validate() } catch { throw WizardBridgeFailure.unsafeApplication }
        var request: [String: Any] = ["version": 1, "discovery": try options.discovery(clients: clients)]
        if streamProgress { guard action == .apply else { throw WizardBridgeFailure.invalidRequest }; request["stream_progress"] = true }
        if let resource { _ = try WizardResourceSelector.decode(resource.wire); request["resource_repair"] = resource.wire }
        if requestErase { request["recovery_policy"] = "request-erase" }
        if let panel { request["panel_request"] = panel.wire }
        if action == .status && probeManagedCommand { request["probe_managed_command"] = true }
        var data = try JSONSerialization.data(withJSONObject: request, options: [.sortedKeys])
        data.append(10)
        guard data.count <= WizardFramer.maxBytes else { throw WizardBridgeFailure.invalidRequest }
        reset(action: action)
        requestedClients = clients
        streamsProgress = streamProgress; lastProgress = nil
        maintenanceRoot = nil; maintenanceChoices = []; requestedResource = resource; requestedErase = requestErase
        approvedMaintenance = []; maintenanceIDs = []
        let run = runIdentity
        let process = Process()
        let stdin = Pipe(), stdout = Pipe(), stderr = Pipe()
        process.executableURL = executable.url
        process.arguments = ["setup", action.rawValue] // Fixed allowlist, never secrets/paths/plans.
        process.currentDirectoryURL = executable.home
        let environment: [String: String] = ["HOME": executable.home.path, "PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "LANG": "en_US.UTF-8"]
        // Profile overrides travel in the explicit bounded discovery snapshot,
        // not an ambient child environment which the engine might ignore.
        process.environment = environment // No inherited API keys, pairing overrides or DYLD injection.
        process.standardInput = stdin; process.standardOutput = stdout; process.standardError = stderr
        input = stdin.fileHandleForWriting; output = stdout.fileHandleForReading; errors = stderr.fileHandleForReading
        let descriptor = stdin.fileHandleForWriting.fileDescriptor
        let flags = fcntl(descriptor, F_GETFL)
        guard flags >= 0, fcntl(descriptor, F_SETFL, flags | O_NONBLOCK) == 0,
              fcntl(descriptor, F_SETNOSIGPIPE, 1) == 0 else { closePipes(); throw WizardBridgeFailure.input }
        for handle in [stdout.fileHandleForReading, stderr.fileHandleForReading] {
            let readFlags = fcntl(handle.fileDescriptor, F_GETFL)
            guard readFlags >= 0, fcntl(handle.fileDescriptor, F_SETFL, readFlags | O_NONBLOCK) == 0 else {
                closePipes(); throw WizardBridgeFailure.input
            }
        }
        let stdoutBudget = WizardPipeBudget(maximum: WizardFramer.maxBytes * 32)
        let stderrBudget = WizardPipeBudget(maximum: 16 * 1024)
        stdout.fileHandleForReading.readabilityHandler = { [weak self] handle in
            switch readWizardPipe(handle) {
            case .bytes(let bytes):
                let allowed = stdoutBudget.accept(bytes.count)
                if bytes.isEmpty || !allowed { handle.readabilityHandler = nil }
                Task { @MainActor [weak self] in self?.receive(bytes, allowed: allowed, run: run) }
            case .retry: return
            case .failed:
                handle.readabilityHandler = nil
                Task { @MainActor [weak self] in self?.receive(Data(), allowed: false, run: run) }
            }
        }
        stderr.fileHandleForReading.readabilityHandler = { [weak self] handle in
            switch readWizardPipe(handle) {
            case .bytes(let bytes):
                let allowed = stderrBudget.accept(bytes.count)
                // Stderr contents never enter a Task, event, diagnostic or log.
                let eof = bytes.isEmpty
                if eof || !allowed { handle.readabilityHandler = nil }
                Task { @MainActor [weak self] in self?.receiveStderr(eof: eof, allowed: allowed, run: run) }
            case .retry: return
            case .failed:
                handle.readabilityHandler = nil
                Task { @MainActor [weak self] in self?.receiveStderr(eof: true, allowed: false, run: run) }
            }
        }
        process.terminationHandler = { [weak self] process in
            let status = process.terminationStatus
            Task { @MainActor [weak self] in
                guard let self, self.runIdentity == run else { return }
                self.exitStatus = status
                self.finishIfDrained()
            }
        }
        child = process
        do {
            try process.run()
            try? stdin.fileHandleForReading.close()
            try? stdout.fileHandleForWriting.close()
            try? stderr.fileHandleForWriting.close()
            try executable.validate()
        } catch {
            fail(.launch, run: run)
            if !process.isRunning { child = nil; closePipes() }
            throw WizardBridgeFailure.launch
        }
        pending = data
        closeAfterWrite = !action.needsApproval
        scheduleWrite(run: run)
        deadlineTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: action.needsApproval ? 900_000_000_000 : 30_000_000_000)
            guard !Task.isCancelled else { return }
            self?.fail(.timeout, run: run)
        }
    }

    func approve(noConcurrentTrustEdits: Bool = false, recoveryLossAcknowledged: Bool = false) throws { try choose(approve: true, noConcurrentTrustEdits: noConcurrentTrustEdits, recoveryLossAcknowledged: recoveryLossAcknowledged) }
    func decline() throws { try choose(approve: false) }

    private func choose(approve: Bool, noConcurrentTrustEdits: Bool = false, recoveryLossAcknowledged: Bool = false) throws {
        guard let preview, !failed, !cancelled, pending.isEmpty, input != nil else { throw WizardBridgeFailure.invalidRequest }
        pending = try preview.approval(approve: approve, noConcurrentTrustEdits: noConcurrentTrustEdits, recoveryLossAcknowledged: recoveryLossAcknowledged)
        if preview.sslTrust != nil { sslChoiceSent = true; sslApproved = approve }
        chosenPreview = preview
        self.preview = nil
        choiceSent = true
        // Only an approved first-effects preview leaves the owner pipe open
        // for the later actual-certificate decision. All final choices use EOF.
        closeAfterWrite = !preview.firstInstall || preview.sslTrust != nil || !approve
        if let m = preview.maintenance {
            maintenanceChoices.append(m.kind!)
            if approve { approvedMaintenance.insert(m.kind!) }
            closeAfterWrite = !approve || m.operation != nil || m.isErase || !(m.kind == "effects" && (m.mayAskSSL || m.requestsErase) || m.kind == "ssl-removal" && requestedErase)
        }
        scheduleWrite(run: runIdentity)
    }

    func cancel() {
        guard let child, !cancelled else { return }
        cancelled = true; preview = nil
        writeTask?.cancel(); pending.removeAll(); closeInput()
        event(.cancellationNeedsReview) // Never declares rollback/no effects.
        if child.isRunning { child.interrupt() }
        boundedTerminate(run: runIdentity)
    }

    private func reset(action: WizardAction) {
        runIdentity = UUID(); self.action = action; framer = WizardFramer(); preview = nil
        terminalFrame = false; stdoutEOF = false; stderrEOF = false; exitStatus = nil
        failed = false; cancelled = false; pending.removeAll(); closeAfterWrite = false
        choiceSent = false
        chosenPreview = nil
        sslChoiceSent = false; sslApproved = false
    }

    private func scheduleWrite(run: UUID) {
        writeTask?.cancel()
        writeTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, self.runIdentity == run, !self.failed, !self.cancelled else { return }
                guard let handle = self.input else { self.fail(.input, run: run); return }
                if self.pending.isEmpty {
                    if self.closeAfterWrite { self.closeInput() }
                    return
                }
                let count = self.pending.withUnsafeBytes { bytes in Darwin.write(handle.fileDescriptor, bytes.baseAddress, bytes.count) }
                if count > 0 { self.pending.removeFirst(count); continue }
                if count < 0 && (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) {
                    try? await Task.sleep(nanoseconds: 20_000_000)
                    continue
                }
                self.fail(.input, run: run); return
            }
        }
    }

    private func receive(_ bytes: Data, allowed: Bool, run: UUID) {
        guard runIdentity == run, !stdoutEOF else { return }
        guard allowed else {
            stdoutEOF = true; output?.readabilityHandler = nil; try? output?.close(); output = nil
            fail(.protocolViolation, run: run); finishIfDrained(); return
        }
        if bytes.isEmpty {
            stdoutEOF = true; output?.readabilityHandler = nil
            if !failed && !cancelled {
                do { try framer.finish() } catch { fail(.protocolViolation, run: run) }
            }
            finishIfDrained(); return
        }
        guard !failed, !cancelled, let action else { return }
        do {
            for raw in try framer.append(bytes) {
                guard !terminalFrame else { throw WizardWireError.invalid }
                let frame = try WizardFrame.decode(raw, expected: action)
                if let discovery = frame.discovery {
                    guard Set(discovery.clients.map(\.client)) == Set(requestedClients) else { throw WizardWireError.invalid }
                }
                if let report = frame.report { guard report.checks.compactMap(\.client).allSatisfy({ requestedClients.contains($0) }) else { throw WizardWireError.invalid } }
                if frame.isProgress {
                    guard streamsProgress, choiceSent, preview == nil, let chosenPreview, frame.corresponds(to: chosenPreview),
                          let p = frame.firstProgress, p.step > 0,
                          (p.step <= 2 && !sslChoiceSent || p.step >= 3 && sslChoiceSent && sslApproved),
                          lastProgress == nil || p.step > lastProgress!.step && p.confirmed.isSuperset(of: lastProgress!.confirmed) else { throw WizardWireError.invalid }
                    lastProgress = p
                } else if frame.isPreview {
                    guard action.needsApproval, preview == nil, !closeAfterWrite else { throw WizardWireError.invalid }
                    if let m = frame.maintenance {
                        guard let id = frame.approvalIdentity, maintenanceIDs.insert(id).inserted else { throw WizardWireError.invalid }
                        if !choiceSent {
                            guard m.kind == "effects" || m.operation != nil,
                                  requestedResource?.operation == m.operation, requestedErase == m.requestsErase else { throw WizardWireError.invalid }
                            if let requestedResource {
                                guard requestedResource.client == nil || requestedResource.client == m.selectorClient,
                                      requestedResource.effectID == nil || requestedResource.effectID == m.selectorEffect,
                                      requestedResource.historicalGeneration == nil || requestedResource.historicalGeneration == m.selectorHistoricalGeneration else { throw WizardWireError.invalid }
                            }
                            maintenanceRoot = m
                        } else {
                            guard let root = maintenanceRoot, root.operation == nil, m.operation == nil,
                                  m.installationID == root.installationID, let created = m.created, let expiry = root.expiry, created < expiry,
                                  m.kind == "ssl-removal" && root.mayAskSSL && maintenanceChoices == ["effects"] ||
                                  m.kind == "erase" && root.requestsErase && (maintenanceChoices == ["effects"] && !root.mayAskSSL || maintenanceChoices == ["effects", "ssl-removal"]) else { throw WizardWireError.invalid }
                        }
                    } else if frame.sslTrust != nil {
                        guard choiceSent, !sslChoiceSent, let chosenPreview, frame.followsEffects(chosenPreview) else { throw WizardWireError.invalid }
                    } else {
                        guard !choiceSent else { throw WizardWireError.invalid }
                    }
                    preview = frame
                } else {
                    guard !action.needsApproval || preview == nil else { throw WizardWireError.invalid }
                    guard !action.needsApproval || choiceSent || frame.display == .reviewRequired else { throw WizardWireError.invalid }
                    if let chosenPreview { guard frame.corresponds(to: chosenPreview) else { throw WizardWireError.invalid } }
                    if let m = frame.maintenance {
                        if m.complete || m.stage == "resource-step-completed-reevaluate" { guard !approvedMaintenance.isEmpty, maintenanceRoot?.operation == m.operation else { throw WizardWireError.invalid } }
                        if !m.recoveryRetained { guard approvedMaintenance.contains("erase") || !choiceSent && m.stage == "recovery-erasure-recorded" else { throw WizardWireError.invalid } }
                        if m.completedSteps.contains("ssl-trust-removed") { guard approvedMaintenance.contains("ssl-removal") else { throw WizardWireError.invalid } }
                    }
                    if frame.firstInstall && frame.display == .waitingForExcel {
                        guard sslChoiceSent, sslApproved else { throw WizardWireError.invalid }
                    }
                    terminalFrame = true
                }
                event(.frame(frame))
            }
        } catch { fail(.protocolViolation, run: run) }
    }

    private func receiveStderr(eof: Bool, allowed: Bool, run: UUID) {
        guard runIdentity == run, !stderrEOF else { return }
        if !allowed {
            stderrEOF = true; errors?.readabilityHandler = nil; try? errors?.close(); errors = nil
            fail(.protocolViolation, run: run); finishIfDrained(); return
        }
        if eof { stderrEOF = true; errors?.readabilityHandler = nil; finishIfDrained() }
    }

    private func fail(_ failure: WizardBridgeFailure, run: UUID) {
        guard runIdentity == run, !failed else { return }
        failed = true; preview = nil; pending.removeAll(); closeInput(); writeTask?.cancel()
        event(.failed(failure)) // Fixed native enum; no raw child/OS errors.
        if let child, child.isRunning { child.interrupt(); boundedTerminate(run: run) }
        finishIfDrained()
    }

    private func boundedTerminate(run: UUID) {
        cancellationTask?.cancel()
        cancellationTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            guard !Task.isCancelled, let self, self.runIdentity == run else { return }
            if let child = self.child, child.isRunning { child.terminate() }
            // No new run/retry is allowed while this owned child is unresolved.
        }
    }

    private func finishIfDrained() {
        guard let status = exitStatus, stdoutEOF, stderrEOF else { return }
        if !failed && !cancelled && (!terminalFrame || status != 0) {
            failed = true; event(.failed(.childFailed))
        }
        deadlineTask?.cancel(); cancellationTask?.cancel(); writeTask?.cancel()
        closePipes(); child = nil; preview = nil
        event(.finished(status))
    }

    private func closeInput() { try? input?.close(); input = nil }
    private func closePipes() {
        closeInput(); output?.readabilityHandler = nil; errors?.readabilityHandler = nil
        try? output?.close(); try? errors?.close(); output = nil; errors = nil
    }
}

extension WizardBridgeFailure: Error {}
