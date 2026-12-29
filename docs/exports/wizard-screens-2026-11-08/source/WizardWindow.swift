import AppKit
import UniformTypeIdentifiers

private enum WizardPalette {
    static func color(_ hex: UInt32) -> NSColor {
        NSColor(srgbRed: CGFloat((hex >> 16) & 255) / 255, green: CGFloat((hex >> 8) & 255) / 255, blue: CGFloat(hex & 255) / 255, alpha: 1)
    }
    static let background = color(0x25251f), surface = color(0x292a23)
    static let text = color(0xfff9e9), muted = color(0xcec8b5)
    static let primary = color(0xf4e3b0), ink = color(0x29291d)
    static let success = color(0xc1dfa3), border = color(0x575646)
}

private enum WizardConnectionState { case waiting, connecting, connected, attention }

private final class WizardPrimaryButton: NSButton {
    override var intrinsicContentSize: NSSize {
        let natural = super.intrinsicContentSize
        return NSSize(width: natural.width + 24, height: max(43, natural.height))
    }
    override var focusRingMaskBounds: NSRect { bounds }
    override func drawFocusRingMask() { NSBezierPath(roundedRect: bounds, xRadius: 9, yRadius: 9).fill() }
    override func draw(_ dirtyRect: NSRect) {
        let fill = isEnabled ? WizardPalette.primary : WizardPalette.border
        (cell?.isHighlighted == true ? fill.blended(withFraction: 0.08, of: .white) ?? fill : fill).setFill()
        NSBezierPath(roundedRect: bounds, xRadius: 9, yRadius: 9).fill()
        if isEnabled {
            WizardPalette.color(0xfff1c7).setStroke()
            let border = NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: 8.5, yRadius: 8.5)
            border.lineWidth = 1; border.stroke()
        }
        let tone = isEnabled ? WizardPalette.ink : WizardPalette.muted
        let text = NSAttributedString(string: title, attributes: [.font: NSFont.systemFont(ofSize: 13, weight: .medium), .foregroundColor: tone])
        let arrow = NSAttributedString(string: "↗", attributes: [.font: NSFont.systemFont(ofSize: 15), .foregroundColor: tone])
        let width = text.size().width + 9 + arrow.size().width
        let start = bounds.midX - width / 2
        text.draw(at: NSPoint(x: start, y: bounds.midY - text.size().height / 2))
        arrow.draw(at: NSPoint(x: start + text.size().width + 9, y: bounds.midY - arrow.size().height / 2))
        if window?.firstResponder === self {
            NSGraphicsContext.saveGraphicsState(); NSFocusRingPlacement.only.set()
            drawFocusRingMask(); NSGraphicsContext.restoreGraphicsState()
        }
    }
}

/// Presentation only: animation never advances the underlying connection state.
@MainActor private final class WizardConnectionView: NSView {
    private var state = WizardConnectionState.waiting
    private var reducedMotion = false
    private let spark = CALayer()
    private let appIcon: NSImage? = NSApplication.shared.applicationIconImage
    private let excelIcon: NSImage? = {
        guard let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.microsoft.Excel") else {
            return NSImage(systemSymbolName: "tablecells", accessibilityDescription: nil)
        }
        return NSWorkspace.shared.icon(forFile: url.path)
    }()
    override var intrinsicContentSize: NSSize { NSSize(width: 280, height: 89) }
    override var isFlipped: Bool { true }
    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
        layer?.isGeometryFlipped = true
        spark.backgroundColor = WizardPalette.primary.cgColor; spark.cornerRadius = 1
        spark.bounds = CGRect(x: 0, y: 0, width: 15, height: 2)
        layer?.addSublayer(spark); spark.isHidden = true
        setAccessibilityElement(true); setAccessibilityRole(.image)
        setAccessibilityLabel("Ожидаем книгу Excel")
    }
    required init?(coder: NSCoder) { nil }
    func update(_ value: WizardConnectionState) {
        let reduce = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        guard state != value || reducedMotion != reduce else { return }
        state = value; reducedMotion = reduce
        setAccessibilityLabel(value == .connected ? "Excel подключён" : value == .connecting ? "Проверяем связь с Excel" : value == .attention ? "Подключение требует проверки" : "Ожидаем книгу Excel")
        needsDisplay = true; animate()
    }
    override func layout() { super.layout(); animate() }
    private func animate() {
        spark.removeAllAnimations()
        spark.isHidden = state != .connecting || reducedMotion || isHidden
        guard !spark.isHidden else { return }
        let animation = CABasicAnimation(keyPath: "position.x")
        animation.fromValue = bounds.midX - 57.5; animation.toValue = bounds.midX + 57.5
        animation.duration = 1.5; animation.repeatCount = .infinity
        spark.position = CGPoint(x: bounds.midX - 57.5, y: 32)
        spark.add(animation, forKey: "connection")
    }
    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        let center = bounds.midX
        let tone = state == .connected ? WizardPalette.success : WizardPalette.border
        tone.setStroke()
        let line = NSBezierPath(); line.move(to: NSPoint(x: center - 57.5, y: 32)); line.line(to: NSPoint(x: center + 57.5, y: 32)); line.lineWidth = 1; line.stroke()
        for (offset, icon, name, size) in [(CGFloat(-89.5), appIcon, "Excel MCP", CGFloat(36)), (CGFloat(89.5), excelIcon, "Excel", CGFloat(44))] {
            let box = NSRect(x: center + offset - 32, y: 0, width: 64, height: 64)
            let path = NSBezierPath(roundedRect: box, xRadius: 20, yRadius: 20)
            if state == .connected {
                NSGraphicsContext.saveGraphicsState()
                let shadow = NSShadow(); shadow.shadowColor = WizardPalette.primary.withAlphaComponent(0.14); shadow.shadowBlurRadius = 20; shadow.set()
                WizardPalette.surface.setFill(); path.fill(); NSGraphicsContext.restoreGraphicsState()
            }
            NSGraphicsContext.saveGraphicsState(); path.addClip()
            NSGradient(starting: WizardPalette.color(0x454735), ending: WizardPalette.color(0x303325))?.draw(from: box.origin, to: NSPoint(x: box.maxX, y: box.maxY), options: [.drawsBeforeStartingLocation, .drawsAfterEndingLocation])
            NSGraphicsContext.restoreGraphicsState()
            (state == .connected ? WizardPalette.color(0xadbd7d) : WizardPalette.color(0x686a52)).setStroke(); path.lineWidth = 1; path.stroke()
            icon?.draw(in: box.insetBy(dx: (64 - size) / 2, dy: (64 - size) / 2), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
            let label = NSAttributedString(string: name, attributes: [.font: NSFont.systemFont(ofSize: 11), .foregroundColor: WizardPalette.muted])
            label.draw(at: NSPoint(x: center + offset - label.size().width / 2, y: 76))
        }
        if state == .connected {
            let rect = NSRect(x: center - 10, y: 22, width: 20, height: 20)
            WizardPalette.background.setFill(); NSBezierPath(ovalIn: rect).fill()
            if let symbol = NSImage(systemSymbolName: "link", accessibilityDescription: nil)?.withSymbolConfiguration(.init(pointSize: 13, weight: .regular)) {
                let image = NSImage(size: NSSize(width: 14, height: 14), flipped: true) { rect in
                    symbol.draw(in: rect)
                    WizardPalette.success.setFill(); rect.fill(using: .sourceIn)
                    return true
                }
                image.draw(in: NSRect(x: center - 7, y: 25, width: 14, height: 14), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
            }
        }
    }
}

private final class WizardScrollDocument: NSView {
    override var isFlipped: Bool { true }
}

private final class WizardSidebarSurface: NSView {
    override func draw(_ dirtyRect: NSRect) {
        WizardPalette.surface.setFill(); bounds.fill()
        NSColor.white.withAlphaComponent(0.03).setStroke()
        let line = NSBezierPath(); line.move(to: NSPoint(x: bounds.maxX - 0.5, y: 0)); line.line(to: NSPoint(x: bounds.maxX - 0.5, y: bounds.maxY)); line.stroke()
    }
}

