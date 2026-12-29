import Foundation
import OSLog

// UI observation only: this never closes Excel or claims workbook readiness.
struct WizardExcelActivation {
    enum Step { case closeExcel, openExcel, openAddin }
    private var previous = Set<String>()
    mutating func requireRestart(processes: Set<String>) { previous = processes }
    mutating func observe(processes: Set<String>) -> Step {
        if !previous.intersection(processes).isEmpty { return .closeExcel }
        previous.removeAll()
        return processes.isEmpty ? .openExcel : .openAddin
    }
}

enum WizardDiagnosticCode: String, Codable { case locationRequired, started, progress, preview, result, permission, submitted, declined, cancelled, finished, failed, exported, exportFailed }

@MainActor final class WizardDiagnosticLog {
    struct Entry {
        let time: String
        let event: WizardDiagnosticCode
        let action: WizardAction?
        let step: Int?
        let exitCode: Int32?
        let failure: String?
    }
    private(set) var entries: [Entry] = []
    private let logger = Logger(subsystem: "local.excel-live-mcp", category: "setup")
    func record(_ event: WizardDiagnosticCode, action: WizardAction? = nil, step: Int? = nil, exitCode: Int32? = nil, failure: WizardBridgeFailure? = nil) {
        let stamp = ISO8601DateFormatter().string(from: Date())
        let errorCode = failure.map { String(describing: $0) } // Enum with no associated/raw error data.
        entries.append(Entry(time: stamp, event: event, action: action, step: step, exitCode: exitCode, failure: errorCode))
        if entries.count > 128 { entries.removeFirst(entries.count - 128) }
        logger.notice("event=\(event.rawValue, privacy: .public) action=\(action?.rawValue ?? "none", privacy: .public) step=\(step ?? -1, privacy: .public) exit=\(exitCode ?? 0, privacy: .public) code=\(errorCode ?? "none", privacy: .public)")
    }
    /// Plain text for whoever helps: states, enum codes and times. Names and
    /// contents of books, paths, addresses and credentials never get here.
    func export(report: WizardReportProjection? = nil, now: Date = Date()) throws -> Data {
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "—"
        var lines = ["Excel MCP, журнал для разбора проблемы", "Без названий и содержимого книг, путей, паролей и ключей", "",
                     "Создан: " + ISO8601DateFormatter().string(from: now), "Версия: " + version, "macOS: " + ProcessInfo.processInfo.operatingSystemVersionString, "", "Состояние:"]
        if let report {
            lines += report.checks.map { check in
                ([check.component] + [check.client?.rawValue].compactMap { $0 } + [check.state] + [check.code].compactMap { $0 }).joined(separator: " ")
            }
            lines.append("books connected=\(report.workbooks.filter(\.connected).count) total=\(report.workbooks.count)")
        } else { lines.append("нет данных последней проверки") }
        lines += ["", "События:"]
        lines += entries.map { entry in
            ([entry.time, entry.event.rawValue] + [entry.action.map { "action=" + $0.rawValue }, entry.step.map { "step=\($0)" }, entry.exitCode.map { "exit=\($0)" }, entry.failure.map { "code=" + $0 }].compactMap { $0 }).joined(separator: " ")
        }
        let data = Data((lines.joined(separator: "\n") + "\n").utf8)
        guard data.count <= 65536 else { throw WizardWireError.oversized }
        return data
    }
    static func fileName(_ date: Date = Date()) -> String {
        let format = DateFormatter(); format.locale = Locale(identifier: "en_US_POSIX"); format.dateFormat = "yyyy-MM-dd"
        return "Excel-MCP-" + format.string(from: date) + ".log"
    }
}

enum WizardPage: Int, CaseIterable {
    case clients, changes, setup, activation, status
    var title: String { ["Клиенты", "Изменения", "Настройка", "Подключение", "Состояние"][rawValue] }
    static let userSteps = ["Приложения", "Настройка", "Подключение Excel", "Готово"]
}

/// The single action behind «Починить подключение», chosen only from a fresh
/// diagnosis. Everything else needs a person, not a guess.
enum WizardConnectionRepair: Equatable, Sendable { case restartService, restoreAddin, restartRelay, reconnect }

/// One line of the everyday screen: what it is on the left, how it is on the right.
struct WizardHomeRow: Equatable, Sendable {
    enum Tone: Sendable { case ok, waiting, problem }
    enum Group: Sendable { case excel, books, helpers }
    let group: Group
    let title: String
    let text: String
    var note = ""
    var state = ""
    let tone: Tone
}

