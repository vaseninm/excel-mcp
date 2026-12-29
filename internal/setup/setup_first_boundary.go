package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// Bounded informational projection. No certificate path, native stamp, key,
// password or executable authority crosses this separate owner decision.
type SetupSSLTrustPreview struct {
	Fingerprint      string    `json:"fingerprint"`
	Domain           string    `json:"domain"`
	Purpose          string    `json:"purpose"`
	Hostname         string    `json:"hostname"`
	NotBefore        time.Time `json:"not_before"`
	NotAfter         time.Time `json:"not_after"`
	OriginalExpiry   time.Time `json:"original_expiry"`
	NoAtomicTrustCAS bool      `json:"no_atomic_trust_cas"`
}

func (preview SetupSSLTrustPreview) Validate() error {
	if !digest(preview.Fingerprint) || preview.Domain != "user" || preview.Purpose != "ssl" || preview.Hostname != "127.0.0.1" ||
		!timestamp(preview.NotBefore) || !timestamp(preview.NotAfter) || !preview.NotAfter.After(preview.NotBefore) ||
		!timestamp(preview.OriginalExpiry) || !preview.NoAtomicTrustCAS {
		return ErrInvalidModel
	}
	return nil
}

// Distinct from SetupApplyChoice: generic effect approval cannot approve SSL.
type SetupSSLTrustChoice struct {
	Version                int    `json:"version"`
	Action                 string `json:"action"`
	PlanID                 string `json:"plan_id"`
	PreviewSHA256          string `json:"preview_sha256"`
	Fingerprint            string `json:"fingerprint"`
	ApproveSSL             bool   `json:"approve_ssl"`
	NoConcurrentTrustEdits bool   `json:"no_concurrent_trust_edits"`
}

func (choice SetupSSLTrustChoice) Validate() error {
	if version(choice.Version) != nil || !identity(choice.PlanID) || !digest(choice.PreviewSHA256) || !digest(choice.Fingerprint) ||
		(choice.Action != "approve-ssl" && choice.Action != "cancel") || choice.Action == "cancel" && (choice.ApproveSSL || choice.NoConcurrentTrustEdits) ||
		choice.Action == "approve-ssl" && (!choice.ApproveSSL || !choice.NoConcurrentTrustEdits) {
		return ErrInvalidModel
	}
	return nil
}

func ReadSetupSSLTrustChoice(reader io.Reader) (SetupSSLTrustChoice, error) {
	var choice SetupSSLTrustChoice
	if decode(reader, &choice) != nil || choice.Validate() != nil {
		return SetupSSLTrustChoice{}, ErrInvalidModel
	}
	return choice, nil
}

// Known receipts only. A failed step can have additional unknown effects in
// the retained journal: false does not authorise cleanup or automatic retry.
type SetupFirstProgress struct {
	Step                  string     `json:"step"`
	PrivateStatePrepared  bool       `json:"private_state_prepared,omitempty"`
	TLSPrepared           bool       `json:"tls_prepared,omitempty"`
	OwnerPrepared         bool       `json:"owner_prepared,omitempty"`
	RecoveryPrepared      bool       `json:"recovery_prepared,omitempty"`
	SSLVerified           bool       `json:"ssl_verified,omitempty"`
	TrustPending          bool       `json:"trust_pending,omitempty"`
	ServiceFilesCommitted bool       `json:"service_files_committed,omitempty"`
	ServiceStarted        bool       `json:"service_started,omitempty"`
	ServicePending        bool       `json:"service_pending,omitempty"`
	HandoffPending        bool       `json:"handoff_pending,omitempty"`
	ManifestCommitted     bool       `json:"manifest_committed,omitempty"`
	ManifestPending       bool       `json:"manifest_pending,omitempty"`
	InvitationIssued      bool       `json:"invitation_issued,omitempty"`
	InvitationPending     bool       `json:"invitation_pending,omitempty"`
	InvitationExpiry      *time.Time `json:"invitation_expires_at,omitempty"`
	EnrollmentPending     bool       `json:"enrollment_pending,omitempty"`
	OwnershipPending      bool       `json:"ownership_pending,omitempty"`
	DirectoryPending      bool       `json:"directory_pending,omitempty"`
	ClientsConfigured     bool       `json:"clients_configured,omitempty"`
}

