import AppKit

// The look of the window: a sheet, its selection frame and one green accent.
// Colors follow the light or dark setting of the Mac; nothing here knows setup.
enum WizardPalette {
    private static func color(_ hex: UInt32, _ alpha: CGFloat = 1) -> NSColor {
        NSColor(srgbRed: CGFloat((hex >> 16) & 255) / 255, green: CGFloat((hex >> 8) & 255) / 255, blue: CGFloat(hex & 255) / 255, alpha: alpha)
    }
    private static func pair(_ light: NSColor, _ dark: NSColor) -> NSColor {
        NSColor(name: nil) { $0.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light }
    }
    static let background = pair(color(0xffffff), color(0x1d1f1f)), paper = pair(color(0xffffff), color(0x242727))
    static let raised = pair(color(0xeef1ef), color(0x2e3131)), raisedHover = pair(color(0xe2e7e4), color(0x3a3e3d))
    static let line = pair(color(0xdde2df), color(0xffffff, 0.09)), hover = pair(color(0x1b211e, 0.045), color(0xffffff, 0.05))
    static let text = pair(color(0x1b211e), color(0xeef0ef)), muted = pair(color(0x56605b), color(0xaab0ad))
    static let accent = pair(color(0x107c41), color(0x217a4b)), accentHover = pair(color(0x0c6a37), color(0x28905a)), ink = color(0xffffff)
    static let frame = pair(color(0x107c41), color(0x5dbb85))
    static let ok = pair(color(0x0c6a37), color(0x7fcf9f)), warn = pair(color(0x9a4d00), color(0xe9b06f))
    static let bad = pair(color(0xa8261d), color(0xf2aaa0)), badFill = pair(color(0xffffff), color(0x3b2523)), badLine = pair(color(0xdfb0ab), color(0x80504a))
    static let offFill = pair(color(0xe9edeb), color(0x2e3131)), off = pair(color(0x58635d), color(0xa3a9a6))
    static let head = pair(color(0xf3f5f4), color(0x2c3030)), hot = pair(color(0xd3eadb), color(0x2c4a3a))
}

@MainActor func wizardLabel(_ text: String = "", size: CGFloat = 13, weight: NSFont.Weight = .regular, color: NSColor = WizardPalette.text, wraps: Bool = true) -> NSTextField {
    let label = wraps ? NSTextField(wrappingLabelWithString: text) : NSTextField(labelWithString: text)
    label.font = .systemFont(ofSize: size, weight: weight); label.textColor = color; label.maximumNumberOfLines = wraps ? 0 : 1
    label.isSelectable = false
    if !wraps { label.lineBreakMode = .byTruncatingMiddle }
    return label
}

final class WizardButton: NSButton {
    enum Role { case primary, quiet, danger, tool, more, bug }
    var role: Role { didSet { invalidateIntrinsicContentSize(); needsDisplay = true } }
    /// Long resource steps wrap instead of being cut.
    var wrapWidth: CGFloat? { didSet { invalidateIntrinsicContentSize() } }
    /// Lines the text up with the column it continues.
    var indent: CGFloat = 0 { didSet { needsDisplay = true } }
    override var title: String { didSet { invalidateIntrinsicContentSize(); needsDisplay = true } }
    private var hovered = false { didSet { needsDisplay = true } }
    /// The ring belongs to the keyboard, as in a browser. A focused button
    /// without a ring shows it on the first key instead of acting unseen.
    private static var keyboard = false

    init(_ title: String, role: Role) {
        self.role = role
        super.init(frame: .zero)
        self.title = title; isBordered = false; setButtonType(.momentaryChange); focusRingType = .none
        setContentHuggingPriority(.required, for: .horizontal)
        setContentCompressionResistancePriority(.required, for: .vertical)
    }
    required init?(coder: NSCoder) { nil }

