package setup

// These wrappers belong to native approved client-file phases only. They do
// not change the low-level effect API or turn a public JSON plan into authority.
type additionClientJournalGuard struct {
	store      ClientEffectJournalAccess
	guard      func() error
	checkpoint func(string) error
}

func (store *additionClientJournalGuard) Load() (FileEffectJournalSnapshot, error) {
	if err := store.guard(); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	loaded, err := store.store.Load()
	if err != nil {
		return loaded, err
	}
	return loaded, store.guard()
}

func (store *additionClientJournalGuard) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	point := "intent"
	if len(next.Effects) != 0 {
		effect := next.Effects[len(next.Effects)-1]
		switch {
		case effect.Phase == EffectCommitted:
			point = "commit"
		case effect.Prepared != nil:
			point = "prepared"
		case effect.Backup != nil:
			point = "backup"
		}
	}
	if store.checkpoint != nil {
		if err := store.checkpoint("before-journal-" + point); err != nil {
			return FileEffectJournalSnapshot{}, err
		}
	}
	if err := store.guard(); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	published, err := store.store.Publish(before, next)
	if err != nil {
		return published, err
	}
	if store.checkpoint != nil {
		if err := store.checkpoint("after-journal-" + point); err != nil {
			return published, err
		}
	}
	return published, store.guard() // A lost/late acknowledgement never grants a retry.
}

type additionClientFilesGuard struct {
	files      CheckpointClientFiles
	guard      func() error
	checkpoint func(string) error
	written    bool // Only a successful native publication proves a changed target.
}

func (files *additionClientFilesGuard) Read(target ClientTarget) (ClientFileSnapshot, error) {
	if err := files.guard(); err != nil {
		return ClientFileSnapshot{}, err
	}
	current, err := files.files.Read(target)
	if err != nil {
		return current, err
	}
	return current, files.guard()
}

func (files *additionClientFilesGuard) Publish(before ClientFileSnapshot, data []byte) (ClientFileSnapshot, error) {
	return files.PublishCheckpoint(before, data, nil)
}

func (files *additionClientFilesGuard) PublishCheckpoint(before ClientFileSnapshot, data []byte, checkpoint ClientFileCheckpoint) (ClientFileSnapshot, error) {
	if err := files.guard(); err != nil {
		return ClientFileSnapshot{}, err
	}
	after, err := files.files.PublishCheckpoint(before, data, func(prepared ClientPreparedFile) error {
		if err := files.guard(); err != nil {
			return err
		}
		if checkpoint != nil {
			if err := checkpoint(prepared); err != nil {
				return err
			}
		}
		if files.checkpoint != nil {
			if err := files.checkpoint("before-file-publish"); err != nil {
				return err
			}
		}
		return files.guard()
	})
	if err != nil {
		return after, err
	}
	files.written = true
	if files.checkpoint != nil {
		if err := files.checkpoint("after-file-publish"); err != nil {
			return after, err
		}
	}
	return after, files.guard()
}
