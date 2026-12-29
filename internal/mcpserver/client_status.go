package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"excel-mcp/internal/relay"
)

// ClientStatus is a read-only owner-authenticated diagnostic, not a public MCP
// tool. It neither registers this observer nor selects a workbook. Old relays
// return an unavailable error, never an invented connection observation.
func (connection *ClientConnection) ClientStatus(ctx context.Context) (relay.ClientStatus, error) {
	if connection == nil || connection.base == nil {
		return relay.ClientStatus{}, ErrInvalidRelayClientConfig
	}
	base := connection.base
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.endpoint+relay.ClientStatusPath, nil)
	if err != nil {
		return relay.ClientStatus{}, errors.New("client observations unavailable")
	}
	base.authorizer.Authorize(request)
	request.Header.Set("Accept", "application/json")
	response, err := base.httpClient.Do(request)
	if err != nil {
		return relay.ClientStatus{}, errors.New("client observations unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return relay.ClientStatus{}, errors.New("client observations unavailable")
	}
	limit := int64(relay.MaxClientStatusBytes)
	if base.maxResponseBytes < limit {
		limit = base.maxResponseBytes
	}
	body, err := readBoundedResponse(response.Body, limit)
	if err != nil {
		return relay.ClientStatus{}, relay.ErrClientStatus
	}
	return relay.ParseClientStatus(body, time.Now().UTC())
}