    private var radius: CGFloat { role == .more ? 0 : 6 }
    private var insets: NSSize {
        switch role { case .primary: NSSize(width: 20, height: 10); case .quiet, .danger: NSSize(width: 14, height: 9); case .tool: NSSize(width: 9, height: 7); case .more: NSSize(width: 0, height: 6); case .bug: .zero }
    }
    private var tone: NSColor {
        if !isEnabled { return role == .primary ? WizardPalette.off : WizardPalette.muted.withAlphaComponent(0.6) }
        switch role {
        case .primary: return WizardPalette.ink
        case .quiet: return WizardPalette.text
        case .danger: return WizardPalette.bad
        case .more: return WizardPalette.ok
        case .tool, .bug: return hovered ? WizardPalette.text : WizardPalette.muted
        }
    }
    private var copy: NSAttributedString {
        let style = NSMutableParagraphStyle(); style.lineBreakMode = .byWordWrapping; style.alignment = role == .more || wrapWidth != nil ? .left : .center
        let weight: NSFont.Weight = [.primary, .danger, .more].contains(role) ? .semibold : .regular
        return NSAttributedString(string: title, attributes: [.font: NSFont.systemFont(ofSize: role == .tool ? 12 : 13, weight: weight), .foregroundColor: tone, .paragraphStyle: style])
    }
    private func textSize(_ width: CGFloat) -> NSSize {
        let size = copy.boundingRect(with: NSSize(width: width, height: 10_000), options: [.usesLineFragmentOrigin, .usesFontLeading]).size
        return NSSize(width: ceil(size.width), height: ceil(size.height))
    }
    override var intrinsicContentSize: NSSize {
        if role == .bug { return NSSize(width: 40, height: 40) }
        let text = textSize(wrapWidth.map { $0 - insets.width * 2 } ?? 10_000)
        let minimum: CGFloat = role == .primary ? 40 : role == .tool || role == .more ? 32 : 36
        return NSSize(width: wrapWidth ?? text.width + insets.width * 2, height: max(minimum, text.height + insets.height * 2))
    }
    override func draw(_ dirtyRect: NSRect) {
        let pressed = cell?.isHighlighted == true
        let shape = NSBezierPath(roundedRect: bounds, xRadius: radius, yRadius: radius)
        let fill: NSColor? = switch role {
        case .primary: !isEnabled ? WizardPalette.offFill : hovered || pressed ? WizardPalette.accentHover : WizardPalette.accent
        case .quiet: hovered || pressed ? WizardPalette.raisedHover : WizardPalette.raised
        case .danger: WizardPalette.badFill
        default: hovered || pressed ? WizardPalette.hover : nil
        }
        if let fill { fill.setFill(); shape.fill() }
        if role == .danger {
            (hovered || pressed ? WizardPalette.bad : WizardPalette.badLine).setStroke()
            let edge = NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: radius, yRadius: radius); edge.lineWidth = hovered ? 2 : 1; edge.stroke()
        }
        if role == .bug { drawBug() } else {
            let area = NSRect(x: insets.width + indent, y: 0, width: bounds.width - insets.width * 2 - indent, height: bounds.height), size = textSize(area.width)
            copy.draw(with: NSRect(x: area.minX, y: bounds.midY - size.height / 2, width: area.width, height: size.height), options: [.usesLineFragmentOrigin, .usesFontLeading])
        }
        if Self.keyboard, window?.firstResponder === self {
            WizardPalette.frame.setStroke()
            let ring = NSBezierPath(roundedRect: bounds.insetBy(dx: 1, dy: 1), xRadius: radius, yRadius: radius); ring.lineWidth = 2; ring.stroke()
            if role == .primary { // The frame alone would melt into the green fill.
                WizardPalette.ink.setStroke()
                let inner = NSBezierPath(roundedRect: bounds.insetBy(dx: 3, dy: 3), xRadius: radius - 2, yRadius: radius - 2); inner.lineWidth = 1.5; inner.stroke()
            }
        }
    }
    private func drawBug() {
        let scale: CGFloat = 19.0 / 24, origin = NSPoint(x: bounds.midX - 9.5, y: bounds.midY - 9.5)
        func point(_ x: CGFloat, _ y: CGFloat) -> NSPoint { NSPoint(x: origin.x + x * scale, y: origin.y + y * scale) }
        let path = NSBezierPath(); path.lineWidth = 1.7 * scale; path.lineCapStyle = .round; path.lineJoinStyle = .round
        path.appendRoundedRect(NSRect(origin: point(8, 5.5), size: NSSize(width: 8 * scale, height: 13 * scale)), xRadius: 4 * scale, yRadius: 4 * scale)
        for (a, b) in [((8.8, 7.2), (7, 5)), ((15.2, 7.2), (17, 5)), ((8, 10.5), (4.2, 10.5)), ((19.8, 10.5), (16, 10.5)), ((8, 14.5), (4.2, 14.5)), ((19.8, 14.5), (16, 14.5)), ((9, 17.6), (6.8, 20)), ((15, 17.6), (17.2, 20)), ((12, 10), (12, 18))] as [((CGFloat, CGFloat), (CGFloat, CGFloat))] {
            path.move(to: point(a.0, a.1)); path.line(to: point(b.0, b.1))
        }
        tone.setStroke(); path.stroke()
    }
    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovered = isEnabled }
    override func mouseExited(with event: NSEvent) { hovered = false }
    override func viewDidHide() { super.viewDidHide(); hovered = false }
    override func mouseDown(with event: NSEvent) { Self.keyboard = false; super.mouseDown(with: event) }
    override func keyDown(with event: NSEvent) {
        if !Self.keyboard {
            Self.keyboard = true; needsDisplay = true
            if event.keyCode == 49 { return } // Space
        }
        super.keyDown(with: event)
    }
    override func becomeFirstResponder() -> Bool {
        if NSApp.currentEvent?.type == .keyDown { Self.keyboard = true }
        needsDisplay = true
        return super.becomeFirstResponder()
    }
    override func resignFirstResponder() -> Bool { needsDisplay = true; return super.resignFirstResponder() }
}

