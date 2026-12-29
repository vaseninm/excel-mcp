import Foundation
import Darwin

@main struct WizardPackagePolicyTests {
    static func main() throws {
        precondition(WizardExecutable.fixturePermittedMode(path: "/Applications", mode: S_IFDIR | 0o775, owner: 0, group: 80))
        for path in ["/Applications/Excel MCP.app", "/Users/Fixture/Applications", "/private/Applications", "/Applications/Other"] {
            precondition(!WizardExecutable.fixturePermittedMode(path: path, mode: S_IFDIR | 0o775, owner: 0, group: 80))
        }
        for mode: mode_t in [S_IFDIR | 0o777, S_IFDIR | 0o1777, S_IFDIR | 0o1775, S_IFDIR | 0o2775, S_IFDIR | 0o4775, S_IFREG | 0o775, S_IFLNK | 0o775] {
            precondition(!WizardExecutable.fixturePermittedMode(path: "/Applications", mode: mode, owner: 0, group: 80))
        }
        precondition(!WizardExecutable.fixturePermittedMode(path: "/Applications", mode: S_IFDIR | 0o775, owner: 501, group: 80))
        precondition(!WizardExecutable.fixturePermittedMode(path: "/Applications", mode: S_IFDIR | 0o775, owner: 0, group: 20))
        precondition(!WizardExecutable.fixturePermittedMode(path: "/Applications", mode: S_IFDIR | 0o775, owner: 0, group: 80, last: true))
        precondition(WizardExecutable.fixturePermittedMode(path: "/Users/Fixture/Applications", mode: S_IFDIR | 0o755, owner: 501, group: 20))
        if CommandLine.arguments.dropFirst().first == "--installed-bundle" {
            let executable = try WizardExecutable.fixture(bundle: URL(fileURLWithPath: "/Applications/Excel MCP.app"), home: FileManager.default.homeDirectoryForCurrentUser)
            try executable.validate() // Read-only; no child or setup action.
        }
        print("PASS: exact system Applications policy, negative modes/owners/paths and native package preflight")
    }
}
