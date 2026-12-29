package setup

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"sync"
	"time"
)

// Separate removal consent, never a setup-effects approval or permission to
// trust/import a replacement. Record digest and private native identity bind
// the exact user-domain SSL record displayed by this owner session.
type SSLTrustRemovalPreview struct {
	Version          int       `json:"version"`
	Scope            string    `json:"scope"`
	PlanID           string    `json:"plan_id"`
	InstallationID   string    `json:"installation_id"`
	Generation       uint64    `json:"generation"`
	CreatedAt        time.Time `json:"created_at"`
	ExpiresAt        time.Time `json:"expires_at"`
	Fingerprint      string    `json:"fingerprint"`
	RecordSHA256     string    `json:"record_sha256"`
	Domain           string    `json:"domain"`
	Purpose          string    `json:"purpose"`
	Hostname         string    `json:"hostname"`
	CANotAfter       time.Time `json:"ca_not_after"`
	NoAtomicTrustCAS bool      `json:"no_atomic_trust_cas"`
}

type SSLTrustRemovalChoice struct {
	Version                int    `json:"version"`
	Action                 string `json:"action"`
	PlanID                 string `json:"plan_id"`
	PreviewSHA256          string `json:"preview_sha256"`
	ApproveRemoval         bool   `json:"approve_ssl_removal"`
	NoConcurrentTrustEdits bool   `json:"no_concurrent_trust_edits"`
}

func (choice SSLTrustRemovalChoice) Validate() error {
	if version(choice.Version) != nil || !identity(choice.PlanID) || !digest(choice.PreviewSHA256) ||
		(choice.Action != "approve-ssl-removal" && choice.Action != "cancel") || choice.Action == "cancel" && choice.ApproveRemoval ||
		choice.ApproveRemoval && !choice.NoConcurrentTrustEdits {
		return ErrInvalidModel
	}
	return nil
}

func ReadSSLTrustRemovalChoice(reader io.Reader) (SSLTrustRemovalChoice, error) {
	var choice SSLTrustRemovalChoice
	if decode(reader, &choice) != nil || choice.Validate() != nil {
		return SSLTrustRemovalChoice{}, ErrInvalidModel
	}
	return choice, nil
}

type SSLTrustRemovalSession struct{ native *sslTrustRemovalSessionState }
type sslTrustRemovalSessionState struct {
	mu         sync.Mutex
	state      *PrivateState
	observer   UninstallSSLTrustObserver
	review     UninstallTrustReview
	preview    SSLTrustRemovalPreview
	digest     string
	consumed   bool
	observedAt time.Time
}

func (SSLTrustRemovalSession) String() string   { return "SSL removal session [INTERNAL]" }
func (SSLTrustRemovalSession) GoString() string { return "SSL removal session [INTERNAL]" }
func (SSLTrustRemovalSession) MarshalJSON() ([]byte, error) {
	return []byte(`"SSL removal session [INTERNAL]"`), nil
}

// A native approval is intentionally not usable by the install trust adapter.
// Consent approval itself performs no effect. The one-shot removal phase must
// journal intent, recheck this original consent and exact before-state, obtain
// OS authorisation and retain uncertain outcomes without replay.
type ApprovedSSLTrustRemoval struct {
	state                  *PrivateState
	observer               UninstallSSLTrustObserver
	review                 UninstallTrustReview
	createdAt              time.Time
	expiresAt              time.Time
	approvedAt             time.Time
	noConcurrentTrustEdits bool
	dispatch               *sslTrustRemovalDispatch
}

func (ApprovedSSLTrustRemoval) String() string   { return "SSL removal approval [INTERNAL]" }
func (ApprovedSSLTrustRemoval) GoString() string { return "SSL removal approval [INTERNAL]" }
func (ApprovedSSLTrustRemoval) MarshalJSON() ([]byte, error) {
	return []byte(`"SSL removal approval [INTERNAL]"`), nil
}

// Lifetime starts before native discovery and entropy. Certificate expiry is
// shown but does not refresh consent or preclude removing an old exact record.
func BeginSSLTrustRemovalConsent(ctx context.Context, state *PrivateState, observer UninstallSSLTrustObserver, clock func() time.Time, random io.Reader) (*SSLTrustRemovalSession, SSLTrustRemovalPreview, string, error) {
	var preview SSLTrustRemovalPreview
	if ctx == nil || ctx.Err() != nil || state == nil || observer == nil || clock == nil {
		return nil, preview, "", ErrTrustConsent
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrTrustConsent
	}
	review, err := ObserveUninstallSSLTrust(ctx, state, observer)
	if err != nil || !review.derived || len(review.items) != 1 || review.items[0].State != "owned-ssl-record" ||
		created.Before(review.snapshot.Installation.UpdatedAt) || created.Before(review.journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrTrustConflict
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	now := clock()
	if !timestamp(now) || now.Before(created) || !now.Before(created.Add(15*time.Minute)) || ctx.Err() != nil {
		return nil, preview, "", ErrTrustConsent
	}
	fresh, err := ObserveUninstallSSLTrust(ctx, state, observer)
	finished := clock()
	if err != nil || !reflect.DeepEqual(fresh, review) || !timestamp(finished) || finished.Before(now) || !finished.Before(created.Add(15*time.Minute)) || ctx.Err() != nil {
		return nil, preview, "", ErrTrustConflict
	}
	preview = SSLTrustRemovalPreview{Version: ModelVersion, Scope: "remove-owned-user-ssl-record-only", PlanID: id,
		InstallationID: review.snapshot.Runtime.InstallationID, Generation: review.snapshot.Runtime.Generation,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Fingerprint: review.target.Fingerprint,
		RecordSHA256: review.proof.RecordSHA256, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", CANotAfter: review.target.NotAfter,
		NoAtomicTrustCAS: true}
	raw, _ := json.Marshal(preview)
	native := &sslTrustRemovalSessionState{state: state, observer: observer, review: review, preview: preview, digest: contentDigest(raw), observedAt: finished}
	return &SSLTrustRemovalSession{native: native}, preview, native.digest, nil
}

// Choice is only correlation inside the native owner session, not authority
// conveyed by JSON. Every attempt consumes the session, including decline and
// failure. Before native dispatch a later workflow must revalidate again.
func ApproveSSLTrustRemoval(ctx context.Context, state *PrivateState, session *SSLTrustRemovalSession, choice SSLTrustRemovalChoice, clock func() time.Time) (*ApprovedSSLTrustRemoval, error) {
	if ctx == nil || state == nil || session == nil || session.native == nil || clock == nil {
		return nil, ErrTrustConsent
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.state != state {
		return nil, ErrTrustConsent
	}
	native.consumed = true
	if ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return nil, ErrTrustConsent
	}
	if choice.Action == "cancel" || !choice.ApproveRemoval {
		return nil, nil
	}
	now := clock()
	if !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return nil, ErrTrustConsent
	}
	fresh, err := ObserveUninstallSSLTrust(ctx, state, native.observer)
	finished := clock()
	if err != nil || !reflect.DeepEqual(fresh, native.review) || ctx.Err() != nil || !timestamp(finished) || finished.Before(now) || !finished.Before(native.preview.ExpiresAt) {
		return nil, ErrTrustConflict
	}
	return &ApprovedSSLTrustRemoval{state: state, observer: native.observer, review: native.review,
		createdAt: native.preview.CreatedAt, expiresAt: native.preview.ExpiresAt, approvedAt: finished,
		noConcurrentTrustEdits: choice.NoConcurrentTrustEdits, dispatch: &sslTrustRemovalDispatch{}}, nil
}
