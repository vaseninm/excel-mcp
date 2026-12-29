//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"path"
	"reflect"
	"strings"
	"time"
)

// Fresh native evidence for an interrupted original manifest phase. This is
// not an ApprovedFirstSSLTrust reconstructed from a snapshot or saved JSON.
type earlyManifestContinuationFacts struct {
	files           map[string]FileProof
	helper          ResourceStamp
	parent          DirectoryProof
	bootstrapAbsent *DirectoryProof
	service         LaunchAgentStatus
	boundary        resourceRepairFixtureBoundary
	directoryID     string
}

func beginEarlyManifestContinuation(ctx context.Context, env DiscoveryEnvironment, boundary resourceRepairFixtureBoundary) (*MissingManifestRepairSession, MissingManifestRepairPreview, string, error) {
	var preview MissingManifestRepairPreview
	if ctx == nil || ctx.Err() != nil || env.Platform.Validate() != nil || env.Platform.OS != "darwin" {
		return nil, preview, "", ErrSetupApproval
	}
	if env.Clock == nil {
		env.Clock = func() time.Time { return time.Now().UTC() }
	}
	created := env.Clock()
	state, err := OpenPrivateState(env.Platform, env.StateBackend, false)
	if err != nil {
		return nil, preview, "", err
	}
	defer state.Close()
	before, err := state.Load()
	pair, _, pairErr := readInitialPublication(state.directory, env.Platform)
	if err != nil || pairErr != nil || pair.Phase != EffectCommitted || pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) ||
		before.Runtime.TLS.AnchorGeneration != 0 || len(pair.History) >= MaxPrivatePairHistory || !timestamp(created) || created.Before(pair.UpdatedAt) || validateManagedTLSSelection(state, before) != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	for _, resource := range before.Installation.Resources {
		if resource.Kind == ResourceManifest {
			return nil, preview, "", ErrResourceReceipt
		}
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, preview, "", err
	}
	journal, err := store.Load()
	if err != nil || unresolvedUninstallJournal(journal.Journal) || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	// Every unresolved dependency needs its own classification, never replay.
	for _, effect := range journal.Journal.Effects {
		if effect.Phase != EffectNotApplied && (effect.Kind == ResourceManifest || effect.Phase != EffectCommitted) {
			return nil, preview, "", ErrResourceReceipt
		}
	}
	for _, effect := range journal.Journal.Services {
		if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
			return nil, preview, "", ErrResourceReceipt
		}
	}
	for _, effect := range journal.Journal.Trusts {
		if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
			return nil, preview, "", ErrResourceReceipt
		}
	}
	for _, effect := range journal.Journal.Directories {
		if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
			return nil, preview, "", ErrResourceReceipt
		}
	}
	for _, effect := range journal.Journal.ManifestDirectories {
		if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
			return nil, preview, "", ErrResourceReceipt
		}
	}
	files, err := NewLocalManifestFiles(before.Runtime, env.Platform)
	if err != nil {
		return nil, preview, "", err
	}
	parent, directory, err := files.readDirectoryEvidence()
	if err != nil || !parent.Exists || !parent.valid() || parent.Mode&0200 == 0 {
		return nil, preview, "", ErrManifestUnavailable
	}
	needed := 1
	if !directory.Exists {
		needed++
	}
	if journal.Journal.effectCount()+needed > MaxFileEffects {
		return nil, preview, "", ErrResourceReceipt
	}
	facts := &earlyManifestContinuationFacts{parent: parent, files: map[string]FileProof{}, boundary: boundary}
	_, trust, err := ownedInitialServiceTrust(state, before, journal, created)
	if err != nil {
		return nil, preview, "", err
	}
	facts.helper, err = macTrustHelperStamp(path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName), env.Platform.UserID)
	if err != nil {
		return nil, preview, "", err
	}
	for _, relative := range []string{"auth/pairing.json", "recovery/signing-keyring.json", tlsInitialFile,
		strings.TrimPrefix(before.Runtime.TLS.CA, before.Runtime.StateDir+"/"), strings.TrimPrefix(before.Runtime.TLS.Certificate, before.Runtime.StateDir+"/"), strings.TrimPrefix(before.Runtime.TLS.PrivateKey, before.Runtime.StateDir+"/")} {
		proof, err := anchorPrivateProof(state, relative)
		if err != nil {
			return nil, preview, "", err
		}
		facts.files[relative] = proof
	}
	var ledger EnrollmentDocument
	if absent, err := absentEarlyBootstrap(state); err == nil {
		facts.bootstrapAbsent = &absent
	} else {
		ledger, err = readManifestEnrollment(state)
		if err != nil || ledger.ClosedAt != nil || created.Before(ledger.UpdatedAt) || len(ledger.Invitations) >= MaxInvitationRecords || len(ledger.Credentials) >= MaxEnrollmentRecords {
			return nil, preview, "", ErrEnrollment
		}
	}
	planID, err := NewIdentity(env.Random)
	if err != nil {
		return nil, preview, "", err
	}
	effectID, err := newClientAdditionEffectID(env.Random)
	if err != nil || uninstallJournalIDs(journal.Journal)[effectID] {
		return nil, preview, "", ErrResourceReceipt
	}
	facts.directoryID, err = newClientAdditionEffectID(env.Random)
	if err != nil || facts.directoryID == effectID || uninstallJournalIDs(journal.Journal)[facts.directoryID] {
		return nil, preview, "", ErrResourceReceipt
	}
	preview = MissingManifestRepairPreview{Version: ModelVersion, Scope: "interrupted-original-manifest-phase-only", PlanID: planID,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, ManifestPath: files.Target().Path, Origin: before.Runtime.Origin,
		Revision: 1, CreatedAt: created, ExpiresAt: created.Add(MaxInvitationLifetime), InvitationLifetimeSeconds: int(MaxInvitationLifetime / time.Second), PreserveActiveCredentials: true}
	native := &missingManifestRepairState{environment: env, before: before, directory: directory, enrollment: ledger, journal: journal,
		preview: preview, effectID: effectID, observedAt: created, early: facts}
	if native.guard(ctx, state, FileProof{}, true) != nil {
		return nil, MissingManifestRepairPreview{}, "", ErrResourceReceipt
	}
	// Bound all future journal bytes before bootstrap creation or issuance.
	probe := journal.Journal
	probe.Effects = append(append([]FileEffect(nil), probe.Effects...), native.intent(FileProof{Exists: true, SHA256: strings.Repeat("a", 64), Mode: 0600}, created))
	if !directory.Exists {
		probe.ManifestDirectories = append(append([]ManifestDirectoryEffect(nil), probe.ManifestDirectories...), facts.directoryIntent(native, created))
	}
	raw, err := json.Marshal(probe)
	if err != nil || len(raw)+4096 > MaxDocumentBytes {
		return nil, MissingManifestRepairPreview{}, "", ErrResourceReceipt
	}
	if state.Close() != nil {
		return nil, MissingManifestRepairPreview{}, "", ErrResourceReceipt
	}
	status, err := facts.observeService(ctx, native, trust)
	if err != nil {
		return nil, MissingManifestRepairPreview{}, "", err
	}
	facts.service = status
	raw, _ = json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingManifestRepairSession{native: native}, preview, native.digest, nil
}

