package setup

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path"
	"reflect"
	"runtime"
	"time"
)

const macTrustHelperName = "excel-mcp-trust"

type macTrustRequest struct {
	Version        int                     `json:"version"`
	Action         string                  `json:"action"`
	Target         TrustTarget             `json:"target"`
	CA             []byte                  `json:"ca_der"`
	Leaf           []byte                  `json:"leaf_der"`
	Before         *TrustProof             `json:"before,omitempty"`
	Consent        *TrustConsent           `json:"consent,omitempty"`
	RemovalConsent *sslTrustRemovalConsent `json:"removal_consent,omitempty"`
}

// Called only by the journalled native owner phase, under its held private
// installation lock. Unlike apply_ssl this cannot import or create trust.
func (native *LocalMacSSLTrustNative) removeOwnedSSL(ctx context.Context, approval *ApprovedSSLTrustRemoval) (MacTrustObservation, error) {
	if native == nil || ctx == nil || ctx.Err() != nil || approval == nil || approval.state == nil || approval.observer != native ||
		approval.dispatch == nil || !approval.dispatch.consumed || native.run == nil || !native.removalEnabled || native.platform != approval.state.platform ||
		runtime.GOOS != "darwin" || native.platform.UserID != os.Getuid() {
		return MacTrustObservation{}, ErrTrustConsent
	}
	review := approval.review
	consent := sslTrustRemovalConsent{Target: review.target, CreatedAt: approval.createdAt, ExpiresAt: approval.expiresAt,
		ApprovedAt: approval.approvedAt, NoConcurrentTrustEdits: approval.noConcurrentTrustEdits}
	if !consent.valid(time.Now().UTC()) || native.target != review.target || !reflect.DeepEqual(native.snapshot, review.snapshot) {
		return MacTrustObservation{}, ErrTrustConsent
	}
	check := func() error {
		current, err := approval.state.Load()
		target, targetErr := LoadManagedTrustTarget(native.platform, nil, review.snapshot, review.target.NotBefore)
		helper, helperErr := macTrustHelperStamp(native.helper.Path, native.platform.UserID)
		if err != nil || !reflect.DeepEqual(current, review.snapshot) || targetErr != nil || target != review.target || helperErr != nil || helper != native.helper ||
			ctx.Err() != nil || !consent.valid(time.Now().UTC()) {
			return ErrTrustConflict
		}
		return nil
	}
	if check() != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	ca, leaf, err := readMacTrustPublicBundle(native.platform, native.snapshot, native.target)
	if err != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	before := review.proof
	raw, err := json.Marshal(macTrustRequest{Version: ModelVersion, Action: "remove_ssl", Target: native.target,
		CA: ca, Leaf: leaf, Before: &before, RemovalConsent: &consent})
	if err != nil || len(raw) > MaxDocumentBytes || check() != nil {
		return MacTrustObservation{}, ErrTrustConsent
	}
	reply, err := native.run(ctx, native.helper.Path, raw, true)
	if err != nil || check() != nil {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	freshCA, freshLeaf, err := readMacTrustPublicBundle(native.platform, native.snapshot, native.target)
	if err != nil || !bytes.Equal(freshCA, ca) || !bytes.Equal(freshLeaf, leaf) {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	return decodeMacTrustResponse(reply, native.target)
}

type macTrustResponse struct {
	Version     int                  `json:"version"`
	Status      string               `json:"status"`
	Observation *MacTrustObservation `json:"observation,omitempty"`
}

// LocalMacSSLTrustNative executes only the fixed bundled Security.framework
// helper, without shell, arguments, private keys or passwords. Certificate
// stamp paths in stdin are binding metadata, never opened by the helper.
// The helper is built separately for the Mac bundle; users never need Swift.
// Actual calls require the approved effect workflow and OS authorisation.
type LocalMacSSLTrustNative struct {
	platform       Platform
	snapshot       Snapshot
	target         TrustTarget
	journal        *PrivateTrustEffectJournal
	helper         ResourceStamp
	run            func(context.Context, string, []byte, bool) ([]byte, error)
	removalEnabled bool
}

var _ MacSSLTrustNative = (*LocalMacSSLTrustNative)(nil)

func NewLocalMacSSLTrustNative(platform Platform, snapshot Snapshot, target TrustTarget) (*LocalMacSSLTrustNative, error) {
	if runtime.GOOS != "darwin" || platform.UserID != os.Getuid() {
		return nil, ErrUnsupportedPlatform
	}
	if snapshot.Runtime.ValidatePlatform(platform) != nil || !trustTargetBound(target, snapshot.Runtime, platform) {
		return nil, ErrInvalidModel
	}
	journal, err := NewPrivateTrustEffectJournal(platform, nil, snapshot, target)
	if err != nil {
		return nil, err
	}
	filename := path.Join(snapshot.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	helper, err := macTrustHelperStamp(filename, platform.UserID)
	if err != nil {
		return nil, err
	}
	return &LocalMacSSLTrustNative{platform: platform, snapshot: snapshot, target: target, journal: journal, helper: helper, run: runMacTrustHelper, removalEnabled: true}, nil
}

func (native *LocalMacSSLTrustNative) Observe(ctx context.Context, target TrustTarget) (MacTrustObservation, error) {
	return native.call(ctx, target, nil, nil)
}

func (native *LocalMacSSLTrustNative) AuthorizeAndApplySSL(ctx context.Context, target TrustTarget, before TrustProof, consent TrustConsent) (MacTrustObservation, error) {
	if consent.Target != target || !consent.valid(time.Now().UTC()) || !before.valid() || before.RecordPresent {
		return MacTrustObservation{}, ErrTrustConsent
	}
	return native.call(ctx, target, &before, &consent)
}

func (native *LocalMacSSLTrustNative) call(ctx context.Context, target TrustTarget, before *TrustProof, consent *TrustConsent) (MacTrustObservation, error) {
	return native.callWithInstallationState(ctx, target, before, consent, nil)
}

// Ownership publication already holds the exact native installation lock.
// This private capability can only observe: it cannot dispatch apply_ssl or
// turn a supplied snapshot/proof into lock authority.
func (native *LocalMacSSLTrustNative) observeTrustOwnership(ctx context.Context, target TrustTarget, state *PrivateState) (MacTrustObservation, error) {
	if state == nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	return native.callWithInstallationState(ctx, target, nil, nil, state)
}

func (native *LocalMacSSLTrustNative) callWithInstallationState(ctx context.Context, target TrustTarget, before *TrustProof, consent *TrustConsent, state *PrivateState) (MacTrustObservation, error) {
	if native == nil || ctx == nil || ctx.Err() != nil || native.run == nil || native.journal == nil || target != native.target ||
		runtime.GOOS != "darwin" || native.platform.UserID != os.Getuid() {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	snapshot := native.journal.Snapshot
	if state != nil {
		if before != nil || consent != nil || state.platform != native.platform {
			return MacTrustObservation{}, ErrTrustUnavailable
		}
		snapshot = func() (Snapshot, error) {
			current, err := state.Load()
			if err != nil {
				return Snapshot{}, err
			}
			anchor, err := LoadManagedTrustTarget(native.platform, nil, current, target.NotBefore)
			if err != nil || anchor != target {
				return Snapshot{}, ErrTrustConflict
			}
			return current, nil
		}
	}
	current, err := snapshot()
	if err != nil || !reflect.DeepEqual(current, native.snapshot) {
		return MacTrustObservation{}, ErrTrustConflict
	}
	helper, err := macTrustHelperStamp(native.helper.Path, native.platform.UserID)
	if err != nil || helper != native.helper {
		return MacTrustObservation{}, ErrTrustConflict
	}
	ca, leaf, err := readMacTrustPublicBundle(native.platform, native.snapshot, native.target)
	if err != nil {
		return MacTrustObservation{}, err
	}
	request := macTrustRequest{Version: ModelVersion, Action: "observe", Target: target, CA: ca, Leaf: leaf, Before: before, Consent: consent}
	if before != nil {
		request.Action = "apply_ssl"
	}
	raw, err := json.Marshal(request)
	if err != nil || len(raw) > MaxDocumentBytes || ctx.Err() != nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	reply, err := native.run(ctx, helper.Path, raw, before != nil)
	if err != nil {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	// A successful child reply is not evidence if the native executable or
	// protected installation/anchor changed while it was running.
	latestHelper, helperErr := macTrustHelperStamp(helper.Path, native.platform.UserID)
	current, stateErr := snapshot()
	if ctx.Err() != nil || helperErr != nil || latestHelper != helper || stateErr != nil || !reflect.DeepEqual(current, native.snapshot) {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	latestCA, latestLeaf, certificateErr := readMacTrustPublicBundle(native.platform, native.snapshot, native.target)
	if certificateErr != nil || !bytes.Equal(latestCA, ca) || !bytes.Equal(latestLeaf, leaf) {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	return decodeMacTrustResponse(reply, target)
}

func decodeMacTrustResponse(raw []byte, target TrustTarget) (MacTrustObservation, error) {
	var response macTrustResponse
	if decode(bytes.NewReader(raw), &response) != nil || response.Version != ModelVersion {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	if response.Status != "ok" {
		if response.Observation != nil {
			return MacTrustObservation{}, ErrTrustUnavailable
		}
		if response.Status == "conflict" {
			return MacTrustObservation{}, ErrTrustConflict
		}
		if response.Status == "unknown" || response.Status == "cancelled" {
			return MacTrustObservation{}, ErrTrustOutcome
		}
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	if response.Observation == nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	if _, err := macSSLTrustProof(target, *response.Observation); err != nil {
		return MacTrustObservation{}, err
	}
	return *response.Observation, nil
}

func runMacTrustHelper(ctx context.Context, executable string, request []byte, applying bool) ([]byte, error) {
	if ctx == nil || ctx.Err() != nil || !absolutePath(executable) || path.Base(executable) != macTrustHelperName ||
		len(request) == 0 || len(request) > MaxDocumentBytes {
		return nil, ErrInvalidModel
	}
	timeout := 8 * time.Second
	if applying {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(ctx, executable) // Only this direct child, no arguments or shell.
	command.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	command.Stdin = bytes.NewReader(request)
	var output bytes.Buffer
	outputBudget := &probeBudget{remaining: MaxDocumentBytes, cancel: cancel}
	errorBudget := &probeBudget{remaining: 16 * 1024, cancel: cancel}
	command.Stdout = &launchdOutput{Writer: &output, budget: outputBudget}
	command.Stderr = &probeDiscard{budget: errorBudget}
	command.WaitDelay = 250 * time.Millisecond
	if command.Run() != nil || ctx.Err() != nil || outputBudget.exceeded() || errorBudget.exceeded() {
		return nil, ErrTrustOutcome
	}
	return output.Bytes(), nil
}

// Public certificates only: no CA/server private key is read by trust setup.
func validateMacTrustPublicBundle(caFile, chainFile StoredFile, target TrustTarget) ([]byte, []byte, error) {
	if target.Validate() != nil || len(caFile.Data) == 0 || len(caFile.Data) > MaxDocumentBytes || len(chainFile.Data) == 0 || len(chainFile.Data) > MaxDocumentBytes ||
		caFile.Stamp.Identity != target.Certificate.Identity || caFile.Stamp.SHA256 != target.Certificate.SHA256 || contentDigest(caFile.Data) != target.Certificate.SHA256 {
		return nil, nil, ErrTrustConflict
	}
	caDER, ok := tlsSinglePEM(caFile.Data, "CERTIFICATE")
	if !ok || contentDigest(caDER) != target.Fingerprint {
		return nil, nil, ErrTrustConflict
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil || !validManagedTrustCA(ca) || !tlsPublicKey(ca.PublicKey) || ca.Subject.CommonName != tlsCAName(target.InstallationID) ||
		!ca.NotBefore.Equal(target.NotBefore) || !ca.NotAfter.Equal(target.NotAfter) {
		return nil, nil, ErrTrustConflict
	}
	leafBlock, rest := pem.Decode(chainFile.Data)
	chainCA, valid := tlsSinglePEM(rest, "CERTIFICATE")
	if leafBlock == nil || leafBlock.Type != "CERTIFICATE" || len(leafBlock.Headers) != 0 ||
		!bytes.HasPrefix(bytes.TrimSpace(chainFile.Data), []byte("-----BEGIN CERTIFICATE-----")) || !valid || !bytes.Equal(chainCA, caDER) {
		return nil, nil, ErrTrustUnavailable
	}
	leaf, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil || !tlsPublicKey(leaf.PublicKey) || !validTLSLeaf(leaf, ca, target.InstallationID, leaf.NotBefore) ||
		bytes.Equal(leaf.RawSubjectPublicKeyInfo, ca.RawSubjectPublicKeyInfo) {
		return nil, nil, ErrTrustUnavailable
	}
	return caDER, leaf.Raw, nil
}
