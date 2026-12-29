// Pure removal-capability and wire fixtures. Never instantiate SecurityTrustNative
// or invoke Keychain, authorisation, certificate import/deletion or trust writes.
import Foundation
import Security

func removalCheck(_ value: @autoclosure () -> Bool, _ label: String) throws {
    guard value() else { throw NSError(domain:"SSL removal fixture",code:1,userInfo:[NSLocalizedDescriptionKey:label]) }
}

func removalObject(expiredCertificate: Bool = false) -> [String: Any] {
    let format = ISO8601DateFormatter()
    let now = Date()
    let target: [String: Any] = ["installation_id":"install-v1."+String(repeating:"a",count:32),
        "certificate":["path":"/fixture/tls/ca.pem","identity":"native:fixture","sha256":String(repeating:"b",count:64)],
        "fingerprint":sha256(Data([1])),"user_id":501,"domain":"user","purpose":"ssl","hostname":"127.0.0.1",
        "not_before":format.string(from:now.addingTimeInterval(-86400)),
        "not_after":format.string(from:now.addingTimeInterval(expiredCertificate ? -3600 : 86400))]
    let proof: [String: Any] = ["certificate_present":true,"certificate_identity":"native:certificate",
        "record_present":true,"record_identity":"native:record","record_sha256":String(repeating:"d",count:64),"narrow_ssl":false]
    return ["version":1,"action":"remove_ssl","target":target,"ca_der":Data([1]).base64EncodedString(),
        "leaf_der":Data([2]).base64EncodedString(),"before":proof,
        "removal_consent":["target":target,"created_at":format.string(from:now.addingTimeInterval(-60)),
            "expires_at":format.string(from:now.addingTimeInterval(600)),
            "approved_at":format.string(from:now.addingTimeInterval(-30)),"no_concurrent_trust_edits":true]]
}

final class FakeSSLRemoval: SSLRemovalNativeAccess {
    var state: TrustNativeSnapshot
    var reads = 0
    var writes = 0
    var onRead: ((Int) -> Void)?
    var onWrite: (() -> Void)?
    var writeFailure: TrustFailure?
    init(_ request: TrustRequestValue) {
        var rule = TrustRuleValue(); rule.policy = "ssl"; rule.server = true
        rule.hostname = "127.0.0.1"; rule.result = "trustRoot"
        state = TrustNativeSnapshot(observation:TrustObservationValue(fingerprint:request.target.fingerprint,user_id:501,
            proof:request.before!,rules:[rule],foreign_domain_record:false,system_ssl_verified:false),unrelatedHash:"unchanged")
    }
    func observe() throws -> TrustNativeSnapshot {
        reads += 1; onRead?(reads); return state
    }
    func removeSSL() throws {
        writes += 1
        if let error = writeFailure { throw error }
        state.observation.proof.record_present = false
        state.observation.proof.record_identity = ""
        state.observation.proof.record_sha256 = ""
        state.observation.rules = []
        onWrite?()
    }
}

