//go:build darwin || linux

package setup

import (
	"encoding/json"
	"errors"
	"reflect"

	"golang.org/x/sys/unix"
)

// Names are syntax only. The one optional staged file needs the exact native
// proof already in this receipt. Unknown/missing staging is never cleaned or
// recreated; an absent authority target alone cannot grant promotion.
func enrollmentContinuationInventory(directory CheckpointStateDirectory, record EnrollmentPublication) error {
	names, err := directory.Names()
	if err != nil {
		return ErrEnrollmentOutcome
	}
	for _, name := range names {
		if name == lockFile || name == enrollmentFile || name == enrollmentPublicationFile {
			continue
		}
		if record.Prepared == nil || name != record.Prepared.Name {
			return ErrEnrollmentOutcome
		}
	}
	if record.Prepared != nil {
		proof, err := directory.ReadProof(record.Prepared.Name)
		if err != nil || proof != record.Prepared.Proof {
			return ErrEnrollmentOutcome
		}
	}
	return nil
}

type preparedEnrollmentPublisher interface {
	publishPreparedEnrollment(StatePreparedFile, FileProof, func() error) error
}

// Fixed authority filename, never a caller path or a generic file promoter.
// Both the installation and bootstrap native locks are held by the fresh child.
func (directory *localStateDirectory) publishPreparedEnrollment(prepared StatePreparedFile, before FileProof, checkpoint func() error) error {
	if directory.lock == nil || checkpoint == nil || prepared.Validate() != nil || before.validate(true) != nil || before.Exists && before.Mode != 0600 {
		return ErrUnsafePath
	}
	check := func() error {
		actual, err := directory.ReadProof(enrollmentFile)
		staged, serr := directory.ReadProof(prepared.Name)
		if err != nil || serr != nil || actual != before || staged != prepared.Proof {
			return ErrStateConflict
		}
		return directory.validateDirectory()
	}
	if check() != nil || checkpoint() != nil || check() != nil {
		return ErrEnrollmentOutcome
	}
	root := int(directory.file.Fd())
	if !before.Exists {
		// Never replace an authority file inserted after the final check.
		// Link publication keeps the recorded inode and is atomically no-replace.
		if err := unix.Linkat(root, prepared.Name, root, enrollmentFile, 0); err != nil {
			if errors.Is(err, unix.EEXIST) {
				return ErrStateConflict
			}
			return ErrStateIO
		}
		if unix.Unlinkat(root, prepared.Name, 0) != nil {
			return ErrStateDurability
		}
	} else if unix.Renameat(root, prepared.Name, root, enrollmentFile) != nil {
		return ErrStateIO
	}
	if directory.file.Sync() != nil {
		return ErrStateDurability
	}
	actual, err := directory.ReadProof(enrollmentFile)
	if err != nil || actual != prepared.Proof {
		return ErrStateDurability
	}
	return directory.validateDirectory()
}

// New explicit consent completes only the recorded document. No entropy for
// invitations/credentials, no mkdir, no ledger rotation/revoke or key reset.
func continueRecordedEnrollment(directory CheckpointStateDirectory, runtime RuntimeConfig, record *EnrollmentPublication, stamp *FileStamp, before FileProof, check func(string) error) error {
	if record == nil || stamp == nil || check == nil || record.Phase != EffectIntent || enrollmentPublicationOutcome(*record, before) != EffectNotApplied || enrollmentContinuationInventory(directory, *record) != nil {
		return ErrEnrollmentOutcome
	}
	raw, err := json.Marshal(record.Document)
	meta, merr := json.Marshal(record)
	if err != nil || merr != nil || len(raw) > MaxDocumentBytes || len(meta)+2048 > MaxDocumentBytes || check("before-authority-continuation") != nil {
		return ErrEnrollmentOutcome
	}
	persist := func() error {
		if record.Validate() != nil || check("before-receipt-publication") != nil {
			return ErrEnrollmentOutcome
		}
		raw, err := json.Marshal(record)
		if err != nil || len(raw) > MaxDocumentBytes {
			return ErrEnrollmentLimit
		}
		if directory.Publish(enrollmentPublicationFile, raw, stamp) != nil {
			return ErrEnrollmentOutcome
		}
		stored, newStamp, err := readEnrollmentPublication(directory, runtime)
		if err != nil || !reflect.DeepEqual(stored, *record) {
			return ErrEnrollmentOutcome
		}
		*stamp = newStamp
		return check("receipt-published")
	}
	if record.Prepared == nil {
		var beforeStamp *FileStamp
		if before.Exists {
			value := FileStamp{Identity: before.Identity, SHA256: before.SHA256}
			beforeStamp = &value
		}
		if err := directory.PublishCheckpoint(enrollmentFile, raw, beforeStamp, func(prepared StatePreparedFile) error {
			actual, err := directory.ReadProof(enrollmentFile)
			if err != nil || actual != before || check("authority-prepared") != nil {
				return ErrEnrollmentOutcome
			}
			record.Prepared = &prepared
			if persist() != nil || enrollmentContinuationInventory(directory, *record) != nil {
				return ErrEnrollmentOutcome
			}
			return check("before-authority-publication")
		}); err != nil {
			return ErrEnrollmentOutcome
		}
	} else {
		publisher, ok := directory.(preparedEnrollmentPublisher)
		if !ok {
			return ErrUnsupportedPlatform
		}
		if publisher.publishPreparedEnrollment(*record.Prepared, before, func() error { return check("before-authority-publication") }) != nil {
			return ErrEnrollmentOutcome
		}
	}
	actual, err := directory.ReadProof(enrollmentFile)
	if err != nil || record.Prepared == nil || actual != record.Prepared.Proof || check("authority-published") != nil {
		return ErrEnrollmentOutcome
	}
	record.Phase = EffectCommitted
	if persist() != nil {
		return ErrEnrollmentOutcome
	}
	if _, _, _, err := readCommittedEnrollment(directory, runtime); err != nil {
		return ErrEnrollmentOutcome
	}
	return check("enrollment-committed")
}