@MainActor final class WizardWindowController: NSWindowController, NSWindowDelegate {
    private var presentation = WizardPresentation()
    private var bridge: WizardProcessBridge?
    private let headline = NSTextField(wrappingLabelWithString: "Excel MCP")
    private let detail = NSTextField(wrappingLabelWithString: "")
    private let eyebrow = NSTextField(labelWithString: "Excel MCP")
    private let actionNote = NSTextField(wrappingLabelWithString: "")
    private let footerLabel = NSTextField(wrappingLabelWithString: "")
    private let footerIcon = NSImageView()
    private var headingMinimum: NSLayoutConstraint?
    private var detailMinimum: NSLayoutConstraint?
    private var statusMinimum: NSLayoutConstraint?
    private let progress = NSProgressIndicator()
    private let clientButtons = WizardClient.allCases.map { NSButton(checkboxWithTitle: $0.title, target: nil, action: nil) }
    private let clientDescriptions = WizardClient.allCases.map { _ in NSTextField(wrappingLabelWithString: "Не проверено") }
    private let stepLabels = WizardPage.userSteps.map { NSTextField(wrappingLabelWithString: $0) }
    private let stepMarks = WizardPage.userSteps.enumerated().map { NSTextField(labelWithString: "\($0.offset + 1)") }
    private let stepMarkSurfaces = WizardPage.userSteps.map { _ in NSView() }
    private let connectionView = WizardConnectionView()
    private let prerequisites = NSTextField(wrappingLabelWithString: "")
    private let clientsBox = NSStackView()
    private let previewBox = NSStackView()
    private let statusBox = NSStackView()
    private let addClientButton = NSButton(title: "Добавить клиентов…", target: nil, action: nil)
    private let repairButton = NSButton(title: "Восстановление…", target: nil, action: nil)
    private let uninstallButton = NSButton(title: "Удалить установку…", target: nil, action: nil)
    private let eraseRequest = NSButton(checkboxWithTitle: "Запросить отдельное удаление recovery", target: nil, action: nil)
    private let eraseAcknowledgements = ["Принимаю потерю подписи и проверки восстановления", "Принимаю потерю статусов, результатов операций и resume identities", "Понимаю: снимки книг не удаляются, forensic wipe не гарантируется"].map { NSButton(checkboxWithTitle: $0, target: nil, action: nil) }
    private let resourceChoices = NSStackView()
    private var expiryTimer: Timer?
    private let advancedBox = NSStackView()
    private let advancedButton = NSButton(title: "Расположения и профили…", target: nil, action: nil)
    private let codexProfileButton = NSButton(title: "Профиль Codex…", target: nil, action: nil)
    private let claudeProfileButton = NSButton(title: "Профиль Claude Code…", target: nil, action: nil)
    private let claudeExecutableButton = NSButton(title: "Расположение Claude Code…", target: nil, action: nil)
    private let geminiProfileButton = NSButton(title: "Профиль Gemini CLI…", target: nil, action: nil)
    private let geminiExecutableButton = NSButton(title: "Расположение Gemini CLI…", target: nil, action: nil)
    private let antigravityProfileButton = NSButton(title: "Профиль Antigravity…", target: nil, action: nil)
    private let antigravityBundleButton = NSButton(title: "Расположение Antigravity…", target: nil, action: nil)
    private let statusButton = WizardPrimaryButton(title: "Проверить снова", target: nil, action: nil)
    private let applyButton = WizardPrimaryButton(title: "Продолжить", target: nil, action: nil)
    private let pairButton = NSButton(title: "Повторить подключение Excel…", target: nil, action: nil)
    private let approveButton = WizardPrimaryButton(title: "Настроить", target: nil, action: nil)
    private let declineButton = NSButton(title: "Назад", target: nil, action: nil)
    private let cancelButton = NSButton(title: "Остановить проверку", target: nil, action: nil)
    private let trustAcknowledgement = NSButton(checkboxWithTitle: "Не менять доверие параллельно", target: nil, action: nil)
    private let detailsButton = NSButton(title: "Подробности", target: nil, action: nil)
    private let diagnosticButton = NSButton(title: "Сохранить диагностику…", target: nil, action: nil)
    private let diagnosticRefreshButton = NSButton(title: "Подробная проверка", target: nil, action: nil)
    private let openExcelButton = WizardPrimaryButton(title: "Открыть Excel", target: nil, action: nil)
    private let technicalLabel = NSTextField(wrappingLabelWithString: "")
    private let diagnosticLog = WizardDiagnosticLog()
    private var detailsVisible = false
    private var startConsent: [WizardClient]?
    private var pairConsent = false
    private var missingManifestConsent: String?
    private var checkingRestoredManifest = false
    private var serviceRestartConsent: String?
    private var checkingServiceUpdate = false
#if WIZARD_BRIDGE_FIXTURE
    private var fixtureExcelProcessTokens: Set<String> = ["fixture-excel"]
#endif
    private var pollDate = Date.distantPast
    private var backgroundRead = false
    private var options = WizardDiscoveryOptions()
    private var inventoryValidated = false
    private var activeAction: WizardAction?
    private var advancedVisible = false
    private var closeWhenDrained = false
    private var clientScroll: NSScrollView?
    private var contentStack: NSStackView?

