package relay

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"time"
	"unicode/utf8"

	"excel-mcp/internal/protocol"
)

const (
	ClientStatusPath      = ClientsPath + "/status"
	ClientHeartbeatPath   = ClientsPath + "/heartbeat"
	ClientIDHeader        = "X-Excel-MCP-Client-ID"
	ClientLabelHeader     = "X-Excel-MCP-Client-Name"
	MaxClientObservations = 128
	ClientLeaseTTL        = 2 * time.Minute
	ClientObservationTTL  = ClientLeaseTTL
	MaxClientStatusBytes  = 64 * 1024
)

// ClientObservation is bounded, in-memory evidence for one authenticated MCP
// process. LeaseUpdatedAt means the process is currently renewing its lease;
// LastRequestAt records only a real application request.
type ClientObservation struct {
	ClientConnectionID string     `json:"client_connection_id"`
	Label              string     `json:"label"`
	LeaseUpdatedAt     time.Time  `json:"lease_updated_at"`
	LastRequestAt      *time.Time `json:"last_request_at,omitempty"`
}

type ClientStatus struct {
	Version     string              `json:"version"`
	Connections []ClientObservation `json:"connections"`
}

var ErrClientStatus = errors.New("invalid client observation status")

// ParseClientStatus validates an owner-authenticated response before it can
// become readiness evidence. Fixed errors never echo payloads or identifiers.
func ParseClientStatus(raw []byte, now time.Time) (ClientStatus, error) {
	if len(raw) > MaxClientStatusBytes || !utf8.Valid(raw) || protocol.Validate("client_status", raw) != nil {
		return ClientStatus{}, ErrClientStatus
	}
	var status ClientStatus
	if json.Unmarshal(raw, &status) != nil {
		return ClientStatus{}, ErrClientStatus
	}
	seen := make(map[string]bool)
	for _, observation := range status.Connections {
		if seen[observation.ClientConnectionID] || observation.LeaseUpdatedAt.IsZero() || observation.LeaseUpdatedAt.After(now) ||
			!observation.LeaseUpdatedAt.After(now.Add(-ClientLeaseTTL)) ||
			(observation.LastRequestAt != nil && (observation.LastRequestAt.IsZero() || observation.LastRequestAt.After(observation.LeaseUpdatedAt))) {
			return ClientStatus{}, ErrClientStatus
		}
		seen[observation.ClientConnectionID] = true
	}
	return status, nil
}

func ValidClientLabel(label string) bool {
	return label == "" || label == "codex" || label == "claude-desktop" || label == "claude-code" || label == "gemini-cli" || label == "antigravity" || label == "setup-probe"
}

func (handler *ControlHTTPHandler) observeClient(id, label string) bool {
	handler.observationsMu.Lock()
	defer handler.observationsMu.Unlock()
	now := handler.clock().UTC()
	handler.pruneObservations(now)
	if _, exists := handler.observations[id]; exists {
		return false // Never reuse a still-observed connection identity.
	}
	if len(handler.observations) == MaxClientObservations {
		var oldest ClientObservation
		for _, observation := range handler.observations {
			if oldest.ClientConnectionID == "" || observation.LeaseUpdatedAt.Before(oldest.LeaseUpdatedAt) ||
				(observation.LeaseUpdatedAt.Equal(oldest.LeaseUpdatedAt) && observation.ClientConnectionID < oldest.ClientConnectionID) {
				oldest = observation
			}
		}
		delete(handler.observations, oldest.ClientConnectionID)
	}
	handler.observations[id] = ClientObservation{ClientConnectionID: id, Label: label, LeaseUpdatedAt: now}
	return true
}

func (handler *ControlHTTPHandler) renewClient(id, label string, applicationRequest bool) bool {
	handler.observationsMu.Lock()
	defer handler.observationsMu.Unlock()
	now := handler.clock().UTC()
	handler.pruneObservations(now)
	observation, exists := handler.observations[id]
	if exists && observation.Label != label {
		return false
	}
	if !exists {
		if len(handler.observations) == MaxClientObservations {
			var oldest ClientObservation
			for _, candidate := range handler.observations {
				if oldest.ClientConnectionID == "" || candidate.LeaseUpdatedAt.Before(oldest.LeaseUpdatedAt) ||
					(candidate.LeaseUpdatedAt.Equal(oldest.LeaseUpdatedAt) && candidate.ClientConnectionID < oldest.ClientConnectionID) {
					oldest = candidate
				}
			}
			delete(handler.observations, oldest.ClientConnectionID)
		}
		observation = ClientObservation{ClientConnectionID: id, Label: label}
	}
	observation.LeaseUpdatedAt = now
	if applicationRequest {
		lastRequestAt := now
		observation.LastRequestAt = &lastRequestAt
	}
	handler.observations[id] = observation
	return true
}

func (handler *ControlHTTPHandler) pruneObservations(now time.Time) {
	for id, observation := range handler.observations {
		if !observation.LeaseUpdatedAt.After(now.Add(-ClientLeaseTTL)) || observation.LeaseUpdatedAt.After(now) {
			delete(handler.observations, id)
		}
	}
}

func (handler *ControlHTTPHandler) serveClientStatus(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(response, http.MethodGet)
		return
	}
	if request.URL.RawQuery != "" || !emptyControlBody(request) {
		http.Error(response, "invalid client status request", http.StatusBadRequest)
		return
	}
	handler.observationsMu.Lock()
	handler.pruneObservations(handler.clock().UTC())
	connections := make([]ClientObservation, 0, len(handler.observations))
	for _, observation := range handler.observations {
		connections = append(connections, observation)
	}
	handler.observationsMu.Unlock()
	sort.Slice(connections, func(i, j int) bool { return connections[i].ClientConnectionID < connections[j].ClientConnectionID })
	handler.writeJSON(response, ClientStatus{Version: protocol.CurrentVersion, Connections: connections})
}