func (facts *earlyManifestContinuationFacts) nativePaths(native *missingManifestRepairState, ctx context.Context) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	helper, err := macTrustHelperStamp(facts.helper.Path, native.environment.Platform.UserID)
	if err != nil || helper != facts.helper {
		return ErrResourceReceipt
	}
	for name, expected := range facts.files {
		// This proof reader has no write/creation capability and no outer lock.
		observed, err := anchorPrivateProof(&PrivateState{platform: native.environment.Platform}, name)
		if err != nil || observed != expected {
			return ErrResourceReceipt
		}
	}
	files, err := NewLocalManifestFiles(native.before.Runtime, native.environment.Platform)
	if err != nil {
		return err
	}
	parent, _, err := files.readDirectoryEvidence()
	if err != nil || parent != facts.parent {
		return ErrResourceReceipt
	}
	return native.consent(ctx)
}

// Never perform owner HTTPS while holding the installation lock.
func (facts *earlyManifestContinuationFacts) observeService(ctx context.Context, native *missingManifestRepairState, trust TrustEffect) (LaunchAgentStatus, error) {
	var status LaunchAgentStatus
	launchd := facts.boundary.launchd
	var err error
	if launchd == nil {
		launchd, err = NewLocalLaunchd(native.before.Runtime, native.environment.Platform)
	}
	if err != nil || launchd == nil {
		return status, ErrServiceUnavailable
	}
	verifier := facts.boundary.verifier
	if verifier == nil {
		verifier = LocalRelayIdentityVerifier{Platform: native.environment.Platform, Backend: native.environment.StateBackend}
	}
	files, err := NewLocalLaunchAgentFiles(native.before.Runtime, native.environment.Platform)
	if err != nil {
		return status, err
	}
	status, err = ObserveLaunchAgent(ctx, native.before, native.environment.Platform, files, launchd, verifier)
	if err != nil || !status.Ready || native.consent(ctx) != nil {
		return status, ErrServiceConflict
	}
	state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
	if err != nil {
		return status, err
	}
	defer state.Close()
	if native.guard(ctx, state, FileProof{}, true) != nil {
		return status, ErrResourceReceipt
	}
	observer := &LocalMacSSLTrustNative{platform: native.environment.Platform, snapshot: native.before, target: trust.Target, helper: facts.helper, run: runMacTrustHelper}
	if facts.boundary.run != nil {
		observer.run = facts.boundary.run
	}
	observed, err := observeUninstallTrust(ctx, observer, trust.Target, state)
	proof, proofErr := macSSLTrustProof(trust.Target, observed)
	if err != nil || proofErr != nil || !proof.NarrowSSL || trust.After == nil || proof != *trust.After || native.guard(ctx, state, FileProof{}, true) != nil {
		return status, ErrTrustConflict
	}
	return status, nil
}