    init(executable: Result<WizardExecutable, WizardExecutableError>, startDiscovery: Bool = true, discoveryOptions: WizardDiscoveryOptions? = nil) {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 666, height: 720), styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        window.title = "Excel MCP — настройка"
        window.minSize = NSSize(width: 620, height: 500)
        window.titleVisibility = .hidden; window.titlebarAppearsTransparent = true
        window.isReleasedWhenClosed = false
        window.appearance = NSAppearance(named: .darkAqua)
        window.backgroundColor = WizardPalette.background
        super.init(window: window)
        window.delegate = self
        buildContent(window)
        switch executable {
        case .success(let executable):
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
                if case .finished = event { self.startConsent = nil; self.pairConsent = false }
                if case .finished = event, self.backgroundRead && self.presentation.excelConnected { self.diagnosticLog.record(.finished, action: .status) }
                if case .finished(let code) = event {
                    let serviceUpdated = code == 0 && self.checkingServiceUpdate && self.activeAction == .repair && self.presentation.maintenance?.stage == "resource-step-completed-reevaluate" && self.presentation.maintenance?.completedSteps == ["restart-service"]
                    self.serviceRestartConsent = nil; self.checkingServiceUpdate = false
                    if serviceUpdated || code == 0 && (self.activeAction == .apply || self.activeAction == .pair) && self.presentation.page == .activation {
                        self.presentation.requireExcelRestart(processes: self.excelProcesses())
                    }
                    let recheck = code == 0 && self.checkingRestoredManifest && self.activeAction == .repair && self.presentation.maintenance?.stage == "resource-step-completed-reevaluate" && self.presentation.maintenance?.completedSteps == ["missing-manifest"]
                    if recheck { self.presentation.requireExcelRestart(processes: self.excelProcesses()) }
                    self.missingManifestConsent = nil; self.checkingRestoredManifest = false
                    self.render()
                    if (recheck || serviceUpdated) && !self.closeWhenDrained { self.start(.status) }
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
                if (self.presentation.page == .activation && !self.presentation.invitationExpired || self.presentation.page == .status && self.presentation.excelConnected),
                   self.bridge?.isRunning == false, Date().timeIntervalSince(self.pollDate) >= 10 {
                    self.pollDate = Date(); self.start(.status, background: true)
                }
            }
        }
    }

    required init?(coder: NSCoder) { nil }

    private func buildContent(_ window: NSWindow) {
        window.contentView?.wantsLayer = true
        window.contentView?.layer?.backgroundColor = WizardPalette.background.cgColor
        headline.font = .systemFont(ofSize: 26, weight: .medium)
        headline.textColor = WizardPalette.text
        detail.font = .systemFont(ofSize: 13); detail.textColor = WizardPalette.muted
        eyebrow.font = .systemFont(ofSize: 12); eyebrow.textColor = WizardPalette.muted
        actionNote.font = .systemFont(ofSize: 11); actionNote.textColor = WizardPalette.muted; actionNote.alignment = .center
        footerLabel.font = .systemFont(ofSize: 11); footerLabel.textColor = WizardPalette.muted
        footerIcon.image = NSImage(systemSymbolName: "checkmark.shield", accessibilityDescription: nil)
        footerIcon.contentTintColor = WizardPalette.muted
        footerIcon.widthAnchor.constraint(equalToConstant: 13).isActive = true
        footerIcon.heightAnchor.constraint(equalToConstant: 13).isActive = true
        headline.maximumNumberOfLines = 0
        detail.maximumNumberOfLines = 0
        detail.setContentCompressionResistancePriority(.required, for: .vertical)
        progress.style = .spinning; progress.controlSize = .small; progress.isDisplayedWhenStopped = false
        progress.setAccessibilityLabel("Выполняется проверка setup")
        let heading = NSStackView(views: [headline, progress]); heading.orientation = .horizontal
        heading.alignment = .centerY; heading.spacing = 12
        clientsBox.orientation = .vertical; clientsBox.alignment = .leading; clientsBox.spacing = 16
        for (index, button) in clientButtons.enumerated() {
            button.target = self; button.action = #selector(clientSelectionChanged)
            button.setAccessibilityLabel(button.title + " — цель настройки")
            clientDescriptions[index].font = .systemFont(ofSize: 12); clientDescriptions[index].textColor = .secondaryLabelColor
            clientDescriptions[index].maximumNumberOfLines = 0
            let description = clientDescriptions[index]
            let descriptionBox = NSView(); description.translatesAutoresizingMaskIntoConstraints = false
            descriptionBox.addSubview(description)
            let row = NSStackView(views: [button, descriptionBox]); row.orientation = .vertical; row.alignment = .leading; row.spacing = 3
            clientsBox.addArrangedSubview(row)
            NSLayoutConstraint.activate([row.widthAnchor.constraint(equalTo: clientsBox.widthAnchor), descriptionBox.widthAnchor.constraint(equalTo: row.widthAnchor), description.leadingAnchor.constraint(equalTo: descriptionBox.leadingAnchor, constant: 22), description.trailingAnchor.constraint(equalTo: descriptionBox.trailingAnchor), description.topAnchor.constraint(equalTo: descriptionBox.topAnchor), description.bottomAnchor.constraint(equalTo: descriptionBox.bottomAnchor)])
        }
        previewBox.orientation = .vertical; previewBox.alignment = .leading; previewBox.spacing = 10
        statusBox.orientation = .vertical; statusBox.alignment = .leading; statusBox.spacing = 14
        advancedBox.orientation = .vertical; advancedBox.alignment = .leading; advancedBox.spacing = 8
        for button in [codexProfileButton, claudeProfileButton, claudeExecutableButton, geminiProfileButton, geminiExecutableButton, antigravityProfileButton, antigravityBundleButton] { advancedBox.addArrangedSubview(button) }
        advancedButton.target = self; advancedButton.action = #selector(toggleAdvanced)
        codexProfileButton.target = self; codexProfileButton.action = #selector(chooseCodexProfile)
        claudeProfileButton.target = self; claudeProfileButton.action = #selector(chooseClaudeProfile)
        claudeExecutableButton.target = self; claudeExecutableButton.action = #selector(chooseClaudeExecutable)
        geminiProfileButton.target = self; geminiProfileButton.action = #selector(chooseGeminiProfile)
        geminiExecutableButton.target = self; geminiExecutableButton.action = #selector(chooseGeminiExecutable)
        antigravityProfileButton.target = self; antigravityProfileButton.action = #selector(chooseAntigravityProfile)
        antigravityBundleButton.target = self; antigravityBundleButton.action = #selector(chooseAntigravityBundle)
        let readOnly = NSStackView(views: [statusButton, applyButton]); readOnly.orientation = .horizontal; readOnly.spacing = 8
        let choices = NSStackView(views: [approveButton, declineButton, cancelButton]); choices.orientation = .horizontal; choices.spacing = 8
        statusButton.target = self; statusButton.action = #selector(primaryStatusAction)
        applyButton.target = self; applyButton.action = #selector(applyClients)
        pairButton.target = self; pairButton.action = #selector(pairExcel)
        addClientButton.target = self; addClientButton.action = #selector(addClients)
        repairButton.target = self; repairButton.action = #selector(repairInstallation)
        uninstallButton.target = self; uninstallButton.action = #selector(uninstallInstallation)
        resourceChoices.orientation = .vertical; resourceChoices.alignment = .leading; resourceChoices.spacing = 8
        for button in eraseAcknowledgements { button.target = self; button.action = #selector(trustAcknowledgementChanged); button.setAccessibilityLabel(button.title) }
        eraseRequest.setAccessibilityHelp("По умолчанию recovery сохраняется. Этот флажок лишь запрашивает отдельный предпросмотр; удаление потребует нового согласия на три последствия.")
        approveButton.target = self; approveButton.action = #selector(approve)
        declineButton.target = self; declineButton.action = #selector(decline)
        cancelButton.target = self; cancelButton.action = #selector(cancel)
        cancelButton.keyEquivalent = "\u{1b}"
        detailsButton.target = self; detailsButton.action = #selector(toggleDetails)
        detailsButton.isBordered = false
        detailsButton.font = .systemFont(ofSize: NSFont.smallSystemFontSize)
        detailsButton.contentTintColor = .secondaryLabelColor
        detailsButton.imagePosition = .imageLeading
        detailsButton.setAccessibilityHelp("Развернуть или свернуть дополнительные настройки и диагностику")
        diagnosticButton.target = self; diagnosticButton.action = #selector(saveDiagnostics)
        diagnosticRefreshButton.target = self; diagnosticRefreshButton.action = #selector(detailedStatus)
        openExcelButton.target = self; openExcelButton.action = #selector(openExcel)
        applyButton.bezelColor = .controlAccentColor
        technicalLabel.maximumNumberOfLines = 0
        trustAcknowledgement.target = self; trustAcknowledgement.action = #selector(trustAcknowledgementChanged)
        trustAcknowledgement.setAccessibilityLabel("Не буду параллельно менять доверие этому сертификату во время системной авторизации")
        let footer = NSStackView(views: [footerIcon, footerLabel]); footer.orientation = .horizontal; footer.spacing = 7; footer.alignment = .centerY
        let maintenanceActions = NSStackView(views: [repairButton, uninstallButton]); maintenanceActions.orientation = .horizontal; maintenanceActions.spacing = 8
        let content = NSStackView()
        content.setViews([eyebrow, heading, detail, connectionView, prerequisites, clientsBox, statusBox, openExcelButton, readOnly, pairButton, choices, actionNote, detailsButton, technicalLabel, diagnosticRefreshButton, diagnosticButton, advancedButton, advancedBox, previewBox, resourceChoices, trustAcknowledgement] + eraseAcknowledgements + [addClientButton, maintenanceActions, eraseRequest, footer], in: .top)
        content.orientation = .vertical; content.alignment = .leading; content.spacing = 18
        content.setHuggingPriority(.defaultHigh, for: .vertical)
        content.translatesAutoresizingMaskIntoConstraints = false
        let document = WizardScrollDocument(); document.translatesAutoresizingMaskIntoConstraints = false
        document.addSubview(content)
        let scroll = NSScrollView(); scroll.hasVerticalScroller = true; scroll.drawsBackground = false; scroll.documentView = document
        clientScroll = scroll; contentStack = content
        let stepRows = zip(stepMarks, stepLabels).enumerated().map { index, pair -> NSStackView in
            let (mark, label) = pair
            let surface = stepMarkSurfaces[index]
            mark.alignment = .center; mark.font = .systemFont(ofSize: 11)
            surface.wantsLayer = true; surface.layer?.cornerRadius = 8.5
            surface.widthAnchor.constraint(equalToConstant: 17).isActive = true
            surface.heightAnchor.constraint(equalToConstant: 17).isActive = true
            mark.translatesAutoresizingMaskIntoConstraints = false; mark.setAccessibilityElement(false)
            surface.addSubview(mark)
            NSLayoutConstraint.activate([mark.centerXAnchor.constraint(equalTo: surface.centerXAnchor), mark.centerYAnchor.constraint(equalTo: surface.centerYAnchor)])
            label.widthAnchor.constraint(equalToConstant: 79).isActive = true
            let row = NSStackView(views: [surface, label]); row.orientation = .horizontal; row.alignment = .top; row.spacing = 9
            return row
        }
        let sidebar = NSStackView(views: stepRows); sidebar.orientation = .vertical; sidebar.alignment = .leading; sidebar.spacing = 28
        let sidebarSurface = WizardSidebarSurface(); sidebarSurface.translatesAutoresizingMaskIntoConstraints = false
        sidebar.translatesAutoresizingMaskIntoConstraints = false; sidebarSurface.addSubview(sidebar)
        NSLayoutConstraint.activate([sidebar.leadingAnchor.constraint(equalTo: sidebarSurface.leadingAnchor, constant: 20), sidebar.topAnchor.constraint(equalTo: sidebarSurface.topAnchor, constant: 34), sidebar.trailingAnchor.constraint(lessThanOrEqualTo: sidebarSurface.trailingAnchor, constant: -12)])
        let outer = NSStackView(views: [sidebarSurface, scroll]); outer.orientation = .horizontal; outer.alignment = .top; outer.spacing = 0
        outer.translatesAutoresizingMaskIntoConstraints = false; scroll.translatesAutoresizingMaskIntoConstraints = false
        let chrome = NSView(); chrome.translatesAutoresizingMaskIntoConstraints = false; chrome.wantsLayer = true; chrome.layer?.backgroundColor = WizardPalette.color(0x2e2e26).cgColor
        let brandTitle = NSTextField(labelWithString: "Excel MCP"); brandTitle.font = .systemFont(ofSize: 12, weight: .medium); brandTitle.textColor = WizardPalette.text
        let caption = NSTextField(labelWithString: "Настройка"); caption.font = .systemFont(ofSize: 11); caption.textColor = WizardPalette.muted
        for label in [brandTitle, caption] { label.translatesAutoresizingMaskIntoConstraints = false; chrome.addSubview(label) }
        NSLayoutConstraint.activate([brandTitle.centerXAnchor.constraint(equalTo: chrome.centerXAnchor), brandTitle.centerYAnchor.constraint(equalTo: chrome.centerYAnchor), caption.trailingAnchor.constraint(equalTo: chrome.trailingAnchor, constant: -18), caption.centerYAnchor.constraint(equalTo: chrome.centerYAnchor)])
        window.contentView?.addSubview(chrome); window.contentView?.addSubview(outer)
        if let parent = window.contentView {
            let naturalHeight = document.heightAnchor.constraint(equalTo: content.heightAnchor, constant: 67)
            naturalHeight.priority = .fittingSizeCompression
            NSLayoutConstraint.activate([
                chrome.leadingAnchor.constraint(equalTo: parent.leadingAnchor), chrome.trailingAnchor.constraint(equalTo: parent.trailingAnchor), chrome.topAnchor.constraint(equalTo: parent.topAnchor), chrome.heightAnchor.constraint(equalToConstant: 50),
                outer.leadingAnchor.constraint(equalTo: parent.leadingAnchor), outer.trailingAnchor.constraint(equalTo: parent.trailingAnchor), outer.topAnchor.constraint(equalTo: chrome.bottomAnchor), outer.bottomAnchor.constraint(equalTo: parent.bottomAnchor),
                sidebarSurface.widthAnchor.constraint(equalToConstant: 137), sidebarSurface.heightAnchor.constraint(equalTo: outer.heightAnchor), scroll.heightAnchor.constraint(equalTo: outer.heightAnchor),
                document.topAnchor.constraint(equalTo: scroll.contentView.topAnchor), document.leadingAnchor.constraint(equalTo: scroll.contentView.leadingAnchor), document.widthAnchor.constraint(equalTo: scroll.contentView.widthAnchor), document.heightAnchor.constraint(greaterThanOrEqualTo: scroll.contentView.heightAnchor), naturalHeight,
                content.topAnchor.constraint(equalTo: document.topAnchor, constant: 42), content.leadingAnchor.constraint(equalTo: document.leadingAnchor, constant: 30), content.trailingAnchor.constraint(lessThanOrEqualTo: document.trailingAnchor, constant: -30), content.bottomAnchor.constraint(lessThanOrEqualTo: document.bottomAnchor, constant: -25),
                heading.widthAnchor.constraint(equalTo: content.widthAnchor), detail.widthAnchor.constraint(equalTo: content.widthAnchor), prerequisites.widthAnchor.constraint(equalTo: content.widthAnchor), clientsBox.widthAnchor.constraint(equalTo: content.widthAnchor), previewBox.widthAnchor.constraint(equalTo: content.widthAnchor), actionNote.widthAnchor.constraint(equalTo: content.widthAnchor), footer.widthAnchor.constraint(equalTo: content.widthAnchor),
                readOnly.widthAnchor.constraint(equalTo: content.widthAnchor), statusButton.widthAnchor.constraint(equalTo: content.widthAnchor), applyButton.widthAnchor.constraint(equalTo: content.widthAnchor), openExcelButton.widthAnchor.constraint(equalTo: content.widthAnchor)
            ])
        }
        window.initialFirstResponder = clientButtons.first
        statusBox.widthAnchor.constraint(equalTo: content.widthAnchor).isActive = true
        statusMinimum = statusBox.heightAnchor.constraint(greaterThanOrEqualToConstant: 21)
        detailsButton.heightAnchor.constraint(greaterThanOrEqualToConstant: 28).isActive = true
        resourceChoices.widthAnchor.constraint(equalTo: content.widthAnchor).isActive = true
        technicalLabel.widthAnchor.constraint(equalTo: content.widthAnchor).isActive = true
        // Keep a readable column in large windows while allowing narrow layouts.
        content.widthAnchor.constraint(lessThanOrEqualToConstant: 520).isActive = true
        let preferredWidth = content.widthAnchor.constraint(equalTo: document.widthAnchor, constant: -60)
        preferredWidth.priority = .defaultHigh; preferredWidth.isActive = true
        connectionView.widthAnchor.constraint(equalTo: content.widthAnchor).isActive = true
        connectionView.heightAnchor.constraint(equalToConstant: 89).isActive = true
        headingMinimum = heading.heightAnchor.constraint(greaterThanOrEqualToConstant: 83)
        detailMinimum = detail.heightAnchor.constraint(greaterThanOrEqualToConstant: 65)
        content.setCustomSpacing(12, after: eyebrow)
        content.setCustomSpacing(17, after: heading)
        content.setCustomSpacing(32, after: detail)
        content.setCustomSpacing(20, after: connectionView)
        content.setCustomSpacing(26, after: statusBox)
        for view in [openExcelButton, readOnly, pairButton, choices] { content.setCustomSpacing(12, after: view) }
        content.setCustomSpacing(18, after: actionNote)
        content.setCustomSpacing(26, after: detailsButton)
        for button in eraseAcknowledgements {
            button.widthAnchor.constraint(equalTo: content.widthAnchor).isActive = true
            button.heightAnchor.constraint(greaterThanOrEqualToConstant: 42).isActive = true
            button.cell?.wraps = true; button.cell?.isScrollable = false
        }
    }

    private var selectedClients: [WizardClient] { zip(WizardClient.allCases, clientButtons).compactMap { $0.1.state == .on ? $0.0 : nil } }
    private func start(_ action: WizardAction, resource: WizardResourceSelector? = nil, background: Bool = false, probe: Bool = false) {
        guard let bridge else { return }
        do {
            let clients = [.pair, .repair, .uninstall].contains(action) ? [] : action == .status ? WizardClient.allCases.filter { !options.invalid($0) } : selectedClients
            try bridge.start(action: action, clients: clients, options: options, streamProgress: action == .apply, resource: resource, requestErase: action == .uninstall && eraseRequest.state == .on, probeManagedCommand: probe)
            activeAction = action
            if action == .status { inventoryValidated = false }
            presentation.begin(action, background: background)
            backgroundRead = background
            if !background { diagnosticLog.record(.started, action: action) }
        } catch {
            startConsent = nil; pairConsent = false; missingManifestConsent = nil; checkingRestoredManifest = false; serviceRestartConsent = nil; checkingServiceUpdate = false
            let failure = (error as? WizardBridgeFailure) ?? .launch
            diagnosticLog.record(.failed, action: action, failure: failure)
            presentation.failure(failure)
        }
        render()
    }

    @objc private func checkStatus() { start(.status) }
    @objc private func detailedStatus() { start(.status, probe: true) }
    @objc private func primaryStatusAction() {
        if presentation.serviceUpdateRequired {
            guard bridge?.isRunning == false, let installation = presentation.report?.installationID else { return }
            serviceRestartConsent = installation
            start(.repair, resource: WizardResourceSelector(operation: "restart-service", client: nil, effectID: nil, historicalGeneration: nil))
        }
        else if presentation.manifestMissing {
            guard bridge?.isRunning == false, let installation = presentation.report?.installationID else { return }
            missingManifestConsent = installation
            start(.repair, resource: WizardResourceSelector(operation: "missing-manifest", client: nil, effectID: nil, historicalGeneration: nil))
        }
        else if presentation.needsReview { saveDiagnostics() }
        else if presentation.excelConnected { window?.performClose(nil) }
        else { checkStatus() }
    }
    @objc private func applyClients() { guard canContinue else { return }; startConsent = selectedClients; start(.apply) }
    @objc private func pairExcel() { pairConsent = true; start(.pair) }
    @objc private func addClients() { presentation.showClients(); render() }
    @objc private func repairInstallation() { start(.repair) }
    @objc private func uninstallInstallation() { start(.uninstall) }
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
    @objc private func toggleAdvanced() { advancedVisible.toggle(); render() }
    @objc private func toggleDetails() { detailsVisible.toggle(); render() }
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
    @objc private func saveDiagnostics() {
        guard let window, let data = try? diagnosticLog.export() else { return }
        let panel = NSSavePanel(); panel.allowedContentTypes = [.json]; panel.nameFieldStringValue = "Excel-MCP-diagnostics.json"
        panel.beginSheetModal(for: window) { [weak self] response in
            guard response == .OK, let url = panel.url else { return }
            do {
                try data.write(to: url, options: .atomic)
                try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
                self?.diagnosticLog.record(.exported)
            } catch { self?.diagnosticLog.record(.exportFailed) }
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

    private var canContinue: Bool {
        guard inventoryValidated, let inventory = presentation.inventory, inventory.prerequisitesAvailable else { return false }
        return selectedClients.allSatisfy { client in !options.invalid(client) && inventory.clients.first(where: { $0.client == client })?.available == true }
    }

    @objc private func chooseCodexProfile() { chooseProfile(.codex) }
    @objc private func chooseClaudeProfile() { chooseProfile(.claudeCode) }
    private func chooseProfile(_ client: WizardClient) {
        guard bridge?.isRunning == false, let window else { return }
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
        guard bridge?.isRunning == false, let window else { return }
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
        guard bridge?.isRunning == false, let window else { return }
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
        case "confirm-executable": return "CLI не найден или не подтверждён — укажите расположение"
        case "profile-review": return "Подтвердите активный профиль в дополнительных настройках"
        case "client-config-review": return "Конфигурация требует проверки; небезопасная или изменённая запись не перезаписывается"
        case "ambiguous-location": return "Найдено несколько расположений — требуется проверка"
        case "move-application": return "Переместите Excel MCP.app в Applications и откройте снова"
        case "reconcile-effects": return "Есть незавершённые эффекты — требуется resource-level repair"
        case "application-location-conflict": return "Расположение приложения не совпадает с существующей установкой"
        default: return "Ресурс не прошёл безопасную проверку; изменения недоступны"
        }
    }

    private func renderPreview() {
        for view in previewBox.arrangedSubviews { previewBox.removeArrangedSubview(view); view.removeFromSuperview() }
        guard presentation.page == .changes, let plan = presentation.currentPreview else { previewBox.isHidden = true; return }
        previewBox.isHidden = false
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
        let directories = plan.discovery.clients.flatMap(\.directories)
        for text in effects + directories.map({ "Создать необходимый каталог: " + $0 }) + ["План действителен до (UTC): " + plan.expiresAt] {
            let label = NSTextField(wrappingLabelWithString: text); label.maximumNumberOfLines = 0
            previewBox.addArrangedSubview(label); label.widthAnchor.constraint(equalTo: previewBox.widthAnchor).isActive = true
        }
    }

    private func render() {
        presentation.observeExcelProcesses(excelProcesses())
        headline.stringValue = presentation.title; detail.stringValue = presentation.detail
        let running = bridge?.isRunning ?? false
        let connectionResult = ["Готово", "Подключите Excel", "Надстройка Excel отсутствует", "Приглашение истекло — повторите подключение Excel"].contains(presentation.title)
        let showConnection = (connectionResult && [.activation, .status].contains(presentation.page) && presentation.hasInstallation && presentation.maintenance == nil) || missingManifestConsent != nil || checkingRestoredManifest
        connectionView.isHidden = !showConnection
        connectionView.update(!showConnection ? .waiting : presentation.needsReview ? .attention : presentation.excelConnected ? .connected : running ? .connecting : .waiting)
        headingMinimum?.isActive = showConnection
        detailMinimum?.isActive = showConnection
        eyebrow.stringValue = "Настройка на этом Mac"
        actionNote.isHidden = !showConnection
        footerIcon.isHidden = !showConnection
        footerLabel.stringValue = showConnection ? "Подключение на этом Mac" : "Тестовая сборка Excel MCP. Подробности и диагностика доступны ниже."
        if connectionResult && showConnection && !presentation.needsReview && !presentation.invitationExpired {
            eyebrow.stringValue = presentation.excelConnected ? "Подключение завершено" : "Остался один шаг"
            headline.stringValue = presentation.excelConnected ? "Ваша книга\nна связи" : presentation.excelActivationStep == .closeExcel ? "Перезапустите\nExcel" : presentation.excelActivationStep == .openExcel ? "Откройте\nExcel" : "Откройте\nExcel MCP"
            detail.stringValue = presentation.excelConnected ? "Excel подключён. Можно вернуться к помощнику и продолжить работу с книгой." : presentation.detail
        } else if presentation.manifestMissing {
            eyebrow.stringValue = "Надстройка Excel отсутствует"
            headline.stringValue = "Добавим\nнадстройку Excel"
            detail.stringValue = "Продолжите настройку. Мастер добавит надстройку и проверит связь с Excel."
        }
        if presentation.serviceUpdateRequired {
            eyebrow.stringValue = "Доступно обновление"
            headline.stringValue = "Обновим\nподключение Excel"
            detail.stringValue = "Работает предыдущая версия службы. Мастер обновит её и проверит новую панель и иконку."
        }
        actionNote.stringValue = presentation.excelConnected ? "Если помощник ещё не видит Excel, перезапустите его.\nСначала сохраните свою работу." : presentation.manifestMissing ? "Сохранённые ключи и настройки приложений сохранятся." : "Главная → Надстройки → Excel MCP\nСохраните книги перед перезапуском Excel."
        let titleStyle = NSMutableParagraphStyle(); titleStyle.lineBreakMode = .byWordWrapping
        titleStyle.minimumLineHeight = showConnection ? 41.4 : 31
        titleStyle.maximumLineHeight = showConnection ? 41.4 : 31
        headline.attributedStringValue = NSAttributedString(string: headline.stringValue, attributes: [.font: NSFont.systemFont(ofSize: showConnection ? 36 : 26, weight: .medium), .foregroundColor: WizardPalette.text, .kern: showConnection ? -1.26 : -0.5, .paragraphStyle: titleStyle])
        let paragraph = NSMutableParagraphStyle(); paragraph.lineBreakMode = .byWordWrapping; paragraph.minimumLineHeight = 21.45; paragraph.maximumLineHeight = 21.45
        detail.attributedStringValue = NSAttributedString(string: detail.stringValue, attributes: [.font: NSFont.systemFont(ofSize: 13), .foregroundColor: WizardPalette.muted, .paragraphStyle: paragraph])
        let noteStyle = NSMutableParagraphStyle(); noteStyle.alignment = .center; noteStyle.lineBreakMode = .byWordWrapping; noteStyle.minimumLineHeight = 18.15; noteStyle.maximumLineHeight = 18.15
        actionNote.attributedStringValue = NSAttributedString(string: actionNote.stringValue, attributes: [.font: NSFont.systemFont(ofSize: 11), .foregroundColor: WizardPalette.muted, .paragraphStyle: noteStyle])
        for (index, client) in WizardClient.allCases.enumerated() {
            let found = inventoryValidated ? presentation.inventory?.clients.first(where: { $0.client == client }) : nil
            let available = found?.available == true && !options.invalid(client)
            clientButtons[index].isEnabled = !running && bridge != nil && (available || clientButtons[index].state == .on)
            clientDescriptions[index].stringValue = options.invalid(client) ? "Нужно уточнить расположение настроек" : found.map {
                let message = $0.available ? "Готово к настройке" : $0.application.present ? "Нужно проверить настройки приложения" : "Приложение не найдено"
                return message + (detailsVisible ? "\n" + issueText($0.issue ?? $0.application.issue) + ($0.configPath.map { "\n" + $0 } ?? "") : "")
            } ?? "Ищем приложение…"
            clientButtons[index].superview?.isHidden = !detailsVisible && inventoryValidated && found?.application.present == false && clientButtons[index].state != .on
        }
        let onClients = presentation.page == .clients
        clientsBox.isHidden = !onClients || bridge == nil; advancedButton.isHidden = !onClients || !detailsVisible || bridge == nil; advancedBox.isHidden = !onClients || !advancedVisible || !detailsVisible || bridge == nil
        prerequisites.isHidden = !onClients || bridge == nil
        if inventoryValidated, let inventory = presentation.inventory {
            prerequisites.stringValue = inventory.excel.available ? "Microsoft Excel найден" : "Не удалось найти Microsoft Excel. Установите Excel и проверьте снова."
            if !inventory.application.available {
                prerequisites.stringValue += inventory.application.issue == "move-application" ? "\nПереместите Excel MCP.app в Applications и откройте снова." : "\nНе удалось проверить приложение Excel MCP. Откройте целый пакет приложения из Applications."
            }
            if detailsVisible { prerequisites.stringValue += "\nExcel MCP: " + issueText(inventory.application.issue) + (inventory.privateIssue.map { "\nУстановка: " + issueText($0) } ?? "") }
        } else { prerequisites.stringValue = "Проверяем установленные приложения…" }
        statusButton.isEnabled = !running && bridge != nil
        applyButton.isEnabled = !running && bridge != nil && canContinue
        applyButton.title = "Начать настройку"
        [advancedButton, codexProfileButton, claudeProfileButton, claudeExecutableButton, geminiProfileButton, geminiExecutableButton, antigravityProfileButton, antigravityBundleButton].forEach { $0.isEnabled = !running && bridge != nil }
        applyButton.isHidden = !onClients || !canContinue
        statusButton.isHidden = bridge == nil || onClients && canContinue || running || presentation.canApprove || presentation.page == .activation && !detailsVisible
        statusButton.title = presentation.needsReview ? "Сохранить диагностику" : presentation.excelConnected ? "Готово" : presentation.page == .activation ? "Проверить подключение" : "Проверить снова"
        if presentation.manifestMissing { statusButton.title = "Продолжить настройку" }
        if presentation.serviceUpdateRequired { statusButton.title = "Обновить подключение" }
        statusButton.bezelColor = presentation.excelConnected ? .controlAccentColor : nil
        openExcelButton.isHidden = presentation.page != .activation || presentation.invitationExpired
        openExcelButton.isEnabled = presentation.inventory?.excel.available == true
        openExcelButton.title = presentation.serviceUpdateRequired ? "Обновить подключение" : presentation.excelActivationStep == .closeExcel ? "Сохраните книги и закройте Excel" : presentation.excelActivationStep == .openAddin ? "Показать Excel" : "Открыть Excel"
        openExcelButton.action = presentation.serviceUpdateRequired ? #selector(primaryStatusAction) : #selector(openExcel)
        openExcelButton.isEnabled = !running && bridge != nil && (presentation.serviceUpdateRequired || presentation.inventory?.excel.available == true && presentation.excelActivationStep != .closeExcel)
        openExcelButton.bezelColor = .controlAccentColor
        pairButton.isHidden = !(presentation.page == .activation && presentation.invitationExpired) && !detailsVisible
        pairButton.title = "Обновить подключение Excel"
        pairButton.isEnabled = !running && bridge != nil && (presentation.page == .activation || presentation.hasInstallation)
        addClientButton.isHidden = presentation.page != .status || !detailsVisible
        addClientButton.isEnabled = !running && bridge != nil && inventoryValidated
        let maintenanceAvailable = presentation.page == .status || presentation.page == .clients && presentation.inventory?.privateIssue != nil
        for button in [repairButton, uninstallButton, eraseRequest] { button.isHidden = !maintenanceAvailable || !detailsVisible; button.isEnabled = !running && bridge != nil }
        for (index, label) in stepLabels.enumerated() {
            let current = index == presentation.userStep
            let done = index < presentation.userStep
            let mark = stepMarks[index]
            let surface = stepMarkSurfaces[index]
            mark.stringValue = done ? "✓" : "\(index + 1)"
            mark.textColor = current ? WizardPalette.ink : WizardPalette.muted
            surface.layer?.backgroundColor = current ? WizardPalette.color(0xf4e6bd).cgColor : NSColor.clear.cgColor
            surface.layer?.borderColor = WizardPalette.color(0x515657).cgColor; surface.layer?.borderWidth = current || done ? 0 : 1
            label.textColor = current ? WizardPalette.text : WizardPalette.muted
            label.font = .systemFont(ofSize: 11)
            label.setAccessibilityLabel(label.stringValue + (current ? " — текущий этап" : done ? " — завершён" : " — впереди"))
        }
        renderPreview()
        if presentation.maintenance == nil && !detailsVisible { previewBox.isHidden = true }
        for view in statusBox.arrangedSubviews { statusBox.removeArrangedSubview(view); view.removeFromSuperview() }
        var statuses: [String] = []
        if let p = presentation.progressSnapshot, presentation.page == .setup { statuses.append(p.simpleText) }
        if [.activation, .status].contains(presentation.page), !presentation.needsReview {
            statuses.append(presentation.excelConnected ? "Excel подключён" : presentation.serviceUpdateRequired ? "Новая панель ещё не загружена" : presentation.excelActivationStep == .closeExcel ? "Ждём закрытия Excel" : presentation.excelActivationStep == .openExcel ? "Excel закрыт — можно открыть снова" : "Ждём открытия панели Excel MCP")
            if !showConnection, let report = presentation.report {
                statuses += report.checks.filter { $0.component == "client-config" && $0.state == "configured" }.compactMap { $0.client.map { $0.title + " — настроено" } }
            }
        }
        if showConnection && presentation.manifestMissing { statuses.append("Надстройка ещё не добавлена") }
        if presentation.page == .status, let m = presentation.maintenance { statuses.append(m.summary) }
        if presentation.page == .activation && presentation.invitationExpired { statuses.append("Время первого подключения истекло. Нажмите «Обновить подключение Excel».") }
        technicalLabel.stringValue = ([presentation.technicalDetail] + (presentation.report?.checksForDisplay(selected: selectedClients).map(\.text) ?? []) + [presentation.invitationText ?? "", "Тестовая сборка Excel MCP. Подробности и диагностика не заменяют живую приёмку."]).filter { !$0.isEmpty }.joined(separator: "\n\n")
        technicalLabel.isHidden = !detailsVisible || technicalLabel.stringValue.isEmpty
        diagnosticButton.isHidden = !detailsVisible
        diagnosticRefreshButton.isHidden = !detailsVisible || bridge == nil
        diagnosticRefreshButton.isEnabled = !running && bridge != nil
        detailsButton.image = NSImage(systemSymbolName: detailsVisible ? "chevron.down" : "chevron.right", accessibilityDescription: nil)
        detailsButton.setAccessibilityValue(detailsVisible ? "Развёрнуто" : "Свёрнуто")
        statusBox.isHidden = statuses.isEmpty
        statusMinimum?.isActive = showConnection && !statuses.isEmpty
        for text in statuses {
            let label = NSTextField(wrappingLabelWithString: text); label.maximumNumberOfLines = 0
            label.textColor = WizardPalette.muted; label.font = .systemFont(ofSize: 12)
            if showConnection {
                let tone = presentation.excelConnected ? WizardPalette.success : presentation.manifestMissing ? WizardPalette.color(0xe5bb8b) : WizardPalette.muted
                label.alignment = .center; label.textColor = tone
                let style = NSMutableParagraphStyle(); style.alignment = .center
                let copy = NSMutableAttributedString(string: "●  " + text, attributes: [.font: NSFont.systemFont(ofSize: 12), .foregroundColor: tone, .paragraphStyle: style])
                copy.addAttributes([.font: NSFont.systemFont(ofSize: 6), .baselineOffset: 2], range: NSRange(location: 0, length: 1))
                label.attributedStringValue = copy
            }
            statusBox.addArrangedSubview(label); label.widthAnchor.constraint(equalTo: statusBox.widthAnchor).isActive = true
            label.setAccessibilityLabel(text)
        }
        let separateTrustAcknowledgement = presentation.needsTrustAcknowledgement && presentation.maintenance != nil
        trustAcknowledgement.isHidden = !separateTrustAcknowledgement
        trustAcknowledgement.isEnabled = presentation.needsTrustAcknowledgement && (bridge?.awaitingApproval ?? false)
        let awaiting = presentation.canApprove && (bridge?.awaitingApproval ?? false)
        for button in eraseAcknowledgements { button.isHidden = !presentation.needsRecoveryAcknowledgements; button.isEnabled = awaiting }
        approveButton.isEnabled = awaiting && (!separateTrustAcknowledgement || trustAcknowledgement.state == .on) && (!presentation.needsRecoveryAcknowledgements || eraseAcknowledgements.allSatisfy({ $0.state == .on }))
        declineButton.isEnabled = awaiting // Declining never requires the trust acknowledgement.
        approveButton.title = presentation.maintenance?.kind != nil ? presentation.maintenance!.approvalTitle : presentation.needsTrustAcknowledgement ? "Разрешить" : "Начать настройку"
        approveButton.bezelColor = presentation.needsTrustAcknowledgement && presentation.maintenance == nil ? .controlAccentColor : nil
        declineButton.title = presentation.needsTrustAcknowledgement && presentation.maintenance == nil ? "Запретить и прервать настройку" : "Назад"
        approveButton.isHidden = !awaiting; declineButton.isHidden = !awaiting
        cancelButton.isEnabled = running
        cancelButton.isHidden = !running || awaiting
        statusButton.superview?.isHidden = statusButton.isHidden && applyButton.isHidden
        approveButton.superview?.isHidden = approveButton.isHidden && declineButton.isHidden && cancelButton.isHidden
        repairButton.superview?.isHidden = repairButton.isHidden && uninstallButton.isHidden
        if running && !awaiting { progress.startAnimation(nil) } else { progress.stopAnimation(nil) }
        for view in resourceChoices.arrangedSubviews { resourceChoices.removeArrangedSubview(view); view.removeFromSuperview() }
        if presentation.page == .status {
            for (index, selector) in (presentation.maintenance?.selectors ?? []).enumerated() {
                let button = NSButton(title: selector.title, target: self, action: #selector(repairResource)); button.tag = index; button.isEnabled = !running
                button.setAccessibilityHelp("Получить новый точный план Go. Нажатие не выполняет восстановление без следующего отдельного согласия.")
                resourceChoices.addArrangedSubview(button)
                button.widthAnchor.constraint(equalTo: resourceChoices.widthAnchor).isActive = true
                button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
                button.cell?.wraps = true; button.cell?.isScrollable = false
            }
        }
        resourceChoices.isHidden = resourceChoices.arrangedSubviews.isEmpty || !detailsVisible
        let controls = clientButtons + [detailsButton, diagnosticRefreshButton, diagnosticButton, openExcelButton, advancedButton, codexProfileButton, claudeProfileButton, claudeExecutableButton, geminiProfileButton, geminiExecutableButton, antigravityProfileButton, antigravityBundleButton, trustAcknowledgement] + eraseAcknowledgements + [statusButton, applyButton, addClientButton, pairButton, repairButton, uninstallButton, eraseRequest] + resourceChoices.arrangedSubviews.compactMap { $0 as? NSButton } + [approveButton, declineButton, cancelButton]
        for button in controls { button.contentTintColor = WizardPalette.text; button.font = .systemFont(ofSize: 13) }
        for button in [applyButton, openExcelButton, approveButton, statusButton] {
            button.bezelColor = WizardPalette.primary; button.contentTintColor = WizardPalette.ink
            button.isBordered = false; button.wantsLayer = true; button.layer?.cornerRadius = 9
            button.layer?.backgroundColor = (button.isEnabled ? WizardPalette.primary : WizardPalette.border).cgColor
            button.attributedTitle = NSAttributedString(string: button.title, attributes: [.font: NSFont.systemFont(ofSize: 13, weight: .medium), .foregroundColor: button.isEnabled ? WizardPalette.ink : WizardPalette.muted])
            button.image = NSImage(systemSymbolName: "arrow.up.right", accessibilityDescription: nil)?.withSymbolConfiguration(NSImage.SymbolConfiguration(pointSize: 13, weight: .regular))
            button.imagePosition = .imageTrailing
        }
        detailsButton.contentTintColor = WizardPalette.muted
        detailsButton.font = .systemFont(ofSize: 11)
        for label in clientDescriptions + [prerequisites, technicalLabel] { label.textColor = WizardPalette.muted }
        let visible = controls.filter { !$0.isHiddenOrHasHiddenAncestor && $0.isEnabled }
        for (index, button) in visible.enumerated() { button.nextKeyView = visible[(index + 1) % visible.count]; button.setAccessibilityLabel(button.title) }
        window?.defaultButtonCell = nil // Return must not implicitly approve destructive/trust/erase decisions.
        if let focus = window?.firstResponder as? NSView, focus.isHiddenOrHasHiddenAncestor || !visible.contains(where: { $0 === focus }) { window?.makeFirstResponder(visible.first) }
        if window?.firstResponder === window { window?.makeFirstResponder(visible.first) }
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
    var fixtureCopy: String { eyebrow.stringValue + "\n" + headline.stringValue + "\n" + detail.stringValue + (actionNote.isHidden ? "" : "\n" + actionNote.stringValue) }
    var fixtureHasNativePairRoute: Bool { pairButton.target === self && pairButton.action == #selector(pairExcel) }
    var fixtureStepTitles: [String] { stepLabels.map(\.stringValue) }
    var fixturePrimaryTitle: String { statusButton.title }
    func fixtureRequireExcelRestart() { presentation.requireExcelRestart(processes: excelProcesses()); render() }
    func fixtureObserveExcelProcesses(_ processes: Set<String>) { fixtureExcelProcessTokens = processes; render() }
    func fixturePrimary() { primaryStatusAction() }
    func fixtureStatus(_ frame: WizardFrame) {
        presentation.begin(.status); presentation.consume(.frame(frame)); presentation.consume(.finished(0)); render()
    }
    func fixtureImage(_ path: String) throws {
        guard let view = window?.contentView else { return }
        view.layoutSubtreeIfNeeded()
        guard let image = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { return }
        view.cacheDisplay(in: view.bounds, to: image)
        try image.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
    }
    var fixtureVisualMetrics: [String: Double] {
        guard let parent = window?.contentView, let content = contentStack else { return [:] }
        parent.layoutSubtreeIfNeeded()
        var result = ["windowWidth": Double(parent.bounds.width), "windowHeight": Double(parent.bounds.height)]
        result["markerWidth"] = Double(stepMarkSurfaces[2].bounds.width)
        result["markerHeight"] = Double(stepMarkSurfaces[2].bounds.height)
        for (name, view) in [("column", content as NSView), ("eyebrow", eyebrow), ("heading", headline), ("description", detail), ("connection", connectionView), ("status", statusBox), ("note", actionNote), ("details", detailsButton), ("footer", footerLabel)] {
            let rect = view.convert(view.bounds, to: parent)
            result[name + "X"] = Double(rect.minX); result[name + "Y"] = Double(parent.bounds.height - rect.maxY)
            result[name + "Width"] = Double(rect.width); result[name + "Height"] = Double(rect.height)
        }
        if let button = [openExcelButton, statusButton, applyButton, approveButton].first(where: { !$0.isHiddenOrHasHiddenAncestor }) {
            let rect = button.convert(button.bounds, to: parent)
            result["buttonX"] = Double(rect.minX); result["buttonY"] = Double(parent.bounds.height - rect.maxY)
            result["buttonWidth"] = Double(rect.width); result["buttonHeight"] = Double(rect.height)
        }
        return result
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
    var fixturePreviewText: String { previewBox.arrangedSubviews.compactMap { ($0 as? NSTextField)?.stringValue }.joined(separator: "\n") }
    var fixtureClientText: String { clientDescriptions.map(\.stringValue).joined(separator: "\n") }
    var fixturePrerequisitesText: String { prerequisites.stringValue }
    var fixtureLayoutIsBounded: Bool {
        window?.contentView?.layoutSubtreeIfNeeded()
        guard let parent = detail.superview, parent.bounds.width > 0 else { return false }
        let labels = [detail, prerequisites, headline] + clientDescriptions + previewBox.arrangedSubviews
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
        let top = eyebrow.convert(eyebrow.bounds, to: parent).maxY
        let sidebarTop = stepLabels[0].convert(stepLabels[0].bounds, to: parent).maxY
        let contentTop = content.convert(content.bounds, to: document).minY
        return abs(top - sidebarTop) <= 24 && abs(contentTop - 42) <= 1 && clientButtons.allSatisfy {
            let frame = $0.convert($0.bounds, to: document)
            return frame.minX >= 6 && frame.maxX <= document.bounds.width - 6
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
        return clientsBox.arrangedSubviews.filter { !$0.isHiddenOrHasHiddenAncestor }.allSatisfy { row in
            guard let stack = row as? NSStackView, stack.arrangedSubviews.count == 2 else { return false }
            let button = stack.arrangedSubviews[0], box = stack.arrangedSubviews[1]
            guard let label = box.subviews.first as? NSTextField else { return false }
            let natural = label.cell?.cellSize(forBounds: NSRect(x: 0, y: 0, width: label.bounds.width, height: 10_000)).height ?? 0
            return label.bounds.height <= natural + 6 && row.bounds.height <= button.bounds.height + natural + 12
        }
    }
    func fixtureResizeLarge() { window?.setContentSize(NSSize(width: 1100, height: 1100)) }
    func fixtureResize() { window?.setContentSize(NSSize(width: 740, height: 500)) }
    func fixtureSelect(_ client: WizardClient, selected: Bool) { clientButtons[WizardClient.allCases.firstIndex(of: client)!].state = selected ? .on : .off; render() }
    func fixtureContinue() { applyClients() }
    func fixtureReviewPlan() { startConsent = nil; start(.apply) }
    func fixtureReviewPair() { pairConsent = false; start(.pair) }
    func fixtureDetails() { detailsVisible = true; render() }
    var fixtureTechnicalCopy: String { technicalLabel.stringValue }
    var fixturePermissionButtons: [String] { [approveButton.title, declineButton.title] }
    var fixtureNormalTrustBoxHidden: Bool { trustAcknowledgement.isHidden }
    var fixtureSpinnerRunning: Bool { !progress.isHidden && (bridge?.isRunning ?? false) && !presentation.canApprove }
    var fixturePermissionAccent: Bool { approveButton.bezelColor == WizardPalette.primary }
    var fixtureAutoConsentAvailable: Bool { startConsent != nil || pairConsent }
    var fixtureDiagnosticData: Data { (try? diagnosticLog.export()) ?? Data() }
    func fixtureApprove() { approve() }
    func fixtureDecline() { decline() }
    func fixtureCancel() { cancel() }
    func fixtureAcknowledgeTrust(_ value: Bool) { trustAcknowledgement.state = value ? .on : .off; render() }
    func fixtureSetOptions(_ options: WizardDiscoveryOptions) { self.options = options; checkStatus() }
    var fixtureStatusText: String { statusBox.arrangedSubviews.compactMap { ($0 as? NSTextField)?.stringValue }.joined(separator: "\n") }
    var fixtureResourceCount: Int { resourceChoices.arrangedSubviews.count }
    var fixtureEraseAcknowledgementsVisible: Bool { eraseAcknowledgements.allSatisfy { !$0.isHidden } }
    var fixtureKeyboardCycle: Bool {
        guard let first = [openExcelButton, statusButton, detailsButton].first(where: { !$0.isHiddenOrHasHiddenAncestor && $0.isEnabled }) else { return false }
        var seen = Set<ObjectIdentifier>(); var view: NSView? = first
        while let current = view, !seen.contains(ObjectIdentifier(current)), seen.count < 64 { seen.insert(ObjectIdentifier(current)); view = current.nextKeyView }
        return view === first && seen.count > 1 && window?.defaultButtonCell == nil
    }
    func fixtureRepair() { repairInstallation() }
    func fixtureRepairResource(_ index: Int) { guard resourceChoices.arrangedSubviews.indices.contains(index), let button = resourceChoices.arrangedSubviews[index] as? NSButton else { return }; repairResource(button) }
    func fixtureUninstall(erase: Bool) { eraseRequest.state = erase ? .on : .off; uninstallInstallation() }
    func fixtureAcknowledgeErase(_ index: Int) { eraseAcknowledgements[index].state = .on; render() }
    func fixtureShowClients() { addClients() }
    func fixturePair() { pairExcel() }
    #endif
}
