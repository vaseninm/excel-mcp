import Foundation

// Display/choice projections only. All native proofs, journals and writes stay
// in Go. A suggested selector is never a saved executable plan or a retry.
struct WizardResourceSelector: Sendable, Equatable {
    let operation: String
    let client: WizardClient?
    let effectID: String?
    let historicalGeneration: UInt64?
    static let scopes: [String: [String]] = [
        "restart-service": ["owned-service-restart-only"],
        "missing-plist": ["missing-owned-plist-only"], "complete-plist-ownership": ["committed-repaired-plist-ownership-only"],
        "missing-client-entry": ["missing-owned-client-entry-only"], "complete-client-ownership": ["committed-repaired-client-ownership-only"],
        "missing-manifest": ["missing-owned-manifest-only"], "complete-manifest-ownership": ["committed-repaired-manifest-ownership-only"],
        "continue-early-manifest": ["interrupted-original-manifest-phase-only"],
        "missing-launchagents-directory": ["missing-owned-resource-parent-directory-only"], "missing-client-directory": ["missing-owned-resource-parent-directory-only"], "missing-wef-directory": ["missing-manifest-parent-directory-only"],
        "classify-file": ["recorded-file-outcome-classification-only"], "classify-repair-file": ["resource-repair-outcome-classification-only"],
        "classify-trust": ["recorded-auxiliary-outcome-classification-only"], "classify-client-directory": ["recorded-auxiliary-outcome-classification-only"], "classify-wef-directory": ["recorded-auxiliary-outcome-classification-only"],
        "complete-recorded-file": ["committed-recorded-file-ownership-only"], "complete-early-service-file": ["early-committed-service-file-ownership-only"],
        "classify-service": ["recorded-service-outcome-classification-only"],
        "prepare-anchor": ["expired-initial-anchor-immutable-bundle-only", "expired-selected-anchor-immutable-bundle-only"], "continue-anchor-bundle": ["prepared-expired-anchor-bundle-continuation-only"],
        "approve-anchor-ssl": ["committed-expired-anchor-separate-ssl-write-only"], "classify-anchor-ssl": ["recorded-expired-anchor-ssl-classification-only"],
        "select-anchor": ["committed-expired-anchor-runtime-selection-only"], "continue-anchor-selection": ["committed-expired-anchor-runtime-selection-only"],
        "start-owned-anchor": ["selected-anchor-owned-service-cold-start-only", "owned-selected-anchor-service-cold-start-only", "owned-initial-root-service-cold-start-only"],
        "remove-historical-trust": ["remove-historical-owned-user-ssl-record-only"], "classify-historical-trust": ["historical-ssl-removal-classification-only"],
        "classify-enrollment": ["recorded-enrollment-publication-metadata-only"], "continue-enrollment": ["recorded-enrollment-exact-publication-continuation-only"]]
    static func decode(_ raw: Any) throws -> Self {
        guard let o = raw as? [String: Any], Set(o.keys).isSubset(of: ["operation", "client", "effect_id", "historical_generation"]),
              let op = o["operation"] as? String, scopes[op] != nil else { throw WizardWireError.invalid }
        let clientOps = ["missing-client-entry", "complete-client-ownership", "missing-client-directory"]
        let effectOps = ["classify-file", "classify-repair-file", "complete-recorded-file", "complete-early-service-file", "classify-service", "classify-trust", "classify-client-directory", "classify-wef-directory"]
        let client = (o["client"] as? String).flatMap(WizardClient.init(rawValue:))
        guard clientOps.contains(op) ? client != nil : o["client"] == nil else { throw WizardWireError.invalid }
        let effect = o["effect_id"] as? String
        guard effectOps.contains(op) ? effect.map({ WizardProjection.hex($0, prefix: "effect-v1.", count: 32) }) == true : o["effect_id"] == nil else { throw WizardWireError.invalid }
        let generation = WizardProjection.integer(o["historical_generation"])
        if o["historical_generation"] != nil { guard let generation, generation >= 2, ["remove-historical-trust", "classify-historical-trust"].contains(op) else { throw WizardWireError.invalid } }
        return Self(operation: op, client: client, effectID: effect, historicalGeneration: generation)
    }
    var wire: [String: Any] {
        var o: [String: Any] = ["operation": operation]
        o["client"] = client?.rawValue; o["effect_id"] = effectID; o["historical_generation"] = historicalGeneration
        return o
    }
    var title: String {
        let names = ["restart-service": "перезапустить службу Excel MCP", "missing-plist": "восстановить автозапуск службы", "missing-manifest": "вернуть надстройку в Excel", "missing-client-entry": "вернуть запись в настройки приложения", "prepare-anchor": "подготовить новый сертификат", "continue-anchor-bundle": "закончить подготовку сертификата", "approve-anchor-ssl": "разрешить новый сертификат", "select-anchor": "перейти на новый сертификат", "continue-anchor-selection": "закончить переход на новый сертификат", "start-owned-anchor": "запустить службу Excel MCP", "remove-historical-trust": "удалить старый сертификат из доверенных", "continue-early-manifest": "закончить установку надстройки", "continue-enrollment": "закончить выдачу приглашения"]
        var text = names[operation] ?? (operation.hasPrefix("classify-") ? "проверить результат прошлого шага" : operation.contains("directory") ? "вернуть отсутствующую папку" : "закончить запись о выполненном шаге")
        if let client { text += " — " + client.title }
        if let effectID { text += " [" + effectID + "]" }
        if let historicalGeneration { text += " (поколение \(historicalGeneration))" }
        return text
    }
}

