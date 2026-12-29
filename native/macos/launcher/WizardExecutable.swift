import Foundation
import Darwin

enum WizardExecutableError: Error { case moveApplication, unsafePackage }

private struct WizardNativeFile: Equatable, Sendable {
    let device: UInt64
    let inode: UInt64
    let mode: UInt16
    let owner: UInt32
    let group: UInt32
    let size: Int64
    let modifiedSeconds: Int64
    let modifiedNanos: Int64
    let changedSeconds: Int64
    let changedNanos: Int64

    init(_ value: stat) {
        device = UInt64(value.st_dev); inode = UInt64(value.st_ino)
        mode = UInt16(value.st_mode); owner = value.st_uid; group = value.st_gid
        size = value.st_size
        modifiedSeconds = Int64(value.st_mtimespec.tv_sec); modifiedNanos = Int64(value.st_mtimespec.tv_nsec)
        changedSeconds = Int64(value.st_ctimespec.tv_sec); changedNanos = Int64(value.st_ctimespec.tv_nsec)
    }
}

// Constructed only from the running bundle/current native home. No URL or
// executable from JSON, a client config, shell or a Go response is executable.
struct WizardExecutable: Sendable {
    let url: URL
    let home: URL
    private let bundle: URL
    private let binaryProof: WizardNativeFile
    private let metadataProof: WizardNativeFile

    static func installed() throws -> WizardExecutable {
        try derive(bundle: Bundle.main.bundleURL, home: FileManager.default.homeDirectoryForCurrentUser)
    }

    #if WIZARD_BRIDGE_FIXTURE
    // Developer-only fixture factory is absent from the production launcher.
    static func fixture(bundle: URL, home: URL) throws -> WizardExecutable {
        try derive(bundle: bundle, home: home)
    }
    static func fixturePermittedMode(path: String, mode: mode_t, owner: uid_t, group: gid_t, last: Bool = false) -> Bool {
        var value = stat(); value.st_mode = mode; value.st_uid = owner; value.st_gid = group
        return permittedMode(value, path: path, last: last)
    }
    #endif

    private static func derive(bundle: URL, home: URL) throws -> WizardExecutable {
        let allowed = ["/Applications/Excel MCP.app", home.path + "/Applications/Excel MCP.app"]
        guard bundle.isFileURL, home.isFileURL, allowed.contains(bundle.path),
              bundle.standardizedFileURL.path == bundle.path, home.standardizedFileURL.path == home.path else {
            throw WizardExecutableError.moveApplication
        }
        let binary = bundle.appendingPathComponent("Contents/MacOS/excel-live-mcp")
        let metadata = bundle.appendingPathComponent("Contents/Info.plist")
        let binaryProof = try inspect(binary, executable: true)
        let metadataProof = try inspect(metadata, executable: false)
        guard metadataProof.size > 0, metadataProof.size <= 65536 else { throw WizardExecutableError.unsafePackage }
        let handle = try FileHandle(forReadingFrom: metadata)
        defer { try? handle.close() }
        guard let data = try handle.read(upToCount: 65537), data.count <= 65536,
              let values = try PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any],
              values["CFBundleIdentifier"] as? String == "local.excel-live-mcp",
              values["CFBundleExecutable"] as? String == "ExcelMCP" else { throw WizardExecutableError.unsafePackage }
        let candidate = WizardExecutable(url: binary, home: home, bundle: bundle, binaryProof: binaryProof, metadataProof: metadataProof)
        try candidate.validate()
        return candidate
    }

    func validate() throws {
        guard try Self.inspect(url, executable: true) == binaryProof,
              try Self.inspect(bundle.appendingPathComponent("Contents/Info.plist"), executable: false) == metadataProof else {
            throw WizardExecutableError.unsafePackage
        }
    }

    // Gives this installation's service a fresh process. When the app opens, only
    // a service of another version or one that does not answer is replaced, so
    // workbooks keep their connection. Status waits for `completion`; errors are
    // left for that status to report.
    @MainActor func restartService(onlyIfNeeded: Bool = false, completion: @escaping @MainActor () -> Void) {
        guard (try? validate()) != nil else { completion(); return }
        let process = Process()
        process.executableURL = url
        process.arguments = ["ensure-service", onlyIfNeeded ? "--update" : "--restart"]
        process.currentDirectoryURL = home
        process.environment = ["HOME": home.path, "PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "LANG": "en_US.UTF-8"]
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        process.terminationHandler = { _ in Task { @MainActor in completion() } }
        guard (try? process.run()) != nil else { process.terminationHandler = nil; completion(); return }
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 25_000_000_000)
            if process.isRunning { process.terminate() }
        }
    }

    private static func inspect(_ url: URL, executable: Bool) throws -> WizardNativeFile {
        guard url.isFileURL, url.path.hasPrefix("/"), url.path == url.standardizedFileURL.path else { throw WizardExecutableError.unsafePackage }
        let components = url.path.split(separator: "/")
        var name = ""
        var result: WizardNativeFile?
        for (index, part) in components.enumerated() {
            name += "/" + part
            var value = stat()
            guard lstat(name, &value) == 0, value.st_uid == 0 || value.st_uid == getuid() else { throw WizardExecutableError.unsafePackage }
            let last = index == components.count - 1
            let kind = value.st_mode & S_IFMT
            guard kind == (last ? S_IFREG : S_IFDIR), Self.permittedMode(value, path: name, last: last) else {
                throw WizardExecutableError.unsafePackage
            }
            if last {
                guard value.st_nlink == 1, value.st_size >= 0, value.st_flags == 0,
                      !executable || value.st_mode & 0o111 != 0 else { throw WizardExecutableError.unsafePackage }
                result = WizardNativeFile(value)
            }
        }
        guard let result else { throw WizardExecutableError.unsafePackage }
        if executable {
            let handle = try FileHandle(forReadingFrom: url)
            defer { try? handle.close() }
            guard let magic = try handle.read(upToCount: 4),
                  [Data([0xcf, 0xfa, 0xed, 0xfe]), Data([0xfe, 0xed, 0xfa, 0xcf]),
                   Data([0xca, 0xfe, 0xba, 0xbe]), Data([0xbe, 0xba, 0xfe, 0xca]),
                   Data([0xca, 0xfe, 0xba, 0xbf]), Data([0xbf, 0xba, 0xfe, 0xca])].contains(magic) else {
                throw WizardExecutableError.unsafePackage // No shebang/interpreter fallback.
            }
        }
        return result
    }

    private static func permittedMode(_ value: stat, path: String, last: Bool) -> Bool {
        if value.st_mode & 0o7022 == 0 { return true }
        if !last && path != "/Applications" && value.st_uid == 0 && value.st_mode & S_ISVTX != 0 && value.st_mode & 0o7000 == S_ISVTX { return true }
        // macOS's built-in admin group is GID 80. Only this exact system
        // directory may be group-writable; the bundle and private paths may not.
        return !last && path == "/Applications" && value.st_uid == 0 && value.st_gid == 80 &&
            value.st_mode & S_IFMT == S_IFDIR && value.st_mode & 0o7777 == 0o775
    }
}
