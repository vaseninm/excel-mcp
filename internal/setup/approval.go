package setup

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"time"
)

var ErrSetupApproval = errors.New("setup effects need a current locally derived and explicitly approved preview")

// A capability held only by the local owner workflow after its effect preview.
// JSON Plan/boolean/labels cannot construct its private fields. CLI/GUI wiring
// must rederive a submitted plan locally before asking this owner boundary to
// approve it; public plan IDs are correlation data, never credentials.
type ApprovedSetupPreview struct {
	preview     SetupPreview
	platform    Platform
	approvedAt  time.Time
	firstResume *FirstInstallPreparation
}

func (ApprovedSetupPreview) String() string   { return "setup effect approval [INTERNAL]" }
func (ApprovedSetupPreview) GoString() string { return "setup effect approval [INTERNAL]" }
func (ApprovedSetupPreview) MarshalJSON() ([]byte, error) {
	return []byte(`"setup effect approval [INTERNAL]"`), nil
}

// No disk/native/network effect occurs here. The trusted local owner UI calls
// this only after displaying/approving the actual preview. All private source
// snapshots and edits must be present and coherently rederived, not JSON data.
func ApproveSetupPreview(preview SetupPreview, platform Platform, now time.Time) (*ApprovedSetupPreview, error) {
	return approveSetupPreview(preview, platform, now, nil)
}

func approveSetupPreview(preview SetupPreview, platform Platform, now time.Time, resume *FirstInstallPreparation) (*ApprovedSetupPreview, error) {
	if preview.ResumePrepared != (resume != nil) || resume != nil && (preview.Discovery.snapshot == nil || !reflect.DeepEqual(*preview.Discovery.snapshot, resume.Snapshot) || resume.resumeProof == nil) {
		return nil, ErrSetupApproval
	}
	if !preview.locallyDerived || preview.derivedPlatform != platform || !digest(preview.previewDigest) || setupPreviewDigest(preview) != preview.previewDigest || preview.Plan.Validate(now) != nil || preview.Plan.Runtime.ValidatePlatform(platform) != nil || !preview.Discovery.ReadyToPlan() ||
		preview.Discovery.App.Path != preview.Plan.Runtime.AppBundle || len(preview.Discovery.Clients) != len(preview.Plan.Clients) || len(preview.edits) != len(preview.Plan.Clients) {
		return nil, ErrSetupApproval
	}
	if before := preview.Discovery.snapshot; before != nil {
		runtime := before.Runtime
		if runtime.Generation == ^uint64(0) {
			return nil, ErrSetupApproval
		}
		runtime.Generation++
		if preview.Plan.Runtime != runtime || preview.Plan.BasedOnGeneration != before.Runtime.Generation {
			return nil, ErrSetupApproval
		}
	} else if preview.Plan.BasedOnGeneration != 0 || preview.Plan.Runtime.Generation != 1 {
		return nil, ErrSetupApproval
	}
	for index, client := range preview.Discovery.Clients {
		if client.Client != preview.Plan.Clients[index] {
			return nil, ErrSetupApproval
		}
		edit, err := discoveryClientEdit(client, preview.Plan.Runtime)
		if err != nil || !reflect.DeepEqual(edit, preview.edits[client.Client]) {
			return nil, ErrSetupApproval
		}
	}
	if !reflect.DeepEqual(preview.Plan.Effects, expectedPreviewEffects(preview)) {
		return nil, ErrSetupApproval
	}
	return &ApprovedSetupPreview{preview: cloneSetupPreview(preview), platform: platform, approvedAt: now, firstResume: resume}, nil
}

func expectedPreviewEffects(preview SetupPreview) []PlannedEffect {
	effects := []PlannedEffect{{Kind: EffectPrivateState}}
	if preview.Discovery.snapshot == nil {
		for _, kind := range []EffectKind{EffectTLS, EffectTrust, EffectService, EffectManifest} {
			effects = append(effects, PlannedEffect{Kind: kind})
		}
	} else {
		for _, item := range []struct {
			resource ResourceKind
			effect   EffectKind
		}{{ResourceTrust, EffectTrust}, {ResourceService, EffectService}, {ResourceManifest, EffectManifest}} {
			present := false
			for _, resource := range preview.Discovery.snapshot.Installation.Resources {
				present = present || resource.Kind == item.resource
			}
			if !present {
				effects = append(effects, PlannedEffect{Kind: item.effect})
			}
		}
	}
	for _, client := range preview.Discovery.Clients {
		if !preview.edits[client.Client].Changed {
			continue
		}
		effect := PlannedEffect{Kind: EffectClient, Client: client.Client}
		if client.file.Exists {
			effect.Before = &ResourceStamp{Path: client.ConfigPath, Identity: client.file.Stamp.Identity, SHA256: client.file.Stamp.SHA256}
		}
		effects = append(effects, effect)
	}
	return effects
}

func cloneSetupPreview(preview SetupPreview) SetupPreview {
	copy := preview
	copy.discoveryRequest = cloneDiscoveryRequest(preview.discoveryRequest)
	copy.Plan.Clients = slices.Clone(preview.Plan.Clients)
	copy.Plan.Effects = slices.Clone(preview.Plan.Effects)
	for index, effect := range copy.Plan.Effects {
		if effect.Before != nil {
			stamp := *effect.Before
			copy.Plan.Effects[index].Before = &stamp
		}
	}
	copy.Discovery.Clients = slices.Clone(preview.Discovery.Clients)
	for index, client := range copy.Discovery.Clients {
		copy.Discovery.Clients[index].Directories = slices.Clone(client.Directories)
		copy.Discovery.Clients[index].file.Data = bytes.Clone(client.file.Data)
		if client.owned != nil {
			owned := *client.owned
			copy.Discovery.Clients[index].owned = &owned
		}
	}
	if preview.Discovery.snapshot != nil {
		snapshot := *preview.Discovery.snapshot
		snapshot.Installation.Resources = slices.Clone(snapshot.Installation.Resources)
		copy.Discovery.snapshot = &snapshot
	}
	copy.edits = make(map[Client]ClientEdit, len(preview.edits))
	for client, edit := range preview.edits {
		edit.After = bytes.Clone(edit.After)
		copy.edits[client] = edit
	}
	return copy
}

func cloneDiscoveryRequest(request DiscoveryRequest) DiscoveryRequest {
	request.Clients = slices.Clone(request.Clients)
	request.Codex.ObservedOtherHomes = slices.Clone(request.Codex.ObservedOtherHomes)
	request.ClaudeCode.ObservedOtherHomes = slices.Clone(request.ClaudeCode.ObservedOtherHomes)
	request.GeminiCLI.ObservedOtherHomes = slices.Clone(request.GeminiCLI.ObservedOtherHomes)
	request.Antigravity.ObservedOtherHomes = slices.Clone(request.Antigravity.ObservedOtherHomes)
	return request
}

func (approval *ApprovedSetupPreview) validate(ctx context.Context, platform Platform, now time.Time) error {
	if approval == nil || ctx == nil || ctx.Err() != nil || approval.platform != platform || !timestamp(approval.approvedAt) ||
		approval.approvedAt.After(now) || !approval.preview.locallyDerived || approval.preview.previewDigest != setupPreviewDigest(approval.preview) || approval.preview.Plan.Validate(now) != nil {
		return ErrSetupApproval
	}
	return nil
}
