// Narrow, current-user Security.framework boundary. No shell, password handling,
// key import, explicit trust anchors, certificate deletion, or whole-domain restore.
import Foundation
import Security
import CryptoKit
import Darwin

enum TrustFailure: String, Error { case unavailable, conflict, cancelled, unknown }

struct CertificateStamp: Codable, Equatable { let path: String; let identity: String; let sha256: String }
struct TrustTargetValue: Codable, Equatable {
    let installation_id: String
    let certificate: CertificateStamp
    let fingerprint: String
    let user_id: Int
    let domain: String
    let purpose: String
    let hostname: String
    let not_before: String
    let not_after: String
}
struct TrustConsentValue: Codable, Equatable { let target: TrustTargetValue; let approved_at: String }
struct TrustRemovalConsentValue: Codable, Equatable {
    let target: TrustTargetValue
    let created_at: String
    let expires_at: String
    let approved_at: String
    let no_concurrent_trust_edits: Bool
}
struct TrustProofValue: Codable, Equatable {
    var certificate_present = false
    var certificate_identity = ""
    var record_present = false
    var record_identity = ""
    var record_sha256 = ""
    var narrow_ssl = false // The Go adapter alone computes this verdict.
}
struct TrustRuleValue: Codable {
    var policy = "unsupported"
    var server = false
    var hostname = ""
    var result = "unsupported"
    var application_bound = false
    var key_usage_bound = false
    var allowed_error = false
    var other_constraints = false
}
struct TrustObservationValue: Encodable {
    let fingerprint: String
    let user_id: Int
    let domain = "user"
    var proof: TrustProofValue
    var rules: [TrustRuleValue]
    var foreign_domain_record: Bool
    var system_ssl_verified: Bool
}
struct TrustRequestValue: Decodable {
    let version: Int
    let action: String
    let target: TrustTargetValue
    let ca_der: Data
    let leaf_der: Data
    let before: TrustProofValue?
    let consent: TrustConsentValue?
    let removal_consent: TrustRemovalConsentValue?
}
struct TrustResponseValue: Encodable {
    let version = 1
    let status: String
    let observation: TrustObservationValue?
}
struct TrustNativeSnapshot {
    var observation: TrustObservationValue
    let unrelatedHash: String
}

func sha256(_ data: Data) -> String { SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined() }
func instant(_ text: String) -> Date? {
    let format = ISO8601DateFormatter()
    format.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    if let value = format.date(from: text) { return value }
    format.formatOptions = [.withInternetDateTime]
    return format.date(from: text)
}
func approved(_ request: TrustRequestValue, at now: Date) -> Bool {
    guard let consent = request.consent, consent.target == request.target,
          let start = instant(request.target.not_before), let end = instant(request.target.not_after),
          let approval = instant(consent.approved_at) else { return false }
    return start <= approval && approval <= now && start <= now && now < end
}
func approvedRemoval(_ request: TrustRequestValue, at now: Date) -> Bool {
    guard let consent = request.removal_consent, consent.target == request.target,
          consent.no_concurrent_trust_edits,
          let created = instant(consent.created_at), let expires = instant(consent.expires_at),
          let approval = instant(consent.approved_at) else { return false }
    // An expired historical certificate can be removed, never newly trusted.
    return expires > created && expires.timeIntervalSince(created) <= 900 &&
        created <= approval && approval <= now && now < expires
}
func exactSSLRecord(_ observed: TrustObservationValue) -> Bool {
    guard observed.proof.certificate_present, observed.proof.record_present,
          !observed.foreign_domain_record, observed.rules.count == 1 else { return false }
    let rule = observed.rules[0]
    return rule.policy == "ssl" && rule.server && rule.hostname == "127.0.0.1" && rule.result == "trustRoot" &&
        !rule.application_bound && !rule.key_usage_bound && !rule.allowed_error && !rule.other_constraints
}
func exactSSL(_ observed: TrustObservationValue) -> Bool {
    return observed.system_ssl_verified && exactSSLRecord(observed)
}