// Fixed native copy/enums and strictly shaped public SSL fingerprint/UTC dates
// reach labels. Raw stdout/stderr, exceptions, invitations and keys never do.
struct WizardPresentation {
    private(set) var title = "Excel MCP"
    private(set) var detail = "Выберите клиентов. Настроенная конфигурация и живое подключение проверяются отдельно."
    private(set) var technicalDetail = ""
    private(set) var busy = false
    private(set) var canApprove = false
    private(set) var needsTrustAcknowledgement = false
    private(set) var page = WizardPage.clients
    private(set) var inventory: WizardDiscoveryProjection?
    private(set) var currentPreview: WizardPlanProjection?
    private(set) var report: WizardReportProjection?
    private(set) var progressSnapshot: WizardProgressProjection?
    private(set) var invitationExpiry: Date?
    private(set) var invitationExpired = false
    private(set) var maintenance: WizardMaintenanceProjection?
    private(set) var needsRecoveryAcknowledgements = false
    private var pendingMaintenance: WizardMaintenanceProjection?
    private var knownInstallation = false
    var hasInstallation: Bool { knownInstallation || invitationExpiry != nil }
    private var pendingReport: WizardReportProjection?
    private var connectIssue: WizardConnectIssue?
    private var approvedAt: Date?
    private var pendingExpiry: Date?
    private var pendingInventory: WizardDiscoveryProjection?
    private var action: WizardAction?
    private var terminal: WizardDisplayState?
    private var failed = false
    private var lostStatusRead = false
    private var cancelled = false
    private var declinedPermission = false
    private var backgroundRead = false
    /// Setup steps belong to the first installation only; later launches are the everyday screen.
    private(set) var firstSetup = false
    private var excelActivation = WizardExcelActivation()
    private var observedExcelProcesses: Set<String>?
    private(set) var excelActivationStep = WizardExcelActivation.Step.openAddin
    private(set) var updatingAddin = false
    private var addinUpdated = false
    // Excel still runs the add-in that an earlier app version registered.
    var canUpdateAddin: Bool {
        guard !busy || backgroundRead, !failed, !cancelled, maintenance == nil, !needsReview, !serviceUpdateRequired, [.activation, .status].contains(page), let report else { return false }
        return report.checks.contains { $0.component == "manifest" && $0.code == "MANIFEST_OUTDATED" } &&
            report.checks.contains { $0.component == "relay" && $0.state == "verified" }
    }
    var addinUpdateFailed: Bool { updatingAddin && failed && !cancelled && !busy }
    mutating func requireExcelRestart(processes: Set<String>, addinUpdated: Bool = false) {
        self.addinUpdated = addinUpdated
        excelActivation.requireRestart(processes: processes)
        observeExcelProcesses(processes)
    }
    mutating func observeExcelProcesses(_ processes: Set<String>) {
        if let previous = observedExcelProcesses, previous != processes, let report {
            self.report = WizardReportProjection(installationID: report.installationID, generation: report.generation, checks: report.checks.filter { $0.component != "workbook" })
        }
        observedExcelProcesses = processes
        excelActivationStep = excelActivation.observe(processes: processes)
        if !busy && !failed && !cancelled && (report != nil || addinUpdated) && maintenance == nil && !needsReview && [.activation, .status].contains(page) { showConnectionResult() }
    }
    static let expiredInvitationTitle = "Приглашение истекло — почините подключение"
    static let firstTask = "Что в моей открытой книге?"
    static let accessNotice = "Помощник сможет читать и менять книгу, в которой вы откроете панель Excel MCP, включая скрытые листы. Прочитанное он передаёт своему ИИ-сервису."

