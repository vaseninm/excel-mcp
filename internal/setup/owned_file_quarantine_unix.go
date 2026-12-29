//go:build darwin || linux

package setup

import (
	"context"
	"io"
	"os"
	"path"
	"reflect"
	"time"

	"golang.org/x/sys/unix"
)

type ownedFileQuarantineCheckpoints struct {
	check    func() error
	intent   func(DirectoryProof) error
	prepared func(DirectoryProof) error
	commit   func(FileProof) error
	hook     func(string) error // Isolated fixtures only; never IPC input.
}

type ownedFileQuarantineResult struct {
	effect            OwnedFileQuarantineEffect
	intentRecorded    bool
	directoryPrepared bool
	moveDispatched    bool
	committed         bool
}

// Internal owner-effect foundation, not a standalone uninstall command. The
// enclosing approved workflow must close bootstrap and stop the owned service
// first. JSON cannot construct a file/native capability or an approval guard.
func quarantineOwnedFile(ctx context.Context, state *PrivateState, kind ResourceKind, id string, clock func() time.Time, approvalGuard func() error) (ownedFileQuarantineResult, error) {
	return quarantineOwnedFileWithHooks(ctx, state, kind, id, clock, approvalGuard, nil, nil)
}

func quarantineOwnedFileWithHooks(ctx context.Context, state *PrivateState, kind ResourceKind, id string, clock func() time.Time,
	approvalGuard func() error, fixtureJournal ClientEffectJournalAccess, hook func(string) error) (ownedFileQuarantineResult, error) {
	var result ownedFileQuarantineResult
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil || approvalGuard == nil || !effectIdentity(id) || approvalGuard() != nil {
		return result, ErrSetupApproval
	}
	before, err := state.Load()
	if err != nil {
		return result, err
	}
	source, err := managedQuarantineSource(before.Runtime, state.platform, kind)
	if err != nil {
		return result, err
	}
	target := ClientTarget{Path: source}
	files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{target: true}}
	file, err := files.Read(target)
	proof, proofErr := nativeFileProof(file)
	resource := OwnedResource{Kind: kind, Stamp: ResourceStamp{Path: source, Identity: proof.Identity, SHA256: proof.SHA256}}
	owned := false
	for _, current := range before.Installation.Resources {
		owned = owned || current == resource
	}
	if err != nil || proofErr != nil || !proof.Exists || proof.Mode != 0o600 || !owned {
		return result, ErrOwnedFileQuarantineConflict
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	var journal ClientEffectJournalAccess = store
	if fixtureJournal != nil {
		journal = fixtureJournal
	}
	loaded, err := journal.Load()
	if err != nil || loaded.Journal.Validate() != nil || unresolvedUninstallJournal(loaded.Journal) ||
		loaded.Journal.effectCount() >= MaxFileEffects || uninstallJournalIDs(loaded.Journal)[id] {
		return result, ErrResourceReceipt
	}
	created := clock()
	if !timestamp(created) || created.Before(before.Installation.UpdatedAt) || created.Before(loaded.Journal.UpdatedAt) {
		return result, ErrSetupApproval
	}
	result.effect = OwnedFileQuarantineEffect{ID: id, Generation: before.Runtime.Generation, RuntimeSHA256: before.Installation.RuntimeSHA256,
		Kind: kind, Path: source, Before: proof, Phase: EffectIntent, CreatedAt: created, UpdatedAt: created}
	if !ownedFileQuarantineInstallReceipt(loaded.Journal, result.effect) {
		return result, ErrResourceReceipt
	}
	last := created
	guard := func() error {
		now := clock()
		if ctx.Err() != nil || !timestamp(now) || now.Before(last) || approvalGuard() != nil {
			return ErrSetupApproval
		}
		last = now
		fresh, err := state.Load()
		if err != nil || !reflect.DeepEqual(fresh, before) {
			return ErrStateConflict
		}
		return nil
	}
	advance := func(change func(*OwnedFileQuarantineEffect)) error {
		if guard() != nil || !result.intentRecorded {
			return ErrSetupApproval
		}
		next := loaded.Journal
		next.Sequence++
		next.UpdatedAt = last
		next.Quarantines = append([]OwnedFileQuarantineEffect(nil), next.Quarantines...)
		index := len(next.Quarantines) - 1
		change(&next.Quarantines[index])
		next.Quarantines[index].UpdatedAt = last
		published, err := journal.Publish(&loaded, next)
		if err != nil {
			return err
		}
		loaded, result.effect = published, published.Journal.Quarantines[index]
		return guard()
	}
	err = quarantineNativeOwnedFile(ctx, files, file, id, ownedFileQuarantineCheckpoints{
		check: guard,
		hook: func(point string) error {
			if hook != nil && hook(point) != nil {
				return ErrOwnedFileQuarantineOutcome
			}
			if point == "before-native-move" {
				result.moveDispatched = true
			}
			return nil
		},
		intent: func(parent DirectoryProof) error {
			if guard() != nil {
				return ErrSetupApproval
			}
			result.effect.Parent = parent
			next := loaded.Journal
			next.Generation, next.Sequence, next.UpdatedAt = before.Runtime.Generation, next.Sequence+1, last
			result.effect.UpdatedAt = last
			next.Quarantines = append(append([]OwnedFileQuarantineEffect(nil), next.Quarantines...), result.effect)
			published, err := journal.Publish(&loaded, next)
			if err == nil {
				loaded, result.intentRecorded = published, true
			}
			return err
		},
		prepared: func(directory DirectoryProof) error {
			if err := advance(func(effect *OwnedFileQuarantineEffect) { effect.Prepared = &directory }); err != nil {
				return err
			}
			result.directoryPrepared = true
			return nil
		},
		commit: func(retained FileProof) error {
			if err := advance(func(effect *OwnedFileQuarantineEffect) { effect.After, effect.Phase = &retained, EffectCommitted }); err != nil {
				return err
			}
			return nil
		},
	})
	// The receipt may have committed before a later proof/consent check failed.
	// Historical effect.Phase is retained, but success is reported only after
	// the complete native boundary has returned with fresh exact proofs.
	result.committed = err == nil
	return result, err
}

