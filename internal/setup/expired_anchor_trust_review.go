//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"os"
	"path"
	"runtime"
	"sync"
	"time"
)

type ExpiredAnchorTrustReviewPreview struct {
	Version        int         `json:"version"`
	Scope          string      `json:"scope"`
	PlanID         string      `json:"plan_id"`
	InstallationID string      `json:"installation_id"`
	Generation     uint64      `json:"generation"`
	Previous       TrustTarget `json:"previous"`
	Candidate      TrustTarget `json:"candidate"`
	CreatedAt      time.Time   `json:"created_at"`
	ExpiresAt      time.Time   `json:"expires_at"`
}

// Read-only observer only. This type intentionally implements neither
// MacSSLTrustNative nor TrustEffectAdapter and has no apply/remove method.
// A generic repair approval/public fingerprint cannot gain SSL write authority.
type ExpiredAnchorTrustReviewSession struct {
	native *expiredAnchorTrustReviewState
}
type expiredAnchorTrustReviewState struct {
	mu          sync.Mutex
	publication *expiredAnchorPublicationState
	helper      ResourceStamp
	target      TrustTarget
	preview     ExpiredAnchorTrustReviewPreview
	digest      string
	run         func(context.Context, string, []byte, bool) ([]byte, error)
	closed      bool
}

func (ExpiredAnchorTrustReviewSession) String() string {
	return "expired anchor SSL review session [OBSERVATION ONLY]"
}
func (session ExpiredAnchorTrustReviewSession) GoString() string { return session.String() }
func (session ExpiredAnchorTrustReviewSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *ExpiredAnchorTrustReviewSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.closed = true
	}
	return nil
}

