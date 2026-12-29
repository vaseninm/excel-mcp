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
    struct Entry: Codable {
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
    func export() throws -> Data {
        struct Export: Encodable { let schema_version = 1; let events: [Entry] }
        let encoder = JSONEncoder(); encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        let data = try encoder.encode(Export(events: entries))
        guard data.count <= 65536 else { throw WizardWireError.oversized }
        return data
    }
}

enum WizardPage: Int, CaseIterable {
    case clients, changes, setup, activation, status
    var title: String { ["Клиенты", "Изменения", "Настройка", "Подключение", "Состояние"][rawValue] }
    static let userSteps = ["Приложения", "Настройка", "Подключение Excel", "Готово"]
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
    private var pendingExpiry: Date?
    private var pendingInventory: WizardDiscoveryProjection?
    private var action: WizardAction?
    private var terminal: WizardDisplayState?
    private var failed = false
    private var cancelled = false
    private var declinedPermission = false
    private var backgroundRead = false
    private var excelActivation = WizardExcelActivation()
    private var observedExcelProcesses: Set<String>?
    private(set) var excelActivationStep = WizardExcelActivation.Step.openAddin
    mutating func requireExcelRestart(processes: Set<String>) {
        excelActivation.requireRestart(processes: processes)
        observeExcelProcesses(processes)
    }
    mutating func observeExcelProcesses(_ processes: Set<String>) {
        if let previous = observedExcelProcesses, previous != processes, let report {
            self.report = WizardReportProjection(installationID: report.installationID, generation: report.generation, checks: report.checks.filter { $0.component != "workbook" })
        }
        observedExcelProcesses = processes
        excelActivationStep = excelActivation.observe(processes: processes)
        if !busy && !failed && !cancelled && report != nil && maintenance == nil && !needsReview && [.activation, .status].contains(page) { showConnectionResult() }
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
    var needsReview: Bool {
        inventory?.privateIssue != nil || report?.checks.contains { !$0.component.hasPrefix("client-") && ["repair-required", "failed"].contains($0.state) } == true
    }
    var manifestMissing: Bool {
        report?.checks.contains { $0.component == "manifest" && $0.state == "repair-required" && $0.code == "MANIFEST_MISSING" } == true
    }
    var serviceUpdateRequired: Bool {
        report?.checks.contains { $0.component == "addin-assets" && $0.state == "waiting-for-restart" && $0.code == "ASSETS_OUTDATED" } == true
    }
    var userStep: Int {
        switch page { case .clients: 0; case .changes, .setup: 1; case .activation: 2; case .status: excelConnected ? 3 : 1 }
    }

    mutating func begin(_ action: WizardAction, background: Bool = false) {
        self.action = action; terminal = nil; failed = false; cancelled = false
        backgroundRead = background
        declinedPermission = false; technicalDetail = ""
        busy = true; canApprove = false
        needsTrustAcknowledgement = false
        if !background { page = action.needsApproval ? .setup : .clients }
        currentPreview = nil; pendingInventory = nil
        pendingReport = nil; pendingExpiry = nil; progressSnapshot = nil
        if action == .status && !background { report = nil }
        maintenance = nil; pendingMaintenance = nil; needsRecoveryAcknowledgements = false
        if !background {
            title = action.needsApproval ? "Готовим настройку" : "Ищем приложения"
            detail = "Проверяем Excel и приложения, которые можно подключить."
        }
    }

    mutating func unavailable(_ error: WizardExecutableError) {
        busy = false; canApprove = false; failed = true
        switch error {
        case .moveApplication:
            title = "Переместите Excel MCP в Applications"
            detail = "Поместите Excel MCP.app в свою папку Applications или /Applications и откройте снова. Не запускайте настройку из Downloads или образа диска."
        case .unsafePackage:
            title = "Пакет приложения требует проверки"
            detail = "Не удалось проверить встроенный исполняемый файл или метаданные. Ни одна команда не запущена. Используйте целый пакет приложения; не ослабляйте защиту macOS."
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
                    title = m.approvalTitle
                    detail = m.summary
                    return
                }
                if let trust = frame.sslTrust {
                    page = .setup
                    title = "Нужно ваше разрешение"
                    detail = "Разрешите Excel подключаться к Excel MCP на этом Mac. macOS может показать системный запрос — пароль вводится только в нём.\nПока идёт этот шаг, не меняйте этот сертификат вручную в «Связке ключей»."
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
                pendingMaintenance = frame.maintenance
                if !backgroundRead {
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
            title = "Запрошена отмена — проверьте оставшиеся изменения"
            detail = "Собственный setup-процесс останавливается. Ранее выполненные эффекты могут остаться. Откат, остановка relay и автоматический повтор не заявлены; перед новым изменением проверьте состояние."
        case .finished(let code):
            busy = false; canApprove = false
            needsTrustAcknowledgement = false
            guard !failed, !cancelled else { return }
            guard code == 0, let terminal else { failure(.childFailed); return }
            if let pendingMaintenance {
                maintenance = pendingMaintenance; page = .status
                if action == .uninstall && pendingMaintenance.complete { knownInstallation = false; invitationExpiry = nil; invitationExpired = false; report = nil }
                title = pendingMaintenance.stage == "cancelled" ? "План обслуживания отклонён" : pendingMaintenance.complete ? "Обслуживание завершено" : pendingMaintenance.stage == "resource-step-completed-reevaluate" ? "Ресурсный шаг завершён — проверьте состояние" : "Обслуживание требует проверки"
                detail = "Не запускайте общий повтор неизвестного результата. Перед следующим действием получите свежую диагностику. Чужие и изменённые ресурсы не удаляются; состояние recovery показано отдельно."
                return
            }
            if let pendingReport { report = pendingReport; knownInstallation = pendingReport.generation > 0 }
            if let pendingExpiry { invitationExpiry = pendingExpiry; invitationExpired = false }
            switch terminal {
            case .reviewed:
                if action == .status {
                    guard let pendingInventory else { failure(.protocolViolation); return }
                    inventory = pendingInventory
                    if needsReview {
                        page = .status; title = "Не удалось завершить настройку"
                        detail = "Готовые настройки сохранены. Нужна проверка незавершённого шага. Сохраните диагностику, чтобы определить безопасное продолжение."
                        if manifestMissing {
                            title = "Надстройка Excel отсутствует"
                            detail = "Добавим Excel MCP в Excel, чтобы снова подключить вашу книгу. Сохранённые ключи и настройки приложений сохранятся."
                        }
                    } else if report?.generation ?? 0 > 0 {
                        showConnectionResult()
                    } else {
                        page = .clients; title = "Какие приложения подключить?"
                        detail = "Выберите приложения. Мы добавим в них Excel MCP, настроим локальное подключение и надстройку Excel. Перед началом сохраните работу и закройте выбранные приложения."
                    }
                } else {
                    page = .changes; title = "План проверен"
                    detail = "Проверка конфигурации не доказывает доверие Excel к HTTPS, открытие книги или подключение выбранного клиента."
                }
            case .configured:
                showConnectionResult()
            case .waitingForExcel:
                showConnectionResult()
            case .cancelled:
                page = .clients; title = "Предпросмотр отклонён"
                detail = "Go engine принял отказ от предпросмотра. Подтверждённое действие настройки не запускалось."
            case .reviewRequired: failure(.childFailed)
            }
            tick(now: Date())
        }
    }

    private mutating func showConnectionResult() {
        page = excelConnected ? .status : .activation
        if serviceUpdateRequired {
            title = "Обновим подключение Excel"
            detail = "Работает предыдущая версия службы. Обновите её, чтобы Excel получил новую панель и иконку."
            return
        }
        title = excelConnected ? "Готово" : "Подключите Excel"
        detail = excelConnected ? "Excel подключён. Приложения с отметкой «Настроено» готовы к работе после перезапуска; их подключение проверяется отдельно."
            : "1. Сохраните книги и при необходимости перезапустите Excel.\n2. В нужной книге откройте «Главная → Надстройки → Excel MCP».\n3. Перезапустите выбранные приложения и подтвердите их обычные запросы подключения.\nМастер сам заметит подключение Excel."
        if !excelConnected {
            switch excelActivationStep {
            case .closeExcel:
                title = "Перезапустите Excel"
                detail = "Сохраните открытые книги и полностью закройте Excel через Excel → Завершить Excel (⌘Q). После закрытия здесь появится кнопка открытия Excel."
            case .openExcel:
                title = "Откройте Excel"
                detail = "Нажмите «Открыть Excel». Затем в нужной книге выберите «Главная → Надстройки → Excel MCP»."
            case .openAddin:
                detail = "В нужной книге выберите «Главная → Надстройки → Excel MCP». Мастер сам подтвердит подключение. Для каждой книги панель открывается отдельно."
            }
        }
    }

    mutating func showClients() {
        guard !busy else { return }
        page = .clients; title = "Добавить клиентов"
        detail = "Выберите дополнительных клиентов. Существующие настройки и снятые флажки не удаляются; перед записью будет свежий предпросмотр Go."
    }

    mutating func tick(now: Date) {
        guard let invitationExpiry else { return }
        invitationExpired = now >= invitationExpiry
        if invitationExpired && page == .activation && !busy { title = "Приглашение истекло — повторите подключение Excel" }
    }
    var invitationText: String? {
        guard let invitationExpiry else { return nil }
        let formatter = ISO8601DateFormatter()
        return (invitationExpired ? "Приглашение истекло. Повторите подключение Excel явной командой." : "Приглашение действует до " + formatter.string(from: invitationExpiry) + " (UTC).") +
            " Сохраните документы перед перезапуском Excel. Откройте Главная → Надстройки (Home → Add-ins) в каждой нужной книге. Истечение приглашения не отзывает уже сохранённые Add-in credentials. Проверка состояния не продлевает приглашение."
    }

    mutating func approvalSent(approved: Bool = true) {
        declinedPermission = !approved && needsTrustAcknowledgement
        canApprove = false
        needsTrustAcknowledgement = false
        needsRecoveryAcknowledgements = false
        if approved { report = nil } // Never keep old verified checks across a new mutation.
        page = .setup
        title = approved ? "Настраиваем Excel MCP" : "Прерываем настройку"
        detail = approved ? "Дождитесь завершения. Готовые шаги сохраняются, чтобы при необходимости продолжить настройку."
                          : "Останавливаем дальнейшую настройку. Уже выполненные шаги сохраняются."
    }

    mutating func failure(_ error: WizardBridgeFailure) {
        failed = true; canApprove = false
        needsTrustAcknowledgement = false
        page = .status; pendingInventory = nil
        pendingReport = nil; pendingExpiry = nil
        needsRecoveryAcknowledgements = false
        maintenance = error == .childFailed ? pendingMaintenance : nil
        pendingMaintenance = nil
        report = nil // A failed refresh must not retain verified completion authority.
        if error != .childFailed { progressSnapshot = nil }
        title = declinedPermission && error == .childFailed ? "Настройка прервана" : "Не удалось завершить настройку"
        switch error {
        case .unsafeApplication:
            detail = "Пакет приложения изменился или не прошёл проверку файлов. Новый запрос настройки не разрешён. Откройте целый пакет из Applications."
        case .invalidRequest:
            detail = "Действие недоступно или предыдущий собственный setup-процесс ещё не завершён. Автоматического повтора нет."
        case .launch:
            detail = "Не удалось проверить или запустить встроенный setup-процесс. Проверьте пакет приложения перед повторной попыткой."
        case .protocolViolation:
            detail = "Ответ setup неполон, неподдерживаем или превышает лимит. Требуется свежая проверка состояния; успех и откат не заявлены."
        case .input:
            detail = "Вход собственного setup-процесса закрыт или недоступен. Перед повторной попыткой проверьте оставшиеся изменения."
        case .timeout:
            detail = "Время проверки истекло. Собственный setup-процесс останавливается; перед новым изменением проверьте состояние."
        case .childFailed:
            detail = declinedPermission ? "Вы запретили разрешение macOS. Дальнейшие шаги не выполнены; подготовленные настройки сохранены."
                : "Настройка остановилась. Готовые шаги сохранены. Проверьте состояние; если продолжить не удаётся, сохраните диагностику."
        }
    }
}