// Exclusive destination rename is not a source-inode CAS. Replaced sources or
// changed directory proofs after dispatch remain in place/quarantine for manual
// review. No unlink, overwrite, rollback, chmod or cleanup fallback exists.
func quarantineNativeOwnedFile(ctx context.Context, files *LocalClientFiles, before ClientFileSnapshot, id string, checkpoints ownedFileQuarantineCheckpoints) error {
	if ctx == nil || ctx.Err() != nil || files == nil || !effectIdentity(id) || checkpoints.check == nil ||
		checkpoints.intent == nil || checkpoints.prepared == nil || checkpoints.commit == nil {
		return ErrInvalidModel
	}
	proof, err := nativeFileProof(before)
	if err != nil || !proof.Exists || proof.Mode != 0o600 {
		return ErrOwnedFileQuarantineConflict
	}
	parent, err := files.openParent(before.Target)
	if err != nil {
		return err
	}
	defer parent.Close()
	parentProof, err := readNativeClientDirectory(int(parent.Fd()), files.userID)
	if err != nil || parentProof.Mode&0o200 == 0 {
		return ErrOwnedFileQuarantineConflict
	}
	directoryPath := quarantineDirectory(before.Target.Path, id)
	hook := func(point string) error {
		if checkpoints.hook != nil {
			return checkpoints.hook(point)
		}
		return nil
	}
	checkParent := func() error {
		current, err := readNativeClientDirectory(int(parent.Fd()), files.userID)
		if ctx.Err() != nil || err != nil || current != parentProof || files.validateParent(parent, before.Target) != nil || checkpoints.check() != nil {
			return ErrOwnedFileQuarantineConflict
		}
		return nil
	}
	checkSource := func() error {
		current, err := files.readAt(parent, before.Target)
		if err != nil || !sameClientFile(before, current) || checkParent() != nil {
			return ErrOwnedFileQuarantineConflict
		}
		return nil
	}
	existing, err := files.clientDirectoryAt(parent, directoryPath)
	if err != nil || existing.Exists || checkSource() != nil {
		return ErrOwnedFileQuarantineConflict
	}
	if err := checkpoints.intent(parentProof); err != nil {
		return err
	}
	if hook("intent-committed") != nil || checkSource() != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	if err := unix.Mkdirat(int(parent.Fd()), path.Base(directoryPath), 0o700); err != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	// Even an empty directory survives an uncertain acknowledgement. It is never
	// adopted or deleted merely because its generated name and mode look right.
	if parent.Sync() != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	fd, err := unix.Openat(int(parent.Fd()), path.Base(directoryPath), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	directory := os.NewFile(uintptr(fd), "setup-owned-file-quarantine")
	defer directory.Close()
	directoryProof, err := readNativeClientDirectory(fd, files.userID)
	if err != nil || directoryProof.Mode != 0o700 {
		return ErrOwnedFileQuarantineOutcome
	}
	retainedTarget := ClientTarget{Path: path.Join(directoryPath, quarantineRetainedName)}
	checkDirectory := func() error {
		observed, err := files.clientDirectoryAt(parent, directoryPath)
		current, currentErr := readNativeClientDirectory(fd, files.userID)
		if err != nil || currentErr != nil || observed != directoryProof || current != directoryProof || checkParent() != nil {
			return ErrOwnedFileQuarantineConflict
		}
		return nil
	}
	if hook("directory-created") != nil || checkDirectory() != nil || checkSource() != nil ||
		quarantineDirectoryEntries(fd, false) != nil || checkpoints.prepared(directoryProof) != nil || hook("directory-prepared") != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	retained, err := files.readAt(directory, retainedTarget)
	if err != nil || retained.Exists || checkDirectory() != nil || quarantineDirectoryEntries(fd, false) != nil || checkSource() != nil || hook("before-native-move") != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	if err := renameOwnedFileExclusive(int(parent.Fd()), path.Base(before.Target.Path), fd, quarantineRetainedName); err != nil {
		// Includes an occupied destination/unsupported filesystem. No copy/unlink
		// fallback, and no inference that the source was left unchanged.
		return ErrOwnedFileQuarantineOutcome
	}
	if hook("native-move-returned") != nil || directory.Sync() != nil || parent.Sync() != nil || checkDirectory() != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	checkAfter := func() error {
		source, sourceErr := files.readAt(parent, before.Target)
		retained, retainedErr := files.readAt(directory, retainedTarget)
		retainedProof, proofErr := nativeFileProof(retained)
		if sourceErr != nil || source.Exists || retainedErr != nil || proofErr != nil || retainedProof != proof ||
			quarantineDirectoryEntries(fd, true) != nil || checkDirectory() != nil {
			return ErrOwnedFileQuarantineOutcome
		}
		return nil
	}
	if checkAfter() != nil || hook("before-quarantine-commit") != nil || checkAfter() != nil || checkpoints.commit(proof) != nil || hook("quarantine-commit-recorded") != nil || checkAfter() != nil {
		return ErrOwnedFileQuarantineOutcome
	}
	return nil
}

func quarantineDirectoryEntries(fd int, retained bool) error {
	opened, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrOwnedFileQuarantineConflict
	}
	directory := os.NewFile(uintptr(opened), "setup-quarantine-inventory")
	defer directory.Close()
	names, err := directory.Readdirnames(2) // A third/foreign entry is never owned.
	if err != nil && len(names) == 0 && !retained {
		// ReadDir at end returns io.EOF; all other failures remain failures.
		if err == io.EOF {
			return nil
		}
	}
	if err != nil && err != io.EOF || !retained && len(names) != 0 || retained && (len(names) != 1 || names[0] != quarantineRetainedName) {
		return ErrOwnedFileQuarantineConflict
	}
	return nil
}

