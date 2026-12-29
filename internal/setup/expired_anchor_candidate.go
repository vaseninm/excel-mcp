//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"reflect"
	"sync"
	"time"
)

// Candidate preparation is read-only and in-memory. It is neither a runtime
// selector nor a trust/publication capability. In particular it must never
// overwrite the initial CA/key bundle or masquerade as same-CA leaf renewal.
type ExpiredAnchorCandidatePreview struct {
	Version        int             `json:"version"`
	Scope          string          `json:"scope"`
	PlanID         string          `json:"plan_id"`
	InstallationID string          `json:"installation_id"`
	Generation     uint64          `json:"generation"`
	Origin         string          `json:"origin"`
	Previous       TrustTarget     `json:"previous"`
	Candidate      TLSMaterialInfo `json:"candidate"`
	CandidatePath  string          `json:"candidate_path"`
	CreatedAt      time.Time       `json:"created_at"`
	ExpiresAt      time.Time       `json:"expires_at"`
}
type ExpiredAnchorCandidateSession struct{ native *expiredAnchorCandidateState }
type expiredAnchorCandidateState struct {
	mu         sync.Mutex
	state      *PrivateState
	before     Snapshot
	pair       InitialPublication
	pairStamp  FileStamp
	initial    TLSInitialPublication
	tlsStamp   FileStamp
	directory  DirectoryProof
	caProof    FileProof
	material   *TLSMaterial
	preview    ExpiredAnchorCandidatePreview
	digest     string
	consumed   bool
	clock      func() time.Time
	observedAt time.Time
}

