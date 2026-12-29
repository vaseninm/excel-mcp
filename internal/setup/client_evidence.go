package setup

import (
	"encoding/json"
	"time"

	"excel-mcp/internal/relay"
)

// ObservedClientCheck consumes only a freshly owner-authenticated status from
// the configured relay. A label is an attribution hint, not proof of which app
// launched the process. A wizard probe/legacy/unrelated label is never promoted
// into selected-client evidence, and absence is only waiting, not a diagnosis.
func ObservedClientCheck(status relay.ClientStatus, client Client, now time.Time) (Check, error) {
	if !client.valid() || !timestamp(now) {
		return Check{}, ErrInvalidModel
	}
	raw, err := json.Marshal(status)
	if err != nil {
		return Check{}, ErrInvalidModel
	}
	validated, err := relay.ParseClientStatus(raw, now)
	if err != nil {
		return Check{}, ErrInvalidModel
	}
	check := Check{Component: "client-connection", Client: client, State: StateWaitingConnection, Evidence: EvidenceNone, NextAction: "restart-client"}
	for _, observation := range validated.Connections {
		if observation.Label == string(client) && (check.ObservedAt == nil || observation.LeaseUpdatedAt.After(*check.ObservedAt)) {
			observed := observation.LeaseUpdatedAt.UTC()
			check.ObservedAt = &observed
			check.State, check.Evidence, check.NextAction = StateVerified, EvidenceClient, "none"
		}
	}
	return check, check.Validate()
}
