package setup

import (
	"context"
	"encoding/json"
	"path"
	"time"
)

// SetupPreview is internal: only Plan/Discovery may cross IPC. Edits and loaded
// snapshots are not serialized. A preview never grants write/trust authority.
type SetupPreview struct {
	Plan             Plan      `json:"plan"`
	Discovery        Discovery `json:"discovery"`
	Noop             bool      `json:"noop"`
	ResumePrepared   bool      `json:"resume_prepared,omitempty"`
	edits            map[Client]ClientEdit
	locallyDerived   bool
	previewDigest    string
	derivedPlatform  Platform
	discoveryFiles   ReadOnlyFS
	discoveryRequest DiscoveryRequest
}

func PreviewSetup(ctx context.Context, environment DiscoveryEnvironment, request DiscoveryRequest, binder EndpointBinder) (SetupPreview, error) {
	var result SetupPreview
	clock := environment.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	now := clock()
	if !timestamp(now) {
		return result, ErrInvalidModel
	}
	var err error
	result.Discovery, err = DiscoverSetup(ctx, environment, request)
	if err != nil {
		return result, err
	}
	if !result.Discovery.ReadyToPlan() {
		return result, ErrDiscovery
	}
	var existing *RuntimeConfig
	if result.Discovery.snapshot != nil {
		existing = &result.Discovery.snapshot.Runtime
		if existing.Generation == ^uint64(0) {
			return result, ErrInvalidModel
		}
	}
	endpoint, err := SelectEndpoint(ctx, existing, binder)
	if err != nil {
		return result, err
	}
	var runtime RuntimeConfig
	if existing != nil {
		runtime = *existing
		runtime.Generation++
	} else {
		id, err := NewIdentity(environment.Random)
		if err != nil {
			return result, err
		}
		root := path.Join(environment.Platform.ConfigDir, "excel-live-mcp")
		runtime = RuntimeConfig{Version: ModelVersion, InstallationID: id, Generation: 1,
			AppBundle: result.Discovery.App.Path, Executable: path.Join(result.Discovery.App.Path, "Contents/MacOS/excel-live-mcp"),
			StateDir: root, Listen: endpoint.Listen, Origin: endpoint.Origin,
			TLS: TLSPaths{CA: path.Join(root, "tls/ca.pem"), Certificate: path.Join(root, "tls/server-chain.pem"), PrivateKey: path.Join(root, "tls/server-key.pem")}}
	}
	planID, err := NewIdentity(environment.Random)
	if err != nil {
		return result, err
	}
	plan := Plan{Version: ModelVersion, PlanID: planID, BasedOnGeneration: runtime.Generation - 1, CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute), Runtime: runtime,
		Clients: append([]Client(nil), request.Clients...), Effects: []PlannedEffect{{Kind: EffectPrivateState}}}
	// No endpoint-dependent artifact is published during first-install planning.
	// Actual bind and Mac feasibility gates remain workflow prerequisites.
	if existing == nil {
		for _, kind := range []EffectKind{EffectTLS, EffectTrust, EffectService, EffectManifest} {
			plan.Effects = append(plan.Effects, PlannedEffect{Kind: kind})
		}
	} else {
		for _, item := range []struct {
			resource ResourceKind
			effect   EffectKind
		}{{ResourceTrust, EffectTrust}, {ResourceService, EffectService}, {ResourceManifest, EffectManifest}} {
			found := false
			for _, resource := range result.Discovery.snapshot.Installation.Resources {
				found = found || resource.Kind == item.resource
			}
			if !found {
				plan.Effects = append(plan.Effects, PlannedEffect{Kind: item.effect})
			}
		}
	}
	result.edits = map[Client]ClientEdit{}
	for _, client := range result.Discovery.Clients {
		edit, err := discoveryClientEdit(client, runtime)
		if err != nil {
			return result, err
		}
		result.edits[client.Client] = edit
		if edit.Changed {
			effect := PlannedEffect{Kind: EffectClient, Client: client.Client}
			if client.file.Exists {
				effect.Before = &ResourceStamp{Path: client.ConfigPath, Identity: client.file.Stamp.Identity, SHA256: client.file.Stamp.SHA256}
			}
			plan.Effects = append(plan.Effects, effect)
		}
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err := plan.Validate(clock()); err != nil || plan.Runtime.ValidatePlatform(environment.Platform) != nil {
		return result, ErrInvalidModel
	}
	result.Plan, result.Noop = plan, existing != nil && len(plan.Effects) == 1
	result.derivedPlatform = environment.Platform
	result.discoveryFiles = environment.Files
	if result.discoveryFiles == nil {
		result.discoveryFiles = LocalReadOnlyFS{}
	}
	result.discoveryRequest = cloneDiscoveryRequest(request)
	result.locallyDerived, result.previewDigest = true, setupPreviewDigest(result)
	return result, nil
}