func firstProgress(result FirstSetupResult) SetupFirstProgress {
	p := SetupFirstProgress{Step: result.Stage, PrivateStatePrepared: result.Preparation.Snapshot.Runtime.Generation != 0,
		TLSPrepared: result.Preparation.TLS.CAFingerprint != "", OwnerPrepared: result.Preparation.OwnerCredentialPrepared,
		RecoveryPrepared: result.Preparation.RecoveryPrepared, SSLVerified: result.Trust.SSLVerified, TrustPending: result.Trust.TrustPending,
		ServiceFilesCommitted: result.ServiceFiles.FileCommitted, ServiceStarted: result.ServiceStart.StartCommitted,
		ServicePending: result.ServiceFiles.FilePending || result.ServiceStart.ServicePending, HandoffPending: result.ServiceStart.HandoffPending,
		ManifestCommitted: result.Manifest.ManifestCommitted, ManifestPending: result.Manifest.ManifestPending,
		InvitationIssued: result.Manifest.InvitationIssued, InvitationPending: result.Manifest.InvitationPending,
		EnrollmentPending: result.Manifest.EnrollmentPending,
		OwnershipPending:  result.Trust.OwnershipPending || result.ServiceFiles.OwnershipPending || result.Manifest.OwnershipPending || result.Clients.OwnershipPending,
		DirectoryPending:  result.ServiceFiles.DirectoryPending || result.Manifest.DirectoryPending || result.Clients.DirectoryPending,
		ClientsConfigured: result.Clients.Configured}
	if !result.Manifest.InvitationExpiry.IsZero() {
		expiry := result.Manifest.InvitationExpiry
		p.InvitationExpiry = &expiry
	}
	return p
}

// SetupApplySession is a native child capability, never reconstructed from
// JSON. Existing installations retain the additive-only client session.
type SetupApplySession struct {
	state *setupApplyState
}

type setupApplyState struct {
	mu          sync.Mutex
	preview     SetupPreview
	environment DiscoveryEnvironment
	clients     *SetupClientApplySession
	lease       *EndpointLease
	consumed    bool
	prepared    *FirstInstallPreparation
}

func (SetupApplySession) String() string   { return "setup workflow session [INTERNAL]" }
func (SetupApplySession) GoString() string { return "setup workflow session [INTERNAL]" }
func (SetupApplySession) MarshalJSON() ([]byte, error) {
	return []byte(`"setup workflow session [INTERNAL]"`), nil
}

func BeginSetupApply(ctx context.Context, environment DiscoveryEnvironment, request SetupReadRequest) (*SetupApplySession, SetupApplyResponse, error) {
	return beginSetupApply(ctx, environment, request, nil)
}