private func drawFrame(_ rect: NSRect) {
    WizardPalette.frame.setStroke()
    let path = NSBezierPath(rect: rect.insetBy(dx: 1, dy: 1)); path.lineWidth = 2; path.stroke()
}
private func drawHandle(_ corner: NSPoint, under: NSColor) {
    under.setFill(); NSRect(x: corner.x - 5.5, y: corner.y - 5.5, width: 10, height: 10).fill()
    WizardPalette.frame.setFill(); NSRect(x: corner.x - 4, y: corner.y - 4, width: 7, height: 7).fill()
}

enum WizardConnectionState { case waiting, connected, attention }

/// A piece of a sheet. The selection frame is the connection: solid when a book
/// is connected, running dashes while we wait, none when something is wrong.
@MainActor final class WizardSheetView: NSView {
    private var state = WizardConnectionState.waiting, name = "", moving = false
    private let ants = CAShapeLayer()
    private let columns = ["", "A", "B", "C"], heights: [CGFloat] = [20, 24, 36, 24]
    override var intrinsicContentSize: NSSize { NSSize(width: NSView.noIntrinsicMetric, height: 105) }
    override var isFlipped: Bool { true }
    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true; ants.fillColor = nil; ants.lineWidth = 2; ants.lineDashPattern = [6, 4]; layer?.addSublayer(ants)
        setAccessibilityElement(true); setAccessibilityRole(.image)
    }
    required init?(coder: NSCoder) { nil }
    private var widths: [CGFloat] {
        let middle = min(190, max(80, bounds.width - 128)), side = (bounds.width - 28 - middle) / 2
        return [28, side, middle, side]
    }
    private var cell: NSRect { NSRect(x: widths[0] + widths[1], y: heights[0] + heights[1], width: widths[2] + 1, height: heights[2] + 1) }
    func update(_ value: WizardConnectionState, name: String) {
        state = value; self.name = name
        setAccessibilityLabel(value == .connected ? "Книга на связи: " + name : value == .attention ? "Подключение требует проверки" : "Ожидаем книгу Excel")
        needsDisplay = true; animate()
    }
    override func layout() { super.layout(); animate() }
    override func viewDidChangeEffectiveAppearance() { super.viewDidChangeEffectiveAppearance(); animate() }
    override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); animate() }
    private func animate() {
        moving = state == .waiting && window?.isVisible == true && !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        ants.isHidden = !moving; needsDisplay = true
        guard moving else { ants.removeAllAnimations(); return }
        CATransaction.begin(); CATransaction.setDisableActions(true)
        ants.frame = bounds; ants.path = CGPath(rect: cell.insetBy(dx: 1, dy: 1), transform: nil)
        effectiveAppearance.performAsCurrentDrawingAppearance { ants.strokeColor = WizardPalette.frame.cgColor }
        CATransaction.commit()
        guard ants.animation(forKey: "ants") == nil else { return }
        let march = CABasicAnimation(keyPath: "lineDashPhase"); march.fromValue = 0; march.toValue = -10; march.duration = 0.7; march.repeatCount = .infinity
        ants.add(march, forKey: "ants")
    }
    override func draw(_ dirtyRect: NSRect) {
        let clip = NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: 4, yRadius: 4)
        WizardPalette.paper.setFill(); clip.fill()
        NSGraphicsContext.saveGraphicsState(); clip.addClip()
        let active = state != .attention
        var y: CGFloat = 0
        for (row, height) in heights.enumerated() {
            var x: CGFloat = 0
            for (column, width) in widths.enumerated() {
                let rect = NSRect(x: x, y: y, width: width, height: height)
                if row == 0 || column == 0 {
                    let hot = active && (row == 0 && column == 2 || column == 0 && row == 2)
                    (hot ? WizardPalette.hot : WizardPalette.head).setFill(); rect.fill()
                    let text = NSAttributedString(string: row == 0 ? columns[column] : "\(row)", attributes: [.font: NSFont.systemFont(ofSize: 11), .foregroundColor: hot ? WizardPalette.text : WizardPalette.muted])
                    text.draw(at: NSPoint(x: rect.midX - text.size().width / 2, y: rect.midY - text.size().height / 2))
                }
                WizardPalette.line.setFill()
                if column < 3 { NSRect(x: rect.maxX, y: rect.minY, width: 1, height: height).fill() }
                if row < 3 { NSRect(x: rect.minX, y: rect.maxY, width: width, height: 1).fill() }
                x += width
            }
            y += height
        }
        NSGraphicsContext.restoreGraphicsState()
        WizardPalette.line.setStroke(); clip.lineWidth = 1; clip.stroke()
        let style = NSMutableParagraphStyle(); style.alignment = .center; style.lineBreakMode = .byTruncatingMiddle
        let text = NSAttributedString(string: name, attributes: [.font: NSFont.systemFont(ofSize: 13, weight: active ? .semibold : .regular), .foregroundColor: active ? WizardPalette.text : WizardPalette.muted, .paragraphStyle: style])
        text.draw(with: NSRect(x: cell.minX + 10, y: cell.midY - text.size().height / 2, width: cell.width - 20, height: text.size().height), options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine])
        switch state {
        case .connected: drawFrame(cell); drawHandle(NSPoint(x: cell.maxX, y: cell.maxY), under: WizardPalette.paper)
        case .waiting where !moving:
            WizardPalette.frame.setStroke()
            let path = NSBezierPath(rect: cell.insetBy(dx: 1, dy: 1)); path.lineWidth = 2; path.setLineDash([6, 4], count: 2, phase: 0); path.stroke()
        default: break
        }
    }
}

