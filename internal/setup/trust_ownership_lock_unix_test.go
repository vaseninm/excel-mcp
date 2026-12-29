//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// The real LocalMacSSLTrustNative.call first calls its journal.Snapshot.
// Reproduce that read-only lock boundary without a helper or Keychain access.
type reobservingTrustFixture struct {
	TrustEffectAdapter
	journal TrustEffectJournalAccess
}

func (adapter reobservingTrustFixture) Observe(ctx context.Context) (TrustProof, error) {
	if _, err := adapter.journal.Snapshot(); err != nil {
		return TrustProof{}, err
	}
	return adapter.TrustEffectAdapter.Observe(ctx)
}

func TestTrustOwnershipReentrantNativeObservationFailsClosedWithoutWrites(t *testing.T) {
	platform, before, journal, native, consent, clock := trustEffectFixture(t)
	adapter := reobservingTrustFixture{TrustEffectAdapter: native, journal: journal}
	publication, err := ApplyJournalledSSLTrust(context.Background(), before, platform, adapter, journal, consent, trustFixtureID, clock)
	if err != nil || publication.Journal == nil || publication.Journal.Journal.Trusts[0].Phase != EffectCommitted {
		t.Fatal("fixture narrow SSL effect did not commit", err)
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if _, err := PublishCommittedTrustResource(context.Background(), state, before, trustFixtureID, adapter, clock()); !errors.Is(err, ErrResourceReceipt) {
		t.Fatal("nested lock gained ownership or did not fail closed", err)
	}
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(before, after) || native.writes != 1 {
		t.Fatal("failed observation replayed trust or invented ownership", err)
	}
}
