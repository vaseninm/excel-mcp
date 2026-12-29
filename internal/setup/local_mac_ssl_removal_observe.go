package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"runtime"
)

// Read-only native observation while metadata publication holds state.mu. The
// exact before/candidate pair is checked by the private owner workflow, not by
// recursively taking the installation lock or trusting a cached observation.
// Neither this method nor its request can dispatch a native write.
func (native *LocalMacSSLTrustNative) observeSSLRemovalPublication(ctx context.Context, state *PrivateState, before Snapshot, target TrustTarget, check func() error) (MacTrustObservation, error) {
	if native == nil || state == nil || state.directory == nil || ctx == nil || ctx.Err() != nil || check == nil ||
		runtime.GOOS != "darwin" || native.platform != state.platform || native.platform.UserID != os.Getuid() ||
		native.run == nil || native.target != target || !reflect.DeepEqual(native.snapshot, before) {
		return MacTrustObservation{}, ErrTrustConflict
	}
	guard := func() error {
		helper, err := macTrustHelperStamp(native.helper.Path, native.platform.UserID)
		anchor, anchorErr := LoadManagedTrustTarget(native.platform, nil, before, target.NotBefore)
		if ctx.Err() != nil || err != nil || helper != native.helper || anchorErr != nil || anchor != target || check() != nil {
			return ErrTrustConflict
		}
		return nil
	}
	if guard() != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	ca, leaf, err := readMacTrustPublicBundle(native.platform, before, target)
	if err != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	raw, err := json.Marshal(macTrustRequest{Version: ModelVersion, Action: "observe", Target: target, CA: ca, Leaf: leaf})
	if err != nil || len(raw) > MaxDocumentBytes || guard() != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	reply, err := native.run(ctx, native.helper.Path, raw, false)
	if err != nil || guard() != nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	freshCA, freshLeaf, err := readMacTrustPublicBundle(native.platform, before, target)
	if err != nil || !bytes.Equal(ca, freshCA) || !bytes.Equal(leaf, freshLeaf) {
		return MacTrustObservation{}, ErrTrustConflict
	}
	return decodeMacTrustResponse(reply, target)
}