/// Setup steps are row headers of the same sheet; the current one is selected.
@MainActor final class WizardStepView: NSView {
    private let mark: NSTextField, label: NSTextField, number: Int
    private var current = false
    override var isFlipped: Bool { true }
    init(_ title: String, number: Int) {
        self.number = number
        mark = wizardLabel("\(number)", size: 12, wraps: false); label = wizardLabel(title, size: 12)
        super.init(frame: .zero)
        mark.alignment = .center; mark.setAccessibilityElement(false)
        for view in [mark, label] { view.translatesAutoresizingMaskIntoConstraints = false; addSubview(view) }
        NSLayoutConstraint.activate([mark.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 8), mark.widthAnchor.constraint(equalToConstant: 18), mark.firstBaselineAnchor.constraint(equalTo: label.firstBaselineAnchor),
            label.leadingAnchor.constraint(equalTo: mark.trailingAnchor, constant: 4), label.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -8),
            label.topAnchor.constraint(equalTo: topAnchor, constant: 9), label.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -9)])
    }
    required init?(coder: NSCoder) { nil }
    var title: String { label.stringValue }
    func update(current: Bool, done: Bool) {
        self.current = current
        mark.stringValue = done ? "✓" : "\(number)"; mark.textColor = done ? WizardPalette.ok : current ? WizardPalette.text : WizardPalette.muted
        label.textColor = current ? WizardPalette.text : WizardPalette.muted; label.font = .systemFont(ofSize: 12, weight: current ? .semibold : .regular)
        label.setAccessibilityLabel(title + (current ? " — текущий этап" : done ? " — завершён" : " — впереди"))
        needsDisplay = true
    }
    override func draw(_ dirtyRect: NSRect) {
        guard current else { return }
        drawFrame(NSRect(x: 0, y: 0, width: bounds.width - 3, height: bounds.height - 3))
        drawHandle(NSPoint(x: bounds.maxX - 3, y: bounds.maxY - 3), under: WizardPalette.background)
    }
}