struct WizardFact: Equatable, Sendable { let title: String, text: String }

struct WizardMaintenanceProjection: Sendable {
    let stage: String
    let kind: String? // effects, ssl-removal, erase, or a typed resource choice
    let installationID: String?
    let expiry: Date?
    let created: Date?
    let fingerprint: String?
    let summary: String
    let selectors: [WizardResourceSelector]
    let recoveryRetained: Bool
    let complete: Bool
    let mayAskSSL: Bool
    let requestsErase: Bool
    let operation: String?
    let completedSteps: [String]
    let selectorClient: WizardClient?
    let selectorEffect: String?
    let selectorHistoricalGeneration: UInt64?
    var needsTrustAcknowledgement: Bool { kind == "ssl" || kind == "ssl-removal" }
    var isErase: Bool { kind == "erase" }
    /// The button names the consequence; the exact plan opens from the bottom bar.
    func approvalTitle(for action: WizardAction) -> String {
        if isErase { return "Стереть навсегда" }
        if kind == "ssl-removal" { return "Удалить сертификат" }
        if action == .uninstall { return "Удалить Excel MCP" }
        return operation == nil ? "Сверить записи" : "Разрешить"
    }
    /// Removal and erasure never look like the recommended next step.
    func isDestructive(for action: WizardAction) -> Bool { isErase || kind == "ssl-removal" || action == .uninstall }
    func question(for action: WizardAction) -> String {
        if isErase { return "Стереть данные для отмены изменений?" }
        if kind == "ssl-removal" { return "Удалить сертификат из доверенных?" }
        if kind == "ssl" { return "Нужно ваше разрешение" }
        if action == .uninstall { return "Удалить Excel MCP?" }
        return operation == nil ? "Сверить записи установки?" : "Разрешите починку"
    }
    func explanation(for action: WizardAction) -> String {
        if isErase { return "Это необратимо: отменить прежние изменения через помощника станет нельзя. Сами книги не изменятся. Отметьте все три пункта, чтобы продолжить." }
        if kind == "ssl-removal" { return "Он нужен был только для связи Excel с Excel MCP на этом Mac. macOS может открыть своё окно и попросить пароль, которым вы входите в этот Mac. Excel MCP его не видит. Точные данные: «О сертификате…» внизу окна." }
        if kind == "ssl" { return "Разрешите Excel подключаться к Excel MCP на этом Mac. macOS может открыть своё окно и попросить пароль, которым вы входите в этот Mac. Excel MCP его не видит. Точные данные: «О сертификате…» внизу окна." }
        if action == .uninstall {
            return "Сначала сохраните работу, закройте Excel и подключённые приложения."
        }
        if operation == nil { return "Файлы и настройки приложений не изменятся: мастер только сверит собственные записи о прошлых действиях." }
        return "Будет выполнен один шаг: " + WizardResourceSelector(operation: operation!, client: selectorClient, effectID: nil, historicalGeneration: nil).title + ". Изменённые вами файлы не перезаписываются. Точный план: «Что изменится…» внизу окна."
    }