    var checking: Bool { busy && action == .status && !backgroundRead }
    var showsSetupSteps: Bool { !checking && maintenance == nil && action != .uninstall && action != .repair && (firstSetup || !hasInstallation) }
    var isHome: Bool { !firstSetup && hasInstallation && (report != nil || outageSince != nil) && maintenance == nil && (!busy || backgroundRead) && !cancelled && (!failed || lostStatusRead) && [.activation, .status].contains(page) }
    /// An open panel that cannot connect: waiting for it to open would never end.
    private var panelCode: String? {
        guard excelActivationStep == .openAddin else { return nil }
        return report?.checks.first { $0.component == "workbook" && ["PANEL_REFUSED", "PANEL_RESTART"].contains($0.code ?? "") }?.code
    }
    /// An open panel waits for its code, even while other books are connected.
    var panelRequest: WizardPanelRequest? {
        guard !busy || backgroundRead, maintenance == nil, excelActivationStep != .openExcel, !needsReview, !serviceUpdateRequired else { return nil }
        return report?.panelRequest
    }
    /// The panel learns about its approval within a few seconds.
    /// Right after a start the service and the panels return within seconds, so
    /// the window looks often; later a rare look is enough.
    private var settlingUntil = Date().addingTimeInterval(60)
    var pollInterval: TimeInterval { panelJustApproved || reconnecting || !excelConnected && Date() < settlingUntil ? 2 : 10 }
    #if WIZARD_BRIDGE_FIXTURE
    mutating func fixtureSettled() { settlingUntil = .distantPast }
    #endif
    var panelJustApproved: Bool { approvedAt.map { Date().timeIntervalSince($0) < 20 } ?? false }
    var panelNeedsRestart: Bool { panelCode == "PANEL_RESTART" }
    /// Known breakage with a known safe action. `reconnect` also stays available
    /// by hand while no workbook is connected, because the pane may ask for it.
    var requiredRepair: WizardConnectionRepair? {
        guard !busy || backgroundRead else { return nil }
        if serviceUpdateRequired { return .restartService }
        if manifestMissing { return .restoreAddin }
        if page == .status && outageSince != nil && !reconnecting { return .restartRelay }
        if panelRequest != nil || panelJustApproved { return nil }
        if page == .activation && (invitationExpired || panelCode == "PANEL_REFUSED") { return .reconnect }
        return nil
    }
    private var clientChecks: [WizardCheckProjection] { report?.checks.filter { $0.component == "client-config" && $0.client != nil } ?? [] }
    var configuredClients: [WizardClient] { clientChecks.filter { ["configured", "verified"].contains($0.state) }.compactMap(\.client) }
    var brokenClients: [WizardClient] { clientChecks.filter { ["conflict", "failed", "repair-required"].contains($0.state) }.compactMap(\.client) }
    /// The process has not confirmed the stop yet; pressing again adds nothing.
    var stopping: Bool { busy && cancelled }
    /// Excel alone is not a finished setup: somebody has to be able to use it.
    var needsAssistant: Bool { !clientChecks.isEmpty && configuredClients.isEmpty }
    var assistantProblem: String? {
        if !brokenClients.isEmpty {
            return "Excel подключён, но в настройках " + brokenClients.map(\.title).joined(separator: ", ") + " запись Excel MCP изменена или повреждена. Мастер не перезаписывает чужие правки."
        }
        return needsAssistant ? "Excel подключён, но ни одно приложение ещё не может с ним работать. Добавьте хотя бы одно." : nil
    }
    /// Names are only for display; the workbook check alone decides readiness.
    var books: [WizardWorkbookProjection] {
        guard let list = report?.workbooks, list.contains(where: \.connected) || list.count > 1 else { return [] }
        return list
    }
    private var connectedBooks: [WizardWorkbookProjection] { books.filter(\.connected) }
    var firstBookName: String? { connectedBooks.first?.name }
    private func sameName(_ book: WizardWorkbookProjection) -> Bool { books.filter { $0.name == book.name }.count > 1 }
    /// With several books the message has to name one: nobody guesses it.
    var example: String {
        guard books.count > 1, let book = connectedBooks.first else { return Self.firstTask }
        return "Что в книге „" + book.name + "“" + (sameName(book) ? ", где открыт лист „" + book.sheet + "“" : "") + "?"
    }
    var exampleIntro: String {
        if books.count > 1 { return "Называйте книгу в сообщении, сам помощник её не угадает. Например:" }
        let names = configuredClients.map(\.title)
        return "Откройте " + (names.count > 1 ? "любого из подключённых: " + names.joined(separator: ", ") : names.first ?? "помощника") + ". Можно начать с такого сообщения:"
    }
    static func plural(_ count: Int) -> String {
        if count % 10 == 1 && count % 100 != 11 { return "книга" }
        return (2...4).contains(count % 10) && !(12...14).contains(count % 100) ? "книги" : "книг"
    }
    private var readyTitle: String {
        let all = books.count, on = connectedBooks.count
        return all < 2 || on == 0 ? "Excel готов к работе" : "На связи \(on) " + Self.plural(on) + (on < all ? " из \(all)" : "")
    }
    private var readyDetail: String {
        (configuredClients.count > 1 ? "Подключённые помощники могут работать с одной книгой или с разными."
            : books.count < 2 ? "Помощник может работать с открытой книгой." : "Помощник может работать с любой из них.")
            + "\nЧтобы подключить ещё одну книгу, откройте в ней панель Excel MCP."
    }
    var homeRows: [WizardHomeRow] {
        guard isHome else { return [] }
        func excel(_ text: String, _ tone: WizardHomeRow.Tone) -> WizardHomeRow { .init(group: .excel, title: "Excel", text: text, tone: tone) }
        let first = manifestMissing ? excel("Надстройка Excel MCP отсутствует", .problem)
            : serviceUpdateRequired ? excel("Новая панель ещё не загружена", .problem)
            : outageSince != nil ? excel(reconnecting ? "Служба Excel MCP перезапускается" : "Служба Excel MCP не отвечает", reconnecting ? .waiting : .problem)
            : needsReview ? excel("Установка требует проверки", .problem)
            : excelActivationStep == .closeExcel ? excel("Ждём закрытия Excel", .waiting)
            : excelActivationStep == .openExcel ? excel("Excel закрыт, можно открыть снова", .waiting)
            : excel("Надстройка установлена", .ok)
        let working = first.tone == .ok
        var rows = [first]
        if books.isEmpty || !excelConnected && books.count < 2 {
            rows.append(excelConnected ? .init(group: .books, title: "Книга", text: "Открытая книга", state: "на связи", tone: .ok)
                : .init(group: .books, title: "Книга", text: !working ? "Не подключена" : panelRequest != nil ? "Ждёт подтверждения кода" : panelJustApproved ? "Подключается" : panelCode == "PANEL_REFUSED" ? "Панель открыта, но приглашение истекло" : panelCode != nil ? "Ждём перезапуска Excel" : "Ждём открытия панели Excel MCP",
                        tone: working && panelRequest == nil && !panelJustApproved && panelCode == "PANEL_REFUSED" ? .problem : .waiting))
        } else {
            rows += books.enumerated().map { index, book in
                let on = working && book.connected
                return .init(group: .books, title: index > 0 ? "" : books.count > 1 ? "Книги" : "Книга", text: book.name, note: sameName(book) ? "лист «" + book.sheet + "»" : "",
                             state: on ? "на связи" : working ? "не на связи" : "не подключена", tone: on ? .ok : .waiting)
            }
        }
        guard !clientChecks.isEmpty else { return rows }
        let helpers = brokenClients.map { ($0, "проверьте настройки", WizardHomeRow.Tone.problem) } + configuredClients.map { ($0, working ? "подключён" : "настроен", .ok) }
        if helpers.isEmpty { return rows + [.init(group: .helpers, title: "Помощники", text: "Ни одного не добавлено", tone: .problem)] }
        return rows + helpers.enumerated().map { index, value in
            .init(group: .helpers, title: index > 0 ? "" : helpers.count > 1 ? "Помощники" : "Помощник", text: value.0.title, state: value.1, tone: value.2)
        }
    }
    /// The setup is over: from now on this window is the everyday screen.
    mutating func finishSetup() {
        guard excelConnected, !busy || backgroundRead else { return }
        firstSetup = false; showConnectionResult()
    }
    /// Something in the last check has a reason worth reading.
    var hasReason: Bool {
        guard !busy || backgroundRead else { return false }
        return maintenance.map { !$0.complete && $0.stage != "cancelled" } ?? (report?.checks.contains { ["failed", "conflict", "repair-required"].contains($0.state) } == true)
    }
    var removalFacts: [WizardFact] {
        guard canApprove, action == .uninstall, let maintenance, maintenance.kind == "effects" else { return [] }
        return maintenance.removal(from: configuredClients)
    }
    var cancelTitle: String {
        if stopping { return "Останавливаем…" }
        return switch action {
        case .apply: "Прервать настройку"
        case .uninstall: "Прервать удаление"
        case .repair, .pair: "Прервать починку"
        case .connect: "Прервать подключение"
        default: "Остановить проверку"
        }
    }
    var excelConnected: Bool {
        guard excelActivationStep == .openAddin else { return false }
        guard let report, report.generation > 0 else { return false }
        let checks = report.checks
        guard checks.contains(where: { $0.component == "addin-assets" && $0.state == "verified" && $0.evidence == "authenticated-relay" }) else { return false }
        guard ["private-state", "tls", "manifest"].allSatisfy({ component in
            checks.contains { $0.component == component && ["configured", "verified"].contains($0.state) && $0.evidence == "configuration" }
        }) else { return false }
        return [("workbook", "authenticated-workbook"), ("relay", "authenticated-relay"), ("trust", "system-ssl-trust")].allSatisfy { component, evidence in
            checks.contains { $0.component == component && $0.state == "verified" && $0.evidence == evidence }
        }
    }
    /// Setup stopped before the service existed, usually at the macOS trust
    /// question. There is nothing to restart yet: the person continues setup.
    var setupUnfinished: Bool {
        guard relayUnreachable, let report, (1...3).contains(report.generation) else { return false }
        return report.checks.contains { $0.component == "manifest" && $0.state == "not-configured" }
    }
    var setupInterrupted: Bool { failed && !busy && !cancelled && firstSetup && action == .apply }
    var needsReview: Bool {
        inventory?.privateIssue != nil || report?.checks.contains { !$0.component.hasPrefix("client-") && ["repair-required", "failed"].contains($0.state) } == true
    }
    // An unreachable relay is a lost connection, not a failed setup: every
    // update restarts it, and macOS may hold it back for about 30 seconds.
    // Any other failing check still needs review.
    private static let outageGrace: TimeInterval = 45
    private(set) var outageSince: Date?
    private var relayUnreachable: Bool {
        guard inventory?.privateIssue == nil, let report else { return false }
        let failing = report.checks.filter { !$0.component.hasPrefix("client-") && ["repair-required", "failed"].contains($0.state) }
        return failing.contains { $0.component == "relay" } && failing.allSatisfy {
            ["tls", "relay", "workbook", "addin-assets"].contains($0.component) && ["CHECK_FAILED", "CHECK_UNAVAILABLE"].contains($0.code ?? "")
        }
    }
    var reconnecting: Bool {
        guard page == .status, let outageSince else { return false }
        return Date().timeIntervalSince(outageSince) < Self.outageGrace
    }
    private mutating func showOutage() {
        outageSince = outageSince ?? Date()
        if reconnecting {
            title = "Возвращаем связь"
            detail = "Служба Excel MCP перезапускается. Обычно это занимает несколько секунд, изредка до минуты. Окно обновится само, ничего нажимать не нужно."
        } else {
            title = "Служба Excel MCP не отвечает"
            detail = "Настройки сохранены. Нажмите «Починить подключение», чтобы перезапустить службу."
        }
    }
    #if WIZARD_BRIDGE_FIXTURE
    mutating func fixtureAgeOutage() { outageSince = outageSince?.addingTimeInterval(-Self.outageGrace) }
    #endif
    // One unlucky read must not leave a problem on screen after it is gone. Only
    // read-only status is repeated, also when the read itself was lost; a failed
    // or cancelled action, or a changed application, stays as shown.
    var refreshesInBackground: Bool {
        switch page {
        case .activation: return true // A saved key can connect after the invitation expired.
        case .status:
            if lostStatusRead { return !busy }
            return excelConnected || needsReview && action == .status && !failed && !cancelled && maintenance == nil
        default: return false
        }
    }
    var manifestMissing: Bool {
        report?.checks.contains { $0.component == "manifest" && $0.state == "repair-required" && $0.code == "MANIFEST_MISSING" } == true
    }
    var serviceUpdateRequired: Bool {
        report?.checks.contains { $0.component == "addin-assets" && $0.state == "waiting-for-restart" && $0.code == "ASSETS_OUTDATED" } == true
    }
    var userStep: Int {
        switch page { case .clients: 0; case .changes, .setup: 1; case .activation: 2; case .status: excelConnected ? 3 : outageSince != nil ? 2 : 1 }
    }