func BeginExpiredAnchorTrustReview(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*ExpiredAnchorTrustReviewSession,
	ExpiredAnchorTrustReviewPreview, string, error) {
	var preview ExpiredAnchorTrustReviewPreview
	if ctx == nil || ctx.Err() != nil || state == nil || state.platform.OS != "darwin" || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	state.mu.Lock()
	defer state.mu.Unlock()
	publication, err := recordedAnchorEvidenceLocked(ctx, state, created, clock)
	if err != nil || publication.record.Phase != EffectCommitted {
		return nil, preview, "", ErrResourceReceipt
	}
	record := publication.record
	target := TrustTarget{InstallationID: record.Source.Runtime.InstallationID,
		Certificate: ResourceStamp{Path: path.Join(record.Source.Runtime.StateDir, tlsAnchorDirectoryName(record.Generation), "ca.pem"),
			Identity: record.Files["ca.pem"].Identity, SHA256: record.Files["ca.pem"].SHA256}, Fingerprint: record.Info.CAFingerprint,
		UserID: state.platform.UserID, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: record.Info.CANotBefore, NotAfter: record.Info.CANotAfter}
	native := &expiredAnchorTrustReviewState{publication: publication, target: target, run: runMacTrustHelper}
	_, _, err = native.publicBundleLocked()
	if err != nil {
		return nil, preview, "", err
	}
	native.helper, err = macTrustHelperStamp(path.Join(record.Source.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName), state.platform.UserID)
	if err != nil {
		return nil, preview, "", ErrTrustUnavailable
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	if native.guardLocked(ctx) != nil {
		return nil, preview, "", ErrTrustConflict
	}
	preview = ExpiredAnchorTrustReviewPreview{Version: ModelVersion, Scope: "committed-expired-anchor-ssl-observation-only", PlanID: id,
		InstallationID: record.Source.Runtime.InstallationID, Generation: record.Source.Runtime.Generation, Previous: record.Previous,
		Candidate: target, CreatedAt: created, ExpiresAt: publication.candidate.preview.ExpiresAt}
	raw, _ := json.Marshal(preview)
	native.preview, native.digest = preview, contentDigest(raw)
	return &ExpiredAnchorTrustReviewSession{native: native}, preview, native.digest, nil
}

// Only public certificate bytes cross this boundary. Native proofs for the
// whole immutable bundle and source pair are checked separately under the lock.
func (native *expiredAnchorTrustReviewState) publicBundleLocked() ([]byte, []byte, error) {
	publication := native.publication
	if publication.record.Phase != EffectCommitted {
		return nil, nil, ErrTrustConflict
	}
	directory, err := publication.files.open(false)
	if err != nil {
		return nil, nil, err
	}
	defer directory.Close()
	proof, err := tlsDirectoryProof(directory)
	if err != nil || proof != *publication.record.Directory {
		return nil, nil, ErrTrustConflict
	}
	ca, err := readPrivateTrustCertificate(directory, "ca.pem")
	if err != nil {
		return nil, nil, err
	}
	chain, err := readPrivateTrustCertificate(directory, "server-chain.pem")
	if err != nil || chain.Stamp.Identity != publication.record.Files["server-chain.pem"].Identity || chain.Stamp.SHA256 != publication.record.Files["server-chain.pem"].SHA256 {
		return nil, nil, ErrTrustConflict
	}
	caDER, leafDER, err := validateMacTrustPublicBundle(ca, chain, native.target)
	if err != nil {
		return nil, nil, err
	}
	caCert, caErr := x509.ParseCertificate(caDER)
	leaf, leafErr := x509.ParseCertificate(leafDER)
	info, now := publication.record.Info, publication.candidate.clock()
	if caErr != nil || leafErr != nil || contentDigest(leafDER) != info.LeafFingerprint ||
		!caCert.NotBefore.Equal(info.CANotBefore) || !caCert.NotAfter.Equal(info.CANotAfter) ||
		!leaf.NotBefore.Equal(info.LeafNotBefore) || !leaf.NotAfter.Equal(info.LeafNotAfter) || !validTLSLeaf(leaf, caCert, info.InstallationID, now) {
		return nil, nil, ErrTLSMaterial
	}
	check, err := tlsDirectoryProof(directory)
	if err != nil || check != proof {
		return nil, nil, ErrTrustConflict
	}
	return caDER, leafDER, nil
}

func (native *expiredAnchorTrustReviewState) guardLocked(ctx context.Context) error {
	if native.publication.guardLocked(ctx) != nil {
		return ErrTrustConflict
	}
	helper, err := macTrustHelperStamp(native.helper.Path, native.publication.candidate.state.platform.UserID)
	if err != nil || helper != native.helper {
		return ErrTrustConflict
	}
	_, _, err = native.publicBundleLocked()
	if err != nil {
		return ErrTrustConflict
	}
	return native.publication.consent(ctx)
}

func (session *ExpiredAnchorTrustReviewSession) Observe(ctx context.Context) (MacTrustObservation, error) {
	if session == nil || session.native == nil || ctx == nil || ctx.Err() != nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	state := native.publication.candidate.state
	if native.closed || native.run == nil || runtime.GOOS != "darwin" || state.platform.UserID != os.Getuid() {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if native.guardLocked(ctx) != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	ca, leaf, err := native.publicBundleLocked()
	if err != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	raw, err := json.Marshal(macTrustRequest{Version: ModelVersion, Action: "observe", Target: native.target, CA: ca, Leaf: leaf})
	if err != nil || len(raw) > MaxDocumentBytes || native.guardLocked(ctx) != nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	// The fixed action is not supplied by JSON, and no consent/before/removal
	// object can be sent through this observer, even for an already narrow record.
	reply, err := native.run(ctx, native.helper.Path, raw, false)
	if err != nil || native.guardLocked(ctx) != nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	freshCA, freshLeaf, err := native.publicBundleLocked()
	if err != nil || !bytes.Equal(freshCA, ca) || !bytes.Equal(freshLeaf, leaf) {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	return decodeMacTrustResponse(reply, native.target)
}