@main struct SSLRemovalFixtures {
    static func main() throws {
        for expired in [false,true] {
            let raw = try JSONSerialization.data(withJSONObject:removalObject(expiredCertificate:expired),options:[.sortedKeys])
            let request = try decodeTrustRequest(raw,userID:501)
            let native = FakeSSLRemoval(request)
            let after = try removeTrust(request,native:native)
            try removalCheck(native.reads == 3 && native.writes == 1 && after.proof.certificate_present &&
                after.proof.certificate_identity == request.before!.certificate_identity && !after.proof.record_present,
                "exact record removal, historical expiry permitted")
        }
        let object = removalObject()
        let raw = try JSONSerialization.data(withJSONObject:object,options:[.sortedKeys])
        let request = try decodeTrustRequest(raw,userID:501)
        for mode in ["stale proof","foreign domain","wrong purpose","broad rules","other constraint","wrong fingerprint","wrong owner",
            "changed prepared proof","changed prepared unrelated","expired before write","clock rewind before write",
            "denied","cancelled","lost response","record retained","certificate removed","certificate replaced","foreign after",
            "unrelated changed after","expired after write","clock rewind after write"] {
            let native = FakeSSLRemoval(request)
            var now = Date()
            switch mode {
            case "stale proof": native.state.observation.proof.record_identity = "native:changed"
            case "foreign domain": native.state.observation.foreign_domain_record = true
            case "wrong purpose": native.state.observation.rules[0].policy = "basic"
            case "broad rules": native.state.observation.rules.append(native.state.observation.rules[0])
            case "other constraint": native.state.observation.rules[0].other_constraints = true
            case "wrong fingerprint": native.state.observation = TrustObservationValue(fingerprint:"foreign",user_id:501,
                proof:native.state.observation.proof,rules:native.state.observation.rules,foreign_domain_record:false,system_ssl_verified:false)
            case "wrong owner": native.state.observation = TrustObservationValue(fingerprint:request.target.fingerprint,user_id:502,
                proof:native.state.observation.proof,rules:native.state.observation.rules,foreign_domain_record:false,system_ssl_verified:false)
            case "changed prepared proof": native.onRead = { if $0 == 2 { native.state.observation.proof.record_identity = "native:changed" } }
            case "changed prepared unrelated": native.onRead = { if $0 == 2 { native.state = TrustNativeSnapshot(observation:native.state.observation,unrelatedHash:"changed") } }
            case "expired before write": native.onRead = { if $0 == 2 { now = instant(request.removal_consent!.expires_at)! } }
            case "clock rewind before write": native.onRead = { if $0 == 2 { now = now.addingTimeInterval(-1) } }
            case "denied": native.writeFailure = .unavailable
            case "cancelled": native.writeFailure = .cancelled
            case "lost response": native.writeFailure = .unknown
            case "record retained": native.onWrite = { native.state.observation.proof = request.before! }
            case "certificate removed": native.onWrite = { native.state.observation.proof.certificate_present = false; native.state.observation.proof.certificate_identity = "" }
            case "certificate replaced": native.onWrite = { native.state.observation.proof.certificate_identity = "native:replacement" }
            case "foreign after": native.onWrite = { native.state.observation.foreign_domain_record = true }
            case "unrelated changed after": native.onWrite = { native.state = TrustNativeSnapshot(observation:native.state.observation,unrelatedHash:"changed") }
            case "expired after write": native.onWrite = { now = instant(request.removal_consent!.expires_at)! }
            case "clock rewind after write": native.onWrite = { now = now.addingTimeInterval(-1) }
            default: break
            }
            var success = false
            do { _ = try removeTrust(request,native:native,clock:{now}); success = true } catch is TrustFailure {}
            try removalCheck(!success && native.writes <= 1,"fail closed without replay: "+mode)
            if ["stale proof","foreign domain","wrong purpose","broad rules","other constraint","wrong fingerprint","wrong owner",
                "changed prepared proof","changed prepared unrelated","expired before write","clock rewind before write"].contains(mode) {
                try removalCheck(native.writes == 0,"failed preflight dispatched removal: "+mode)
            }
        }
        for mode in ["no consent","install consent","mixed consent","no acknowledgement","long deadline","expired consent","future approval",
            "wrong consent target","missing before","missing record","readiness proof","foreign domain","extra action"] {
            var invalid = object
            var consent = object["removal_consent"] as! [String: Any]
            var before = object["before"] as! [String: Any]
            switch mode {
            case "no consent": invalid.removeValue(forKey:"removal_consent")
            case "install consent": invalid.removeValue(forKey:"removal_consent"); invalid["consent"] = ["target":object["target"]!,"approved_at":consent["approved_at"]!]
            case "mixed consent": invalid["consent"] = ["target":object["target"]!,"approved_at":consent["approved_at"]!]
            case "no acknowledgement": consent["no_concurrent_trust_edits"] = false; invalid["removal_consent"] = consent
            case "long deadline": consent["expires_at"] = "2099-01-01T00:00:00Z"; invalid["removal_consent"] = consent
            case "expired consent": consent["expires_at"] = consent["approved_at"]; invalid["removal_consent"] = consent
            case "future approval": consent["approved_at"] = "2099-01-01T00:00:00Z"; invalid["removal_consent"] = consent
            case "wrong consent target": var target = consent["target"] as! [String: Any]; target["hostname"] = "localhost"; consent["target"] = target; invalid["removal_consent"] = consent
            case "missing before": invalid.removeValue(forKey:"before")
            case "missing record": before["record_present"] = false; invalid["before"] = before
            case "readiness proof": before["narrow_ssl"] = true; invalid["before"] = before
            case "foreign domain": var target = object["target"] as! [String: Any]; target["domain"] = "system"; invalid["target"] = target
            case "extra action": invalid["shell"] = "DO-NOT-ECHO"
            default: break
            }
            var accepted = false
            do { _ = try decodeTrustRequest(JSONSerialization.data(withJSONObject:invalid),userID:501); accepted = true } catch {}
            try removalCheck(!accepted,"untrusted removal input: "+mode)
        }
        let text = String(data:raw,encoding:.utf8)!
        for invalid in [text.replacingOccurrences(of:"\"version\":1",with:"\"version\":1,\"ver\\u0073ion\":1"),text+"{}",String(repeating:" ",count:65537)] {
            var accepted = false
            do { _ = try decodeTrustRequest(Data(invalid.utf8),userID:501); accepted = true } catch {}
            try removalCheck(!accepted,"duplicate/trailing/oversized removal frame")
        }
        print("PASS: exact SSL removal fixtures; no Keychain calls")
    }
}
