import AppKit

@MainActor private final class ExcelMCPApplicationDelegate: NSObject, NSApplicationDelegate {
    private var controller: WizardWindowController?
    func applicationDidFinishLaunching(_ notification: Notification) {
        let executable: Result<WizardExecutable, WizardExecutableError>
        do { executable = .success(try WizardExecutable.installed()) }
        catch { executable = .failure((error as? WizardExecutableError) ?? .unsafePackage) }
        guard case .success(let value) = executable else { show(executable); return }
        value.restartService(onlyIfNeeded: true) { [weak self] in self?.show(executable) }
    }
    private func show(_ executable: Result<WizardExecutable, WizardExecutableError>) {
        controller = WizardWindowController(executable: executable)
        controller?.showWindow(nil)
        NSApplication.shared.activate(ignoringOtherApps: true)
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if let window = controller?.window, controller?.windowShouldClose(window) == false { return .terminateCancel }
        return .terminateNow
    }
}

@main struct ExcelMCPMain {
    @MainActor static func main() {
        let application = NSApplication.shared
        let delegate = ExcelMCPApplicationDelegate()
        application.delegate = delegate
        application.setActivationPolicy(.regular)
        let menu = NSMenu()
        let applicationItem = NSMenuItem()
        let applicationMenu = NSMenu(title: "Excel MCP")
        applicationMenu.addItem(withTitle: "Quit Excel MCP", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        applicationItem.submenu = applicationMenu; menu.addItem(applicationItem)
        application.mainMenu = menu
        application.run()
        withExtendedLifetime(delegate) {}
    }
}
