from pathlib import Path
import subprocess, shutil, os
ROOT = Path(__file__).resolve().parents[4]
OUT = Path(__file__).resolve().parents[1]
BUILD = ROOT / '.cache/wizard-screen-export'
BUILD.mkdir(parents=True, exist_ok=True)
for name in ['WizardWire', 'WizardMaintenance', 'WizardExecutable', 'WizardProcessBridge', 'WizardPresentation', 'WizardWindow']:
    source = ROOT / 'native/macos/launcher' / (name + '.swift')
    shutil.copy2(source, OUT / 'source' / (name + '.swift'))
    text = source.read_text()
    if name == 'WizardWindow':
        # Export-only bridge simulation; production source is never changed.
        text = text.replace('let running = bridge?.isRunning ?? false', 'let running = presentation.busy')
        text = text.replace('bridge?.awaitingApproval ?? false', 'presentation.canApprove')
        marker = '    #if WIZARD_BRIDGE_FIXTURE\n'
        helper = '''    func exportBegin(_ action: WizardAction) { expiryTimer?.invalidate(); presentation.begin(action); render() }
    func exportEvent(_ event: WizardBridgeEvent) { presentation.consume(event); inventoryValidated = presentation.inventory != nil; render() }
    func exportApproval(_ allow: Bool) { presentation.approvalSent(approved: allow); render() }
    func exportExpired() { presentation.tick(now: Date(timeIntervalSince1970: 4102444800)); render() }
    func exportOptions(details: Bool, advanced: Bool = false) { detailsVisible = details; advancedVisible = advanced; inventoryValidated = presentation.inventory != nil; render() }
    func exportCapture(_ path: String) throws -> [String: Any] {
        window?.contentView?.layoutSubtreeIfNeeded()
        try fixtureImage(path + ".png")
        if let window, let document = clientScroll?.documentView {
            let original = window.contentView!.bounds.size
            let height = max(original.height, document.bounds.height + 100)
            window.setContentSize(NSSize(width: original.width, height: height))
            window.contentView?.layoutSubtreeIfNeeded()
            try fixtureImage(path + "-full.png")
            window.setContentSize(original)
            window.contentView?.layoutSubtreeIfNeeded()
        }
        var widgets: [[String: Any]] = []
        func visit(_ view: NSView) {
            guard !view.isHiddenOrHasHiddenAncestor else { return }
            if let button = view as? NSButton { widgets.append(["kind": "button", "text": button.title, "enabled": button.isEnabled, "checked": button.state == .on]) }
            else if let field = view as? NSTextField, !field.stringValue.isEmpty { widgets.append(["kind": "text", "text": field.stringValue]) }
            for child in view.subviews { visit(child) }
        }
        if let view = window?.contentView { visit(view) }
        return ["page": String(describing: presentation.page), "userStep": presentation.userStep + 1,
                "title": headline.stringValue, "description": detail.stringValue, "busy": presentation.busy,
                "canApprove": presentation.canApprove, "needsReview": presentation.needsReview,
                "excelConnected": presentation.excelConnected, "widgets": widgets, "metrics": fixtureVisualMetrics]
    }
'''
        assert marker in text
        text = text.replace(marker, marker + helper, 1)
    (BUILD / (name + '.swift')).write_text(text)
for name in ['mac-wizard-setup-ui-test', 'mac-wizard-operations-test', 'mac-wizard-wire-test', 'mac-wizard-visual-fixture']:
    path = ROOT / 'tests/setup' / (name + '.swift')
    shutil.copy2(path, OUT / 'source' / (name + '.swift'))
    (BUILD / (name + '.swift')).write_text(path.read_text().replace('@main struct ', 'struct '))
shutil.copy2(OUT / 'source/ExportScreens.swift', BUILD / 'ExportScreens.swift')
cmd = ['swiftc', '-swift-version', '6', '-D', 'WIZARD_BRIDGE_FIXTURE', '-module-cache-path', str(ROOT / '.cache/swift-module-cache')]
cmd += [str(path) for path in sorted(BUILD.glob('*.swift'))]
cmd += ['-o', str(BUILD / 'export-screens')]
subprocess.run(cmd, cwd=ROOT, check=True)
subprocess.run([str(BUILD / 'export-screens'), str(OUT)], cwd=ROOT, check=True)