func (ExpiredAnchorCandidateSession) String() string {
	return "expired anchor candidate session [PRIVATE KEYS REDACTED]"
}
func (session ExpiredAnchorCandidateSession) GoString() string { return session.String() }
func (session ExpiredAnchorCandidateSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *ExpiredAnchorCandidateSession) Close() error {
	if session == nil || session.native == nil {
		return nil
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	native.consumed = true
	if native.material != nil {
		for _, raw := range native.material.files() {
			clear(raw)
		}
		native.material = nil
	}
	return nil
}

// Expiry of a natively proven initial or selected anchor. Missing/damaged
// lineage refuses generation rather than inventing provenance. Publication,
// SSL consent, selection and historical removal have separate capabilities.
func BeginExpiredAnchorCandidate(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*ExpiredAnchorCandidateSession,
	ExpiredAnchorCandidatePreview, string, error) {
	var public ExpiredAnchorCandidatePreview
	if ctx == nil || ctx.Err() != nil || state == nil || state.platform.OS != "darwin" || clock == nil {
		return nil, public, "", ErrSetupApproval
	}
	created := clock()
	before, err := state.Load()
	if err != nil || !timestamp(created) || created.Before(before.Installation.UpdatedAt) || before.Runtime.Generation == ^uint64(0) {
		return nil, public, "", ErrResourceReceipt
	}
	state.mu.Lock()
	pair, pairStamp, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || pair.PreparedRuntime == nil || pair.PreparedInstallation == nil || len(pair.History) >= MaxPrivatePairHistory ||
		pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) || created.Before(pair.UpdatedAt) {
		return nil, public, "", ErrResourceReceipt
	}
	store, err := NewPrivateTLSMaterial(state)
	if err != nil {
		return nil, public, "", err
	}
	state.mu.Lock()
	initial, tlsStamp, err := store.ownedRecord(before)
	state.mu.Unlock()
	if err != nil || initial.Phase != EffectCommitted || initial.Directory == nil || created.Before(initial.UpdatedAt) {
		return nil, public, "", ErrTLSMaterial
	}
	// Historical validity here identifies the exact public certificate, not
	// current TLS readiness or permission to keep using an expired trust anchor.
	previousTime := initial.CreatedAt
	expectedDirectory, expectedCA := *initial.Directory, initial.Files["ca.pem"]
	if before.Runtime.TLS.AnchorGeneration != 0 {
		state.mu.Lock()
		_, bundle, _, lineageErr := nativeAnchorSelection(state.directory, state.platform, pair)
		state.mu.Unlock()
		if lineageErr != nil || bundle.Directory == nil {
			return nil, public, "", ErrResourceReceipt
		}
		previousTime, expectedDirectory, expectedCA = bundle.Info.CANotBefore, *bundle.Directory, bundle.Files["ca.pem"]
	}
	previous, err := LoadManagedTrustTarget(state.platform, nil, before, previousTime)
	if err != nil || created.Before(previous.NotAfter) {
		return nil, public, "", ErrTLSMaterial
	}
	directory, caProof, err := expiredAnchorPublicProof(state, before)
	if err != nil || directory != expectedDirectory || caProof != expectedCA ||
		previous.Certificate != (ResourceStamp{Path: before.Runtime.TLS.CA, Identity: caProof.Identity, SHA256: caProof.SHA256}) {
		return nil, public, "", ErrResourceReceipt
	}
	// Exact entropy/crypto checks finish before returning any capability. No
	// candidate directory, file, journal, invitation or trust effect is created.
	id, err := NewIdentity(random)
	if err != nil {
		return nil, public, "", err
	}
	material, err := GenerateTLSMaterial(before.Runtime.InstallationID, created, random)
	if err != nil {
		return nil, public, "", err
	}
	native := &expiredAnchorCandidateState{state: state, before: before, pair: pair, pairStamp: pairStamp, initial: initial, tlsStamp: tlsStamp,
		directory: directory, caProof: caProof, material: material}
	session := &ExpiredAnchorCandidateSession{native: native}
	failed := true
	defer func() {
		if failed {
			_ = session.Close()
		}
	}()
	info, err := ValidateTLSMaterial(material, created)
	if err != nil || info.CAFingerprint == previous.Fingerprint {
		return nil, public, "", ErrTLSMaterial
	}
	public = ExpiredAnchorCandidatePreview{Version: ModelVersion, Scope: "expired-initial-anchor-in-memory-candidate-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Origin: before.Runtime.Origin, Previous: previous, Candidate: info,
		CandidatePath: path.Join(before.Runtime.StateDir, tlsAnchorDirectoryName(before.Runtime.Generation+1), "ca.pem"), CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	if before.Runtime.TLS.AnchorGeneration != 0 {
		public.Scope = "expired-selected-anchor-in-memory-candidate-only"
	}
	now := clock()
	if ctx.Err() != nil || !timestamp(now) || now.Before(created) || !now.Before(public.ExpiresAt) {
		return nil, ExpiredAnchorCandidatePreview{}, "", ErrSetupApproval
	}
	observedAt := now
	current, err := state.Load()
	state.mu.Lock()
	freshPair, freshPairStamp, pairErr := readInitialPublication(state.directory, state.platform)
	freshInitial, freshTLSStamp, tlsErr := store.ownedRecord(before)
	state.mu.Unlock()
	freshDir, freshCA, caErr := expiredAnchorPublicProof(state, before)
	freshTarget, targetErr := LoadManagedTrustTarget(state.platform, nil, before, previousTime)
	if err != nil || pairErr != nil || tlsErr != nil || caErr != nil || targetErr != nil || !reflect.DeepEqual(current, before) || !reflect.DeepEqual(freshPair, pair) ||
		freshPairStamp != pairStamp || !reflect.DeepEqual(freshInitial, initial) || freshTLSStamp != tlsStamp || freshDir != directory || freshCA != caProof || freshTarget != previous {
		return nil, ExpiredAnchorCandidatePreview{}, "", ErrResourceReceipt
	}
	now = clock()
	if ctx.Err() != nil || !timestamp(now) || now.Before(observedAt) || !now.Before(public.ExpiresAt) {
		return nil, ExpiredAnchorCandidatePreview{}, "", ErrSetupApproval
	}
	raw, _ := json.Marshal(public)
	native.preview, native.digest, native.clock, native.observedAt = public, contentDigest(raw), clock, now
	failed = false
	return session, public, native.digest, nil
}

func expiredAnchorPublicProof(state *PrivateState, before Snapshot) (DirectoryProof, FileProof, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Dir(before.Runtime.TLS.CA), state.platform.UserID, false)
	if err != nil {
		return DirectoryProof{}, FileProof{}, err
	}
	defer directory.Close()
	local, ok := directory.(*localStateDirectory)
	if !ok {
		return DirectoryProof{}, FileProof{}, ErrUnsupportedPlatform
	}
	parent, err := tlsDirectoryProof(local)
	if err != nil {
		return DirectoryProof{}, FileProof{}, err
	}
	proof, err := local.readProofAt("ca.pem")
	if err != nil {
		return DirectoryProof{}, FileProof{}, err
	}
	check, err := tlsDirectoryProof(local)
	if err != nil || check != parent {
		return DirectoryProof{}, FileProof{}, ErrResourceReceipt
	}
	return parent, proof, nil
}