// A bounded structural pass detects duplicate/escaped-alias object keys BEFORE
// Foundation decoding can collapse them. JSONDecoder validates scalar syntax.
struct UniqueJSON {
    let bytes: [UInt8]
    var offset = 0
    mutating func space() { while offset < bytes.count && [9,10,13,32].contains(bytes[offset]) { offset += 1 } }
    mutating func string() throws -> String {
        let start = offset
        guard offset < bytes.count && bytes[offset] == 34 else { throw TrustFailure.unavailable }
        offset += 1
        while offset < bytes.count {
            if bytes[offset] == 92 { offset += 2; continue }
            if bytes[offset] == 34 {
                offset += 1
                return try JSONDecoder().decode(String.self, from: Data(bytes[start..<offset]))
            }
            offset += 1
        }
        throw TrustFailure.unavailable
    }
    mutating func take(_ byte: UInt8) throws {
        space(); guard offset < bytes.count && bytes[offset] == byte else { throw TrustFailure.unavailable }; offset += 1
    }
    mutating func value(_ depth: Int = 0) throws {
        guard depth < 24 else { throw TrustFailure.unavailable }
        space(); guard offset < bytes.count else { throw TrustFailure.unavailable }
        switch bytes[offset] {
        case 123:
            offset += 1; space(); var keys = Set<String>()
            if offset < bytes.count && bytes[offset] == 125 { offset += 1; return }
            while true {
                space(); let key = try string()
                guard keys.insert(key).inserted, keys.count <= 4096 else { throw TrustFailure.unavailable }
                try take(58); try value(depth + 1); space()
                if offset < bytes.count && bytes[offset] == 125 { offset += 1; return }
                try take(44)
            }
        case 91:
            offset += 1; space(); var count = 0
            if offset < bytes.count && bytes[offset] == 93 { offset += 1; return }
            while true {
                count += 1; guard count <= 4096 else { throw TrustFailure.unavailable }
                try value(depth + 1); space()
                if offset < bytes.count && bytes[offset] == 93 { offset += 1; return }
                try take(44)
            }
        case 34: _ = try string()
        default:
            let start = offset
            while offset < bytes.count && ![9,10,13,32,44,93,125].contains(bytes[offset]) { offset += 1 }
            guard start != offset else { throw TrustFailure.unavailable }
        }
    }
}

func keys(_ object: Any?, required: Set<String>, optional: Set<String> = []) throws -> [String: Any] {
    guard let dictionary = object as? [String: Any], required.isSubset(of: Set(dictionary.keys)),
          Set(dictionary.keys).isSubset(of: required.union(optional)) else { throw TrustFailure.unavailable }
    return dictionary
}
func targetKeys(_ object: Any?) throws {
    let target = try keys(object, required: ["installation_id","certificate","fingerprint","user_id","domain","purpose","hostname","not_before","not_after"])
    _ = try keys(target["certificate"], required: ["path","identity","sha256"])
}
func proofKeys(_ object: Any?) throws {
    _ = try keys(object, required: ["certificate_present","certificate_identity","record_present","record_identity","record_sha256","narrow_ssl"])
}
func decodeTrustRequest(_ data: Data, userID: Int) throws -> TrustRequestValue {
    guard !data.isEmpty, data.count <= 65536, userID > 0 else { throw TrustFailure.unavailable }
    var scanner = UniqueJSON(bytes: Array(data)); try scanner.value(); scanner.space()
    guard scanner.offset == data.count else { throw TrustFailure.unavailable }
    let root = try keys(JSONSerialization.jsonObject(with: data), required: ["version","action","target","ca_der","leaf_der"], optional: ["before","consent","removal_consent"])
    try targetKeys(root["target"])
    if let before = root["before"] { try proofKeys(before) }
    if let consent = root["consent"] {
        let value = try keys(consent, required: ["target","approved_at"]); try targetKeys(value["target"])
    }
    if let consent = root["removal_consent"] {
        let value = try keys(consent, required: ["target","created_at","expires_at","approved_at","no_concurrent_trust_edits"])
        try targetKeys(value["target"])
    }
    let request = try JSONDecoder().decode(TrustRequestValue.self, from: data)
    let target = request.target
    guard request.version == 1, ["observe","apply_ssl","remove_ssl"].contains(request.action), target.user_id == userID,
          target.domain == "user", target.purpose == "ssl", target.hostname == "127.0.0.1",
          target.installation_id.range(of: "^install-v1\\.[0-9a-f]{32}$", options: .regularExpression) != nil,
          target.fingerprint == sha256(request.ca_der), request.ca_der.count <= 16384, !request.ca_der.isEmpty,
          !request.leaf_der.isEmpty, request.leaf_der.count <= 16384,
          let start = instant(target.not_before), let end = instant(target.not_after), end > start
    else { throw TrustFailure.unavailable }
    switch request.action {
    case "observe":
        guard request.before == nil, request.consent == nil, request.removal_consent == nil else { throw TrustFailure.unavailable }
    case "apply_ssl":
        guard request.before != nil, request.removal_consent == nil, approved(request, at: Date()) else { throw TrustFailure.unavailable }
    case "remove_ssl":
        guard let before = request.before, before.certificate_present, before.record_present, !before.narrow_ssl,
              !before.certificate_identity.isEmpty, !before.record_identity.isEmpty,
              before.record_sha256.range(of:"^[0-9a-f]{64}$",options:.regularExpression) != nil,
              request.consent == nil, approvedRemoval(request, at: Date()) else { throw TrustFailure.unavailable }
    default: throw TrustFailure.unavailable
    }
    return request
}

