package setup

import (
	"context"
	"time"
)

type ManifestFile struct {
	Target ManifestTarget
	Proof  FileProof
	XML    ManifestXML
}

// Like the service adapter, this boundary requires a caller-held installation
// lock and locally revalidated consent. Checkpoints must be durable before
// returning. Authority reads digest-only enrollment under that SAME lock, not
// from UI input or a stale captured proposal; it must not reacquire the lock.
type ManifestFileCheckpoints struct {
	Authority func() (EnrollmentDocument, error)
	Intent    func(ManifestTarget, FileProof, FileProof) error
	Prepared  func(ManifestTarget, ClientPreparedFile) error
	Commit    func(ManifestFile) error
}

type ManifestDirectoryCheckpoints struct {
	Intent func(DirectoryProof) error
	Check  func() error // Optional additional consent guard after durable intent.
	Commit func(DirectoryProof) error
}

type LocalManifestFiles struct {
	platform Platform
	target   ManifestTarget
	files    *LocalClientFiles
}

func NewLocalManifestFiles(runtime RuntimeConfig, platform Platform) (*LocalManifestFiles, error) {
	target, err := ManagedManifest(runtime, platform)
	if err != nil {
		return nil, err
	}
	capability := ClientTarget{Path: target.Path}
	return &LocalManifestFiles{platform: platform, target: target, files: &LocalClientFiles{userID: platform.UserID, targets: map[ClientTarget]bool{capability: true}}}, nil
}

func (files *LocalManifestFiles) Target() ManifestTarget {
	if files == nil {
		return ManifestTarget{}
	}
	return files.target
}

// No directories are created by reads or status. No data is returned through
// public setup IPC; ManifestXML formatting/serialization remains redacted.
func (files *LocalManifestFiles) Read(target ManifestTarget) (ManifestFile, error) {
	if files == nil || target != files.target {
		return ManifestFile{}, ErrUnsafePath
	}
	file, err := files.files.Read(ClientTarget{Path: target.Path})
	if err != nil {
		return ManifestFile{}, err
	}
	proof, err := nativeFileProof(file)
	if err != nil {
		return ManifestFile{}, err
	}
	if proof.Exists && (proof.Mode != 0o600 || len(file.Data) > MaxDocumentBytes) {
		return ManifestFile{}, ErrUnsafePath
	}
	return ManifestFile{Target: target, Proof: proof, XML: ManifestXML{data: file.Data}}, nil
}

func ownedManifestFile(snapshot Snapshot, target ManifestTarget, file ManifestFile) (uint16, EnrollmentSecret, error) {
	if file.Target != target || !file.Proof.Exists || file.Proof.validate(true) != nil || file.Proof.Mode != 0o600 || file.Proof.SHA256 != contentDigest(file.XML.data) {
		return 0, EnrollmentSecret{}, ErrManifestConflict
	}
	found := false
	for _, resource := range snapshot.Installation.Resources {
		if resource.Kind == ResourceManifest {
			if found || resource.Client != "" || resource.Stamp != (ResourceStamp{Path: target.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}) {
				return 0, EnrollmentSecret{}, ErrManifestConflict
			}
			found = true
		}
	}
	if !found {
		return 0, EnrollmentSecret{}, ErrManifestConflict
	}
	return parseOwnedManifest(target, file.XML)
}

// Install updates only an unchanged privately owned file. Empty invitation
// means keep a healthy existing manifest; consumed/expired fragments are not
// silently refreshed. A new invitation must already have been explicitly issued
// by owner enrollment. This adapter never issues/revokes credentials itself.
func (files *LocalManifestFiles) Install(ctx context.Context, snapshot Snapshot, invitation EnrollmentSecret, clock func() time.Time, checkpoints ManifestFileCheckpoints) (ManifestFile, error) {
	if files == nil || ctx == nil || ctx.Err() != nil || clock == nil || checkpoints.Authority == nil || checkpoints.Intent == nil || checkpoints.Prepared == nil || checkpoints.Commit == nil {
		return ManifestFile{}, ErrInvalidModel
	}
	if _, err := validateServiceSnapshot(snapshot, files.platform); err != nil {
		return ManifestFile{}, ErrInvalidModel
	}
	target, err := ManagedManifest(snapshot.Runtime, files.platform)
	if err != nil || target != files.target {
		return ManifestFile{}, ErrInvalidModel
	}
	before, err := files.Read(target)
	if err != nil {
		return ManifestFile{}, err
	}
	revision := uint16(1)
	if before.Proof.Exists {
		oldRevision, oldSecret, err := ownedManifestFile(snapshot, target, before)
		if err != nil {
			return before, err
		}
		if invitation.value == "" || invitation == oldSecret {
			return before, nil
		}
		if oldRevision == ^uint16(0) {
			return before, ErrManifestConflict
		}
		revision = oldRevision + 1
	} else {
		for _, resource := range snapshot.Installation.Resources {
			if resource.Kind == ResourceManifest {
				return before, ErrManifestConflict
			}
		}
	}
	validate := func() bool {
		if ctx.Err() != nil {
			return false
		}
		document, err := checkpoints.Authority()
		return err == nil && manifestInvitationValid(target, document, invitation, clock())
	}
	if !validate() {
		return before, ErrManifestUnavailable
	}
	material, err := generateManifest(target, revision, invitation)
	if err != nil {
		return before, err
	}
	desired := before.Proof
	desired.Exists, desired.Identity, desired.SHA256, desired.Mode = true, "", contentDigest(material.data), 0o600
	if checkpoints.Intent(target, before.Proof, desired) != nil {
		return before, ErrManifestUnavailable
	}
	if !validate() {
		return before, ErrManifestOutcome
	}
	native := ClientFileSnapshot{Target: ClientTarget{Path: target.Path}, Exists: before.Proof.Exists,
		Mode: before.Proof.Mode, Group: before.Proof.Group, MetadataSHA256: before.Proof.MetadataSHA256, Data: before.XML.data}
	if before.Proof.Exists {
		native.Stamp = FileStamp{Identity: before.Proof.Identity, SHA256: before.Proof.SHA256}
	}
	publication, err := files.files.PublishCheckpoint(native, material.data, func(prepared ClientPreparedFile) error {
		if checkpoints.Prepared(target, prepared) != nil || !validate() {
			return ErrManifestOutcome
		}
		return nil
	})
	if err != nil {
		return before, ErrManifestOutcome
	}
	proof, err := nativeFileProof(publication)
	if err != nil {
		return before, ErrManifestOutcome
	}
	after := ManifestFile{Target: target, Proof: proof, XML: ManifestXML{data: publication.Data}}
	if ctx.Err() != nil || checkpoints.Commit(after) != nil {
		return after, ErrManifestOutcome
	}
	return after, nil
}