    mutating func begin(_ action: WizardAction, background: Bool = false, updatingAddin: Bool = false) {
        self.updatingAddin = updatingAddin
        if action == .apply && !hasInstallation { firstSetup = true }
        self.action = action; terminal = nil; failed = false; cancelled = false; lostStatusRead = false
        backgroundRead = background
        declinedPermission = false; technicalDetail = ""
        busy = true; canApprove = false
        needsTrustAcknowledgement = false
        connectIssue = nil
        if !background { approvedAt = nil; page = action.needsApproval || action == .connect ? .setup : .clients }
        currentPreview = nil; pendingInventory = nil
        pendingReport = nil; pendingExpiry = nil; progressSnapshot = nil
        if action == .status && !background { report = nil }
        maintenance = nil; pendingMaintenance = nil; needsRecoveryAcknowledgements = false
        if !background {
            switch action {
            case .apply: title = "Готовим настройку"; detail = "Проверяем Excel и выбранные приложения."
            case .connect: title = "Подключаем книгу"; detail = "Передаём панели Excel ваше разрешение."
            case .pair, .repair: title = "Чиним подключение"; detail = "Проверяем, что нужно исправить. Книги не меняются."
            case .uninstall: title = "Готовим удаление"; detail = "Составляем список того, что установил Excel MCP. Пока ничего не удаляется."
            default: title = "Проверяем Excel MCP"; detail = "Ищем Excel, открытую книгу и приложения-помощники."
            }
        }
        if updatingAddin { showAddinUpdate() }
    }