protocol TrustNativeAccess {
    func observe() throws -> TrustNativeSnapshot
    func importCertificate() throws
    func setSSL() throws
}
protocol SSLRemovalNativeAccess {
    func observe() throws -> TrustNativeSnapshot
    func removeSSL() throws
}

// Separate removal boundary: no certificate import/delete, trust creation,
// retries or whole-domain rollback. Before/after checks are not native CAS.
func removeTrust(_ request: TrustRequestValue, native: SSLRemovalNativeAccess, clock: () -> Date = Date.init) throws -> TrustObservationValue {
    var last = clock()
    func liveConsent() -> Bool {
        let now = clock()
        guard now >= last, approvedRemoval(request, at: now) else { return false }
        last = now
        return true
    }
    guard request.action == "remove_ssl", request.consent == nil,
          liveConsent(), let expected = request.before,
          expected.certificate_present, expected.record_present, !expected.narrow_ssl else { throw TrustFailure.conflict }
    let before = try native.observe()
    guard before.observation.proof == expected, exactSSLRecord(before.observation),
          before.observation.fingerprint == request.target.fingerprint,
          before.observation.user_id == request.target.user_id else { throw TrustFailure.conflict }
    let prepared = try native.observe()
    guard prepared.observation.proof == expected, exactSSLRecord(prepared.observation),
          prepared.observation.fingerprint == request.target.fingerprint,
          prepared.observation.user_id == request.target.user_id,
          prepared.unrelatedHash == before.unrelatedHash,
          liveConsent() else { throw TrustFailure.conflict }
    try native.removeSSL() // OS authorisation; no password reaches this process.
    let after = try native.observe()
    guard liveConsent(),
          after.observation.fingerprint == request.target.fingerprint,
          after.observation.user_id == request.target.user_id,
          after.observation.proof.certificate_present,
          after.observation.proof.certificate_identity == expected.certificate_identity,
          !after.observation.proof.record_present, after.observation.proof.record_identity.isEmpty,
          after.observation.proof.record_sha256.isEmpty, !after.observation.proof.narrow_ssl,
          after.observation.rules.isEmpty, !after.observation.foreign_domain_record,
          after.unrelatedHash == before.unrelatedHash else { throw TrustFailure.unknown }
    return after.observation
}

func applyTrust(_ request: TrustRequestValue, native: TrustNativeAccess, clock: () -> Date = Date.init) throws -> TrustObservationValue {
    guard request.action == "apply_ssl", approved(request, at: clock()), let expected = request.before,
          !expected.record_present, !expected.narrow_ssl else { throw TrustFailure.conflict }
    let before = try native.observe()
    guard before.observation.proof == expected, !before.observation.foreign_domain_record else { throw TrustFailure.conflict }
    if !expected.certificate_present { try native.importCertificate() }
    let prepared = try native.observe()
    guard prepared.observation.proof.certificate_present, !prepared.observation.proof.record_present,
          !prepared.observation.foreign_domain_record, prepared.unrelatedHash == before.unrelatedHash,
          !expected.certificate_present || expected.certificate_identity == prepared.observation.proof.certificate_identity,
          approved(request, at: clock()) else { throw TrustFailure.unknown }
    // There is no native CAS through the following OS prompt. Concurrent edits
    // to this exact certificate during the prompt are explicitly unsupported.
    try native.setSSL()
    let after = try native.observe()
    guard exactSSL(after.observation), after.unrelatedHash == before.unrelatedHash,
          after.observation.proof.certificate_identity == prepared.observation.proof.certificate_identity,
          approved(request, at: clock()) else { throw TrustFailure.unknown }
    return after.observation
}

