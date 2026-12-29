import Foundation
import Security
import Darwin

// No command-line actions or password inputs. Exactly one bounded owner-engine
// request per child; no daemon, retries, cleanup or alternate trust purposes.
do {
    guard CommandLine.arguments.count == 1 else { throw TrustFailure.unavailable }
    let data = FileHandle.standardInput.readData(ofLength:65537)
    let request = try decodeTrustRequest(data, userID:Int(getuid()))
    guard SecKeychainSetUserInteractionAllowed(request.action != "observe") == errSecSuccess else { throw TrustFailure.unavailable }
    let native = try SecurityTrustNative(request)
    let observation: TrustObservationValue
    switch request.action {
    case "observe": observation = try native.observe().observation
    case "apply_ssl": observation = try applyTrust(request,native:native)
    case "remove_ssl": observation = try removeTrust(request,native:native)
    default: throw TrustFailure.unavailable
    }
    let encoder = JSONEncoder(); encoder.outputFormatting = [.sortedKeys]
    let response = try encoder.encode(TrustResponseValue(status:"ok",observation:observation))
    guard response.count <= 65536 else { throw TrustFailure.unavailable }
    FileHandle.standardOutput.write(response)
} catch {
    let status = (error as? TrustFailure)?.rawValue ?? "unavailable"
    if let response = try? JSONEncoder().encode(TrustResponseValue(status:status,observation:nil)) { FileHandle.standardOutput.write(response) }
    // Fixed response only. Native exception/certificate/keychain text is never emitted.
}