func (facts *earlyManifestContinuationFacts) directoryIntent(native *missingManifestRepairState, now time.Time) ManifestDirectoryEffect {
	return ManifestDirectoryEffect{ID: facts.directoryID, InstallationID: native.before.Runtime.InstallationID, Generation: native.before.Runtime.Generation,
		RuntimeSHA256: native.before.Installation.RuntimeSHA256, Origin: native.before.Runtime.Origin, Path: path.Dir(native.preview.ManifestPath), Parent: facts.parent,
		Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
}

func (facts *earlyManifestContinuationFacts) prepare(ctx context.Context, native *missingManifestRepairState) error {
	state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
	if err != nil {
		return err
	}
	_, trust, err := ownedInitialServiceTrust(state, native.before, native.journal, native.environment.Clock())
	if state.Close() != nil || err != nil {
		return ErrResourceReceipt
	}
	status, err := facts.observeService(ctx, native, trust)
	if err != nil || status.Service != facts.service.Service || status.File != facts.service.File {
		return ErrServiceConflict
	}
	check := func(point string) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		return native.consent(ctx)
	}
	if facts.bootstrapAbsent != nil {
		store := PrivateEnrollmentStore{Platform: native.environment.Platform, Backend: native.environment.StateBackend, Expected: native.before.Runtime,
			setupGuard: func(state *PrivateState, _ Snapshot) error { return native.guard(ctx, state, FileProof{}, true) }}
		registry, err := NewEnrollmentRegistry(store, native.before.Runtime, native.environment.Clock, native.environment.Random)
		if err != nil || check("before-enrollment") != nil {
			return ErrEnrollment
		}
		if registry.Initialize(ctx) != nil {
			return ErrEnrollmentOutcome
		}
		facts.bootstrapAbsent = nil
		// Read only the just-initialized empty ledger, then bind subsequent
		// issuance to that exact document. Do not absorb a concurrent identity.
		plain := store
		plain.setupGuard = nil
		ledger, err := plain.Load(ctx)
		if err != nil || ledger.Document.Sequence != 1 || ledger.Document.ClosedAt != nil || len(ledger.Document.Invitations)+len(ledger.Document.Credentials)+len(ledger.Document.Sessions) != 0 || ledger.Document.UpdatedAt.Before(native.preview.CreatedAt) {
			return ErrEnrollmentOutcome
		}
		native.enrollment = cloneEnrollment(ledger.Document)
		if check("enrollment-committed") != nil {
			return ErrEnrollmentOutcome
		}
	}
	if !native.directory.Exists {
		state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
		if err != nil {
			return err
		}
		defer state.Close()
		files, err := NewLocalManifestFiles(native.before.Runtime, native.environment.Platform)
		if err != nil || native.guard(ctx, state, FileProof{}, true) != nil || check("before-wef-directory") != nil {
			return ErrResourceReceipt
		}
		base := native.journal
		guard := func() error {
			if facts.nativePaths(native, ctx) != nil {
				return ErrResourceReceipt
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, native.before) {
				return ErrResourceReceipt
			}
			ledger, err := readManifestEnrollment(state)
			if err != nil || !reflect.DeepEqual(ledger, native.enrollment) {
				return ErrResourceReceipt
			}
			store, err := NewPrivateFileEffectJournal(state)
			if err != nil {
				return err
			}
			currentJournal, err := store.Load()
			if err != nil {
				return err
			}
			if reflect.DeepEqual(currentJournal, base) {
				return nil
			}
			j := currentJournal.Journal
			if len(j.ManifestDirectories) != len(base.Journal.ManifestDirectories)+1 || j.Sequence != base.Journal.Sequence+1 {
				return ErrResourceReceipt
			}
			own := j.ManifestDirectories[len(j.ManifestDirectories)-1]
			if own != facts.directoryIntent(native, own.CreatedAt) {
				return ErrResourceReceipt
			}
			if len(base.Journal.ManifestDirectories) != 0 && !reflect.DeepEqual(j.ManifestDirectories[:len(j.ManifestDirectories)-1], base.Journal.ManifestDirectories) {
				return ErrResourceReceipt
			}
			j.ManifestDirectories = base.Journal.ManifestDirectories
			j.Sequence, j.Generation, j.UpdatedAt = base.Journal.Sequence, base.Journal.Generation, base.Journal.UpdatedAt
			if !reflect.DeepEqual(j, base.Journal) {
				return ErrResourceReceipt
			}
			return native.consent(ctx)
		}
		effect, err := prepareJournalledManifestDirectory(ctx, state, files, facts.directoryID, native.environment.Clock, guard)
		if err != nil || effect.Phase != EffectCommitted || effect.After == nil {
			return ErrManifestOutcome
		}
		store, err := NewPrivateFileEffectJournal(state)
		if err != nil {
			return err
		}
		journal, err := store.Load()
		want := base.Journal
		want.Generation, want.Sequence, want.UpdatedAt = native.before.Runtime.Generation, base.Journal.Sequence+2, effect.UpdatedAt
		want.ManifestDirectories = append(append([]ManifestDirectoryEffect(nil), want.ManifestDirectories...), effect)
		if err != nil || !reflect.DeepEqual(journal.Journal, want) {
			return ErrResourceReceipt
		}
		native.journal, native.directory = journal, *effect.After
		if native.guard(ctx, state, FileProof{}, true) != nil || check("wef-directory-committed") != nil {
			return ErrManifestOutcome
		}
	}
	return native.consent(ctx)
}