    private mutating func showAddinUpdate() {
        title = "Обновляем надстройку Excel"
        detail = "В Excel установлена предыдущая версия надстройки. Заменяем её новой, книги при этом не меняются."
    }

    mutating func unavailable(_ error: WizardExecutableError) {
        busy = false; canApprove = false; failed = true
        switch error {
        case .moveApplication:
            title = "Переместите Excel MCP в Applications"
            detail = "Перетащите Excel MCP в папку «Программы» (Applications) и откройте оттуда. Из «Загрузок» или образа диска настройка не запускается."
        case .unsafePackage:
            title = "Приложение Excel MCP повреждено"
            detail = "Файлы приложения не прошли проверку, поэтому ничего не запущено. Скачайте Excel MCP заново и не ослабляйте защиту macOS."
        }
    }

    mutating func consume(_ event: WizardBridgeEvent) {
        switch event {
        case .frame(let frame):
            guard busy, frame.action == action, !failed, !cancelled else { return }
            if frame.isProgress {
                progressSnapshot = frame.firstProgress; page = .setup
                title = "Настраиваем Excel MCP"
                detail = "Готовим подключение, добавляем надстройку Excel и настраиваем выбранные приложения."
            } else if frame.isPreview {
                canApprove = true
                needsTrustAcknowledgement = frame.sslTrust != nil || frame.maintenance?.needsTrustAcknowledgement == true
                if let m = frame.maintenance {
                    maintenance = m; page = .changes; needsRecoveryAcknowledgements = m.isErase
                    title = m.question(for: frame.action)
                    detail = m.explanation(for: frame.action)
                    technicalDetail = m.summary
                    return
                }
                if let trust = frame.sslTrust {
                    page = .setup
                    title = "Нужно ваше разрешение"
                    detail = "После «Разрешить» macOS откроет своё окно. Введите в нём пароль, которым вы входите в этот Mac, или приложите палец к Touch ID. Excel MCP его не видит.\nТак Excel начнёт доверять Excel MCP. Сертификат создан только для этого Mac; пока идёт этот шаг, не меняйте его в «Связке ключей»."
                    technicalDetail = "Только SSL-доверие к сертификату этой установки для 127.0.0.1 в области текущего пользователя.\nSHA-256: " + trust.fingerprint +
                        "\nСрок (UTC): " + trust.notBefore + " — " + trust.notAfter + "\nСогласие действительно до " + trust.originalExpiry +
                        ".\nСертификат CA и его закрытый ключ чувствительны. macOS может запросить авторизацию в системном окне; приложение никогда не запрашивает ваш пароль. Не меняйте доверие этому сертификату параллельно во время авторизации: у macOS нет атомарного compare-and-set. Неопределённый результат требует проверки, не автоматического повтора. При отказе подготовленное локальное состояние останется; Excel не подключён."
                    return
                }
                if frame.action == .apply && frame.setupPreview == nil { failure(.protocolViolation); return }
                page = .changes
                currentPreview = frame.setupPreview
                title = "Что изменится"
                detail = frame.action == .pair
                    ? "Excel получит новое разрешение на подключение. Книги и сохранённые ключи не меняются. Сохраните книги: Excel может понадобиться перезапустить."
                    : frame.resumePrepared
                        ? "Продолжим с того места, где настройка остановилась. Сохраните работу и закройте выбранные приложения. Разрешение macOS спросим отдельно. Книги не меняются."
                    : frame.firstInstall
                        ? "Добавим надстройку в Excel, фоновую службу и Excel MCP в выбранные приложения. Сохраните работу и закройте их. Разрешение macOS спросим отдельно. Книги и другие настройки не меняются."
                        : "Добавим Excel MCP в выбранные приложения. Уже подключённые останутся. Сохраните работу и закройте выбранные приложения."
                technicalDetail = frame.action == .pair
                    ? "Обновить временное приглашение Excel и только собственный манифест этой установки. Существующие Add-in credentials, сертификаты и recovery-ключи не меняются. Сохраните документы перед перезагрузкой Excel."
                    : frame.resumePrepared
                        ? "Продолжить с проверенной локальной подготовки, сохранив адрес, сертификаты, owner/recovery-ключи. Закройте выбранные клиенты, сохранив работу. SSL-доверие требует отдельного согласия на точный сертификат. Неизвестные результаты сверяются, а не повторяются. Книги не открываются и не изменяются."
                    : frame.firstInstall
                        ? "Подготовить защищённое состояние и HTTPS-ключи, один relay с автозапуском, собственную надстройку Excel и выбранные клиенты. Другие настройки сохраняются. Закройте выбранные клиенты, сохранив работу. SSL-доверие будет отдельным решением. Книги не открываются и не изменяются."
                        : "Добавить выбранные клиенты к существующей установке. Другие настройки сохраняются; снятие флажка не удаляет клиент. Закройте выбранные клиенты, сохранив работу. Доверие сертификату и сопряжение Excel не меняются."
            } else {
                terminal = frame.display; canApprove = false
                needsTrustAcknowledgement = false
                pendingInventory = frame.action == .status ? frame.discovery : nil
                pendingReport = frame.report; pendingExpiry = frame.invitationExpiry
                progressSnapshot = frame.firstProgress ?? progressSnapshot
                pendingMaintenance = frame.maintenance; connectIssue = frame.connectIssue
                if !backgroundRead && action != .connect {
                    title = "Завершаем проверку"
                    detail = "Дождитесь результата текущего шага."
                }
            }
        case .failed(let error): failure(error)
        case .cancellationNeedsReview:
            cancelled = true; canApprove = false
            needsTrustAcknowledgement = false
            needsRecoveryAcknowledgements = false
            page = .status
            title = "Остановлено — проверьте оставшиеся изменения"
            detail = "Часть шагов могла уже выполниться, сами они не отменяются. Проверьте снова, чтобы увидеть, что получилось."
        case .finished(let code):
            busy = false; canApprove = false
            needsTrustAcknowledgement = false
            guard !failed, !cancelled else { return }
            guard code == 0, let terminal else { failure(.childFailed); return }
            if let pendingMaintenance {
                maintenance = pendingMaintenance; page = .status
                if action == .uninstall && pendingMaintenance.complete { knownInstallation = false; invitationExpiry = nil; invitationExpired = false; report = nil }
                showMaintenanceResult(pendingMaintenance)
                return
            }
            if let pendingReport { report = pendingReport; knownInstallation = pendingReport.generation > 0 }
            if let pendingExpiry, !updatingAddin { invitationExpiry = pendingExpiry; invitationExpired = false }
            switch terminal {
            case .reviewed:
                if action == .status {
                    guard let pendingInventory else { failure(.protocolViolation); return }
                    inventory = pendingInventory
                    if excelConnected { invitationExpiry = nil; invitationExpired = false } // The invitation did its job.
                    if setupUnfinished {
                        firstSetup = true; outageSince = nil
                        page = .clients; title = "Настройка не закончена"
                        detail = "Готовые шаги сохранены. Отметьте приложения и продолжите: macOS ещё раз спросит разрешение.\n" + Self.accessNotice
                    } else if needsReview {
                        page = .status; title = knownInstallation ? "Excel MCP требует внимания" : "Не удалось завершить настройку"
                        detail = "Автоматически это не починить: мастер не меняет то, в чём не уверен. Готовые настройки сохранены. Если нужна помощь, сохраните журнал: кнопка с жуком внизу окна."
                        if relayUnreachable { showOutage() } else { outageSince = nil }
                        if manifestMissing {
                            title = "Надстройка Excel отсутствует"
                            detail = "Добавим Excel MCP в Excel, чтобы снова подключить вашу книгу. Сохранённые ключи и настройки приложений сохранятся."
                        }
                    } else if report?.generation ?? 0 > 0 {
                        outageSince = nil
                        showConnectionResult()
                    } else {
                        page = .clients; title = "Какие приложения подключить?"
                        detail = "Выберите приложения. Мы добавим в них Excel MCP и поставим надстройку Excel. Перед началом сохраните работу и закройте выбранные приложения.\n" + Self.accessNotice
                    }
                } else {
                    page = .changes; title = "План проверен"
                    detail = "Проверка конфигурации не доказывает доверие Excel к HTTPS, открытие книги или подключение выбранного клиента."
                }
            case .configured:
                if action == .connect { // The new key works at once: no restart is due any more.
                    approvedAt = Date(); report = nil; addinUpdated = false; invitationExpiry = nil; invitationExpired = false
                    excelActivation = .init(); excelActivationStep = .openAddin
                }
                showConnectionResult()
            case .waitingForExcel:
                showConnectionResult()
            case .cancelled:
                page = .clients; title = "Настройка отменена"
                detail = "Действие не запускалось, ничего не изменено."
            case .reviewRequired: failure(.childFailed)
            }
            tick(now: Date())
        }
    }

