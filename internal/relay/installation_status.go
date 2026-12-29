package relay

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"excel-mcp/internal/protocol"
)

const InstallationStatusPath = "/v1/installation/status"
const MaxInstallationStatusBytes = 4096

var ErrInstallationStatus = errors.New("managed installation identity is unavailable")

type InstallationStatus struct {
	Version        string `json:"version"`
	InstallationID string `json:"installation_id"`
	Generation     uint64 `json:"generation"`
	Origin         string `json:"origin"`
	ProcessID      int    `json:"process_id"`
}

// The source is installed only for managed serve. Owner control authentication
// is deliberately separate from the future Add-in transport validator.
type InstallationStatusSource interface {
	InstallationStatus(context.Context) (InstallationStatus, error)
}

func ParseInstallationStatus(raw []byte) (InstallationStatus, error) {
	if len(raw) > MaxInstallationStatusBytes || !utf8.Valid(raw) || protocol.Validate("installation_status", raw) != nil {
		return InstallationStatus{}, ErrInstallationStatus
	}
	var value InstallationStatus
	if json.Unmarshal(raw, &value) != nil {
		return InstallationStatus{}, ErrInstallationStatus
	}
	host, text, err := net.SplitHostPort(strings.TrimPrefix(value.Origin, "https://"))
	port, portErr := strconv.Atoi(text)
	if err != nil || portErr != nil || host != "127.0.0.1" || port < 1024 || port > 65535 || text != strconv.Itoa(port) {
		return InstallationStatus{}, ErrInstallationStatus
	}
	return value, nil
}

func (handler *ControlHTTPHandler) serveInstallationStatus(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(response, http.MethodGet)
		return
	}
	if request.URL.RawQuery != "" || request.URL.ForceQuery || !emptyControlBody(request) {
		http.Error(response, "invalid installation status request", http.StatusBadRequest)
		return
	}
	if handler.installation == nil {
		http.NotFound(response, request)
		return
	}
	value, err := handler.installation.InstallationStatus(request.Context())
	if err != nil {
		http.Error(response, "managed installation identity is unavailable", http.StatusServiceUnavailable)
		return
	}
	raw, err := json.Marshal(value)
	if err != nil {
		http.Error(response, "managed installation identity is unavailable", http.StatusServiceUnavailable)
		return
	}
	if _, err := ParseInstallationStatus(raw); err != nil {
		http.Error(response, "managed installation identity is unavailable", http.StatusServiceUnavailable)
		return
	}
	handler.writeJSON(response, value)
}
