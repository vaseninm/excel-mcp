//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// A read-only prerequisite check, not root selection/start/stop consent.
// A live replacement requires a separate journalled selector, which is not
// implied by these flags or an installation label/PID supplied in JSON.
// Unloaded job evidence is not plist ownership or a free endpoint. Those
// resource/identity checks remain separate in the controlled transition.
type ExpiredAnchorActivationEvidence struct {
	ReplacementSSLVerified bool   `json:"replacement_ssl_verified"`
	ServiceState           string `json:"service_state"`
	ServiceUnloaded        bool   `json:"service_unloaded"`
}
type ExpiredAnchorActivationReviewSession struct {
	native *expiredAnchorActivationReviewState
}
type expiredAnchorActivationReviewState struct {
	mu      sync.Mutex
	ssl     *expiredAnchorSSLTrustState
	service UninstallServiceObserver
	agent   LaunchAgent
	preview ExpiredAnchorSSLTrustPreview
	closed  bool
}

func (ExpiredAnchorActivationReviewSession) String() string {
	return "expired anchor activation review [OBSERVATION ONLY]"
}
func (session ExpiredAnchorActivationReviewSession) GoString() string { return session.String() }
func (session ExpiredAnchorActivationReviewSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *ExpiredAnchorActivationReviewSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.closed = true
	}
	return nil
}

func BeginExpiredAnchorActivationReview(ctx context.Context, state *PrivateState, observer UninstallServiceObserver, clock func() time.Time, random io.Reader) (*ExpiredAnchorActivationReviewSession, ExpiredAnchorSSLTrustPreview, error) {
	var preview ExpiredAnchorSSLTrustPreview
	ssl, original, _, err := BeginExpiredAnchorSSLTrustReconciliation(ctx, state, clock, random)
	if err != nil {
		return nil, preview, err
	}
	defer ssl.Close()
	// Neither a pending attempt nor independently matching native settings can
	// substitute for acknowledged replacement trust before activation.
	record := ssl.native.record
	if record == nil || record.Effect.Phase != EffectCommitted || record.Effect.After == nil || record.AcknowledgedAt == nil {
		return nil, preview, ErrTrustOutcome
	}
	agent, err := ManagedLaunchAgent(ssl.native.observer.publication.record.Source.Runtime, state.platform)
	if err != nil {
		return nil, preview, err
	}
	if observer == nil {
		observer, err = NewLocalLaunchd(ssl.native.observer.publication.record.Source.Runtime, state.platform)
		if err != nil {
			return nil, preview, err
		}
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if ssl.native.guardLocked(ctx) != nil {
		return nil, preview, ErrTrustConflict
	}
	preview = original
	preview.Scope = "committed-expired-anchor-pre-activation-observation-only"
	return &ExpiredAnchorActivationReviewSession{native: &expiredAnchorActivationReviewState{ssl: ssl.native, service: observer, agent: agent, preview: preview}}, preview, nil
}

func (session *ExpiredAnchorActivationReviewSession) Observe(ctx context.Context) (result ExpiredAnchorActivationEvidence, resultErr error) {
	result.ServiceState = "not-observed"
	if session == nil || session.native == nil || ctx == nil || ctx.Err() != nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.closed || native.service == nil {
		return result, ErrSetupApproval
	}
	ssl := native.ssl
	state := ssl.observer.publication.candidate.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if ssl.guardLocked(ctx) != nil || ssl.record == nil || ssl.record.Effect.Phase != EffectCommitted || ssl.record.Effect.After == nil {
		return result, ErrTrustConflict
	}
	remaining := native.preview.ExpiresAt.Sub(ssl.observer.publication.candidate.clock())
	if remaining <= 0 {
		return result, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	observed, err := (&expiredAnchorSSLNative{state: ssl}).Observe(ctx, ssl.observer.target)
	if err != nil {
		return result, ErrTrustUnavailable
	}
	proof, err := macSSLTrustProof(ssl.observer.target, observed)
	if err != nil || !proof.NarrowSSL || proof != *ssl.record.Effect.After {
		return result, ErrTrustConflict
	}
	result.ReplacementSSLVerified = true // Exact target only, never Excel readiness.
	for i := 0; i < 2; i++ {
		result.ServiceState = "unavailable"
		service, err := native.service.Inspect(ctx, native.agent)
		if err != nil || !service.valid() || ssl.guardLocked(ctx) != nil {
			return result, ErrServiceUnavailable
		}
		if service.Loaded {
			// This scope covers an expired initial CA. TLS cannot authenticate
			// its loaded service. Even a matching label/plist or positive PID
			// never enables a bootout, historical-time TLS bypass or live reload.
			result.ServiceState = "loaded-manual-review"
			return result, ErrServiceRepair
		}
	}
	if ssl.guardLocked(ctx) != nil {
		return result, ErrServiceUnavailable
	}
	result.ServiceState, result.ServiceUnloaded = "unloaded", true
	return result, nil
}