    private var deadline: String {
        guard let invitationExpiry, !invitationExpired else { return "" }
        return "\nСделайте это до " + DateFormatter.localizedString(from: invitationExpiry, dateStyle: .none, timeStyle: .short) + ", потом понадобится новое приглашение."
    }

    private mutating func showConnectionResult() {
        page = excelConnected ? .status : .activation
        if serviceUpdateRequired {
            title = "Нужно обновить службу"
            detail = "Приложение новее работающей службы. Кнопка ниже перезапустит её; книги не изменятся."
            return
        }
        if excelConnected { approvedAt = nil }
        if panelRequest != nil {
            title = "Excel просит подключиться"
            detail = "Сверьте этот код с кодом в панели Excel и нажмите «Подключить». Если в панели другой код или кода нет, не подключайте."
            return
        }
        if excelConnected {
            title = assistantProblem != nil ? "Проверьте помощника" : firstSetup ? "Ваша книга на связи" : readyTitle
            detail = assistantProblem ?? (firstSetup ? "Настройка закончена, " + (configuredClients.count > 1 ? "помощники могут" : "помощник может") + " работать с этой книгой." : readyDetail)
            return
        }
        if panelJustApproved {
            title = "Подключаем книгу"
            detail = "Код подтверждён. Панель в Excel подключится сама за несколько секунд."
            return
        }
        switch excelActivationStep {
        case .closeExcel:
            title = "Закройте Excel"
            detail = "Сохраните открытые книги и завершите Excel: меню Excel → Завершить Excel (⌘Q). Он увидит новую надстройку, когда откроется снова." + deadline
            if addinUpdated {
                title = "Надстройка обновлена"
                detail = "Excel загрузит новую версию после перезапуска. Когда будет удобно, сохраните книги и завершите Excel (⌘Q). До этого открытые книги остаются на связи."
            }
        case .openExcel:
            title = "Откройте Excel"
            detail = "Откройте нужную книгу. На вкладке «Главная» нажмите «Excel MCP» или выберите «Главная → Надстройки → Excel MCP»." + deadline
        case .openAddin where panelCode == "PANEL_REFUSED":
            title = "Панели нужно новое приглашение"
            detail = "Прежнее истекло или уже использовано. Нажмите «Починить подключение», затем перезапустите Excel. Книги не изменятся."
        case .openAddin where panelNeedsRestart:
            title = "Перезапустите Excel"
            detail = "Новое приглашение готово, но Excel увидит его только после перезапуска. Сохраните книги, завершите Excel (⌘Q), откройте его снова и откройте панель." + deadline
        case .openAddin:
            title = "Откройте Excel MCP в книге"
            detail = "Нажмите «Excel MCP» на вкладке «Главная» или выберите «Главная → Надстройки → Excel MCP». Здесь всё обновится само. Для каждой книги панель открывается отдельно."
        }
    }

