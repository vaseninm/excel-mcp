// Pure policy/JSON/native-capability fixtures. Does not construct the real
// SecurityTrustNative, open any Keychain, import, trust, or evaluate OS settings.
import Foundation
import Security
import Darwin

func check(_ condition: @autoclosure () -> Bool, _ label: String) throws {
    guard condition() else { throw NSError(domain:"fixture failed",code:1,userInfo:[NSLocalizedDescriptionKey:label]) }
}

func requestObject() -> [String: Any] {
    let format = ISO8601DateFormatter()
    let now = Date()
    let target: [String: Any] = ["installation_id":"install-v1."+String(repeating:"a",count:32),
        "certificate":["path":"/fixture/tls/ca.pem","identity":"native:fixture","sha256":String(repeating:"b",count:64)],
        "fingerprint":sha256(Data([1])), "user_id":501,"domain":"user","purpose":"ssl","hostname":"127.0.0.1",
        "not_before":format.string(from:now.addingTimeInterval(-3600)),"not_after":format.string(from:now.addingTimeInterval(86400))]
    let proof: [String: Any] = ["certificate_present":false,"certificate_identity":"","record_present":false,
        "record_identity":"","record_sha256":"","narrow_ssl":false]
    return ["version":1,"action":"apply_ssl","target":target,"ca_der":Data([1]).base64EncodedString(),"leaf_der":Data([2]).base64EncodedString(),
        "before":proof,"consent":["target":target,"approved_at":format.string(from:now.addingTimeInterval(-60))]]
}

final class FakeTrustNative: TrustNativeAccess {
    var state: TrustNativeSnapshot
    var reads = 0
    var imports = 0
    var writes = 0
    var failImport: TrustFailure?
    var failWrite: TrustFailure?
    var afterImport: (() -> Void)?
    var afterWrite: (() -> Void)?
    init(_ request: TrustRequestValue) {
        state = TrustNativeSnapshot(observation:TrustObservationValue(fingerprint:request.target.fingerprint,user_id:501,proof:TrustProofValue(),
            rules:[],foreign_domain_record:false,system_ssl_verified:false),unrelatedHash:"unchanged-unrelated-records")
    }
    func observe() throws -> TrustNativeSnapshot { reads += 1; return state }
    func importCertificate() throws {
        imports += 1
        if let error = failImport { throw error }
        state.observation.proof.certificate_present = true
        state.observation.proof.certificate_identity = "native:certificate"
        afterImport?()
    }
    func setSSL() throws {
        writes += 1
        if let error = failWrite { throw error }
        state.observation.proof.record_present = true
        state.observation.proof.record_identity = "native:record"
        state.observation.proof.record_sha256 = String(repeating:"d",count:64)
        var rule = TrustRuleValue(); rule.policy = "ssl"; rule.server = true; rule.hostname = "127.0.0.1"; rule.result = "trustRoot"
        state.observation.rules = [rule]; state.observation.system_ssl_verified = true
        afterWrite?()
    }
}

