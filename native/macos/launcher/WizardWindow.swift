import AppKit
import UniformTypeIdentifiers

private final class WizardScrollDocument: NSView {
    override var isFlipped: Bool { true }
}

@MainActor final class WizardWindowController: NSWindowController, NSWindowDelegate {
    private var presentation = WizardPresentation()
    private var bridge: WizardProcessBridge?
    private let headline = wizardLabel("Excel MCP", size: 24, weight: .semibold)
    private let detail = wizardLabel(color: WizardPalette.muted)
    private let actionNote = wizardLabel(size: 12, color: WizardPalette.muted)
    private let progress = NSProgressIndicator()
    private let steps = WizardPage.userSteps.enumerated().map { WizardStepView($0.element, number: $0.offset + 1) }
    private let sidebar = WizardFill(.right)
    private let sheetView = WizardSheetView()
    private let statusBox = NSStackView()
    private let homeTable = WizardTableView()
    private let codeLabel = wizardLabel(size: 40, weight: .semibold)
    private let removalBox = NSStackView()
    private let prerequisites = wizardLabel(color: WizardPalette.muted)
    private let clientsTable = WizardTableView()
    private let clientButtons = WizardClient.allCases.map { NSButton(checkboxWithTitle: $0.title, target: nil, action: nil) }
    private let clientStates = WizardClient.allCases.map { _ in wizardLabel(size: 12, color: WizardPalette.muted, wraps: false) }
    private let clientDescriptions = WizardClient.allCases.map { _ in wizardLabel(size: 12, color: WizardPalette.muted) }
    private let clientFixButtons = WizardClient.allCases.map { _ in WizardButton("Указать, где настройки…", role: .quiet) }
    private let sayBox = NSStackView()
    private let sayTitle = wizardLabel("Напишите помощнику", weight: .semibold)
    private let sayIntro = wizardLabel(color: WizardPalette.muted)
    private let phrase = wizardLabel()
    private let copyButton = WizardButton("Скопировать", role: .tool)
    private let resourceChoices = NSStackView()
    private let applyButton = WizardButton("Начать настройку", role: .primary)
    private let statusButton = WizardButton("Проверить снова", role: .primary)
    private let openExcelButton = WizardButton("Открыть Excel", role: .primary)
    private let backButton = WizardButton("Назад", role: .quiet)
    private let approveButton = WizardButton("Настроить", role: .primary)
    private let declineButton = WizardButton("Назад", role: .quiet)
    private let cancelButton = WizardButton("Остановить проверку", role: .quiet)
    private let trustAcknowledgement = NSButton(checkboxWithTitle: "Я не буду менять этот сертификат в «Связке ключей» во время этого шага", target: nil, action: nil)
    private let eraseRequest = NSButton(checkboxWithTitle: "Стереть и служебные данные отмены. После этого прежние изменения нельзя будет отменить; подтверждение попросим ещё раз.", target: nil, action: nil)
    private let eraseAcknowledgements = ["Прежние изменения больше нельзя будет отменить", "История и результаты прошлых команд пропадут", "Скрытые копии данных внутри книг останутся; полное уничтожение файлов не гарантируется"].map { NSButton(checkboxWithTitle: $0, target: nil, action: nil) }
    // The bottom bar: everything that is not the next step.
    private let tools = WizardFlowView()
    private let said = wizardLabel(size: 12, color: WizardPalette.ok)
    private let addClientButton = WizardButton("Добавить приложение…", role: .tool)
    private let pairButton = WizardButton("Починить подключение", role: .tool)
    private let verifyButton = WizardButton("Проверить всё", role: .tool)
    private let placesButton = WizardButton("Расположения и профили…", role: .tool)
    private let infoButton = WizardButton("Показать причину…", role: .tool)
    private let repairButton = WizardButton("Проверить записи установки…", role: .tool)
    private let uninstallButton = WizardButton("Удалить Excel MCP…", role: .tool)
    private let bugButton = WizardButton("Сообщить о проблеме", role: .bug)
    private let bugPopover = NSPopover()
    private var sheet: NSWindow?
    private var executable: WizardExecutable?
    private var restartingRelay = false
    private var expiryTimer: Timer?
    private let diagnosticLog = WizardDiagnosticLog()
    private var startConsent: [WizardClient]?
    private var pairConsent = false
    private var addinUpdateTried = false // Once per launch, so a refusal cannot loop.
    private var missingManifestConsent: String?
    private var checkingRestoredManifest = false
    private var serviceRestartConsent: String?
    private var checkingServiceUpdate = false
#if WIZARD_BRIDGE_FIXTURE
    private var fixtureExcelProcessTokens: Set<String> = ["fixture-excel"]
#endif
    private var pollDate = Date.distantPast
    private var backgroundRead = false
    /// A click during our own ten-second check waits for it instead of getting lost.
    private var queuedAction: (@MainActor () -> Void)?
    private var copiedExample: String?
    private var expanded = Set<WizardHomeRow.Group>()
    private var shownRows: [WizardHomeRow]?
    private var connectedClients = Set<WizardClient>()
    /// What to say in the bottom bar once the running check is over.
    private enum Notice { case checked, added }
    private var notice: Notice?
    private var options = WizardDiscoveryOptions()
    private var inventoryValidated = false
    private var activeAction: WizardAction?
    private var closeWhenDrained = false
    private var clientScroll: NSScrollView?
    private var contentStack: NSStackView?

