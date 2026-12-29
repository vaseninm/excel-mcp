package setup

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"time"
)

// waitingPanel is one open panel which has a key but no usable invitation. It
// lives in memory only and is forgotten soon after the panel stops asking.
// Only one is kept, so that the code the owner compares names exactly one key.
type waitingPanel struct {
	PanelRequest
	seen time.Time
}

// panelRequestResponse: "waiting" with its code, "valid" once connected, or
// "busy" while another panel key waits. It never repeats the key.
type panelRequestResponse struct {
	Version int    `json:"version"`
	Status  string `json:"status"`
	Code    string `json:"code,omitempty"`
}

func newPanelCode() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return "", ErrEnrollment
	}
	return fmt.Sprintf("%04d", value), nil
}

func (handler *EnrollmentHTTPHandler) waitingLocked() *waitingPanel {
	if handler.waiting == nil {
		return nil
	}
	if age := handler.clock().Sub(handler.waiting.seen); age < 0 || age > panelRefusalFresh {
		handler.waiting = nil
	}
	return handler.waiting
}

func (handler *EnrollmentHTTPHandler) panelWaiting() *PanelRequest {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if waiting := handler.waitingLocked(); waiting != nil {
		request := waiting.PanelRequest
		return &request
	}
	return nil
}

// requestPanel grants nothing: it only lets the owner see the asking panel.
func (handler *EnrollmentHTTPHandler) requestPanel(ctx context.Context, raw string) (panelRequestResponse, error) {
	credential, err := ParseAddinCredential(raw)
	if err != nil {
		return panelRequestResponse{}, ErrEnrollmentDenied
	}
	identity, enrolled, err := handler.registry.candidate(ctx, credential)
	if err != nil {
		return panelRequestResponse{}, err
	}
	if enrolled {
		return panelRequestResponse{Version: ModelVersion, Status: string(EnrollmentValid)}, nil
	}
	handler.mu.Lock()
	defer handler.mu.Unlock()
	waiting := handler.waitingLocked()
	if waiting != nil && waiting.Identity != identity {
		return panelRequestResponse{Version: ModelVersion, Status: "busy"}, nil
	}
	if waiting == nil {
		code, err := newPanelCode()
		if err != nil {
			return panelRequestResponse{}, err
		}
		waiting = &waitingPanel{PanelRequest: PanelRequest{Identity: identity, Code: code}}
		handler.waiting = waiting
	}
	waiting.seen = handler.clock()
	return panelRequestResponse{Version: ModelVersion, Status: "waiting", Code: waiting.Code}, nil
}

// approvePanel connects the waiting panel only if the owner confirmed exactly
// the key and the code that are waiting now.
func (handler *EnrollmentHTTPHandler) approvePanel(ctx context.Context, approval PanelRequest) error {
	waiting := handler.panelWaiting()
	if waiting == nil || subtle.ConstantTimeCompare([]byte(waiting.Identity), []byte(approval.Identity)) != 1 ||
		subtle.ConstantTimeCompare([]byte(waiting.Code), []byte(approval.Code)) != 1 {
		return ErrEnrollmentDenied
	}
	if err := handler.registry.Approve(ctx, approval.Identity); err != nil {
		return err
	}
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if handler.waiting != nil && handler.waiting.Identity == approval.Identity {
		handler.waiting = nil
	}
	handler.refused = time.Time{}
	return nil
}

// candidate says whether a key is already connected or may still be approved.
// A revoked key and a closed installation are denied; a full history is a limit.
func (registry *EnrollmentRegistry) candidate(ctx context.Context, credential EnrollmentSecret) (identity string, enrolled bool, err error) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	current, _, err := registry.load(ctx)
	if err != nil {
		return "", false, err
	}
	if current.Document.ClosedAt != nil {
		return "", false, ErrEnrollmentDenied
	}
	identity = enrollmentDigest(registry.runtime.InstallationID, registry.runtime.Origin, credential)
	for _, record := range current.Document.Credentials {
		if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(identity)) == 1 {
			if record.RevokedAt != nil {
				return "", false, ErrEnrollmentDenied
			}
			return identity, true, nil
		}
	}
	if len(current.Document.Invitations) >= MaxInvitationRecords || len(current.Document.Credentials) >= MaxEnrollmentRecords {
		return "", false, ErrEnrollmentLimit
	}
	return identity, false, nil
}

// Approve connects one key, known only by its digest, by the owner's explicit
// decision. The history stays the usual one: an invitation issued and consumed
// at once, whose secret never leaves this call.
func (registry *EnrollmentRegistry) Approve(ctx context.Context, credentialDigest string) error {
	if registry == nil {
		return ErrEnrollment
	}
	if !digest(credentialDigest) {
		return ErrEnrollmentDenied
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	current, _, err := registry.load(ctx)
	if err != nil {
		return err
	}
	for _, record := range current.Document.Credentials {
		if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(credentialDigest)) == 1 {
			return ErrEnrollmentDenied // Neither rebound nor un-revoked.
		}
	}
	invitation, err := registry.issueLocked(ctx, MaxInvitationLifetime)
	if err != nil {
		return err
	}
	return registry.redeemLocked(ctx, enrollmentDigest(registry.runtime.InstallationID, registry.runtime.Origin, invitation), credentialDigest)
}
