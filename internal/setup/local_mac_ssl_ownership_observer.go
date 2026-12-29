package setup

import (
	"os"
	"path"
	"runtime"
)

// The caller has already derived and validated the protected removal receipt
// and exact before/candidate pair under its recovery lock. Unlike the ordinary
// installation adapter, this fresh-process factory does not reopen that lock
// or enable an ordinary pending runtime view. It has no trust effect journal,
// so apply_ssl/public Observe are unavailable. The owner phase uses only the
// held-lock observeSSLRemovalPublication capability with fresh pair checks.
func newLocalSSLTrustOwnershipObserver(state *PrivateState, before Snapshot, target TrustTarget) (*LocalMacSSLTrustNative, error) {
	if state == nil || runtime.GOOS != "darwin" || state.platform.UserID != os.Getuid() ||
		before.Runtime.ValidatePlatform(state.platform) != nil || !trustTargetBound(target, before.Runtime, state.platform) {
		return nil, ErrUnsupportedPlatform
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return nil, ErrStateClosed
	}
	anchor, err := LoadManagedTrustTarget(state.platform, nil, before, target.NotBefore)
	if err != nil || anchor != target {
		return nil, ErrTrustConflict
	}
	helper, err := macTrustHelperStamp(path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName), state.platform.UserID)
	if err != nil {
		return nil, err
	}
	return &LocalMacSSLTrustNative{platform: state.platform, snapshot: before, target: target, helper: helper, run: runMacTrustHelper}, nil
}