func beginSetupApply(ctx context.Context, environment DiscoveryEnvironment, request SetupReadRequest, binder EndpointBinder) (*SetupApplySession, SetupApplyResponse, error) {
	response := SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "failed", ErrorCode: "SETUP_REVIEW_REQUIRED"}
	if ctx == nil || ctx.Err() != nil || request.Validate() != nil {
		return nil, response, ErrInvalidModel
	}
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	preview, err := PreviewSetup(ctx, environment, request.Discovery, binder)
	if err != nil {
		return nil, response, err
	}
	if preview.Discovery.snapshot != nil {
		needsWorkflow := false
		for _, effect := range preview.Plan.Effects {
			needsWorkflow = needsWorkflow || effect.Kind != EffectPrivateState && effect.Kind != EffectClient
		}
		if needsWorkflow {
			prepared, err := loadPreparedFirstResume(ctx, environment, *preview.Discovery.snapshot)
			if err != nil {
				return nil, response, err
			}
			lease, err := reservePreparedFirstEndpoint(ctx, prepared.Snapshot.Runtime)
			if err != nil {
				return nil, response, err
			}
			preview.ResumePrepared = true
			preview.previewDigest = setupPreviewDigest(preview)
			public := publicSetupPreview(preview)
			response = SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "preview", FirstInstall: true, ResumePrepared: true,
				PlanID: preview.Plan.PlanID, PreviewSHA256: preview.previewDigest, Preview: &public}
			return &SetupApplySession{state: &setupApplyState{preview: cloneSetupPreview(preview), environment: environment, lease: lease, prepared: &prepared}}, response, nil
		}
		clients, response, err := beginSetupClientPreview(environment, preview)
		if err != nil {
			return nil, response, err
		}
		return &SetupApplySession{state: &setupApplyState{preview: preview, environment: environment, clients: clients}}, response, nil
	}
	lease, err := ReserveFirstInstallEndpoint(ctx, EndpointCandidate{Listen: preview.Plan.Runtime.Listen, Origin: preview.Plan.Runtime.Origin})
	if err != nil {
		return nil, response, err
	}
	preview, err = RebindUnpublishedPreview(preview, lease, environment.Clock())
	if err != nil {
		_ = lease.Close()
		return nil, response, err
	}
	public := publicSetupPreview(preview)
	response = SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "preview", FirstInstall: true,
		PlanID: preview.Plan.PlanID, PreviewSHA256: preview.previewDigest, Preview: &public}
	return &SetupApplySession{state: &setupApplyState{preview: cloneSetupPreview(preview), environment: environment, lease: lease}}, response, nil
}

func (session *SetupApplySession) ExpiresAt() time.Time {
	if session == nil || session.state == nil {
		return time.Time{}
	}
	return session.state.preview.Plan.ExpiresAt
}

func (session *SetupApplySession) FirstInstall() bool {
	return session != nil && session.state != nil && session.state.clients == nil
}

func (session *SetupApplySession) ResumePrepared() bool {
	return session != nil && session.state != nil && session.state.prepared != nil
}

// Closing only the master's retained descriptor never stops the launched own
// relay or a foreign process. The CLI must defer this on every output/error path.
func (session *SetupApplySession) Close() error {
	if session == nil || session.state == nil {
		return nil
	}
	return session.state.lease.Close()
}

type SetupSSLTrustApprover func(context.Context, SetupApplyResponse) (SetupSSLTrustChoice, error)

func (session *SetupApplySession) Apply(ctx context.Context, choice SetupApplyChoice, approveTrust SetupSSLTrustApprover) (SetupApplyResponse, error) {
	return session.apply(ctx, choice, approveTrust, firstWorkflowBoundary{})
}

// Opt-in public metadata only. A failed writer stops subsequent phases; prior
// durable effects remain known/unknown for reconciliation, never rollback.
func (session *SetupApplySession) ApplyWithProgress(ctx context.Context, choice SetupApplyChoice, approveTrust SetupSSLTrustApprover, observe func(SetupApplyResponse) error) (SetupApplyResponse, error) {
	boundary := firstWorkflowBoundary{}
	if observe != nil && session != nil && session.state != nil {
		boundary.progress = func(p SetupFirstProgress) error {
			return observe(SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "progress", FirstInstall: true,
				ResumePrepared: session.ResumePrepared(), PlanID: session.state.preview.Plan.PlanID, FirstProgress: &p,
				OwnershipPending: p.OwnershipPending, DirectoryPending: p.DirectoryPending})
		}
	}
	return session.apply(ctx, choice, approveTrust, boundary)
}