    mutating func showClients() {
        guard !busy else { return }
        page = .clients; title = "Добавить приложение"
        detail = "Отметьте приложения, которым нужен доступ к Excel. Уже подключённые останутся, даже если их не отмечать. Перед началом закройте выбранные приложения.\n" + Self.accessNotice
    }

    mutating func tick(now: Date) {
        guard let invitationExpiry else { return }
        invitationExpired = now >= invitationExpiry
        if invitationExpired && page == .activation && !busy && panelRequest == nil && !panelJustApproved {
            title = Self.expiredInvitationTitle
            detail = "Время первого подключения истекло. Нажмите «Починить подключение»: Excel получит новое приглашение, книги не изменятся."
        }
    }
    var invitationText: String? {
        guard let invitationExpiry else { return nil }
        let formatter = ISO8601DateFormatter()
        return (invitationExpired ? "Приглашение истекло. Нажмите «Починить подключение»." : "Приглашение действует до " + formatter.string(from: invitationExpiry) + " (UTC).") +
            " Истечение приглашения не отзывает уже сохранённые ключи Excel. Проверка состояния не продлевает приглашение."
    }

    mutating func approvalSent(approved: Bool = true) {
        declinedPermission = !approved && needsTrustAcknowledgement
        canApprove = false
        needsTrustAcknowledgement = false
        needsRecoveryAcknowledgements = false
        if approved { report = nil } // Never keep old verified checks across a new mutation.
        page = .setup
        switch (action, approved) {
        case (_, false): title = "Отменяем"; detail = "Дальнейшие шаги не выполняются. Уже выполненные сохраняются."
        case (.uninstall, _): title = "Удаляем Excel MCP"; detail = "Дождитесь завершения. Книги не меняются."
        case (.pair, _), (.repair, _): title = "Чиним подключение"; detail = "Дождитесь завершения. Книги не меняются."
        default: title = "Настраиваем Excel MCP"; detail = "Дождитесь завершения. Готовые шаги сохраняются, чтобы при необходимости продолжить настройку."
        }
        if approved && updatingAddin { showAddinUpdate() }
    }