@main struct FixtureTests {
    static func main() throws {
        let object = requestObject()
        let raw = try JSONSerialization.data(withJSONObject:object,options:[.sortedKeys])
        let request = try decodeTrustRequest(raw,userID:501)
        for mode in ["success","denied","cancelled","import error","foreign before","changed before","changed after import","changed unrelated before write","changed unrelated after write","imported but ineffective","replaced certificate","expired during authorisation"] {
            let native = FakeTrustNative(request)
            var now = Date()
            switch mode {
            case "denied": native.failWrite = .unavailable
            case "cancelled": native.failWrite = .cancelled
            case "import error": native.failImport = .unknown
            case "foreign before": native.state.observation.foreign_domain_record = true
            case "changed before": native.state.observation.proof.certificate_present = true; native.state.observation.proof.certificate_identity = "native:foreign"
            case "changed after import": native.afterImport = { native.state.observation.proof.record_present = true }
            case "changed unrelated before write": native.afterImport = { native.state = TrustNativeSnapshot(observation:native.state.observation,unrelatedHash:"changed") }
            case "changed unrelated after write": native.afterWrite = { native.state = TrustNativeSnapshot(observation:native.state.observation,unrelatedHash:"changed") }
            case "imported but ineffective": native.afterWrite = { native.state.observation.system_ssl_verified = false }
            case "replaced certificate": native.afterWrite = { native.state.observation.proof.certificate_identity = "native:replacement" }
            case "expired during authorisation": native.afterWrite = { now = instant(request.target.not_after)! }
            default: break
            }
            var success = false
            do { let observed = try applyTrust(request,native:native,clock:{now}); success = exactSSL(observed) } catch is TrustFailure {}
            try check(success == (mode == "success"),mode)
            try check(native.imports <= 1 && native.writes <= 1,"no replay: "+mode)
            if ["foreign before","changed before","import error","changed after import","changed unrelated before write"].contains(mode) {
                try check(native.writes == 0,"failed preflight wrote trust: "+mode)
            }
        }
        let settings: [String: Any] = [kSecTrustSettingsPolicy as String:SecPolicyCreateSSL(true,nil),
            kSecTrustSettingsPolicyString as String:"127.0.0.1", kSecTrustSettingsResult as String:SecTrustSettingsResult.trustRoot.rawValue]
        let rule = try projectTrustRule(settings)
        try check(rule.policy == "ssl" && rule.server && rule.hostname == "127.0.0.1" && rule.result == "trustRoot" && !rule.other_constraints,"actual in-memory SSL policy projection")
        var named = settings; named["kSecTrustSettingsPolicyName"] = "sslServer"
        let nativeNamed = try projectTrustRule(named)
        try check(!nativeNamed.other_constraints && nativeNamed.policy == "ssl" && nativeNamed.server && nativeNamed.hostname == "127.0.0.1", "native sslServer metadata was rejected")
        for value: Any in ["sslClient", "basicX509", "", NSNumber(value: 1), ["sslServer"]] {
            var invalid = named; invalid["kSecTrustSettingsPolicyName"] = value
            let invalidRule = try projectTrustRule(invalid)
            try check(invalidRule.other_constraints, "foreign/malformed policy name accepted")
        }
        var namedForeign = named; namedForeign[kSecTrustSettingsPolicy as String] = SecPolicyCreateBasicX509()
        let foreignRule = try projectTrustRule(namedForeign)
        try check(foreignRule.other_constraints, "sslServer metadata authenticated a foreign policy")
        var namedClient = named; namedClient[kSecTrustSettingsPolicy as String] = SecPolicyCreateSSL(false,nil)
        let clientRule = try projectTrustRule(namedClient)
        try check(clientRule.other_constraints, "sslServer metadata authenticated a client policy")
        for field in [kSecTrustSettingsApplication as String,kSecTrustSettingsKeyUsage as String,kSecTrustSettingsAllowedError as String,"unsupported-key"] {
            var changed = settings; changed[field] = 1
            let projected = try projectTrustRule(changed)
            try check(projected.application_bound || projected.key_usage_bound || projected.allowed_error || projected.other_constraints,"constraint not discarded")
        }
        let basic = try projectTrustRule([kSecTrustSettingsPolicy as String:SecPolicyCreateBasicX509()])
        let client = try projectTrustRule([kSecTrustSettingsPolicy as String:SecPolicyCreateSSL(false,nil)])
        try check(basic.policy != "ssl" && !client.server,"foreign/non-server purpose")
        let text = String(data:raw,encoding:.utf8)!
        for invalid in [text.replacingOccurrences(of:"\"version\":1",with:"\"version\":1,\"version\":1"),
            text.replacingOccurrences(of:"\"version\":1",with:"\"version\":1,\"ver\\u0073ion\":1"),
            text.replacingOccurrences(of:"\"domain\":\"user\"",with:"\"domain\":\"system\""),
            text.replacingOccurrences(of:"\"version\":1",with:"\"version\":1,\"shell\":\"forbidden\""),
            text+"{}", String(repeating:" ",count:65537)] {
            var accepted = false
            do { _ = try decodeTrustRequest(Data(invalid.utf8),userID:501); accepted = true } catch {}
            try check(!accepted,"untrusted/duplicate/oversized input")
        }
        var observe = object; observe["action"] = "observe"; observe.removeValue(forKey:"before"); observe.removeValue(forKey:"consent")
        _ = try decodeTrustRequest(JSONSerialization.data(withJSONObject:observe),userID:501)
        let firstHash = try nativeHash(["b":1,"a":2])
        let secondHash = try nativeHash(["a":2,"b":1])
        try check(firstHash == secondHash,"canonical native hash")
        try checkKeychainPaths()
        print("PASS: native trust fixtures; no Keychain calls")
    }
}

func checkKeychainPaths() throws {
    // Ordinary owned files only: these are not Keychain databases and are never
    // passed to Security.framework. Cleanup is confined to this fresh fixture.
    guard let resolved = realpath(FileManager.default.temporaryDirectory.path,nil) else { throw TrustFailure.unavailable }
    let temporary = String(cString:resolved); free(resolved)
    let root = URL(fileURLWithPath:temporary).appendingPathComponent("ssl-path-fixture-"+UUID().uuidString)
    let home = root.appendingPathComponent("home")
    let directory = home.appendingPathComponent("Library/Keychains")
    let file = directory.appendingPathComponent("fixture.keychain-db")
    try FileManager.default.createDirectory(at:directory,withIntermediateDirectories:true,attributes:[.posixPermissions:0o700])
    defer { try? FileManager.default.removeItem(at:root) }
    try Data("not a keychain".utf8).write(to:file)
    guard chmod(file.path,0o600) == 0 else { throw TrustFailure.unavailable }
    do { try validateUserKeychainPath(file.path,home:home.path,userID:getuid()) }
    catch { throw NSError(domain:"fixture failed",code:1,userInfo:[NSLocalizedDescriptionKey:"owned fixture path rejected"]) }
    for invalid in ["relative","/home//keychain","/home/../keychain","/home/./keychain","/home/keychain/","/home/\0keychain"] {
        try check(!canonicalAbsolutePath(invalid),"noncanonical path")
    }
    for mode in ["outside home","file symlink","parent symlink","writable parent","writable file"] {
        var candidate = file.path
        switch mode {
        case "outside home": candidate = root.appendingPathComponent("fixture.keychain-db").path
        case "file symlink":
            candidate = directory.appendingPathComponent("alias.keychain-db").path
            try FileManager.default.createSymbolicLink(atPath:candidate,withDestinationPath:file.path)
        case "parent symlink":
            let alias = directory.appendingPathComponent("alias").path
            try FileManager.default.createSymbolicLink(atPath:alias,withDestinationPath:directory.path)
            candidate = alias+"/fixture.keychain-db"
        case "writable parent": guard chmod(directory.path,0o722) == 0 else { throw TrustFailure.unavailable }
        case "writable file": guard chmod(file.path,0o622) == 0 else { throw TrustFailure.unavailable }
        default: break
        }
        var accepted = false
        do { try validateUserKeychainPath(candidate,home:home.path,userID:getuid()); accepted = true } catch {}
        try check(!accepted,"unsafe keychain path: "+mode)
        guard chmod(directory.path,0o700) == 0, chmod(file.path,0o600) == 0 else { throw TrustFailure.unavailable }
    }
}