func (session *SetupApplySession) apply(ctx context.Context, choice SetupApplyChoice, approveTrust SetupSSLTrustApprover, boundary firstWorkflowBoundary) (SetupApplyResponse, error) {
	response := SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "failed", ErrorCode: "SETUP_APPROVAL_REQUIRED"}
	if session == nil || session.state == nil {
		return response, ErrSetupApproval
	}
	native := session.state
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return response, ErrSetupApproval
	}
	native.consumed = true
	if native.clients != nil {
		return native.clients.Apply(ctx, choice)
	}
	response.FirstInstall = true
	response.ResumePrepared = native.prepared != nil
	preview := native.preview
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != preview.Plan.PlanID || choice.PreviewSHA256 != preview.previewDigest {
		return response, ErrSetupApproval
	}
	response.PlanID = preview.Plan.PlanID
	if choice.Action == "cancel" || !choice.ApproveEffects {
		response.Stage, response.ErrorCode = "cancelled", ""
		return response, nil
	}
	if approveTrust == nil {
		return response, ErrTrustConsent
	}
	approval, err := approveSetupPreview(preview, native.environment.Platform, native.environment.Clock(), native.prepared)
	if err != nil {
		return response, err
	}
	result, err := applyApprovedFirstSetup(ctx, native.environment, approval, native.lease, func(ctx context.Context, target FirstSSLTrustPreview) (FirstSSLTrustChoice, error) {
		public := SetupSSLTrustPreview{Fingerprint: target.Target.Fingerprint, Domain: target.Target.Domain, Purpose: target.Target.Purpose,
			Hostname: target.Target.Hostname, NotBefore: target.Target.NotBefore, NotAfter: target.Target.NotAfter,
			OriginalExpiry: target.OriginalExpiry, NoAtomicTrustCAS: target.NoAtomicTrustCAS}
		hash := sslTrustPreviewDigest(target.PlanID, public)
		frame := SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "ssl-trust-preview", FirstInstall: true, ResumePrepared: response.ResumePrepared,
			PlanID: target.PlanID, PreviewSHA256: hash, SSLTrustPreview: &public}
		choice, err := approveTrust(ctx, frame)
		if err != nil || choice.Validate() != nil || choice.PlanID != target.PlanID || choice.PreviewSHA256 != hash || choice.Fingerprint != public.Fingerprint {
			return FirstSSLTrustChoice{}, ErrTrustConsent
		}
		return FirstSSLTrustChoice{Version: ModelVersion, Fingerprint: choice.Fingerprint,
			ApproveSSL: choice.Action == "approve-ssl" && choice.ApproveSSL, NoConcurrentTrustEdits: choice.NoConcurrentTrustEdits}, nil
	}, boundary)
	progress := firstProgress(result)
	response.FirstProgress = &progress
	response.Changed, response.PreparedDirectories = result.Clients.Changed, len(result.Clients.PreparedDirectories)
	response.OwnershipPending, response.DirectoryPending = progress.OwnershipPending, progress.DirectoryPending
	if err != nil {
		response.ErrorCode = "SETUP_RECONCILE_REQUIRED"
		return response, err
	}
	response.Stage, response.ErrorCode = "configured-waiting-for-activation", ""
	return response, nil
}

