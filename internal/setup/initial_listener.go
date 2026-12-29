package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path"
	"reflect"
	"time"
)

const initialListenerFile = "initial-listener.json"
const anchorListenerFile = "tls-anchor-listener.json"
const MaxInitialListenerLifetime = 30 * time.Second

var ErrInitialListener = errors.New("initial listener handoff needs explicit reconciliation; endpoint was not changed")

type InitialListenerRecord struct {
	Version        int               `json:"version"`
	InstallationID string            `json:"installation_id"`
	RuntimeSHA256  string            `json:"runtime_sha256"`
	Endpoint       EndpointCandidate `json:"endpoint"`
	Directory      string            `json:"directory"`
	DirectoryID    string            `json:"directory_id"`
	SocketID       string            `json:"socket_id"`
	Phase          EffectPhase       `json:"phase"`
	ConsumerPID    int               `json:"consumer_pid,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	ExpiresAt      time.Time         `json:"expires_at"`
}

func (record InitialListenerRecord) Validate() error {
	if version(record.Version) != nil || !identity(record.InstallationID) || !digest(record.RuntimeSHA256) || record.Endpoint.Validate() != nil ||
		!absolutePath(record.Directory) || !safeLabel(record.DirectoryID) || !safeLabel(record.SocketID) || !timestamp(record.CreatedAt) ||
		!timestamp(record.ExpiresAt) || !record.ExpiresAt.After(record.CreatedAt) || record.ExpiresAt.Sub(record.CreatedAt) > MaxInitialListenerLifetime ||
		(record.Phase != EffectIntent && record.Phase != EffectCommitted) || record.ConsumerPID < 0 || record.ConsumerPID > 2147483647 ||
		(record.Phase == EffectIntent && record.ConsumerPID != 0) || (record.Phase == EffectCommitted && record.ConsumerPID == 0) {
		return ErrInvalidModel
	}
	return nil
}

func readInitialListener(state *PrivateState) (InitialListenerRecord, FileStamp, error) {
	stored, err := state.directory.Read(initialListenerFile)
	if err != nil {
		return InitialListenerRecord{}, FileStamp{}, err
	}
	var record InitialListenerRecord
	if decode(bytes.NewReader(stored.Data), &record) != nil || record.Validate() != nil {
		return InitialListenerRecord{}, FileStamp{}, ErrInitialListener
	}
	return record, stored.Stamp, nil
}

// InitialListenerHandoff is a one-shot native capability, not a service-start
// receipt. Setup still verifies owner-authenticated TLS identity after Start.
// Native transport contains only a retained TCP descriptor, never auth secrets.
type InitialListenerHandoff struct {
	native initialListenerNative
}

type initialListenerNative interface {
	Record() InitialListenerRecord
	Serve(context.Context) error
	Close() error
}

// PrepareInitialListenerHandoff requires the already-reserved final endpoint
// and a journalled first setup with no workbook/client activation. It publishes
// a bounded private receipt, then the caller MUST release PrivateState's OS
// lock before starting launchd/Serve. It never changes a published origin.
func PrepareInitialListenerHandoff(ctx context.Context, state *PrivateState, before Snapshot, lease *EndpointLease, now time.Time) (*InitialListenerHandoff, error) {
	if ctx == nil || ctx.Err() != nil || state == nil || lease == nil || !timestamp(now) {
		return nil, ErrInvalidModel
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	current, err := state.load()
	if err != nil || !reflect.DeepEqual(current, before) {
		return nil, ErrStateConflict
	}
	if lease.Endpoint() != (EndpointCandidate{Listen: current.Runtime.Listen, Origin: current.Runtime.Origin}) {
		return nil, ErrInitialListener
	}
	publication, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil || publication.Phase != EffectCommitted {
		return nil, ErrInitialListener
	}
	for _, resource := range current.Installation.Resources {
		if resource.Kind != ResourceService && resource.Kind != ResourceTrust {
			return nil, ErrInitialListener
		}
	}
	_, _, err = readInitialListener(state)
	if err == nil || !errors.Is(err, ErrStateMissing) {
		return nil, ErrInitialListener
	}
	// Existing bootstrap/workbook activity cannot acquire first-start authority.
	names, err := state.directory.Names()
	if err != nil {
		return nil, err
	}
	for _, present := range names {
		if present == "sessions" || present == "operations" {
			return nil, ErrInitialListener
		}
	}
	if err := firstListenerAuthority(state, current); err != nil {
		return nil, err
	}
	native, err := newInitialListenerNative(lease, current.Runtime, now)
	if err != nil {
		return nil, err
	}
	record := native.Record()
	raw, err := json.Marshal(record)
	if err != nil || record.Validate() != nil || ctx.Err() != nil {
		_ = native.Close()
		return nil, ErrInitialListener
	}
	if err := state.directory.Publish(initialListenerFile, raw, nil); err != nil {
		_ = native.Close()
		return nil, err // A lost durable receipt is not silently recreated.
	}
	return &InitialListenerHandoff{native: native}, nil
}

// Called with the existing installation lock, never reacquiring it. An old
// start/stop or external file effect is not first-install authority, even if
// its resources were subsequently removed. Enrollment must still be empty.
func firstListenerAuthority(state *PrivateState, snapshot Snapshot) error {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(snapshot.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if err == nil {
		defer directory.Close()
		if lockEffectJournal(directory, false) != nil {
			return ErrInitialListener
		}
		journal, err := readEffectJournal(directory, state, snapshot)
		if err != nil || len(journal.Journal.Effects) != 0 || len(journal.Journal.Directories) != 0 || len(journal.Journal.ManifestDirectories) != 0 || len(journal.Journal.Quarantines) != 0 {
			return ErrInitialListener
		}
		for _, effect := range journal.Journal.Services {
			if effect.Phase != EffectCommitted || (effect.Action != ServiceDirectory && effect.Action != ServiceFile) {
				return ErrInitialListener
			}
		}
		for _, effect := range journal.Journal.Trusts {
			if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
				return ErrInitialListener
			}
		}
	} else if !errors.Is(err, ErrStateMissing) {
		return ErrInitialListener
	}
	bootstrap, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(snapshot.Runtime.StateDir, "auth/bootstrap"), state.platform.UserID, false)
	if errors.Is(err, ErrStateMissing) {
		return nil
	}
	if err != nil {
		return ErrInitialListener
	}
	defer bootstrap.Close()
	if bootstrap.Lock(false) != nil {
		return ErrInitialListener
	}
	native, ok := bootstrap.(CheckpointStateDirectory)
	if !ok {
		return ErrInitialListener
	}
	enrolled, _, _, err := readCommittedEnrollment(native, snapshot.Runtime)
	if err != nil || len(enrolled.Document.Invitations) != 0 || len(enrolled.Document.Credentials) != 0 {
		return ErrInitialListener
	}
	return nil
}

func (handoff *InitialListenerHandoff) Serve(ctx context.Context) error {
	if handoff == nil || handoff.native == nil || ctx == nil || ctx.Err() != nil {
		return ErrInitialListener
	}
	return handoff.native.Serve(ctx)
}

func (handoff *InitialListenerHandoff) Close() error {
	if handoff == nil || handoff.native == nil {
		return nil
	}
	return handoff.native.Close()
}

// Managed cold starts may consume a distinct, installation-bound anchor repair
// handoff. First-install authority and its receipt are never reused or replaced.
func ReceiveManagedListener(ctx context.Context, platform Platform, backend StateBackend, expected RuntimeConfig) (net.Listener, error) {
	listener, found, err := receiveAnchorListener(ctx, platform, backend, expected, func() time.Time { return time.Now().UTC() })
	if err != nil || found {
		return listener, err
	}
	return ReceiveInitialListener(ctx, platform, backend, expected)
}

// ReceiveInitialListener returns nil ONLY for no receipt or an already consumed
// receipt. An expired/dead/interrupted intent must not fall back to another
// bind. It is consumed durably before acknowledgement; lost ACK cannot replay.
func ReceiveInitialListener(ctx context.Context, platform Platform, backend StateBackend, expected RuntimeConfig) (net.Listener, error) {
	if ctx == nil || ctx.Err() != nil || expected.ValidatePlatform(platform) != nil {
		return nil, ErrInvalidModel
	}
	state, err := OpenPrivateState(platform, backend, false)
	if err != nil {
		return nil, err
	}
	current, err := state.Load()
	if err != nil || current.Runtime != expected {
		_ = state.Close()
		return nil, ErrStateConflict
	}
	record, stamp, err := readInitialListener(state)
	_ = state.Close()
	if errors.Is(err, ErrStateMissing) {
		return nil, nil
	}
	if err != nil || record.InstallationID != expected.InstallationID || record.Endpoint != (EndpointCandidate{Listen: expected.Listen, Origin: expected.Origin}) {
		return nil, ErrInitialListener
	}
	if record.Phase == EffectCommitted {
		return nil, nil // Ordinary restart binds the same immutable endpoint.
	}
	raw, _ := json.Marshal(expected)
	now := time.Now().UTC()
	if record.RuntimeSHA256 != contentDigest(raw) || now.Before(record.CreatedAt) || !now.Before(record.ExpiresAt) {
		return nil, ErrInitialListener
	}
	listener, acknowledge, err := receiveInitialListenerNative(ctx, record)
	if err != nil {
		return nil, err
	}
	defer acknowledge(false)
	failed := true
	defer func() {
		if failed {
			_ = listener.Close()
		}
	}()
	state, err = OpenPrivateState(platform, backend, false)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	current, err = state.Load()
	actual, activeStamp, recordErr := readInitialListener(state)
	if err != nil || recordErr != nil || ctx.Err() != nil || current.Runtime != expected || actual != record || activeStamp != stamp || !time.Now().UTC().Before(record.ExpiresAt) {
		return nil, ErrInitialListener
	}
	record.Phase, record.ConsumerPID = EffectCommitted, os.Getpid()
	raw, _ = json.Marshal(record)
	if err := state.directory.Publish(initialListenerFile, raw, &stamp); err != nil {
		return nil, err
	}
	// Close the installation lock before native IPC/parent TLS verification.
	if err := state.Close(); err != nil {
		return nil, err
	}
	_ = acknowledge(true) // Durable consume + descriptor possession beats lost ACK.
	failed = false
	return listener, nil
}