// Read-only observation for manual reconciliation. Matching bytes without the
// exact prepared directory and file proofs cannot fabricate a removal receipt.
// An uncommitted native move stays unknown, never automatically committed.
func observeOwnedFileQuarantine(files *LocalClientFiles, effect OwnedFileQuarantineEffect) (FileEffectDecision, error) {
	decision := FileEffectDecision{Phase: EffectConflict}
	if files == nil || effect.Validate() != nil {
		return decision, ErrInvalidModel
	}
	target := ClientTarget{Path: effect.Path}
	parent, err := files.openParent(target)
	if err != nil {
		return decision, err
	}
	defer parent.Close()
	parentProof, err := readNativeClientDirectory(int(parent.Fd()), files.userID)
	if err != nil || parentProof != effect.Parent {
		return decision, ErrOwnedFileQuarantineConflict
	}
	source, err := files.readAt(parent, target)
	if err != nil {
		return decision, err
	}
	sourceProof, err := nativeFileProof(source)
	if err != nil {
		return decision, err
	}
	directoryPath := quarantineDirectory(effect.Path, effect.ID)
	directoryProof, err := files.clientDirectoryAt(parent, directoryPath)
	if err != nil {
		return decision, err
	}
	if !directoryProof.Exists {
		if effect.Prepared == nil && sourceProof == effect.Before {
			decision.Phase = EffectNotApplied // Not retry authority.
		}
	} else if effect.Prepared == nil {
		decision.Phase = EffectUnknown
	} else if directoryProof == *effect.Prepared {
		fd, err := unix.Openat(int(parent.Fd()), path.Base(directoryPath), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return decision, ErrOwnedFileQuarantineConflict
		}
		directory := os.NewFile(uintptr(fd), "setup-quarantine-review")
		defer directory.Close()
		retained, readErr := files.readAt(directory, ClientTarget{Path: path.Join(directoryPath, quarantineRetainedName)})
		retainedProof, proofErr := nativeFileProof(retained)
		if readErr != nil || proofErr != nil || quarantineDirectoryEntries(fd, retained.Exists) != nil {
			return decision, ErrOwnedFileQuarantineConflict
		}
		if !sourceProof.Exists && retainedProof == effect.Before {
			decision.Phase = EffectUnknown
			if effect.Phase == EffectCommitted && effect.After != nil {
				decision.Phase = EffectCommitted
			}
		} else if effect.After == nil && sourceProof == effect.Before && !retainedProof.Exists {
			decision.Phase = EffectNotApplied
		}
		current, currentErr := readNativeClientDirectory(fd, files.userID)
		linked, linkedErr := files.clientDirectoryAt(parent, directoryPath)
		freshRetained, freshErr := files.readAt(directory, ClientTarget{Path: path.Join(directoryPath, quarantineRetainedName)})
		if currentErr != nil || linkedErr != nil || current != directoryProof || linked != directoryProof || freshErr != nil || !sameClientFile(freshRetained, retained) {
			return FileEffectDecision{Phase: EffectConflict}, ErrOwnedFileQuarantineConflict
		}
	}
	current, currentErr := files.readAt(parent, target)
	freshParent, parentErr := readNativeClientDirectory(int(parent.Fd()), files.userID)
	if currentErr != nil || !sameClientFile(current, source) || parentErr != nil || freshParent != parentProof || files.validateParent(parent, target) != nil {
		return FileEffectDecision{Phase: EffectConflict}, ErrOwnedFileQuarantineConflict
	}
	return decision, nil
}