func finishEarlyManifestOwnership(ctx context.Context, state *PrivateState, native *missingManifestRepairState, proof FileProof) (Snapshot, error) {
	runtime, installation := native.before.Runtime, native.before.Installation
	if runtime.Generation == ^uint64(0) {
		return Snapshot{}, ErrResourceReceipt
	}
	for _, resource := range installation.Resources {
		if resource.Kind == ResourceManifest {
			return Snapshot{}, ErrResourceReceipt
		}
	}
	installation.Resources = append(append([]OwnedResource(nil), installation.Resources...), OwnedResource{Kind: ResourceManifest, Stamp: ResourceStamp{Path: native.preview.ManifestPath, Identity: proof.Identity, SHA256: proof.SHA256}})
	runtime.Generation++
	installation.Generation, installation.UpdatedAt = runtime.Generation, native.environment.Clock()
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	guard := func(point string) error {
		if native.checkpoint != nil && native.checkpoint("ownership:"+point) != nil {
			return ErrStateDurability
		}
		if native.nativeGuard(ctx, proof) != nil || quarantineOwnershipJournalUnchangedLocked(state, native.journal) != nil {
			return ErrResourceReceipt
		}
		ledger, err := readRepairEnrollmentLocked(state, native.before.Runtime)
		if err != nil || !reflect.DeepEqual(ledger, native.enrollment) {
			return ErrResourceReceipt
		}
		return native.consent(ctx)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if guard("before-publication") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	after, err := state.publishJournalledWithCheckpoint(native.before, runtime, installation, installation.UpdatedAt, guard)
	if err != nil || guard("committed") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	return after, nil
}