// Canonical native export hashes include every target/unrelated setting without
// sending raw trust-domain contents outside the helper.
func canonical(_ value: Any, depth: Int = 0) throws -> Any {
    guard depth < 24 else { throw TrustFailure.unavailable }
    if let date = value as? Date { return ["native-date-bits": String(date.timeIntervalSince1970.bitPattern, radix:16)] }
    if let data = value as? Data { return ["native-data": data.base64EncodedString()] }
    if let dictionary = value as? [String: Any] {
        guard dictionary.count <= 4096 else { throw TrustFailure.unavailable }
        return try dictionary.mapValues { try canonical($0, depth: depth+1) }
    }
    if let array = value as? [Any] { guard array.count <= 4096 else { throw TrustFailure.unavailable }; return try array.map { try canonical($0, depth: depth+1) } }
    if value is String || value is NSNumber { return value }
    throw TrustFailure.unavailable
}
func nativeHash(_ value: Any) throws -> String { sha256(try JSONSerialization.data(withJSONObject: canonical(value), options: [.sortedKeys, .fragmentsAllowed])) }

func canonicalAbsolutePath(_ value: String) -> Bool {
    // Foundation standardizedFileURL rewrites /private/var to the /var symlink
    // on macOS. Validate lexically instead, then lstat every actual component.
    guard value.hasPrefix("/"), !value.contains("\0"), value.utf8.count <= 4096 else { return false }
    return value.split(separator:"/",omittingEmptySubsequences:false).dropFirst().allSatisfy { !$0.isEmpty && $0 != "." && $0 != ".." }
}

// The selected keychain comes from Security.framework, never from the request.
// Check every component without following symlinks; only the current user's
// private, non-other-writable home subtree is an allowed destination.
func validateUserKeychainPath(_ name: String, home: String, userID: uid_t) throws {
    let prefix = home + "/Library/Keychains/"
    guard canonicalAbsolutePath(home), canonicalAbsolutePath(name),
          name.hasPrefix(prefix) else { throw TrustFailure.unavailable }
    var component = name
    while true {
        var info = stat()
        guard lstat(component, &info) == 0,
              info.st_mode & S_IFMT == (component == name ? S_IFREG : S_IFDIR),
              info.st_uid == 0 || info.st_uid == userID else { throw TrustFailure.unavailable }
        if component == home || component.hasPrefix(home + "/") {
            guard info.st_uid == userID, info.st_mode & 0o022 == 0 else { throw TrustFailure.unavailable }
        }
        if component == "/" { break }
        component = URL(fileURLWithPath:component).deletingLastPathComponent().path
    }
}

final class SecurityTrustNative: TrustNativeAccess, SSLRemovalNativeAccess {
    let request: TrustRequestValue
    let ca: SecCertificate
    let leaf: SecCertificate
    let keychain: SecKeychain
    let keychainPath: String

    init(_ request: TrustRequestValue) throws {
        guard let ca = SecCertificateCreateWithData(nil, request.ca_der as CFData),
              let leaf = SecCertificateCreateWithData(nil, request.leaf_der as CFData) else { throw TrustFailure.unavailable }
        var optional: SecKeychain?
        guard SecKeychainCopyDefault(&optional) == errSecSuccess, let keychain = optional else { throw TrustFailure.unavailable }
        var size: UInt32 = 4096; var buffer = [CChar](repeating:0, count:Int(size))
        guard SecKeychainGetPath(keychain, &size, &buffer) == errSecSuccess, size > 0, size < 4096 else { throw TrustFailure.unavailable }
        let name = String(cString: buffer)
        try validateUserKeychainPath(name, home:FileManager.default.homeDirectoryForCurrentUser.path, userID:getuid())
        self.request = request; self.ca = ca; self.leaf = leaf; self.keychain = keychain; self.keychainPath = name
    }