    init(executable: Result<WizardExecutable, WizardExecutableError>, startDiscovery: Bool = true, discoveryOptions: WizardDiscoveryOptions? = nil) {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 900, height: 720), styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        window.title = "Excel MCP — настройка"
        window.minSize = NSSize(width: 620, height: 500)
        window.titleVisibility = .hidden; window.titlebarAppearsTransparent = true
        window.isReleasedWhenClosed = false
        window.backgroundColor = WizardPalette.background
        super.init(window: window)
        window.delegate = self
        buildContent(window)
        switch executable {
        case .success(let executable):
            self.executable = executable
            options = discoveryOptions ?? WizardDiscoveryOptions.observed(home: executable.home, environment: ProcessInfo.processInfo.environment,
                                                                          exists: { FileManager.default.fileExists(atPath: $0) })
            bridge = WizardProcessBridge(executable: executable) { [weak self] event in
                guard let self else { return }
                self.record(event)
                if case .frame(let frame) = event, frame.isPreview { self.trustAcknowledgement.state = .off; self.eraseAcknowledgements.forEach { $0.state = .off } }
                self.presentation.consume(event)
                if case .frame(let frame) = event, frame.isPreview, let installation = self.serviceRestartConsent {
                    self.serviceRestartConsent = nil
                    guard frame.action == .repair, let plan = frame.maintenance,
                          plan.operation == "restart-service", plan.kind == "service-restart",
                          plan.installationID == installation, plan.recoveryRetained,
                          !plan.needsTrustAcknowledgement, !plan.isErase else {
                        self.bridge?.cancel(); self.presentation.failure(.protocolViolation); self.render(); return
                    }
                    do {
                        try self.bridge?.approve(); self.checkingServiceUpdate = true
                        self.diagnosticLog.record(.submitted, action: .repair); self.presentation.approvalSent()
                    } catch { self.presentation.failure(.invalidRequest) }
                }
                if case .frame(let frame) = event, frame.isPreview, let installation = self.missingManifestConsent {
                    self.missingManifestConsent = nil
                    guard frame.action == .repair, let plan = frame.maintenance,
                          plan.operation == "missing-manifest", plan.kind == "effects",
                          plan.installationID == installation, plan.recoveryRetained,
                          !plan.needsTrustAcknowledgement, !plan.isErase else {
                        self.bridge?.cancel(); self.presentation.failure(.protocolViolation); self.render(); return
                    }
                    do {
                        try self.bridge?.approve(); self.checkingRestoredManifest = true
                        self.diagnosticLog.record(.submitted, action: .repair); self.presentation.approvalSent()
                    } catch { self.presentation.failure(.invalidRequest) }
                }
                if case .frame(let frame) = event, frame.isPreview, frame.maintenance == nil, frame.sslTrust == nil {
                    if let consent = self.startConsent, frame.action == .apply {
                        self.startConsent = nil
                        guard let plan = frame.setupPreview, Set(plan.clients) == Set(consent), plan.clients.count == consent.count else {
                            self.bridge?.cancel(); self.presentation.failure(.protocolViolation); self.render(); return
                        }
                        do { try self.bridge?.approve(); self.diagnosticLog.record(.submitted, action: .apply); self.presentation.approvalSent() }
                        catch { self.presentation.failure(.invalidRequest) }
                    } else if self.pairConsent && frame.action == .pair {
                        self.pairConsent = false
                        do { try self.bridge?.approve(); self.diagnosticLog.record(.submitted, action: .pair); self.presentation.approvalSent() }
                        catch { self.presentation.failure(.invalidRequest) }
                    }
                }
                if case .failed = event { self.inventoryValidated = false; self.missingManifestConsent = nil; self.checkingRestoredManifest = false; self.serviceRestartConsent = nil; self.checkingServiceUpdate = false }
                if case .finished(let code) = event, self.activeAction == .status {
                    self.inventoryValidated = code == 0 && self.presentation.inventory != nil
                }
                self.render()
                if case .finished = event, self.closeWhenDrained { self.window?.close() }
                if case .finished = event, let next = self.queuedAction {
                    self.queuedAction = nil
                    if !self.closeWhenDrained { self.render(); next() }
                    return
                }
                if case .finished = event { self.startConsent = nil; self.pairConsent = false }
                if case .finished = event, self.backgroundRead && self.presentation.excelConnected { self.diagnosticLog.record(.finished, action: .status) }
                if case .finished(let code) = event {
                    let serviceUpdated = code == 0 && self.checkingServiceUpdate && self.activeAction == .repair && self.presentation.maintenance?.stage == "resource-step-completed-reevaluate" && self.presentation.maintenance?.completedSteps == ["restart-service"]
                    self.serviceRestartConsent = nil; self.checkingServiceUpdate = false
                    // Another assistant needs its own restart, not a restart of Excel. Only a
                    // (continued) first setup reports progress, and that one changes Excel.
                    let assistantAdded = code == 0 && self.activeAction == .apply && !self.presentation.firstSetup && self.presentation.progressSnapshot == nil && self.presentation.page == .activation
                    if serviceUpdated || code == 0 && !assistantAdded && (self.activeAction == .apply || self.activeAction == .pair) && self.presentation.page == .activation {
                        self.presentation.requireExcelRestart(processes: self.excelProcesses(), addinUpdated: self.activeAction == .pair && self.presentation.updatingAddin)
                    }
                    let recheck = code == 0 && self.checkingRestoredManifest && self.activeAction == .repair && self.presentation.maintenance?.stage == "resource-step-completed-reevaluate" && self.presentation.maintenance?.completedSteps == ["missing-manifest"]
                    if recheck { self.presentation.requireExcelRestart(processes: self.excelProcesses()) }
                    self.missingManifestConsent = nil; self.checkingRestoredManifest = false
                    self.render()
                    if self.activeAction == .status && !self.backgroundRead { self.sayResult(code == 0) }
                    if code == 0 && self.activeAction == .connect && !self.closeWhenDrained { self.pollDate = Date(); self.start(.status, background: true) }
                    else if (recheck || serviceUpdated || assistantAdded) && !self.closeWhenDrained { self.start(.status, notice: assistantAdded ? .added : nil) }
                    else if self.presentation.addinUpdateFailed && !self.closeWhenDrained { self.start(.status) } // The old add-in still works.
                    else if code == 0 && self.activeAction == .status && self.presentation.canUpdateAddin && !self.addinUpdateTried && !self.closeWhenDrained { self.updateAddin() }
                }
            }
        case .failure(let error):
            presentation.unavailable(error)
            switch error {
            case .moveApplication: diagnosticLog.record(.locationRequired)
            case .unsafePackage: diagnosticLog.record(.failed, failure: .unsafeApplication)
            }
        }
        render()
        window.center()
        if startDiscovery && bridge != nil { checkStatus() } // Read-only, never apply.
        expiryTimer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }; let previous = self.presentation.invitationExpired
                self.presentation.tick(now: Date())
                if previous != self.presentation.invitationExpired { self.render() }
                if self.presentation.refreshesInBackground,
                   self.bridge?.isRunning == false, Date().timeIntervalSince(self.pollDate) >= self.presentation.pollInterval {
                    self.pollDate = Date(); self.start(.status, background: true)
                }
            }
        }
    }

    required init?(coder: NSCoder) { nil }

    private func buildContent(_ window: NSWindow) {
        guard let root = window.contentView else { return }
        progress.style = .spinning; progress.controlSize = .small; progress.isDisplayedWhenStopped = false
        progress.setAccessibilityLabel("Идёт работа")
        let heading = NSStackView(views: [headline, progress]); heading.orientation = .horizontal; heading.alignment = .centerY; heading.spacing = 10
        for (index, button) in clientButtons.enumerated() {
            button.target = self; button.action = #selector(clientSelectionChanged)
            clientFixButtons[index].target = self; clientFixButtons[index].action = #selector(fixClient(_:)); clientFixButtons[index].tag = index
            clientsTable.add(clientRow(index))
        }
        for stack in [statusBox, removalBox, resourceChoices, sayBox] { stack.orientation = .vertical; stack.alignment = .leading; stack.spacing = 8 }
        sheetView.setContentHuggingPriority(.required, for: .vertical)
        let phraseRow = WizardFill(.box)
        for view in [phrase, copyButton] as [NSView] { view.translatesAutoresizingMaskIntoConstraints = false; phraseRow.addSubview(view) }
        phrase.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        NSLayoutConstraint.activate([phrase.leadingAnchor.constraint(equalTo: phraseRow.leadingAnchor, constant: 12), phrase.topAnchor.constraint(equalTo: phraseRow.topAnchor, constant: 11), phrase.bottomAnchor.constraint(equalTo: phraseRow.bottomAnchor, constant: -11),
            copyButton.leadingAnchor.constraint(greaterThanOrEqualTo: phrase.trailingAnchor, constant: 12), copyButton.trailingAnchor.constraint(equalTo: phraseRow.trailingAnchor, constant: -4), copyButton.centerYAnchor.constraint(equalTo: phraseRow.centerYAnchor)])
        for view in [sayTitle, sayIntro, phraseRow] { sayBox.addArrangedSubview(view) }
        sayBox.setCustomSpacing(4, after: sayTitle)
        phraseRow.widthAnchor.constraint(equalTo: sayBox.widthAnchor).isActive = true
        for (button, action) in [(statusButton, #selector(primaryStatusAction)), (applyButton, #selector(applyClients)), (openExcelButton, #selector(openExcel)), (backButton, #selector(checkStatus)), (approveButton, #selector(approve)),
                                 (declineButton, #selector(decline)), (cancelButton, #selector(cancel)), (copyButton, #selector(copyExample)), (addClientButton, #selector(addClients)), (pairButton, #selector(repairConnection)),
                                 (verifyButton, #selector(detailedStatus)), (placesButton, #selector(showPlaces)), (infoButton, #selector(showInfo)), (repairButton, #selector(repairInstallation)), (uninstallButton, #selector(uninstallInstallation)), (bugButton, #selector(toggleBug))] {
            button.target = self; button.action = action
        }
        cancelButton.keyEquivalent = "\u{1b}"
        let checkboxes = [trustAcknowledgement] + eraseAcknowledgements + [eraseRequest]
        for button in checkboxes { button.target = self; button.action = #selector(trustAcknowledgementChanged); button.cell?.wraps = true; button.cell?.isScrollable = false }
        eraseRequest.action = #selector(eraseRequestChanged)
        trustAcknowledgement.setAccessibilityLabel("Не буду параллельно менять доверие этому сертификату во время системной авторизации")
        eraseRequest.setAccessibilityHelp("По умолчанию данные для отмены сохраняются. Флажок только добавляет отдельный вопрос; без ответа на него ничего не стирается.")
        let next = NSStackView(views: [applyButton, statusButton, openExcelButton, backButton]), choices = NSStackView(views: [approveButton, declineButton, cancelButton])
        for row in [next, choices] { row.orientation = .horizontal; row.spacing = 8 }

        let content = NSStackView()
        content.setViews([heading, detail, codeLabel, sheetView, statusBox, homeTable, said, removalBox, prerequisites, clientsTable, sayBox, eraseRequest, trustAcknowledgement] + eraseAcknowledgements + [next, choices, actionNote, resourceChoices], in: .top)
        content.orientation = .vertical; content.alignment = .leading; content.spacing = 20
        content.setCustomSpacing(12, after: heading); content.setCustomSpacing(10, after: sheetView); content.setCustomSpacing(10, after: homeTable)
        for button in checkboxes.dropLast() { content.setCustomSpacing(12, after: button) }
        content.setHuggingPriority(.defaultHigh, for: .vertical); content.translatesAutoresizingMaskIntoConstraints = false
        let document = WizardScrollDocument(); document.translatesAutoresizingMaskIntoConstraints = false; document.addSubview(content)
        let scroll = NSScrollView(); scroll.hasVerticalScroller = true; scroll.drawsBackground = false; scroll.documentView = document
        clientScroll = scroll; contentStack = content
        let stepList = NSStackView(views: steps); stepList.orientation = .vertical; stepList.alignment = .leading; stepList.spacing = 2
        stepList.translatesAutoresizingMaskIntoConstraints = false; sidebar.addSubview(stepList)
        let middle = NSStackView(views: [sidebar, scroll]); middle.orientation = .horizontal; middle.alignment = .top; middle.spacing = 0
        let chrome = WizardFill(.bottom), brand = wizardLabel("Excel MCP", weight: .semibold, wraps: false), footer = WizardFill(.top)
        chrome.addSubview(brand); brand.translatesAutoresizingMaskIntoConstraints = false
        tools.setButtons([addClientButton, pairButton, verifyButton, placesButton, infoButton, repairButton, uninstallButton])
        for view in [tools, bugButton] as [NSView] { view.translatesAutoresizingMaskIntoConstraints = false; footer.addSubview(view) }
        for view in [chrome, middle, footer, scroll, sidebar] as [NSView] { view.translatesAutoresizingMaskIntoConstraints = false }
        for view in [middle, chrome, footer] as [NSView] { root.addSubview(view) }
        let footerFit = footer.heightAnchor.constraint(equalTo: tools.heightAnchor, constant: 16); footerFit.priority = .defaultHigh
        let naturalHeight = document.heightAnchor.constraint(equalTo: content.heightAnchor, constant: 56); naturalHeight.priority = .fittingSizeCompression
        let preferredWidth = content.widthAnchor.constraint(equalTo: document.widthAnchor, constant: -64); preferredWidth.priority = .defaultHigh
        NSLayoutConstraint.activate([
            chrome.leadingAnchor.constraint(equalTo: root.leadingAnchor), chrome.trailingAnchor.constraint(equalTo: root.trailingAnchor), chrome.topAnchor.constraint(equalTo: root.topAnchor), chrome.heightAnchor.constraint(equalToConstant: 44),
            brand.centerXAnchor.constraint(equalTo: chrome.centerXAnchor), brand.centerYAnchor.constraint(equalTo: chrome.centerYAnchor),
            middle.leadingAnchor.constraint(equalTo: root.leadingAnchor), middle.trailingAnchor.constraint(equalTo: root.trailingAnchor), middle.topAnchor.constraint(equalTo: chrome.bottomAnchor), middle.bottomAnchor.constraint(equalTo: footer.topAnchor),
            footer.leadingAnchor.constraint(equalTo: root.leadingAnchor), footer.trailingAnchor.constraint(equalTo: root.trailingAnchor), footer.bottomAnchor.constraint(equalTo: root.bottomAnchor), footer.heightAnchor.constraint(greaterThanOrEqualToConstant: 56), footerFit,
            tools.leadingAnchor.constraint(equalTo: footer.leadingAnchor, constant: 23), tools.trailingAnchor.constraint(equalTo: bugButton.leadingAnchor, constant: -10), tools.centerYAnchor.constraint(equalTo: footer.centerYAnchor), tools.topAnchor.constraint(greaterThanOrEqualTo: footer.topAnchor, constant: 8),
            bugButton.trailingAnchor.constraint(equalTo: footer.trailingAnchor, constant: -14), bugButton.centerYAnchor.constraint(equalTo: footer.centerYAnchor),
            sidebar.widthAnchor.constraint(equalToConstant: 156), sidebar.heightAnchor.constraint(equalTo: middle.heightAnchor), scroll.heightAnchor.constraint(equalTo: middle.heightAnchor),
            stepList.leadingAnchor.constraint(equalTo: sidebar.leadingAnchor, constant: 14), stepList.trailingAnchor.constraint(equalTo: sidebar.trailingAnchor, constant: -12), stepList.topAnchor.constraint(equalTo: sidebar.topAnchor, constant: 24),
            document.topAnchor.constraint(equalTo: scroll.contentView.topAnchor), document.leadingAnchor.constraint(equalTo: scroll.contentView.leadingAnchor), document.widthAnchor.constraint(equalTo: scroll.contentView.widthAnchor), document.heightAnchor.constraint(greaterThanOrEqualTo: scroll.contentView.heightAnchor), naturalHeight,
            content.topAnchor.constraint(equalTo: document.topAnchor, constant: 32), content.leadingAnchor.constraint(equalTo: document.leadingAnchor, constant: 32), content.trailingAnchor.constraint(lessThanOrEqualTo: document.trailingAnchor, constant: -32), content.bottomAnchor.constraint(lessThanOrEqualTo: document.bottomAnchor, constant: -24),
            content.widthAnchor.constraint(lessThanOrEqualToConstant: 836), preferredWidth, heading.widthAnchor.constraint(lessThanOrEqualTo: content.widthAnchor)
        ] + steps.map { $0.widthAnchor.constraint(equalTo: stepList.widthAnchor) }
          + ([detail, sheetView, statusBox, homeTable, said, removalBox, prerequisites, clientsTable, sayBox, actionNote, resourceChoices] + checkboxes).map { $0.widthAnchor.constraint(equalTo: content.widthAnchor) })
        for button in checkboxes { button.heightAnchor.constraint(greaterThanOrEqualToConstant: 36).isActive = true }
        bugPopover.behavior = .transient; bugPopover.contentViewController = NSViewController(); bugPopover.contentViewController?.view = bugContent()
        window.initialFirstResponder = clientButtons.first
    }

    /// Name on the left, state on the right, the reason and its fix below.
    private func clientRow(_ index: Int) -> NSView {
        let button = clientButtons[index], state = clientStates[index], reason = clientDescriptions[index], fix = clientFixButtons[index]
        let gap = NSView(); gap.setContentHuggingPriority(.init(1), for: .horizontal)
        let line = NSStackView(views: [button, gap, state]); line.orientation = .horizontal; line.alignment = .centerY; line.spacing = 10
        let row = NSStackView(views: [line, reason, fix]); row.orientation = .vertical; row.alignment = .leading; row.spacing = 6
        row.edgeInsets = NSEdgeInsets(top: 10, left: 12, bottom: 10, right: 12)
        line.widthAnchor.constraint(equalTo: row.widthAnchor, constant: -24).isActive = true
        reason.widthAnchor.constraint(equalTo: row.widthAnchor, constant: -24).isActive = true
        return row
    }

    private func bugContent() -> NSView {
        let save = WizardButton("Сохранить файл .log…", role: .quiet); save.target = self; save.action = #selector(saveLog)
        let views = [wizardLabel("Что-то не так?", weight: .semibold),
                     wizardLabel("Сохраните журнал и приложите его к сообщению о проблеме. В нём шаги и ошибки, без названий и содержимого книг, паролей и ключей.", size: 12, color: WizardPalette.muted),
                     save, wizardLabel("Тестовая сборка Excel MCP", size: 11, color: WizardPalette.muted)]
        let stack = NSStackView(views: views); stack.orientation = .vertical; stack.alignment = .leading; stack.spacing = 10
        stack.edgeInsets = NSEdgeInsets(top: 16, left: 16, bottom: 14, right: 16)
        stack.widthAnchor.constraint(equalToConstant: 290).isActive = true
        for view in views { view.widthAnchor.constraint(equalToConstant: 258).isActive = true }
        return stack
    }
    @objc private func toggleBug() {
        if bugPopover.isShown { bugPopover.performClose(nil) } else { bugPopover.show(relativeTo: bugButton.bounds, of: bugButton, preferredEdge: .minY) }
    }

    // MARK: Sheets for what is read rarely

    private func makeSheet(_ title: String, lead: String, body: [NSView]) -> NSWindow {
        let close = WizardButton("Закрыть", role: .quiet); close.target = self; close.action = #selector(closeSheet); close.keyEquivalent = "\u{1b}"
        let views = [wizardLabel(title, size: 18, weight: .semibold)] + (lead.isEmpty ? [] : [wizardLabel(lead, color: WizardPalette.muted)]) + body + [close]
        let stack = NSStackView(views: views); stack.orientation = .vertical; stack.alignment = .leading; stack.spacing = 14
        stack.edgeInsets = NSEdgeInsets(top: 24, left: 24, bottom: 20, right: 24)
        for view in views where view !== close { view.widthAnchor.constraint(equalToConstant: 452).isActive = true }
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 500, height: 300), styleMask: [.titled], backing: .buffered, defer: true)
        window.title = title; window.isReleasedWhenClosed = false; window.backgroundColor = WizardPalette.paper; window.contentView = stack
        window.setContentSize(stack.fittingSize); window.initialFirstResponder = close; window.autorecalculatesKeyViewLoop = true
        return window
    }
    private func open(_ sheet: NSWindow) {
        closeSheet(); self.sheet = sheet
#if !WIZARD_BRIDGE_FIXTURE
        window?.beginSheet(sheet)
#endif
    }
    @objc private func closeSheet() {
        guard let sheet else { return }
        self.sheet = nil; window?.endSheet(sheet); sheet.orderOut(nil)
    }
    private var infoTitle: String? {
        if presentation.needsTrustAcknowledgement { return "О сертификате…" }
        if presentation.canApprove { return "Что изменится…" }
        return presentation.hasReason || !presentation.technicalDetail.isEmpty && presentation.maintenance != nil ? "Показать причину…" : nil
    }
    private var infoText: String {
        // What is wrong comes first; the healthy rest is there to compare.
        let all = presentation.canApprove ? [] : presentation.report?.checksForDisplay(selected: selectedClients) ?? []
        let wrong = { (check: WizardCheckProjection) in ["failed", "conflict", "repair-required"].contains(check.state) }
        let checks = (all.filter(wrong) + all.filter { !wrong($0) }).map(\.text)
        return ([presentation.technicalDetail] + previewLines + checks + [presentation.canApprove ? "" : presentation.invitationText ?? ""]).filter { !$0.isEmpty }.joined(separator: "\n\n")
    }
    private func infoSheet() -> NSWindow {
        let text = NSTextView(frame: NSRect(x: 0, y: 0, width: 436, height: 10)); text.string = infoText; text.isEditable = false; text.drawsBackground = false
        text.font = .systemFont(ofSize: 12); text.textColor = WizardPalette.text; text.textContainerInset = NSSize(width: 6, height: 8); text.isVerticallyResizable = true
        text.autoresizingMask = [.width]; text.textContainer?.widthTracksTextView = true
        if let container = text.textContainer { text.layoutManager?.ensureLayout(for: container) }
        text.sizeToFit()
        let scroll = NSScrollView(); scroll.documentView = text; scroll.hasVerticalScroller = true; scroll.drawsBackground = false; scroll.borderType = .noBorder
        scroll.heightAnchor.constraint(equalToConstant: min(360, max(60, text.frame.height))).isActive = true
        return makeSheet((infoTitle ?? "Показать причину…").replacingOccurrences(of: "…", with: "").replacingOccurrences(of: "Показать причину", with: "Что нашла проверка"), lead: "", body: [scroll])
    }
    @objc private func showInfo() { open(infoSheet()) }
    private func placesSheet() -> NSWindow {
        let table = WizardTableView()
        let rows: [(String, [(String, Selector)])] = [("ChatGPT / Codex", [("Профиль…", #selector(chooseCodexProfile))]),
            ("Claude Code", [("Профиль…", #selector(chooseClaudeProfile)), ("Расположение…", #selector(chooseClaudeExecutable))]),
            ("Gemini CLI", [("Профиль…", #selector(chooseGeminiProfile)), ("Расположение…", #selector(chooseGeminiExecutable))]),
            ("Gemini Desktop / Antigravity", [("Настройки…", #selector(chooseAntigravityProfile)), ("Расположение…", #selector(chooseAntigravityBundle))])]
        for (name, actions) in rows {
            let buttons = actions.map { title, action -> NSView in
                let button = WizardButton(title, role: .tool); button.target = self; button.action = action; button.setAccessibilityLabel(name + ": " + title); return button
            }
            let gap = NSView(); gap.setContentHuggingPriority(.init(1), for: .horizontal)
            let row = NSStackView(views: [wizardLabel(name, wraps: false), gap] + buttons); row.orientation = .horizontal; row.spacing = 2
            row.edgeInsets = NSEdgeInsets(top: 4, left: 12, bottom: 4, right: 4); row.heightAnchor.constraint(equalToConstant: 40).isActive = true; table.add(row)
        }
        return makeSheet("Расположения и профили", lead: "Меняйте, только если приложение или его настройки лежат не в обычном месте.", body: [table])
    }
    @objc private func showPlaces() { open(placesSheet()) }

    private var selectedClients: [WizardClient] { zip(WizardClient.allCases, clientButtons).compactMap { $0.1.state == .on && !connectedClients.contains($0.0) ? $0.0 : nil } }
    private func start(_ action: WizardAction, resource: WizardResourceSelector? = nil, background: Bool = false, probe: Bool = false, updatingAddin: Bool = false, notice: Notice? = nil, panel: WizardPanelRequest? = nil) {
        guard let bridge else { return }
        if !background && checkingQuietly {
            let consents = (startConsent, pairConsent, missingManifestConsent, serviceRestartConsent)
            whenIdle { [weak self] in
                guard let self else { return }
                (self.startConsent, self.pairConsent, self.missingManifestConsent, self.serviceRestartConsent) = consents
                self.start(action, resource: resource, probe: probe, updatingAddin: updatingAddin, notice: notice, panel: panel)
            }
            return
        }
        do {
            let clients = [.pair, .repair, .uninstall, .connect].contains(action) ? [] : action == .status ? WizardClient.allCases.filter { !options.invalid($0) } : selectedClients
            try bridge.start(action: action, clients: clients, options: options, streamProgress: action == .apply, resource: resource, requestErase: action == .uninstall && eraseRequest.state == .on, probeManagedCommand: probe, panel: panel)
            activeAction = action
            if action == .status && !background { inventoryValidated = false }
            presentation.begin(action, background: background, updatingAddin: updatingAddin)
            backgroundRead = background
            if !background { self.notice = notice; said.stringValue = ""; closeSheet(); bugPopover.close() }
            if !background { diagnosticLog.record(.started, action: action) }
        } catch {
            startConsent = nil; pairConsent = false; missingManifestConsent = nil; checkingRestoredManifest = false; serviceRestartConsent = nil; checkingServiceUpdate = false
            let failure = (error as? WizardBridgeFailure) ?? .launch
            diagnosticLog.record(.failed, action: action, failure: failure)
            presentation.failure(failure)
        }
        render()
    }

    /// Our own periodic read: it changes nothing and is not the user's concern.
    private var checkingQuietly: Bool { backgroundRead && bridge?.isRunning == true }
    private var availableForUser: Bool { bridge != nil && queuedAction == nil && (bridge?.isRunning == false || checkingQuietly) }
    private func whenIdle(_ action: @escaping @MainActor () -> Void) {
        guard checkingQuietly else { action(); return }
        queuedAction = action; render()
    }
    @objc private func checkStatus() { start(.status) }
    @objc private func detailedStatus() { start(.status, probe: true, notice: .checked) }
    private func sayResult(_ success: Bool) {
        guard let notice, success else { notice = nil; return }
        self.notice = nil
        let time = DateFormatter.localizedString(from: Date(), dateStyle: .none, timeStyle: .short)
        let healthy = !presentation.hasReason && presentation.requiredRepair == nil && presentation.assistantProblem == nil
        said.stringValue = notice == .added ? "Приложения подключены. Перезапустите их." : healthy ? "Проверено, проблем нет · " + time : "Проверено, есть что исправить · " + time
        said.textColor = notice == .added || healthy ? WizardPalette.ok : WizardPalette.warn
        render()
    }
    @objc private func primaryStatusAction() {
        // Exactly the code on screen is confirmed, not whatever waits a moment later.
        if let panel = presentation.panelRequest { start(.connect, panel: panel); return }
        if presentation.requiredRepair == .restartRelay { restartRelay() }
        else if presentation.requiredRepair == .reconnect { pairExcel() }
        else if presentation.serviceUpdateRequired {
            guard availableForUser, let installation = presentation.report?.installationID else { return }
            serviceRestartConsent = installation
            start(.repair, resource: WizardResourceSelector(operation: "restart-service", client: nil, effectID: nil, historicalGeneration: nil))
        }
        else if presentation.manifestMissing {
            guard availableForUser, let installation = presentation.report?.installationID else { return }
            missingManifestConsent = installation
            start(.repair, resource: WizardResourceSelector(operation: "missing-manifest", client: nil, effectID: nil, historicalGeneration: nil))
        }
        else if presentation.needsReview && !presentation.setupUnfinished { showInfo() }
        else if presentation.excelConnected && presentation.assistantProblem != nil { presentation.brokenClients.isEmpty ? addClients() : showInfo() }
        else if presentation.excelConnected { presentation.finishSetup(); render() }
        else if uninstalled { window?.performClose(nil) }
        else { checkStatus() }
    }
    @objc private func copyExample() {
        let text = presentation.example
#if WIZARD_BRIDGE_FIXTURE
        fixtureCopiedExample = text
#else
        NSPasteboard.general.clearContents()
        guard NSPasteboard.general.setString(text, forType: .string) else { return }
#endif
        copiedExample = text; render()
    }
    private var uninstalled: Bool { presentation.maintenance?.complete == true && activeAction == .uninstall }
    /// «Починить подключение»: a diagnosed fault first, otherwise a fresh
    /// connection for Excel. It never picks from the engine's resource list,
    /// which names every known resource, not the broken ones.
    @objc private func repairConnection() {
        if presentation.requiredRepair != nil { primaryStatusAction() } else { pairExcel() }
    }
    private func restartRelay() {
        guard availableForUser, !restartingRelay, let executable else { return }
        restartingRelay = true; presentation.relayRestarting(); render()
        executable.restartService { [weak self] in
            guard let self else { return }
            self.restartingRelay = false; self.start(.status)
        }
    }
    @objc private func fixClient(_ sender: NSButton) {
        let client = WizardClient.allCases[sender.tag]
        let executableMissing = presentation.inventory?.clients.first { $0.client == client }?.application.available == false
        switch client {
        case .codex: chooseCodexProfile()
        case .claudeCode: executableMissing ? chooseClaudeExecutable() : chooseClaudeProfile()
        case .geminiCLI: executableMissing ? chooseGeminiExecutable() : chooseGeminiProfile()
        case .antigravity: executableMissing ? chooseAntigravityBundle() : chooseAntigravityProfile()
        case .claudeDesktop: break
        }
    }
    @objc private func applyClients() { guard canContinue else { return }; startConsent = selectedClients; start(.apply) }
    @objc private func pairExcel() {
        if presentation.canUpdateAddin { updateAddin(); return }
        pairConsent = true; start(.pair)
    }
    // Rewrites only this installation's own manifest. Excel keeps the loaded
    // add-in, and the open workbook its connection, until the user restarts it.
    private func updateAddin() {
        addinUpdateTried = true; pairConsent = true
        start(.pair, updatingAddin: true)
    }
    @objc private func addClients() { whenIdle { [weak self] in self?.presentation.showClients(); self?.render() } }
    @objc private func repairInstallation() { start(.repair) }
    @objc private func uninstallInstallation() { eraseRequest.state = .off; start(.uninstall) }
    /// The plan on screen was made for the other answer: ask for a new one.
    @objc private func eraseRequestChanged() {
        guard presentation.canApprove, activeAction == .uninstall, queuedAction == nil else { return }
        do { try bridge?.decline(); diagnosticLog.record(.declined, action: .uninstall); presentation.replan(); queuedAction = { [weak self] in self?.start(.uninstall) } }
        catch { presentation.failure(.invalidRequest) }
        render()
    }
    @objc private func repairResource(_ sender: NSButton) {
        guard let selectors = presentation.maintenance?.selectors, selectors.indices.contains(sender.tag) else { return }
        start(.repair, resource: selectors[sender.tag])
    }
    @objc private func approve() {
        guard presentation.canApprove else { return }
        guard !presentation.needsRecoveryAcknowledgements || eraseAcknowledgements.allSatisfy({ $0.state == .on }) else { return }
        let trustApproved = presentation.needsTrustAcknowledgement && (presentation.maintenance == nil || trustAcknowledgement.state == .on)
        do { try bridge?.approve(noConcurrentTrustEdits: trustApproved, recoveryLossAcknowledged: eraseAcknowledgements.allSatisfy({ $0.state == .on })); diagnosticLog.record(.submitted, action: activeAction); presentation.approvalSent() }
        catch { presentation.failure(.invalidRequest) }
        render()
    }
    @objc private func decline() {
        do { try bridge?.decline(); diagnosticLog.record(.declined, action: activeAction); presentation.approvalSent(approved: false) }
        catch { presentation.failure(.invalidRequest) }
        render()
    }
    @objc private func cancel() {
        missingManifestConsent = nil; checkingRestoredManifest = false; serviceRestartConsent = nil; checkingServiceUpdate = false
        bridge?.cancel()
    }
    @objc private func trustAcknowledgementChanged() { render() }
    @objc private func clientSelectionChanged() { render() }
    @objc private func openExcel() {
        guard let path = presentation.inventory?.excel.path,
              ["/Applications/Microsoft Excel.app", FileManager.default.homeDirectoryForCurrentUser.path + "/Applications/Microsoft Excel.app"].contains(path),
              Bundle(url: URL(fileURLWithPath: path))?.bundleIdentifier == "com.microsoft.Excel" else { return }
        NSWorkspace.shared.openApplication(at: URL(fileURLWithPath: path), configuration: NSWorkspace.OpenConfiguration())
    }
    private func excelProcesses() -> Set<String> {
#if WIZARD_BRIDGE_FIXTURE
        return fixtureExcelProcessTokens
#else
        Set(NSWorkspace.shared.runningApplications.filter { $0.bundleIdentifier == "com.microsoft.Excel" }.map {
            "\($0.processIdentifier):\($0.launchDate?.timeIntervalSince1970 ?? 0)"
        })
#endif
    }
    @objc private func saveLog() {
        bugPopover.close()
        guard let window, let data = try? diagnosticLog.export(report: presentation.report) else { return }
        let panel = NSSavePanel(); panel.allowedContentTypes = [.log]; panel.nameFieldStringValue = WizardDiagnosticLog.fileName()
        panel.beginSheetModal(for: window) { [weak self] response in
            guard let self, response == .OK, let url = panel.url else { return }
            do {
                try data.write(to: url, options: .atomic)
                try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
                self.diagnosticLog.record(.exported); self.said.stringValue = "Журнал сохранён: " + url.lastPathComponent; self.said.textColor = WizardPalette.ok
            } catch { self.diagnosticLog.record(.exportFailed); self.said.stringValue = "Не удалось сохранить журнал. Выберите другую папку."; self.said.textColor = WizardPalette.warn }
            self.render()
        }
    }
    private func record(_ event: WizardBridgeEvent) {
        if backgroundRead { if case .failed = event {} else { return } }
        switch event {
        case .frame(let frame): diagnosticLog.record(frame.isProgress ? .progress : frame.sslTrust != nil ? .permission : frame.isPreview ? .preview : .result, action: frame.action, step: frame.firstProgress?.step)
        case .failed(let failure): diagnosticLog.record(.failed, action: activeAction, failure: failure)
        case .finished(let code): diagnosticLog.record(.finished, action: activeAction, exitCode: code)
        case .cancellationNeedsReview: diagnosticLog.record(.cancelled, action: activeAction)
        }
    }

    private var readyToChoose: Bool { inventoryValidated && presentation.inventory?.prerequisitesAvailable == true }
    private var canContinue: Bool {
        guard readyToChoose, let inventory = presentation.inventory, !selectedClients.isEmpty else { return false }
        return selectedClients.allSatisfy { client in !options.invalid(client) && inventory.clients.first(where: { $0.client == client })?.available == true }
    }

    @objc private func chooseCodexProfile() { chooseProfile(.codex) }
    @objc private func chooseClaudeProfile() { chooseProfile(.claudeCode) }
    private func chooseProfile(_ client: WizardClient) {
        closeSheet()
        guard availableForUser, let window else { return }
        let panel = NSOpenPanel(); panel.canChooseDirectories = true; panel.canChooseFiles = false; panel.allowsMultipleSelection = false
        panel.title = "Подтвердите папку профиля " + client.title
        panel.message = client == .codex ? "В выбранной папке используется config.toml. Обнаруженный активный CODEX_HOME не перенаправляется молча." : "В выбранной папке используется .claude.json. Обнаруженный CLAUDE_CONFIG_DIR сохраняется; project/local настройки не меняются."
        panel.prompt = "Подтвердить профиль"
        panel.beginSheetModal(for: window) { [weak self] response in
            guard let self, response == .OK, let url = panel.url, let path = try? WizardProjection.optionalPath(url.path) else { return }
            if client == .codex { self.options.codexConfig = path + "/config.toml"; self.options.codexOtherHomes = [path]; self.options.invalidCodexOverride = false }
            else { self.options.claudeConfig = path + "/.claude.json"; self.options.claudeOtherHomes = [path]; self.options.invalidClaudeOverride = false }
            self.checkStatus()
        }
    }
    @objc private func chooseClaudeExecutable() {
        closeSheet()
        guard availableForUser, let window else { return }
        let panel = NSOpenPanel(); panel.canChooseDirectories = false; panel.canChooseFiles = true; panel.allowsMultipleSelection = false
        panel.title = "Подтвердите установленный CLI Claude Code"; panel.message = "Выберите исполняемый файл claude. Мастер не запускает CLI: путь проверяется read-only движком Go. Симлинк или небезопасное расположение требуют проверки."
        panel.prompt = "Проверить расположение"
        panel.beginSheetModal(for: window) { [weak self] response in
            guard let self, response == .OK, let url = panel.url else { return }
            guard let path = try? WizardProjection.optionalPath(url.path), url.lastPathComponent == "claude" else { self.presentation.failure(.invalidRequest); self.inventoryValidated = false; self.render(); return }
            self.options.claudeExecutable = path; self.checkStatus()
        }
    }

    @objc private func chooseGeminiProfile() { chooseGoogleLocation(.geminiCLI, executable: false) }
    @objc private func chooseGeminiExecutable() { chooseGoogleLocation(.geminiCLI, executable: true) }
    @objc private func chooseAntigravityProfile() { chooseGoogleLocation(.antigravity, executable: false) }
    @objc private func chooseAntigravityBundle() { chooseGoogleLocation(.antigravity, executable: true) }

    private func chooseGoogleLocation(_ client: WizardClient, executable: Bool) {
        closeSheet()
        guard availableForUser, let window else { return }
        let panel = NSOpenPanel(); panel.canChooseDirectories = false; panel.canChooseFiles = true; panel.allowsMultipleSelection = false
        if client == .geminiCLI && !executable { panel.canChooseDirectories = true; panel.canChooseFiles = false }
        panel.title = "Подтвердите " + client.title + (executable ? " — расположение" : " — конфигурацию")
        panel.message = executable ? "Проверка read-only: выбранный клиент не запускается. MCP будет использовать встроенный Go executable Excel MCP."
            : client == .geminiCLI ? "Выберите домашнюю папку профиля: будет использован .gemini/settings.json, даже если файл ещё не создан. Активный GEMINI_CLI_HOME не перенаправляется молча."
            : "Выберите пользовательский .gemini/config/mcp_config.json либо legacy .gemini/antigravity/mcp_config.json. Миграция и двойная запись не выполняются."
        panel.prompt = "Подтвердить"
        panel.beginSheetModal(for: window) { [weak self] response in
            guard let self, response == .OK, let url = panel.url, let path = try? WizardProjection.optionalPath(url.path) else { return }
            if client == .geminiCLI {
                if executable { self.options.geminiExecutable = path }
                else {
                    self.options.geminiConfig = path + "/.gemini/settings.json"
                    self.options.geminiOtherHomes = [path]
                    // Invalid observed environment stays a blocker; a picker
                    // cannot silently replace an active policy/home override.
                }
            } else if executable {
                guard url.pathExtension == "app" else { self.presentation.failure(.invalidRequest); self.render(); return }
                self.options.antigravityBundle = path
            } else {
                guard url.lastPathComponent == "mcp_config.json" else { self.presentation.failure(.invalidRequest); self.render(); return }
                self.options.antigravityConfig = path
            }
            self.checkStatus()
        }
    }

    private func issueText(_ issue: String?) -> String {
        switch issue {
        case nil: return "Найдено"
        case "not-installed": return "Не найдено — установите приложение или добавьте позже"
        case "confirm-executable": return "Программа не найдена — укажите, где она установлена"
        case "profile-review": return "Найдено несколько мест настроек — укажите нужное"
        case "client-config-review": return "Файл настроек изменён или повреждён; мастер его не перезаписывает"
        case "ambiguous-location": return "Найдено несколько расположений — требуется проверка"
        case "move-application": return "Переместите Excel MCP.app в Applications и откройте снова"
        case "reconcile-effects": return "Прошлый шаг настройки не завершён — нужна проверка"
        case "application-location-conflict": return "Расположение приложения не совпадает с существующей установкой"
        default: return "Файл не прошёл проверку безопасности; изменения недоступны"
        }
    }

    private var previewLines: [String] {
        guard presentation.page == .changes, let plan = presentation.currentPreview else { return [] }
        let effects = plan.noop ? ["Изменений не требуется"] : plan.effects.map { effect -> String in
            switch effect.kind {
            case "publish-private-state": return "Защищённое локальное состояние: " + plan.statePath
            case "prepare-tls": return "Уникальные HTTPS-ключи: " + plan.origin
            case "trust-ssl": return "SSL-доверие: отдельное согласие на точный сертификат после подготовки"
            case "start-service": return "Один локальный relay с автозапуском при входе"
            case "install-manifest": return "Добавить или обновить только собственный манифест Excel MCP"
            default:
                guard let client = effect.client, let target = plan.discovery.clients.first(where: { $0.client == client }) else { return "Проверка изменения" }
                return (effect.existingTarget ? "Обновить конфигурацию " : "Добавить запись ") + client.title + ": " + (target.configPath ?? "")
            }
        }
        return effects + plan.discovery.clients.flatMap(\.directories).map { "Создать необходимый каталог: " + $0 } + ["План действителен до (UTC): " + plan.expiresAt]
    }

    private func render() {
        presentation.observeExcelProcesses(excelProcesses())
        let waiting = queuedAction != nil && checkingQuietly
        let running = (bridge?.isRunning ?? false) && !(backgroundRead && !waiting)
        let home = presentation.isHome && !restartingRelay
        let repair = presentation.requiredRepair
        let idle = !running && !restartingRelay && bridge != nil
        let awaiting = presentation.canApprove && (bridge?.awaitingApproval ?? false)
        let page = presentation.page, connected = presentation.excelConnected
        let onClients = page == .clients && !presentation.checking && bridge != nil
        let onStatus = [.activation, .status].contains(page)
        let finishing = connected && !home && page == .status && presentation.maintenance == nil // The last step of the first setup.
        headline.attributedStringValue = styled(waiting ? "Секунду…" : presentation.title, size: 24, weight: .semibold, line: 30, color: WizardPalette.text)
        detail.attributedStringValue = styled(waiting ? "Заканчиваем проверку связи и сразу продолжаем." : presentation.detail, size: 13, line: 20, color: WizardPalette.muted)
        if (running && !awaiting && !backgroundRead) || restartingRelay || waiting { progress.startAnimation(nil) } else { progress.stopAnimation(nil) }
        sidebar.isHidden = !presentation.showsSetupSteps
        for (index, step) in steps.enumerated() { step.update(current: index == presentation.userStep, done: index < presentation.userStep) }

        let asking = !running && !restartingRelay ? presentation.panelRequest : nil
        codeLabel.stringValue = asking?.code ?? ""; codeLabel.isHidden = asking == nil
        codeLabel.setAccessibilityLabel(asking.map { "Код " + $0.code.map(String.init).joined(separator: " ") } ?? "")
        let waitingForPane = asking == nil && page == .activation && !connected && presentation.excelActivationStep == .openAddin && repair == nil
        sheetView.isHidden = home || running || restartingRelay || !(finishing || waitingForPane)
        sheetView.update(connected ? .connected : .waiting, name: presentation.firstBookName ?? "Ваша книга")
        renderStatuses(home: home, sheetShown: !sheetView.isHidden, running: running)
        homeTable.isHidden = !home
        if home { renderHomeRows() } else { shownRows = nil; expanded = []; homeTable.clear() }
        renderRemoval()
        renderClients(onClients: onClients, running: running, idle: idle)

        let healthy = connected && presentation.assistantProblem == nil && !running
        sayBox.isHidden = asking != nil || !(healthy && (finishing || home && presentation.books.count > 1))
        sayTitle.isHidden = presentation.books.count > 1
        sayIntro.stringValue = presentation.exampleIntro; phrase.stringValue = presentation.example
        copyButton.title = copiedExample == presentation.example ? "Скопировано" : "Скопировать"
        actionNote.stringValue = onClients && idle && readyToChoose && selectedClients.isEmpty ? (connectedClients.isEmpty ? "Выберите хотя бы одно приложение." : "Выберите приложение, которое нужно добавить.")
            : home && healthy && presentation.books.count < 2 ? "Если помощник не видит Excel, перезапустите его." : ""
        actionNote.isHidden = actionNote.stringValue.isEmpty

        // The next step: at most one filled button.
        applyButton.title = presentation.setupUnfinished ? "Продолжить настройку" : presentation.hasInstallation ? "Подключить" : "Начать настройку"
        applyButton.isHidden = !onClients || !readyToChoose; applyButton.isEnabled = idle && canContinue
        backButton.isHidden = !(onClients && presentation.hasInstallation) || presentation.setupUnfinished || running; backButton.isEnabled = idle
        statusButton.title = asking != nil ? "Подключить" : repair != nil ? "Починить подключение" : presentation.setupInterrupted ? "Продолжить настройку" : presentation.needsReview && !presentation.setupUnfinished ? "Показать причину"
            : connected && presentation.assistantProblem != nil ? (presentation.brokenClients.isEmpty ? "Добавить приложение" : "Показать причину") : connected || uninstalled ? "Готово" : "Проверить снова"
        statusButton.isHidden = bridge == nil || restartingRelay || presentation.reconnecting || onClients && readyToChoose || running || presentation.canApprove || asking == nil && (page == .activation && repair == nil || home && healthy)
        statusButton.isEnabled = idle
        let closing = presentation.excelActivationStep == .closeExcel
        openExcelButton.title = closing ? "Ждём закрытия Excel" : presentation.excelActivationStep == .openAddin ? "Показать Excel" : "Открыть Excel"
        openExcelButton.isHidden = page != .activation || repair != nil || running || asking != nil || presentation.panelJustApproved
        openExcelButton.isEnabled = idle && presentation.inventory?.excel.available == true && !closing

        let separateTrustAcknowledgement = presentation.needsTrustAcknowledgement && presentation.maintenance != nil
        trustAcknowledgement.isHidden = !separateTrustAcknowledgement; trustAcknowledgement.isEnabled = awaiting
        for button in eraseAcknowledgements { button.isHidden = !presentation.needsRecoveryAcknowledgements; button.isEnabled = awaiting }
        eraseRequest.isHidden = presentation.removalFacts.isEmpty || !awaiting; eraseRequest.isEnabled = queuedAction == nil
        approveButton.title = presentation.maintenance?.kind != nil ? presentation.maintenance!.approvalTitle(for: activeAction ?? .repair) : presentation.needsTrustAcknowledgement ? "Разрешить" : "Начать настройку"
        approveButton.role = presentation.maintenance?.isDestructive(for: activeAction ?? .repair) == true ? .danger : .primary
        approveButton.isEnabled = awaiting && (!separateTrustAcknowledgement || trustAcknowledgement.state == .on) && (!presentation.needsRecoveryAcknowledgements || eraseAcknowledgements.allSatisfy({ $0.state == .on }))
        declineButton.title = presentation.needsTrustAcknowledgement && presentation.maintenance == nil ? "Не сейчас" : presentation.maintenance?.kind == "ssl-removal" ? "Оставить" : presentation.maintenance != nil ? "Отмена" : "Назад"
        declineButton.isEnabled = awaiting // Declining never requires the trust acknowledgement.
        approveButton.isHidden = !awaiting; declineButton.isHidden = !awaiting
        cancelButton.isEnabled = running && !presentation.stopping; cancelButton.title = presentation.cancelTitle
        cancelButton.isHidden = !running || awaiting || waiting
        for row in [statusButton.superview, approveButton.superview] { row?.isHidden = row?.subviews.allSatisfy(\.isHidden) == true }
        renderResourceChoices(running: running)

        // Everything else lives at the bottom, always in the same order.
        let free = !running && !restartingRelay && !presentation.canApprove && bridge != nil && !uninstalled
        let maintenanceAvailable = page == .status && !finishing || onClients && (presentation.inventory?.privateIssue != nil || presentation.setupUnfinished)
        addClientButton.isHidden = !home || connected && presentation.needsAssistant && presentation.brokenClients.isEmpty // Already the main button.
        addClientButton.isEnabled = idle && presentation.inventory != nil
        // The pane sends people here by this exact name: always in sight, once.
        pairButton.isHidden = !free || repair != nil || !presentation.hasInstallation || !onStatus || presentation.maintenance != nil
        pairButton.title = presentation.canUpdateAddin && addinUpdateTried ? "Обновить надстройку" : "Починить подключение"
        verifyButton.isHidden = !free || !statusButton.isHidden && statusButton.title == "Проверить снова" && !home
        placesButton.isHidden = !free || !onClients
        infoButton.title = infoTitle ?? "Показать причину…"
        infoButton.isHidden = infoTitle == nil || running && !awaiting || !statusButton.isHidden && statusButton.title == "Показать причину"
        repairButton.isHidden = !free || !(home || maintenanceAvailable)
        uninstallButton.isHidden = !free || !(home || maintenanceAvailable && presentation.maintenance == nil)
        for button in [pairButton, verifyButton, placesButton, repairButton, uninstallButton] { button.isEnabled = idle }
        said.isHidden = said.stringValue.isEmpty
        tools.needsLayout = true

        let choices = resourceChoices.arrangedSubviews.compactMap { $0 as? NSButton }, more = homeTable.arrangedSubviews.compactMap { $0 as? NSButton }
        let clientControls = zip(clientButtons, clientFixButtons).flatMap { [$0.0, $0.1 as NSButton] }
        let actions: [NSButton] = [copyButton, eraseRequest, trustAcknowledgement] + eraseAcknowledgements + [applyButton, statusButton, openExcelButton, backButton, approveButton, declineButton, cancelButton]
        let controls = more + clientControls + actions + choices + [addClientButton, pairButton, verifyButton, placesButton, infoButton, repairButton, uninstallButton, bugButton]
        let visible = controls.filter { !$0.isHiddenOrHasHiddenAncestor && $0.isEnabled }
        for (index, button) in visible.enumerated() { button.nextKeyView = visible[(index + 1) % visible.count]; button.setAccessibilityLabel(button.title) }
        copyButton.setAccessibilityLabel(copyButton.title + " пример сообщения")
        window?.defaultButtonCell = nil // Return must not implicitly approve destructive/trust/erase decisions.
        if let focus = window?.firstResponder as? NSView, focus.isHiddenOrHasHiddenAncestor || !visible.contains(where: { $0 === focus }) { window?.makeFirstResponder(visible.first) }
        if window?.firstResponder === window { window?.makeFirstResponder(visible.first) }
    }

    private func styled(_ text: String, size: CGFloat, weight: NSFont.Weight = .regular, line: CGFloat, color: NSColor) -> NSAttributedString {
        let style = NSMutableParagraphStyle(); style.lineBreakMode = .byWordWrapping; style.minimumLineHeight = line; style.maximumLineHeight = line
        return NSAttributedString(string: text, attributes: [.font: NSFont.systemFont(ofSize: size, weight: weight), .foregroundColor: color, .paragraphStyle: style, .kern: size > 20 ? -0.4 : 0])
    }

    private func renderStatuses(home: Bool, sheetShown: Bool, running: Bool) {
        for view in statusBox.arrangedSubviews { statusBox.removeArrangedSubview(view); view.removeFromSuperview() }
        var lines: [(String, NSColor)] = []
        if let progress = presentation.progressSnapshot, presentation.page == .setup { lines.append((progress.simpleText, WizardPalette.muted)) }
        if sheetShown { lines.append(presentation.excelConnected ? ("Excel подключён", WizardPalette.ok) : ("Ждём открытия панели Excel MCP", WizardPalette.muted)) }
        if presentation.canUpdateAddin && addinUpdateTried { lines.append(("Обновить надстройку не удалось. Текущая версия продолжает работать.", WizardPalette.warn)) }
        for (text, color) in lines {
            let label = wizardLabel(text, color: color); statusBox.addArrangedSubview(label); label.widthAnchor.constraint(equalTo: statusBox.widthAnchor).isActive = true
        }
        statusBox.isHidden = lines.isEmpty
    }

    private func renderHomeRows() {
        let rows = presentation.homeRows
        guard rows != shownRows || homeTable.arrangedSubviews.isEmpty else { return } // Keep the keyboard where it is.
        shownRows = rows; homeTable.clear()
        for group in [WizardHomeRow.Group.excel, .books, .helpers] {
            let items = rows.filter { $0.group == group }
            let folded = items.count > 4 && !expanded.contains(group)
            for row in folded ? Array(items.prefix(3)) : items { homeTable.add(homeRow(row)) }
            if folded {
                let more = WizardButton("Показать ещё \(items.count - 3)", role: .more); more.target = self; more.action = #selector(expand(_:)); more.tag = group == .books ? 1 : 2
                more.setContentHuggingPriority(.init(1), for: .horizontal); more.indent = 140; homeTable.add(more)
            }
        }
    }
    @objc private func expand(_ sender: NSButton) { expanded.insert(sender.tag == 1 ? .books : .helpers); shownRows = nil; render() }
    private func homeRow(_ row: WizardHomeRow) -> NSView {
        let tone = row.tone == .ok ? WizardPalette.ok : row.tone == .problem ? WizardPalette.warn : WizardPalette.muted
        let mark = wizardLabel(row.tone == .ok ? "✓" : row.tone == .problem ? "!" : "○", weight: .semibold, color: tone, wraps: false); mark.alignment = .center; mark.setAccessibilityElement(false)
        let title = wizardLabel(row.title, weight: .semibold, wraps: false)
        let named = !row.state.isEmpty
        let copy = NSMutableAttributedString(string: row.text, attributes: [.font: NSFont.systemFont(ofSize: 13), .foregroundColor: named ? WizardPalette.text : row.tone == .problem ? tone : WizardPalette.muted])
        if !row.note.isEmpty { copy.append(NSAttributedString(string: "  " + row.note, attributes: [.font: NSFont.systemFont(ofSize: 13), .foregroundColor: WizardPalette.muted])) }
        let text = wizardLabel(); text.attributedStringValue = copy
        text.setContentCompressionResistancePriority(.defaultLow, for: .horizontal); text.setContentHuggingPriority(.init(1), for: .horizontal)
        text.setAccessibilityLabel([row.group == .excel ? "Excel" : row.group == .books ? "Книга" : "Помощник", row.text, row.note, row.state].filter { !$0.isEmpty }.joined(separator: ", ") + (row.tone == .problem ? " — требует внимания" : ""))
        let state = wizardLabel(row.state, size: 12, color: row.tone == .problem ? tone : WizardPalette.muted, wraps: false)
        state.setContentCompressionResistancePriority(.required, for: .horizontal); state.setAccessibilityElement(false)
        mark.widthAnchor.constraint(equalToConstant: 16).isActive = true; title.widthAnchor.constraint(equalToConstant: 92).isActive = true
        let line = NSView()
        for view in [mark, title, text, state] { view.translatesAutoresizingMaskIntoConstraints = false; line.addSubview(view) }
        NSLayoutConstraint.activate([mark.leadingAnchor.constraint(equalTo: line.leadingAnchor, constant: 12), title.leadingAnchor.constraint(equalTo: mark.trailingAnchor, constant: 10), text.leadingAnchor.constraint(equalTo: title.trailingAnchor, constant: 10),
            state.leadingAnchor.constraint(equalTo: text.trailingAnchor, constant: named ? 10 : 0), state.trailingAnchor.constraint(equalTo: line.trailingAnchor, constant: -12),
            text.topAnchor.constraint(equalTo: line.topAnchor, constant: 8), text.bottomAnchor.constraint(equalTo: line.bottomAnchor, constant: -8)]
            + [mark, title, state].map { $0.firstBaselineAnchor.constraint(equalTo: text.firstBaselineAnchor) })
        return line
    }

    private func renderRemoval() {
        for view in removalBox.arrangedSubviews { removalBox.removeArrangedSubview(view); view.removeFromSuperview() }
        for fact in presentation.removalFacts {
            let title = wizardLabel(fact.title, weight: .medium, wraps: false), text = wizardLabel(fact.text, color: WizardPalette.muted)
            title.widthAnchor.constraint(equalToConstant: 140).isActive = true; text.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
            let line = NSStackView(views: [title, text]); line.orientation = .horizontal; line.alignment = .firstBaseline; line.spacing = 16
            removalBox.addArrangedSubview(line); line.widthAnchor.constraint(equalTo: removalBox.widthAnchor).isActive = true
        }
        removalBox.isHidden = removalBox.arrangedSubviews.isEmpty
    }

    private func renderClients(onClients: Bool, running: Bool, idle: Bool) {
        // Already connected assistants are a fact on this page, not a choice.
        let connected = presentation.hasInstallation && !presentation.setupUnfinished ? Set(presentation.configuredClients) : []
        for (index, client) in WizardClient.allCases.enumerated() where presentation.report != nil {
            if connected.contains(client) { clientButtons[index].state = .on } else if connectedClients.contains(client) { clientButtons[index].state = .off }
        }
        if presentation.report != nil { connectedClients = connected }
        for (index, client) in WizardClient.allCases.enumerated() {
            let found = inventoryValidated ? presentation.inventory?.clients.first(where: { $0.client == client }) : nil
            let available = found?.available == true && !options.invalid(client), button = clientButtons[index], done = connectedClients.contains(client)
            button.isEnabled = !running && bridge != nil && !done && (available || button.state == .on)
            clientStates[index].stringValue = done ? "уже подключено" : found == nil ? "ищем…" : available ? "найдено" : "нужна проверка"
            clientStates[index].textColor = found != nil && !available && !done ? WizardPalette.warn : WizardPalette.muted
            clientDescriptions[index].stringValue = options.invalid(client) ? "Нужно уточнить расположение настроек."
                : found.map { $0.available || done ? "" : $0.application.present ? "Нужно проверить настройки приложения. " + issueText($0.issue ?? $0.application.issue) : "Приложение не найдено." } ?? ""
            clientDescriptions[index].isHidden = clientDescriptions[index].stringValue.isEmpty
            // The fix sits next to the problem, not in another section.
            let fixable = found.map { !$0.available && $0.application.present && ["profile-review", "ambiguous-location"].contains($0.issue ?? $0.application.issue ?? "") } ?? false
            clientFixButtons[index].isHidden = client == .claudeDesktop || !(fixable || options.invalid(client)); clientFixButtons[index].isEnabled = idle
            clientsTable.arrangedSubviews[index].isHidden = inventoryValidated && found?.application.present == false && button.state != .on && !options.invalid(client)
        }
        clientsTable.needsDisplay = true
        let nothing = clientsTable.arrangedSubviews.allSatisfy(\.isHidden)
        clientsTable.isHidden = !onClients || nothing
        var notes: [String] = []
        if inventoryValidated, let inventory = presentation.inventory {
            if !inventory.excel.available { notes.append("Не удалось найти Microsoft Excel. Установите Excel и проверьте снова.") }
            if !inventory.application.available { notes.append(inventory.application.issue == "move-application" ? "Переместите Excel MCP.app в Applications и откройте снова." : "Не удалось проверить приложение Excel MCP. Откройте целый пакет приложения из Applications.") }
            if let issue = inventory.privateIssue { notes.append("Установка: " + issueText(issue)) }
            if nothing { notes.append("Подходящих приложений не нашлось. Установите одно из них или укажите, где оно лежит: «Расположения и профили…» внизу окна.") }
        }
        prerequisites.stringValue = notes.joined(separator: "\n"); prerequisites.textColor = WizardPalette.warn
        prerequisites.isHidden = !onClients || notes.isEmpty
    }

    private func renderResourceChoices(running: Bool) {
        for view in resourceChoices.arrangedSubviews { resourceChoices.removeArrangedSubview(view); view.removeFromSuperview() }
        let selectors = presentation.page == .status ? presentation.maintenance?.selectors ?? [] : []
        for (index, selector) in selectors.enumerated() {
            let title = selector.title
            let button = WizardButton(title.prefix(1).uppercased() + title.dropFirst(), role: .quiet); button.target = self; button.action = #selector(repairResource); button.tag = index; button.isEnabled = !running
            button.wrapWidth = 480; button.setAccessibilityHelp("Показать точный план шага. Без отдельного согласия ничего не выполняется.")
            resourceChoices.addArrangedSubview(button)
        }
        resourceChoices.isHidden = selectors.isEmpty || running
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        guard bridge?.isRunning == true else { return true }
        missingManifestConsent = nil; checkingRestoredManifest = false
        closeWhenDrained = true; bridge?.cancel()
        return false // Keep the bridge alive until its owned child is reaped.
    }
    func windowWillClose(_ notification: Notification) { expiryTimer?.invalidate(); expiryTimer = nil }

    #if WIZARD_BRIDGE_FIXTURE
    var fixtureButtonTitles: [String] { clientButtons.map(\.title) + [statusButton.title, applyButton.title, pairButton.title] }
    var fixtureMutationButtonsDisabled: Bool { !applyButton.isEnabled && !pairButton.isEnabled && !approveButton.isEnabled }
    var fixtureCopy: String {
        var lines = [headline.stringValue, detail.stringValue, actionNote.stringValue]
        for row in presentation.homeRows { lines.append([row.title, row.text, row.note, row.state].filter { !$0.isEmpty }.joined(separator: " | ")) }
        for fact in presentation.removalFacts { lines.append(fact.title + ": " + fact.text) }
        if !sayBox.isHidden { lines += [sayIntro.stringValue, phrase.stringValue] }
        return lines.joined(separator: "\n")
    }
    var fixtureCode: String { codeLabel.isHidden ? "" : codeLabel.stringValue }
    var fixtureSaid: String { said.isHidden ? "" : said.stringValue }
    func fixtureCopyExample() { copyExample() }
    func fixtureVerify() { detailedStatus() }
    func fixtureSayChecked() { notice = .checked; sayResult(true) }
    /// The result stands by the rows it speaks of, not among the tools.
    var fixtureSaidUnderRows: Bool {
        guard let root = window?.contentView else { return false }
        root.layoutSubtreeIfNeeded()
        let line = said.convert(said.bounds, to: root), rows = homeTable.convert(homeTable.bounds, to: root), bar = tools.convert(tools.bounds, to: root)
        return !line.intersects(rows) && !line.intersects(bar) && abs(line.midY - rows.midY) < abs(line.midY - bar.midY)
    }
    var fixtureToolRows: Int { Set(tools.subviews.filter { !$0.isHidden }.map(\.frame.minY)).count }
    func fixtureExpand() { for case let button as WizardButton in homeTable.arrangedSubviews { expand(button) } }
    func fixtureToggleErase() { eraseRequest.state = eraseRequest.state == .on ? .off : .on; eraseRequestChanged() }
    var fixtureEraseRequested: Bool { !eraseRequest.isHidden && eraseRequest.state == .on }
    func fixtureSaveSheets(_ prefix: String) throws {
        for (name, view) in [("info", infoSheet().contentView), ("places", placesSheet().contentView), ("bug", bugPopover.contentViewController?.view)] {
            guard let view else { continue }
            let panel = NSWindow(contentRect: NSRect(origin: .zero, size: view.fittingSize), styleMask: [.titled], backing: .buffered, defer: true)
            panel.isReleasedWhenClosed = false; panel.appearance = window?.appearance; panel.backgroundColor = WizardPalette.paper; panel.contentView = view
            try fixtureImage(prefix + "-" + name + ".png", of: view)
        }
    }
    var fixtureStepsVisible: Bool { !sidebar.isHidden }
    private(set) var fixtureCopiedExample: String?
    var fixtureDestructiveApproval: Bool { approveButton.role == .danger }
    var fixtureFocusTitle: String? { (window?.firstResponder as? NSButton)?.title }
    var fixtureEnabledButtons: [String] {
        func collect(_ view: NSView) -> [String] { view.isHidden ? [] : (view as? NSButton).map { $0.isEnabled ? [$0.title] : [] } ?? view.subviews.flatMap(collect) }
        return window?.contentView.map(collect) ?? []
    }
    func fixtureBackgroundStatus() { pollDate = Date(); start(.status, background: true) }
    var fixtureHome: Bool { presentation.isHome }
    var fixtureCancelTitle: String { cancelButton.isHidden ? "" : cancelButton.title }
    var fixtureVisibleButtons: [String] {
        func collect(_ view: NSView) -> [String] { view.isHidden ? [] : (view as? NSButton).map { [$0.title] } ?? view.subviews.flatMap(collect) }
        return window?.contentView.map(collect) ?? []
    }
    var fixtureHasNativePairRoute: Bool { pairButton.target === self && pairButton.action == #selector(repairConnection) }
    var fixtureStepTitles: [String] { steps.map(\.title) }
    var fixturePrimaryTitle: String { statusButton.isHidden ? "" : statusButton.title }
    func fixtureRequireExcelRestart() { presentation.requireExcelRestart(processes: excelProcesses()); render() }
    func fixtureObserveExcelProcesses(_ processes: Set<String>) { fixtureExcelProcessTokens = processes; render() }
    func fixturePrimary() { primaryStatusAction() }
    func fixtureFirstSetup() { presentation.begin(.apply); presentation.consume(.failed(.timeout)); presentation.consume(.finished(1)) }
    func fixtureStatus(_ frame: WizardFrame) {
        presentation.begin(.status); presentation.consume(.frame(frame)); presentation.consume(.finished(0)); inventoryValidated = presentation.inventory != nil; render()
    }
    func fixtureImage(_ path: String, of target: NSView? = nil) throws {
        guard let view = target ?? window?.contentView else { return }
        for _ in 0..<3 { view.needsLayout = true; tools.needsLayout = true; view.layoutSubtreeIfNeeded() }
        guard let image = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { return }
        view.effectiveAppearance.performAsCurrentDrawingAppearance {
            NSGraphicsContext.saveGraphicsState(); NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: image)
            WizardPalette.paper.setFill(); if target == nil { WizardPalette.background.setFill() }; view.bounds.fill(); NSGraphicsContext.restoreGraphicsState()
        }
        view.cacheDisplay(in: view.bounds, to: image)
        try image.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
    }
    /// Everything a person must be able to read is inside the window.
    var fixtureClipped: [String] {
        guard let root = window?.contentView else { return [] }
        root.layoutSubtreeIfNeeded()
        func collect(_ view: NSView) -> [String] {
            if view.isHidden { return [] }
            if let label = view as? NSTextField, !label.stringValue.isEmpty {
                let need = label.attributedStringValue.boundingRect(with: NSSize(width: label.bounds.width, height: 10_000), options: [.usesLineFragmentOrigin]).height
                return label.maximumNumberOfLines == 0 && need > label.bounds.height + 3 ? [label.stringValue] : []
            }
            return view.subviews.flatMap(collect)
        }
        return collect(root)
    }
    var fixtureHasPasswordField: Bool {
        func contains(_ view: NSView) -> Bool { view is NSSecureTextField || view.subviews.contains(where: contains) }
        return window?.contentView.map(contains) ?? false
    }
    var fixtureClientEnabled: [Bool] { clientButtons.map(\.isEnabled) }
    var fixtureContinueEnabled: Bool { applyButton.isEnabled }
    var fixtureCanApprove: Bool { approveButton.isEnabled }
    var fixtureCanDecline: Bool { declineButton.isEnabled }
    var fixturePage: WizardPage { presentation.page }
    var fixtureRunning: Bool { bridge?.isRunning ?? false }
    var fixturePreviewText: String { previewLines.joined(separator: "\n") }
    var fixtureClientText: String { clientDescriptions.map(\.stringValue).joined(separator: "\n") }
    var fixturePrerequisitesText: String { prerequisites.stringValue }
    var fixtureLayoutIsBounded: Bool {
        window?.contentView?.layoutSubtreeIfNeeded()
        guard let parent = detail.superview, parent.bounds.width > 0 else { return false }
        let labels = [detail, prerequisites, headline] + clientDescriptions
        return labels.filter { !$0.isHiddenOrHasHiddenAncestor }.allSatisfy {
            // AppKit labels draw outside their alignment rect by two pixels
            // on each side; compare the actual layout width, not that outset.
            let width = $0.alignmentRect(forFrame: $0.frame).width
            return width > 0 && width <= parent.bounds.width + 1
        }
    }
    var fixtureLayoutGeometry: String {
        ([detail, prerequisites, headline] + clientDescriptions).map { String(describing: $0.frame) }.joined(separator: "; ") + "; parent " + String(describing: detail.superview?.frame)
    }
    var fixtureTopAndFocusClearance: Bool {
        window?.contentView?.layoutSubtreeIfNeeded()
        guard let parent = window?.contentView, let scroll = clientScroll,
              let document = scroll.documentView, let content = contentStack else { return false }
        let top = headline.convert(headline.bounds, to: parent).maxY
        let sidebarTop = steps[0].convert(steps[0].bounds, to: parent).maxY
        let contentTop = content.convert(content.bounds, to: document).minY
        return abs(top - sidebarTop) <= 24 && abs(contentTop - 32) <= 1 && clientButtons.allSatisfy {
            let frame = $0.convert($0.bounds, to: document)
            return $0.isHiddenOrHasHiddenAncestor || frame.minX >= 6 && frame.maxX <= document.bounds.width - 6
        }
    }
    var fixtureScrollReachesEnd: Bool {
        window?.contentView?.layoutSubtreeIfNeeded()
        guard let scroll = clientScroll, let document = scroll.documentView, let content = contentStack else { return false }
        let height = scroll.contentView.bounds.height
        let end = content.convert(content.bounds, to: document).maxY
        scroll.contentView.scroll(to: NSPoint(x: 0, y: max(0, document.bounds.height - height)))
        scroll.reflectScrolledClipView(scroll.contentView)
        let visible = scroll.contentView.bounds
        let reached = end <= visible.maxY + 1
        scroll.contentView.scroll(to: .zero); scroll.reflectScrolledClipView(scroll.contentView)
        return reached
    }
    var fixtureClientRowsKeepNaturalHeight: Bool {
        window?.contentView?.layoutSubtreeIfNeeded()
        return clientsTable.arrangedSubviews.enumerated().filter { !$0.element.isHiddenOrHasHiddenAncestor && clientDescriptions[$0.offset].isHidden }.allSatisfy { $0.element.bounds.height <= 48 }
    }
    func fixtureResizeLarge() { window?.setContentSize(NSSize(width: 1100, height: 1100)) }
    func fixtureResize() { window?.setContentSize(NSSize(width: 740, height: 500)) }
    func fixtureSelect(_ client: WizardClient, selected: Bool) { clientButtons[WizardClient.allCases.firstIndex(of: client)!].state = selected ? .on : .off; render() }
    func fixtureContinue() { applyClients() }
    func fixtureReviewPlan() { startConsent = nil; start(.apply) }
    func fixtureReviewPair() { pairConsent = false; start(.pair) }
    var fixtureTechnicalCopy: String { infoText }
    var fixturePermissionButtons: [String] { [approveButton.title, declineButton.title] }
    var fixtureNormalTrustBoxHidden: Bool { trustAcknowledgement.isHidden }
    var fixtureSpinnerRunning: Bool { !progress.isHidden && (bridge?.isRunning ?? false) && !presentation.canApprove }
    var fixturePermissionAccent: Bool { approveButton.role == .primary }
    var fixtureAutoConsentAvailable: Bool { startConsent != nil || pairConsent }
    var fixtureDiagnosticData: Data { (try? diagnosticLog.export(report: presentation.report)) ?? Data() }
    func fixtureApprove() { approve() }
    func fixtureDecline() { decline() }
    func fixtureCancel() { cancel() }
    func fixtureAcknowledgeTrust(_ value: Bool) { trustAcknowledgement.state = value ? .on : .off; render() }
    func fixtureSetOptions(_ options: WizardDiscoveryOptions) { self.options = options; checkStatus() }
    var fixtureStatusText: String {
        func collect(_ view: NSView) -> [String] { (view as? NSTextField).map { [$0.stringValue] } ?? view.subviews.flatMap(collect) }
        return (statusBox.arrangedSubviews + homeTable.arrangedSubviews).flatMap(collect).joined(separator: "\n")
    }
    var fixtureResourceCount: Int { resourceChoices.arrangedSubviews.count }
    var fixtureEraseAcknowledgementsVisible: Bool { eraseAcknowledgements.allSatisfy { !$0.isHidden } }
    var fixtureKeyboardCycle: Bool {
        guard let first = [openExcelButton, statusButton, addClientButton, bugButton].first(where: { !$0.isHiddenOrHasHiddenAncestor && $0.isEnabled }) else { return false }
        var seen = Set<ObjectIdentifier>(); var view: NSView? = first
        while let current = view, !seen.contains(ObjectIdentifier(current)), seen.count < 64 { seen.insert(ObjectIdentifier(current)); view = current.nextKeyView }
        return view === first && seen.count > 1 && window?.defaultButtonCell == nil
    }
    func fixtureRepair() { repairInstallation() }
    func fixtureRepairResource(_ index: Int) { guard resourceChoices.arrangedSubviews.indices.contains(index), let button = resourceChoices.arrangedSubviews[index] as? NSButton else { return }; repairResource(button) }
    func fixtureUninstall(erase: Bool) { eraseRequest.state = erase ? .on : .off; start(.uninstall) }
    func fixtureAcknowledgeErase(_ index: Int) { eraseAcknowledgements[index].state = .on; render() }
    func fixtureShowClients() { addClients() }
    func fixturePair() { pairExcel() }
    func fixtureCheckStatus() { checkStatus() }
    var fixturePairVisible: Bool { !pairButton.isHidden }
    var fixtureInvitationExpires: Bool { presentation.invitationExpiry != nil }
    #endif
}
