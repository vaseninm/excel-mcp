// Read-only Security.framework evaluation. Never calls trust-setting or
// keychain import APIs; explicit anchors affect only each SecTrust object.
import Foundation
import Security

struct Result: Encodable {
    let name: String
    let accepted: Bool
    let expected: Bool
    let errorCode: Int?
}

struct Report: Encodable {
    let probe = "excel-mcp-setup-mac-trust-probe-v1"
    let mode: String
    let trustStoreChanged = false
    let results: [Result]
}

enum ProbeError: Error {
    case arguments, certificate, securityAPI
}

func certificate(_ directory: URL, _ name: String) throws -> SecCertificate {
    let data = try Data(contentsOf: directory.appendingPathComponent(name + ".der"))
    guard let value = SecCertificateCreateWithData(nil, data as CFData) else {
        throw ProbeError.certificate
    }
    return value
}

func evaluate(
    directory: URL, mode: String, name: String,
    hostname: String, purpose: String, expected: Bool
) throws -> Result {
    let root = try certificate(directory, "ca")
    var chain = [try certificate(directory, name)]
    if name == "subca" { chain.append(try certificate(directory, "intermediate")) }
    chain.append(root)
    let policy: SecPolicy
    if purpose == "basic" {
        policy = SecPolicyCreateBasicX509()
    } else if purpose == "signing" {
        guard let signing = SecPolicyCreateWithProperties(kSecPolicyAppleCodeSigning, nil) else {
            throw ProbeError.securityAPI
        }
        policy = signing
    } else {
        policy = SecPolicyCreateSSL(true, hostname as CFString)
    }
    var optionalTrust: SecTrust?
    guard SecTrustCreateWithCertificates(chain as CFArray, policy, &optionalTrust) == errSecSuccess,
          let trust = optionalTrust else { throw ProbeError.securityAPI }
    guard SecTrustSetNetworkFetchAllowed(trust, false) == errSecSuccess else {
        throw ProbeError.securityAPI
    }
    if mode == "explicit-anchor" {
        guard SecTrustSetAnchorCertificates(trust, [root] as CFArray) == errSecSuccess,
              SecTrustSetAnchorCertificatesOnly(trust, true) == errSecSuccess else {
            throw ProbeError.securityAPI
        }
    }
    var error: CFError?
    let accepted = SecTrustEvaluateWithError(trust, &error)
    // Full CFError descriptions can include paths/certificate details.
    return Result(
        name: name + ":" + purpose, accepted: accepted, expected: expected,
        errorCode: error.map { CFErrorGetCode($0) }
    )
}

do {
    guard CommandLine.arguments.count == 3,
          ["explicit-anchor", "system"].contains(CommandLine.arguments[2]),
          CommandLine.arguments[1].hasPrefix("/") else { throw ProbeError.arguments }
    let directory = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
    let mode = CommandLine.arguments[2]
    let cases: [(String, String, String, Bool)] = [
        ("loopback", "127.0.0.1", "ssl", true),
        ("renewed", "127.0.0.1", "ssl", true),
        ("external-ip", "203.0.113.10", "ssl", false),
        ("external-dns", "outside.invalid", "ssl", false),
        ("wrong-purpose", "127.0.0.1", "ssl", false),
        ("subca", "127.0.0.1", "ssl", false),
        ("loopback", "", "signing", false),
    ] + (mode == "system" ? [("loopback", "", "basic", false)] : [])
    let results = try cases.map { candidate in
        try evaluate(
            directory: directory, mode: mode, name: candidate.0,
            hostname: candidate.1, purpose: candidate.2, expected: candidate.3
        )
    }
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    let data = try encoder.encode(Report(mode: mode, results: results))
    FileHandle.standardOutput.write(data)
    FileHandle.standardOutput.write(Data([10]))
    exit(results.allSatisfy { $0.accepted == $0.expected } ? 0 : 1)
} catch {
    FileHandle.standardError.write(Data("mac trust probe failed; no trust store changes made\n".utf8))
    exit(2)
}