    func certificateIdentity() throws -> String {
        let query: [String: Any] = [kSecClass as String:kSecClassCertificate, kSecMatchSearchList as String:[keychain],
            kSecMatchLimit as String:kSecMatchLimitAll, kSecReturnData as String:true, kSecReturnPersistentRef as String:true]
        var raw: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &raw)
        if status == errSecItemNotFound { return "" }
        guard status == errSecSuccess, let values = raw as? [[String: Any]], values.count <= 4096 else { throw TrustFailure.unavailable }
        var result = ""
        for value in values {
            guard let der = value[kSecValueData as String] as? Data else { throw TrustFailure.unavailable }
            if der == request.ca_der {
                guard result.isEmpty, let reference = value[kSecValuePersistentRef as String] as? Data,
                      !reference.isEmpty, reference.count <= 4096 else { throw TrustFailure.conflict }
                result = "certificate:" + sha256(Data(keychainPath.utf8) + reference)
            }
        }
        return result
    }
    func trustArray(_ domain: SecTrustSettingsDomain) throws -> CFArray? {
        var result: CFArray?
        let status = SecTrustSettingsCopyTrustSettings(ca, domain, &result)
        if status == errSecItemNotFound || status == errSecNoTrustSettings { return nil }
        guard status == errSecSuccess, result != nil else { throw TrustFailure.unavailable }
        return result
    }
    func userExport() throws -> (Any?, String) {
        var data: CFData?
        let status = SecTrustSettingsCreateExternalRepresentation(.user, &data)
        if status == errSecNoTrustSettings { return (nil, try nativeHash([String: Any]())) }
        guard status == errSecSuccess, let data = data as Data?, data.count <= 8*1024*1024,
              let root = try PropertyListSerialization.propertyList(from:data, format:nil) as? [String: Any],
              var entries = root["trustList"] as? [String: Any], entries.count <= 4096 else { throw TrustFailure.unavailable }
        let key = Insecure.SHA1.hash(data: request.ca_der).map { String(format:"%02X",$0) }.joined()
        let found = entries.keys.filter { $0.uppercased() == key }
        guard found.count <= 1 else { throw TrustFailure.unavailable }
        let own = found.first.flatMap { entries.removeValue(forKey:$0) }
        return (own, try nativeHash(entries))
    }
    func effectiveSSL() throws -> Bool {
        var trust: SecTrust?
        guard SecTrustCreateWithCertificates([leaf,ca] as CFArray, SecPolicyCreateSSL(true,"127.0.0.1" as CFString), &trust) == errSecSuccess,
              let trust = trust, SecTrustSetNetworkFetchAllowed(trust,false) == errSecSuccess else { throw TrustFailure.unavailable }
        return SecTrustEvaluateWithError(trust,nil) // System trust only; no explicit anchors/exceptions.
    }
    func observe() throws -> TrustNativeSnapshot {
        let identity = try certificateIdentity()
        let user = try trustArray(.user)
        let foreign = try trustArray(.admin) != nil || trustArray(.system) != nil
        let (own, unrelated) = try userExport()
        var proof = TrustProofValue(); proof.certificate_present = !identity.isEmpty; proof.certificate_identity = identity
        var rules = [TrustRuleValue]()
        if let user = user {
            guard !identity.isEmpty, let array = user as? [[String: Any]], array.count <= 16, let own = own else { throw TrustFailure.unavailable }
            var modified: CFDate?
            guard SecTrustSettingsCopyModificationDate(ca,.user,&modified) == errSecSuccess, let modified = modified as Date? else { throw TrustFailure.unavailable }
            proof.record_present = true
            proof.record_identity = "trust:" + sha256(Data("\(request.target.user_id):\(request.target.fingerprint):\(modified.timeIntervalSince1970.bitPattern)".utf8))
            proof.record_sha256 = try nativeHash(own)
            rules = try array.map { try projectTrustRule($0) }
        } else if own != nil { throw TrustFailure.unavailable }
        return TrustNativeSnapshot(observation:TrustObservationValue(fingerprint:request.target.fingerprint, user_id:request.target.user_id,
            proof:proof, rules:rules, foreign_domain_record:foreign, system_ssl_verified:try effectiveSSL()), unrelatedHash:unrelated)
    }
    func importCertificate() throws {
        let attrs: [String: Any] = [kSecClass as String:kSecClassCertificate, kSecValueRef as String:ca, kSecUseKeychain as String:keychain]
        let status = SecItemAdd(attrs as CFDictionary,nil)
        if status == errSecDuplicateItem { throw TrustFailure.conflict }
        if status == errSecUserCanceled { throw TrustFailure.cancelled }
        guard status == errSecSuccess else { throw TrustFailure.unknown }
    }
    func setSSL() throws {
        let settings: [String: Any] = [kSecTrustSettingsPolicy as String:SecPolicyCreateSSL(true,nil),
            kSecTrustSettingsPolicyString as String:"127.0.0.1", kSecTrustSettingsResult as String:SecTrustSettingsResult.trustRoot.rawValue]
        let status = SecTrustSettingsSetTrustSettings(ca,.user,[settings] as CFArray)
        if status == errSecUserCanceled { throw TrustFailure.cancelled }
        guard status == errSecSuccess else { throw TrustFailure.unknown }
    }
    func removeSSL() throws {
        // Exact DER certificate, user trust domain only. The certificate itself
        // and every other certificate/settings record are intentionally retained.
        let status = SecTrustSettingsRemoveTrustSettings(ca,.user)
        if status == errSecUserCanceled { throw TrustFailure.cancelled }
        guard status == errSecSuccess else { throw TrustFailure.unknown }
    }
}