    /// What removal touches and what it leaves, before anybody agrees to it.
    func removal(from clients: [WizardClient]) -> [WizardFact] {
        [WizardFact(title: "Удалится", text: "надстройка в Excel, фоновая служба, записи Excel MCP в приложениях" + (clients.isEmpty ? "" : ": " + clients.map(\.title).joined(separator: ", "))),
         WizardFact(title: "Не изменится", text: "книги и остальные настройки приложений"),
         WizardFact(title: "Останется в книгах", text: "скрытый лист с прежними значениями. Чтобы его убрать, сначала нажмите «Удалить прежние значения» в панели каждой книги")]
            + (mayAskSSL ? [WizardFact(title: "Спросим отдельно", text: "про сертификат этого Mac")] : [])
    }

    static func decode(_ o: [String: Any], action: WizardAction) throws -> Self {
        let keys: Set<String> = ["version", "action", "stage", "plan_id", "preview_sha256", "preview", "completed_steps", "retained_items", "recovery_retained", "complete", "error_code", "ssl_removal_preview", "recovery_erase_preview", "recovery_erase_result", "owned_files_result", "resource_preview", "resource_outcome", "resource_review"]
        guard Set(o.keys).isSubset(of: keys), let stage = o["stage"] as? String,
              let retained = WizardProjection.bool(o["recovery_retained"]), let complete = WizardProjection.bool(o["complete"]) else { throw WizardWireError.invalid }
        let previewKeys = ["preview", "ssl_removal_preview", "recovery_erase_preview", "resource_preview"].filter { o[$0] != nil }
        guard previewKeys.count <= 1 else { throw WizardWireError.invalid }
        var kind: String?, installation: String?, created: Date?, expiry: Date?, fingerprint: String?, operation: String?
        var selectorClient: WizardClient?, selectorEffect: String?, selectorHistoricalGeneration: UInt64?
        var lines: [String] = [], maySSL = false, erase = false
        if let key = previewKeys.first {
            guard let p = o[key] as? [String: Any], retained, !complete, o["error_code"] == nil,
                  o["completed_steps"] == nil, o["retained_items"] == nil, o["resource_outcome"] == nil,
                  o["resource_review"] == nil || (action == .repair && key == "preview"),
                  o["owned_files_result"] == nil, o["recovery_erase_result"] == nil,
                  WizardProjection.integer(p["version"]) == 1,
                  let id = p["plan_id"] as? String, WizardProjection.hex(id, prefix: "install-v1.", count: 32), o["plan_id"] as? String == id,
                  let hash = o["preview_sha256"] as? String, WizardProjection.hex(hash, prefix: "", count: 64),
                  let install = p["installation_id"] as? String, WizardProjection.hex(install, prefix: "install-v1.", count: 32),
                  let start = WizardSSLTrust.date(p["created_at"] as Any), let end = WizardSSLTrust.date(p["expires_at"] as Any), end > start, end.timeIntervalSince(start) <= 900 else { throw WizardWireError.invalid }
            installation = install; created = start; expiry = end
            let base: Set<String> = ["version", "scope", "plan_id", "installation_id", "generation", "created_at", "expires_at"]
            switch key {
            case "preview":
                guard stage == "preview", p["action"] as? String == action.rawValue,
                      p["scope"] as? String == (action == .uninstall ? "installation-owned-uninstall" : "recorded-uninstall-metadata-only"),
                      Set(p.keys) == base.union(["action", "recovery_policy", "items"]), let gen = WizardProjection.integer(p["generation"]), gen > 0,
                      let policy = p["recovery_policy"] as? String, ["retain", "request-erase"].contains(policy), action == .uninstall || policy == "retain" else { throw WizardWireError.invalid }
                kind = "effects"; erase = policy == "request-erase"
                let items = try WizardProjection.array(p["items"], maximum: 128)
                for item in items {
                    let (summary, currentTrust) = try itemText(item, preview: true)
                    lines.append(summary)
                    if action == .uninstall && currentTrust {
                        maySSL = true
                    }
                }
                lines.insert(action == .uninstall ? "Удалить только собственные ресурсы этой установки; чужие и изменённые ресурсы сохраняются. Сохраните работу и самостоятельно закройте Excel и клиенты перед подтверждением. SSL-доверие удаляется только по отдельному согласию." : "Только сверка записей о состоянии установки. После сверки повторите проверку состояния.", at: 0)
                lines.append(erase ? "Запрошено отдельное решение об удалении recovery. Это согласие ещё не разрешает потерю recovery-данных." : "Recovery-данные сохраняются по умолчанию.")
            case "ssl_removal_preview":
                guard action == .uninstall, stage == "ssl-removal-approval", Set(p.keys) == base.union(["fingerprint", "record_sha256", "domain", "purpose", "hostname", "ca_not_after", "no_atomic_trust_cas"]),
                      p["scope"] as? String == "remove-owned-user-ssl-record-only", (WizardProjection.integer(p["generation"]) ?? 0) > 0 else { throw WizardWireError.invalid }
                kind = "ssl-removal"; fingerprint = try trustRemoval(p); lines = ["Удалить только точную собственную запись SSL-доверия для 127.0.0.1 текущего пользователя.", "SHA-256: " + fingerprint!, "CA до (UTC): " + (p["ca_not_after"] as! String), "Не редактируйте доверие этому сертификату параллельно с системной авторизацией. Неопределённый результат не повторяется автоматически."]
            case "recovery_erase_preview":
                let warnings = ["restore-signing-and-verification-will-be-lost", "operation-status-results-and-resume-identities-will-be-lost", "workbook-snapshots-and-backups-are-not-erased", "no-forensic-wipe-guarantee", "empty-private-file-shells-and-installation-metadata-remain"]
                guard action == .uninstall, stage == "recovery-erase-approval", Set(p.keys) == base.subtracting(["generation"]).union(["files", "bytes", "warnings"]), p["scope"] as? String == "owned-recovery-data-only", p["warnings"] as? [String] == warnings,
                      let files = WizardProjection.integer(p["files"]), files <= 120, let bytes = WizardProjection.integer(p["bytes"]), bytes <= UInt64(Int64.max) else { throw WizardWireError.invalid }
                kind = "erase"; lines = ["Отдельное необратимое решение: удалить только собственные recovery-данные (\(files) файлов, \(bytes) байт).", "Будут потеряны подпись/проверка восстановления, статусы операций, результаты и resume identities. Снимки и резервные копии книг не удаляются. Forensic wipe не гарантируется; пустые файловые оболочки и метаданные установки останутся."]
            default:
                guard action == .repair, stage == "resource-preview", Set(p.keys) == base.union(["operation", "choice_kind", "details"]),
                      let op = p["operation"] as? String, let scopes = WizardResourceSelector.scopes[op], let scope = p["scope"] as? String, scopes.contains(scope),
                      let choice = p["choice_kind"] as? String else { throw WizardWireError.invalid }
                let expected = op == "restart-service" ? "service-restart" : op == "approve-anchor-ssl" ? "ssl" : ["select-anchor", "continue-anchor-selection"].contains(op) ? "anchor-selection" : op == "start-owned-anchor" ? "service" : op == "remove-historical-trust" ? "ssl-removal" : "effects"
                guard choice == expected, let d = p["details"] as? [String: Any], let generation = WizardProjection.integer(p["generation"]),
                      expected == "anchor-selection" ? generation == 0 : generation > 0 else { throw WizardWireError.invalid }
                for field in ["version", "scope", "plan_id", "installation_id", "created_at", "expires_at"] { guard (d[field] as? NSObject) == (p[field] as? NSObject) else { throw WizardWireError.invalid } }
                if expected != "anchor-selection" { guard WizardProjection.integer(d["generation"]) == generation else { throw WizardWireError.invalid } }
                let allowed = base.union(["path", "client", "state", "manifest_path", "origin", "revision", "invitation_lifetime_seconds", "preserve_active_credentials", "kind", "resource_path", "effect_id", "outcome", "service_action", "previous", "candidate", "candidate_path", "candidate_generation", "previous_fingerprint", "ssl", "source_generation", "selected_generation", "selected_fingerprint", "fingerprint", "historical_generation", "record_sha256", "domain", "purpose", "hostname", "ca_not_after", "no_atomic_trust_cas", "replacement_fingerprint", "recorded_phase"])
                guard Set(d.keys).isSubset(of: allowed) else { throw WizardWireError.invalid }
                lines = [WizardResourceSelector(operation: op, client: nil, effectID: nil, historicalGeneration: nil).title, "Область: " + scope]
                for path in ["path", "resource_path", "manifest_path", "candidate_path"] where d[path] != nil { guard let value = try WizardProjection.optionalPath(d[path]) else { throw WizardWireError.invalid }; lines.append(value) }
                if let origin = d["origin"] {
                    guard let origin = origin as? String, origin.hasPrefix("https://127.0.0.1:"), let port = Int(origin.dropFirst(18)), (1024...65535).contains(port), origin == "https://127.0.0.1:\(port)" else { throw WizardWireError.invalid }
                    lines.append(origin)
                }
                if op.contains("manifest") {
                    guard try WizardProjection.optionalPath(d["manifest_path"]) != nil, WizardProjection.integer(d["invitation_lifetime_seconds"]) == 900, WizardProjection.bool(d["preserve_active_credentials"]) == true else { throw WizardWireError.invalid }
                    lines.append("Свежий invite до 15 минут, без отзыва здоровых Add-in credentials.")
                }
                if op == "prepare-anchor" || op == "continue-anchor-bundle" {
                    guard let previous = d["previous"] as? [String: Any], let candidate = d["candidate"] as? [String: Any],
                          previous["installation_id"] as? String == install, candidate["installation_id"] as? String == install,
                          let old = previous["fingerprint"] as? String, WizardProjection.hex(old, prefix: "", count: 64),
                          let new = candidate["ca_fingerprint"] as? String, WizardProjection.hex(new, prefix: "", count: 64),
                          let end = candidate["ca_not_after"] as? String, WizardSSLTrust.date(end) != nil else { throw WizardWireError.invalid }
                    lines += ["Прежний CA: " + old, "Подготовленный CA: " + new + "; срок (UTC): " + end, "Только неизменяемый CA bundle. SSL-доверие и выбор CA требуют своих свежих решений."]
                }
                if let raw = d["client"] { guard let name = raw as? String, let client = WizardClient(rawValue: name) else { throw WizardWireError.invalid }; lines.append(client.title) }
                selectorClient = (d["client"] as? String).flatMap(WizardClient.init(rawValue:))
                if let raw = d["effect_id"] { guard let id = raw as? String, WizardProjection.hex(id, prefix: "effect-v1.", count: 32) else { throw WizardWireError.invalid }; selectorEffect = id; lines.append(id) }
                if let raw = d["historical_generation"] { guard let g = WizardProjection.integer(raw), g >= 2, g <= generation else { throw WizardWireError.invalid }; selectorHistoricalGeneration = g; lines.append("Историческое поколение: \(g)") }
                for key in ["fingerprint", "previous_fingerprint", "selected_fingerprint", "replacement_fingerprint"] where d[key] != nil { guard let value = d[key] as? String, WizardProjection.hex(value, prefix: "", count: 64) else { throw WizardWireError.invalid }; lines.append(key + ": " + value) }
                if expected == "ssl" || op == "classify-anchor-ssl" { guard let ssl = d["ssl"] as? [String: Any] else { throw WizardWireError.invalid }; let trust = try WizardSSLTrust.decode(ssl); fingerprint = trust.fingerprint; lines += ["SHA-256: " + trust.fingerprint, "Только user / SSL / 127.0.0.1; CA до " + trust.notAfter] }
                if expected == "anchor-selection" { guard let value = d["selected_fingerprint"] as? String else { throw WizardWireError.invalid }; fingerprint = value }
                if expected == "service" { guard let value = d["fingerprint"] as? String else { throw WizardWireError.invalid }; fingerprint = value }
                if op == "remove-historical-trust" || op == "classify-historical-trust" { fingerprint = try trustRemoval(d); lines.append("Только точная historical user SSL-запись для 127.0.0.1; текущее доверие сохраняется.") }
                kind = expected; operation = op
                lines.append("Один свежий ресурсный шаг; это не общий повтор и не подтверждение готовности Excel/клиентов. Здоровые credentials и неизвестные результаты сохраняются. После шага нужна новая диагностика.")
                if kind == "ssl" || kind == "ssl-removal" { lines.append("Не меняйте доверие этому сертификату параллельно с системной авторизацией; неизвестный результат не повторяется автоматически.") }
            }
            lines.append("Согласие до (UTC): " + (p["expires_at"] as! String))
        } else {
            guard o["plan_id"] == nil, o["preview_sha256"] == nil else { throw WizardWireError.invalid }
            let terminalStages = ["failed", "approval", "cancelled", "metadata-reconciliation", "outcome-reconciliation", "client-ownership-reconciliation", "bootstrap-close", "service-stop", "owned-files", "client-entries", "ssl-removal", "recovery-policy", "recovery-erase-approval-required", "manual-review-required", "historical-trust-review-required", "metadata-reconciled", "uninstalled-recovery-retained", "uninstalled-recovery-erased", "recovery-erasure-recorded", "resource-approval", "resource-review-required", "resource-step-completed-reevaluate"]
            guard terminalStages.contains(stage) else { throw WizardWireError.invalid }
            if stage == "recovery-erasure-recorded" { guard !complete, !retained, o["error_code"] as? String == "RECOVERY_ERASURE_REVIEW_REQUIRED", o["recovery_erase_result"] != nil, o["owned_files_result"] == nil, o["resource_outcome"] == nil, o["completed_steps"] == nil, o["retained_items"] == nil else { throw WizardWireError.invalid } }
            let errors = ["MAINTENANCE_REVIEW_REQUIRED", "MAINTENANCE_APPROVAL_REQUIRED", "RECOVERY_ERASURE_REVIEW_REQUIRED", "NATIVE_OUTCOME_UNRESOLVED", "OWNED_RESOURCES_RETAINED", "HISTORICAL_TRUST_REMOVAL_UNCONFIRMED", "UNEXPECTED_MAINTENANCE_INPUT", "RESOURCE_REPAIR_APPROVAL_REQUIRED", "RESOURCE_REPAIR_REVIEW_REQUIRED"]
            if let e = o["error_code"] { guard let e = e as? String, errors.contains(e), !complete else { throw WizardWireError.invalid } }
            if complete {
                guard (action == .repair ? stage == "metadata-reconciled" && retained && o["owned_files_result"] == nil && o["recovery_erase_result"] == nil : ["uninstalled-recovery-retained", "uninstalled-recovery-erased"].contains(stage) && o["owned_files_result"] != nil),
                      o["error_code"] == nil, o["resource_outcome"] == nil, o["resource_review"] == nil, o["retained_items"] == nil else { throw WizardWireError.invalid }
                if action == .uninstall {
                    guard let steps = o["completed_steps"] as? [String], ["bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed"].allSatisfy({ required in steps.filter { $0 == required }.count == 1 }) else { throw WizardWireError.invalid }
                    guard stage == "uninstalled-recovery-retained" ? retained : !retained && steps.contains("recovery-data-erased") else { throw WizardWireError.invalid }
                }
            }
            lines = ["Этап: " + stage, "Ниже — результаты, которые вернул процесс обслуживания. Это не проверка живых подключений."]
            if let steps = o["completed_steps"] { guard let steps = steps as? [String], steps.count <= 32, steps.allSatisfy({ WizardResourceSelector.scopes[$0] != nil || ["recorded-metadata-reconciled", "native-outcome-classified", "quarantine-ownership-completed", "bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed", "ssl-trust-removed", "recovery-data-erased"].contains($0) }) else { throw WizardWireError.invalid }; lines.append("Подтверждённые шаги: " + steps.joined(separator: ", ")) }
            if let items = o["retained_items"] { for item in try WizardProjection.array(items, maximum: 256) { lines.append("Сохранено: " + (try itemText(item, preview: false)).0) } }
            if let outcome = o["resource_outcome"] as? [String: Any] {
                let flags: Set<String> = ["step_complete", "directory_committed", "file_committed", "ownership_pending", "effect_pending", "trust_committed", "selection_committed", "service_ready", "service_committed", "listener_consumed", "invitation_issued"]
                guard action == .repair, !complete, retained, Set(outcome.keys).isSubset(of: flags.union(["operation", "outcome"])), let op = outcome["operation"] as? String, WizardResourceSelector.scopes[op] != nil, WizardProjection.bool(outcome["step_complete"]) != nil else { throw WizardWireError.invalid }
                for flag in flags where outcome[flag] != nil { guard WizardProjection.bool(outcome[flag]) != nil else { throw WizardWireError.invalid } }
                if let phase = outcome["outcome"] { guard let phase = phase as? String, ["intent", "committed", "not-applied", "unknown", "conflict"].contains(phase) else { throw WizardWireError.invalid }; lines.append("Исход ресурса: " + phase) }
                operation = op; lines.append(WizardProjection.bool(outcome["step_complete"]) == true ? "Ресурсный шаг завершён; установка требует повторной диагностики." : "Ресурсный шаг не подтверждён полностью.")
                if stage == "resource-step-completed-reevaluate" { guard WizardProjection.bool(outcome["step_complete"]) == true, o["error_code"] == nil, o["completed_steps"] as? [String] == [op], !complete else { throw WizardWireError.invalid } }
                if stage == "resource-review-required" { guard WizardProjection.bool(outcome["step_complete"]) == false else { throw WizardWireError.invalid } }
            } else if o["resource_outcome"] != nil { throw WizardWireError.invalid }
            else if stage == "resource-step-completed-reevaluate" { throw WizardWireError.invalid }
            if let files = o["owned_files_result"] as? [String: Any] {
                guard Set(files.keys) == ["quarantined_items", "retained_items", "effect_pending", "ownership_pending", "cancelled"] else { throw WizardWireError.invalid }
                for flag in ["effect_pending", "ownership_pending", "cancelled"] { guard let value = WizardProjection.bool(files[flag]), !complete || !value else { throw WizardWireError.invalid } }
                let kept = try WizardProjection.array(files["retained_items"], maximum: 2), moved = try WizardProjection.array(files["quarantined_items"], maximum: 2)
                guard kept.count + moved.count <= 2, !complete || kept.isEmpty else { throw WizardWireError.invalid }
                for item in kept { lines.append("Сохранено: " + (try itemText(item, preview: false)).0) }
                for item in moved { lines.append("Перемещено в собственный quarantine: " + (try itemText(item, preview: false, quarantined: true)).0) }
            } else if o["owned_files_result"] != nil { throw WizardWireError.invalid }
            if let result = o["recovery_erase_result"] as? [String: Any] {
                guard Set(result.keys) == ["files_erased", "committed", "pending", "cancelled"], let files = WizardProjection.integer(result["files_erased"]), files <= 120,
                      let committed = WizardProjection.bool(result["committed"]), let pending = WizardProjection.bool(result["pending"]), let cancelled = WizardProjection.bool(result["cancelled"]), !(committed && pending), !retained || files == 0 && !committed, !cancelled || files == 0 && !committed && !pending else { throw WizardWireError.invalid }
                if complete && stage == "uninstalled-recovery-erased" { guard committed && !pending && !cancelled else { throw WizardWireError.invalid } }
                if stage == "recovery-erasure-recorded" { guard committed || pending else { throw WizardWireError.invalid } }
                lines.append("Recovery: \(files) файлов обработано; " + (committed ? "удаление записано" : pending ? "исход требует сверки" : "удаление не подтверждено"))
            } else { guard o["recovery_erase_result"] == nil, retained else { throw WizardWireError.invalid } }
        }
        var selectors: [WizardResourceSelector] = []
        if let review = o["resource_review"] as? [String: Any] {
            guard action == .repair, !complete, Set(review.keys).isSubset(of: ["reason", "next_action", "preserve_recorded_state", "suggested_selectors", "suggestions_truncated"]),
                  let reason = review["reason"] as? String, ["native-resource-proof-or-outcome-requires-review", "resource-selectors-require-fresh-native-preview", "recorded-private-pair-publication-pending", "recorded-uninstall-is-terminal-or-pending"].contains(reason), WizardProjection.bool(review["preserve_recorded_state"]) == true else { throw WizardWireError.invalid }
            selectors = try WizardProjection.array(review["suggested_selectors"] ?? [], maximum: 32).map(WizardResourceSelector.decode)
            guard selectors.enumerated().allSatisfy({ index, item in !selectors.prefix(index).contains(item) }) else { throw WizardWireError.invalid }
            if reason == "recorded-uninstall-is-terminal-or-pending" {
                lines.append("В журнале установки есть действие, результат которого требует сверки. Пока оно не подтверждено, добавление клиентов и восстановление отдельных ресурсов недоступны.")
            } else if reason == "recorded-private-pair-publication-pending" {
                lines.append("Предыдущее обновление локальных записей установки не завершено. Сначала сверьте эти записи.")
            } else if !selectors.isEmpty && previewKeys.isEmpty {
                lines.append("Состояние сохранено. Выберите ресурс, чтобы открыть отдельный план восстановления.")
            }
            if let raw = review["suggestions_truncated"] { guard let truncated = WizardProjection.bool(raw), !truncated || selectors.count == 32 else { throw WizardWireError.invalid }; if truncated { lines.append("Список ограничен; после шага повторите проверку.") } }
        } else if o["resource_review"] != nil { throw WizardWireError.invalid }
        lines.append(retained ? "Recovery-данные сохранены." : "Recovery не сохранён полностью; см. точный результат выше.")
        return Self(stage: stage, kind: kind, installationID: installation, expiry: expiry, created: created, fingerprint: fingerprint, summary: lines.joined(separator: "\n"), selectors: selectors, recoveryRetained: retained, complete: complete, mayAskSSL: maySSL, requestsErase: erase, operation: operation, completedSteps: o["completed_steps"] as? [String] ?? [], selectorClient: selectorClient, selectorEffect: selectorEffect, selectorHistoricalGeneration: selectorHistoricalGeneration)
    }
    private static func trustRemoval(_ p: [String: Any]) throws -> String {
        guard let fingerprint = p["fingerprint"] as? String, WizardProjection.hex(fingerprint, prefix: "", count: 64),
              let hash = p["record_sha256"] as? String, WizardProjection.hex(hash, prefix: "", count: 64),
              p["domain"] as? String == "user", p["purpose"] as? String == "ssl", p["hostname"] as? String == "127.0.0.1", WizardSSLTrust.date(p["ca_not_after"] as Any) != nil, WizardProjection.bool(p["no_atomic_trust_cas"]) == true else { throw WizardWireError.invalid }
        return fingerprint
    }
    private static func itemText(_ raw: Any, preview: Bool, quarantined: Bool = false) throws -> (String, Bool) {
        guard let i = raw as? [String: Any], Set(i.keys).isSubset(of: ["kind", "client", "path", "state", "fingerprint", "historical_generation"]),
              let kind = i["kind"] as? String, ["excel-manifest", "client-config", "launch-agent", "ssl-trust"].contains(kind),
              let path = try WizardProjection.optionalPath(i["path"]), let state = i["state"] as? String else { throw WizardWireError.invalid }
        let historical = WizardProjection.integer(i["historical_generation"])
        if historical != nil || i["fingerprint"] != nil {
            guard kind == "ssl-trust", let historical, historical >= 2, let fingerprint = i["fingerprint"] as? String, WizardProjection.hex(fingerprint, prefix: "", count: 64), state == "historical-trust-removal-unconfirmed" else { throw WizardWireError.invalid }
        } else { guard (quarantined ? ["quarantined"] : preview ? ["owned-resource-review"] : ["review-required", "unknown", "conflict", "missing", "file-missing", "entry-missing"]).contains(state) else { throw WizardWireError.invalid } }
        if let raw = i["client"] { guard kind == "client-config", let name = raw as? String, WizardClient(rawValue: name) != nil else { throw WizardWireError.invalid } }
        return (kind + ": " + path + " (" + state + ")" + (historical.map { " generation \($0), SHA-256 " + (i["fingerprint"] as! String) } ?? ""), kind == "ssl-trust" && historical == nil)
    }
}