func sslTrustPreviewDigest(planID string, preview SetupSSLTrustPreview) string {
	// Domain-separated from generic setup previews; correlate the exact plan,
	// actual certificate, scope and original deadline, not a stale UI boolean.
	raw, _ := json.Marshal(struct {
		Domain  string               `json:"domain"`
		PlanID  string               `json:"plan_id"`
		Preview SetupSSLTrustPreview `json:"preview"`
	}{"excel-mcp-first-ssl-consent-v1", planID, preview})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validateFirstApplyResponse(response SetupApplyResponse) error {
	switch response.Stage {
	case "preview":
		if response.Preview == nil || response.Preview.ResumePrepared != response.ResumePrepared ||
			!response.ResumePrepared && (response.Preview.Plan.BasedOnGeneration != 0 || response.Preview.Plan.Runtime.Generation != 1) ||
			response.ResumePrepared && (response.Preview.Plan.BasedOnGeneration < 1 || response.Preview.Plan.BasedOnGeneration > 3 || response.Preview.Plan.Runtime.Generation != response.Preview.Plan.BasedOnGeneration+1) || response.SSLTrustPreview != nil || response.FirstProgress != nil {
			return ErrInvalidModel
		}
	case "ssl-trust-preview":
		if !identity(response.PlanID) || response.SSLTrustPreview == nil || response.SSLTrustPreview.Validate() != nil ||
			response.PreviewSHA256 != sslTrustPreviewDigest(response.PlanID, *response.SSLTrustPreview) || response.Preview != nil || response.Report != nil ||
			response.FirstProgress != nil || response.ErrorCode != "" || len(response.Changed) != 0 || response.PreparedDirectories != 0 || response.OwnershipPending || response.DirectoryPending {
			return ErrInvalidModel
		}
	case "progress", "configured-waiting-for-activation", "failed":
		if response.SSLTrustPreview != nil || response.Preview != nil || response.Report != nil || response.PreviewSHA256 != "" ||
			response.FirstProgress != nil && response.FirstProgress.Validate() != nil {
			return ErrInvalidModel
		}
		if response.FirstProgress != nil && !identity(response.PlanID) || response.FirstProgress == nil &&
			(len(response.Changed) != 0 || response.PreparedDirectories != 0 || response.OwnershipPending || response.DirectoryPending) {
			return ErrInvalidModel
		}
		if response.FirstProgress != nil && (response.OwnershipPending != response.FirstProgress.OwnershipPending || response.DirectoryPending != response.FirstProgress.DirectoryPending) {
			return ErrInvalidModel
		}
		if response.Stage == "progress" && (!identity(response.PlanID) || response.FirstProgress == nil || response.ErrorCode != "" ||
			response.FirstProgress.Step == "configured-waiting-for-activation" || len(response.Changed) != 0 || response.PreparedDirectories != 0) {
			return ErrInvalidModel
		}
		if response.Stage == "configured-waiting-for-activation" && (!identity(response.PlanID) || response.ErrorCode != "" || response.FirstProgress == nil || !response.FirstProgress.complete()) {
			return ErrInvalidModel
		}
	case "cancelled":
		if response.SSLTrustPreview != nil || response.FirstProgress != nil {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	return nil
}

func (p SetupFirstProgress) Validate() error {
	switch p.Step {
	case "approval", "private-preparation", "trust-consent", "ssl-trust", "service-files", "service-start", "manifest", "clients", "configured-waiting-for-activation":
	default:
		return ErrInvalidModel
	}
	if p.InvitationExpiry != nil && !timestamp(*p.InvitationExpiry) || p.InvitationIssued && p.InvitationExpiry == nil ||
		p.TLSPrepared && !p.PrivateStatePrepared || (p.OwnerPrepared || p.RecoveryPrepared) && !p.TLSPrepared ||
		p.SSLVerified && (!p.OwnerPrepared || !p.RecoveryPrepared) || p.ServiceFilesCommitted && !p.SSLVerified ||
		p.ServiceStarted && !p.ServiceFilesCommitted || p.ManifestCommitted && (!p.ServiceStarted || !p.InvitationIssued) ||
		p.ClientsConfigured && !p.ManifestCommitted {
		return ErrInvalidModel
	}
	return nil
}

func (p SetupFirstProgress) complete() bool {
	return p.Validate() == nil && p.Step == "configured-waiting-for-activation" && p.PrivateStatePrepared && p.TLSPrepared &&
		p.OwnerPrepared && p.RecoveryPrepared && p.SSLVerified && p.ServiceFilesCommitted && p.ServiceStarted && p.ManifestCommitted &&
		p.InvitationIssued && p.ClientsConfigured && !p.TrustPending && !p.ServicePending && !p.HandoffPending && !p.ManifestPending &&
		!p.InvitationPending && !p.EnrollmentPending && !p.OwnershipPending && !p.DirectoryPending
}