/// A bordered table: rows one under another, a hairline between them.
@MainActor final class WizardTableView: NSStackView {
    override var isFlipped: Bool { true }
    override init(frame: NSRect) {
        super.init(frame: frame)
        orientation = .vertical; alignment = .leading; spacing = 0; edgeInsets = NSEdgeInsets(top: 1, left: 1, bottom: 1, right: 1)
        setHuggingPriority(.required, for: .vertical)
    }
    required init?(coder: NSCoder) { nil }
    func add(_ row: NSView) { addArrangedSubview(row); row.widthAnchor.constraint(equalTo: widthAnchor, constant: -2).isActive = true }
    func clear() { for view in arrangedSubviews { removeArrangedSubview(view); view.removeFromSuperview() } }
    override func layout() { super.layout(); needsDisplay = true }
    override func draw(_ dirtyRect: NSRect) {
        let edge = NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: 4, yRadius: 4)
        WizardPalette.paper.setFill(); edge.fill(); WizardPalette.line.setStroke(); edge.stroke()
        WizardPalette.line.setFill()
        for row in arrangedSubviews.filter({ !$0.isHidden }).dropFirst() { NSRect(x: 1, y: row.frame.minY, width: bounds.width - 2, height: 1).fill() }
    }
}

/// Buttons in a line that continue on the next one when the window is narrow.
@MainActor final class WizardFlowView: NSView {
    private lazy var height = heightAnchor.constraint(equalToConstant: 0)
    override var isFlipped: Bool { true }
    func setButtons(_ buttons: [WizardButton]) {
        for button in buttons { button.translatesAutoresizingMaskIntoConstraints = true; addSubview(button) }
        height.isActive = true
    }
    override func layout() {
        super.layout()
        var x: CGFloat = 0, y: CGFloat = 0, row: CGFloat = 0
        for view in subviews where !view.isHidden {
            let size = view.intrinsicContentSize
            if x > 0 && x + size.width > bounds.width { x = 0; y += row + 2; row = 0 }
            view.frame = NSRect(origin: NSPoint(x: x, y: y), size: size)
            x += size.width + 2; row = max(row, size.height)
        }
        if height.constant != y + row { height.constant = y + row }
    }
}

@MainActor final class WizardFill: NSView {
    enum Edge { case top, bottom, right, box }
    private let edge: Edge
    init(_ edge: Edge) { self.edge = edge; super.init(frame: .zero) }
    required init?(coder: NSCoder) { nil }
    override var isFlipped: Bool { true }
    override func draw(_ dirtyRect: NSRect) {
        WizardPalette.background.setFill(); bounds.fill(); WizardPalette.line.set()
        switch edge {
        case .top: NSRect(x: 0, y: 0, width: bounds.width, height: 1).fill()
        case .bottom: NSRect(x: 0, y: bounds.maxY - 1, width: bounds.width, height: 1).fill()
        case .right: NSRect(x: bounds.maxX - 1, y: 0, width: 1, height: bounds.height).fill()
        case .box: NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: 4, yRadius: 4).stroke()
        }
    }
}