    private var failureTitle: String {
        switch action {
        case .uninstall: "Не удалось завершить удаление"
        case .repair, .pair: "Не удалось починить подключение"
        case .status: "Не удалось проверить состояние"
        case .connect: "Не удалось подключить"
        default: "Не удалось завершить настройку"
        }
    }

    private mutating func showMaintenanceResult(_ result: WizardMaintenanceProjection) {
        technicalDetail = result.summary
        if result.stage == "cancelled" {
            title = "Отменено"; detail = "Ничего не изменено."
        } else if result.complete && action == .uninstall {
            title = "Excel MCP удалён"
            detail = "Книги не изменены. Приложение Excel MCP можно убрать из папки «Программы». " +
                (result.recoveryRetained ? "Служебные данные отмены остались на этом Mac." : "Служебные данные отмены стёрты.")
        } else if result.complete {
            title = "Записи сверены"; detail = "Проверьте состояние, чтобы увидеть, что ещё нужно."
        } else if result.stage == "resource-step-completed-reevaluate" {
            title = "Шаг починки выполнен"; detail = "Проверьте состояние, чтобы увидеть, что ещё нужно."
        } else if action == .uninstall {
            title = "Удалено не всё"
            detail = "Excel MCP не трогает то, что изменили вы или другая программа, и не повторяет шаг с неясным результатом. Что осталось: «Показать причину…» внизу окна."
        } else {
            title = "Автоматически починить не получилось"
            detail = "Готовые шаги сохранены. Если есть безопасный шаг, он показан ниже. Причина: «Показать причину…» внизу окна."
        }
    }

    /// The person changed the question itself; nothing was agreed to.
    mutating func replan() { canApprove = false; title = "Готовим удаление"; detail = "Составляем список заново. Пока ничего не удаляется." }

    mutating func relayRestarting() { title = "Перезапускаем службу"; detail = "Это занимает до 30 секунд. Книги не меняются."; settlingUntil = Date().addingTimeInterval(60) }

    mutating func failure(_ error: WizardBridgeFailure) {
        failed = true; canApprove = false
        lostStatusRead = action == .status && !cancelled && error != .unsafeApplication && error != .invalidRequest
        needsTrustAcknowledgement = false
        page = .status; pendingInventory = nil
        pendingReport = nil; pendingExpiry = nil
        needsRecoveryAcknowledgements = false
        maintenance = error == .childFailed ? pendingMaintenance : nil
        pendingMaintenance = nil
        report = nil // A failed refresh must not retain verified completion authority.
        if error != .childFailed { progressSnapshot = nil }
        title = declinedPermission && error == .childFailed ? "Настройка прервана" : failureTitle
        switch error {
        case .unsafeApplication:
            detail = "Файлы приложения изменились или не прошли проверку. Откройте целое приложение Excel MCP из папки «Программы»."
        case .invalidRequest:
            detail = "Сейчас это действие недоступно: предыдущее ещё не завершилось. Подождите немного и проверьте снова."
        case .launch:
            detail = "Не удалось запустить проверку. Закройте Excel MCP и откройте снова из папки «Программы»."
        case .protocolViolation:
            detail = "Получен непонятный ответ, поэтому результат не подтверждён. Проверьте состояние, прежде чем повторять."
        case .input:
            detail = "Связь с процессом настройки прервалась. Проверьте состояние, прежде чем повторять."
        case .timeout:
            detail = "Проверка заняла слишком много времени и остановлена. Проверьте снова."
        case .childFailed:
            detail = declinedPermission ? "Вы не дали разрешение, поэтому Excel MCP пока не подключён. Готовые шаги сохранены: настройку можно продолжить."
                : setupInterrupted || firstSetup && action == .apply ? "Готовые шаги сохранены. Если вы закрыли окно macOS или отказались, нажмите «Продолжить настройку». Если ошибка повторится, сохраните журнал: кнопка с жуком внизу окна."
                : "Действие остановилось. Готовые шаги сохранены. Проверьте снова. Если не поможет, сохраните журнал: кнопка с жуком внизу окна."
        }
        if action == .connect && error == .childFailed {
            detail = switch connectIssue {
            case .changed: "Код уже сменился или панель закрыта. Проверьте снова: если панель ещё ждёт, здесь появится новый код."
            case .limit: "Служба больше не принимает новые подключения: их было слишком много. Сохраните журнал: кнопка с жуком внизу окна. Уже подключённые книги продолжают работать."
            default: "Служба Excel MCP не подтвердила подключение. Проверьте снова и повторите."
            }
        }
        // The engine reports a partial outcome with a failing exit code: say what is left.
        if error == .childFailed, let maintenance, !maintenance.complete { showMaintenanceResult(maintenance) }
        // A background read changed nothing, so losing it says nothing about setup.
        if lostStatusRead && backgroundRead { showOutage() } else { outageSince = nil }
    }
}