// This projection is independently fixture-testable with in-memory SecPolicy
// objects; tests do not construct SecurityTrustNative or open a keychain.
func projectTrustRule(_ dictionary: [String: Any]) throws -> TrustRuleValue {
        var rule = TrustRuleValue()
        let policyNameKey = "kSecTrustSettingsPolicyName"
        let known: Set<String> = [kSecTrustSettingsPolicy as String,kSecTrustSettingsPolicyString as String,kSecTrustSettingsResult as String,policyNameKey,
            kSecTrustSettingsApplication as String,kSecTrustSettingsKeyUsage as String,kSecTrustSettingsAllowedError as String]
        rule.other_constraints = !Set(dictionary.keys).isSubset(of:known)
        rule.application_bound = dictionary[kSecTrustSettingsApplication as String] != nil
        rule.key_usage_bound = dictionary[kSecTrustSettingsKeyUsage as String] != nil
        rule.allowed_error = dictionary[kSecTrustSettingsAllowedError as String] != nil
        rule.hostname = dictionary[kSecTrustSettingsPolicyString as String] as? String ?? ""
        if let value = dictionary[kSecTrustSettingsResult as String] as? NSNumber {
            rule.result = value.uint32Value == SecTrustSettingsResult.trustRoot.rawValue ? "trustRoot" : "unsupported"
        } else if dictionary[kSecTrustSettingsResult as String] == nil { rule.result = "trustRoot" }
        if let value = dictionary[kSecTrustSettingsPolicy as String] {
            guard CFGetTypeID(value as CFTypeRef) == SecPolicyGetTypeID() else { rule.other_constraints = true; return rule }
            let policy = value as! SecPolicy
            guard let properties = SecPolicyCopyProperties(policy) as? [String: Any],
                  let expected = SecPolicyCopyProperties(SecPolicyCreateSSL(true,nil)) as? [String: Any] else { throw TrustFailure.unavailable }
            guard let expectedOID = expected[kSecPolicyOid as String] as? String else { throw TrustFailure.unavailable }
            rule.policy = (properties[kSecPolicyOid as String] as? String) == expectedOID ? "ssl" : "unsupported"
            rule.server = (properties[kSecPolicyClient as String] as? Bool) != true
            if let client = properties[kSecPolicyClient as String], !(client is Bool) { rule.other_constraints = true }
            let allowed: Set<String> = [kSecPolicyOid as String,kSecPolicyClient as String,kSecPolicyName as String]
            rule.other_constraints = rule.other_constraints || !Set(properties.keys).isSubset(of:allowed)
            if let name = properties[kSecPolicyName as String], (name as? String) != "127.0.0.1" { rule.other_constraints = true }
        }
        // Security.framework adds this metadata when reading back a stored
        // server SSL rule. It cannot authenticate a policy or relax constraints.
        if let name = dictionary[policyNameKey] {
            if (name as? String) != "sslServer" || rule.policy != "ssl" || !rule.server || rule.hostname != "127.0.0.1" || rule.result != "trustRoot" {
                rule.other_constraints = true
            }
        }
        return rule
}