func setupPreviewDigest(preview SetupPreview) string {
	raw, err := json.Marshal(preview)
	if err != nil {
		return ""
	}
	return contentDigest(raw)
}

func discoveryClientEdit(client ClientDiscovery, runtime RuntimeConfig) (ClientEdit, error) {
	switch client.Client {
	case ClientCodex:
		return EditCodex(client.file.Data, runtime, client.owned, false)
	case ClientClaudeDesktop:
		return EditClaudeDesktop(client.file.Data, runtime, client.owned, false)
	case ClientClaudeCode:
		return EditClaudeCode(client.file.Data, runtime, client.profile, client.owned, false)
	case ClientGeminiCLI:
		return EditGeminiCLI(client.file.Data, runtime, client.owned, false)
	case ClientAntigravity:
		return EditAntigravity(client.file.Data, runtime, client.owned, false)
	}
	return ClientEdit{}, ErrInvalidModel
}

func discoveryOwnedClient(snapshot *Snapshot, file ClientFileSnapshot) (*OwnedClientEntry, error) {
	entrySHA, present, err := discoveryEntry(file.Target.Client, file.Data)
	if err != nil {
		return nil, err
	}
	if snapshot != nil {
		for _, resource := range snapshot.Installation.Resources {
			if resource.Kind != ResourceClient || resource.Client != file.Target.Client {
				continue
			}
			// Matching command bytes never adopt a manual entry. Only the exact
			// trusted full-file stamp allows deriving its internal entry digest.
			if !file.Exists || !present || resource.Stamp != (ResourceStamp{Path: file.Target.Path, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256}) {
				return nil, ErrClientOwnership
			}
			return &OwnedClientEntry{InstallationID: snapshot.Runtime.InstallationID, Client: file.Target.Client, EntrySHA256: entrySHA}, nil
		}
	}
	if present {
		return nil, ErrClientCollision
	}
	return nil, nil
}

func discoveryEntry(client Client, data []byte) (string, bool, error) {
	if data == nil {
		return "", false, nil
	}
	if client == ClientCodex {
		root, err := readCodexTOML(data)
		if err != nil {
			return "", false, err
		}
		servers, _ := root["mcp_servers"].(map[string]any)
		entry, present := servers[ManagedServerName].(map[string]any)
		if present {
			return tomlEntryDigest(entry), true, nil
		}
		return "", false, nil
	}
	if googleClient(client) {
		var err error
		data, err = googleJSON(data)
		if err != nil {
			return "", false, err
		}
	}
	if err := validateClientJSON(data); err != nil {
		return "", false, err
	}
	root, err := jsonObject(data)
	if err != nil {
		return "", false, err
	}
	servers, present := root["mcpServers"]
	if !present {
		return "", false, nil
	}
	entries, err := jsonObject(servers)
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if err := validateServerJSON(entry); err != nil {
			return "", false, err
		}
	}
	entry, present := entries[ManagedServerName]
	if present {
		return entryDigest(entry), true, nil
	}
	return "", false, nil
}

// DiscoveryStatus reports configuration evidence only. It does not infer SSL
// trust, relay/workbook health or a client connection from files/app presence.
func DiscoveryStatus(discovery Discovery, now time.Time) (Report, error) {
	report := Report{Version: ModelVersion, GeneratedAt: now, Checks: []Check{}}
	private := Check{Component: "private-state", State: StateNotConfigured, Evidence: EvidenceNone, NextAction: "approve-setup"}
	if snapshot := discovery.snapshot; snapshot != nil {
		report.InstallationID, report.Generation = snapshot.Runtime.InstallationID, snapshot.Runtime.Generation
		private.State, private.Evidence, private.ObservedAt, private.NextAction = StateConfigured, EvidenceConfiguration, &now, "none"
	}
	if discovery.PrivateIssue != "" {
		private.State, private.NextAction = StateRepairRequired, "review-conflict"
		private.Code = discovery.privateCode
		if private.Code == "" {
			private.Code = "STATE_UNAVAILABLE"
		}
	}
	report.Checks = append(report.Checks, private)
	for _, client := range discovery.Clients {
		check := Check{Component: "client-config", Client: client.Client, State: StateNotConfigured, Evidence: EvidenceNone, NextAction: "approve-setup"}
		if client.configuration != nil {
			check = *client.configuration
			if check.Evidence == EvidenceConfiguration {
				check.ObservedAt = &now
			}
		} else if client.Issue != "" {
			check.State, check.Code, check.NextAction = StateFailed, "CONFIG_UNAVAILABLE", "review-conflict"
		}
		connection := Check{Component: "client-connection", Client: client.Client, State: StateNotTested, Evidence: EvidenceNone, NextAction: "none", Code: "CHECK_UNAVAILABLE"}
		report.Checks = append(report.Checks, check, connection)
	}
	return report, report.Validate()
}
