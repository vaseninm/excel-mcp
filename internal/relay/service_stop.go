package relay

import (
	"net/http"
	"sync"
)

// ServiceStopPath asks the relay to finish dispatched commands and exit, as a
// termination signal does elsewhere. It is served only where the host allows it.
const ServiceStopPath = "/v1/installation/stop"

type ServiceStopHandler struct {
	owner     BearerValidator
	once      sync.Once
	requested chan struct{}
}

func NewServiceStopHandler(owner BearerValidator) (*ServiceStopHandler, error) {
	if owner == nil {
		return nil, ErrInvalidTransportConfig
	}
	return &ServiceStopHandler{owner: owner, requested: make(chan struct{})}, nil
}

func (handler *ServiceStopHandler) Requested() <-chan struct{} { return handler.requested }

func (handler *ServiceStopHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if !authorizeBearer(response, request, handler.owner) {
		return
	}
	if request.Method != http.MethodPost {
		methodNotAllowed(response, http.MethodPost)
		return
	}
	// Only the owner's own program asks for this, never a page.
	if len(request.Header.Values("Origin")) != 0 || request.URL.RawQuery != "" || request.URL.ForceQuery || !emptyControlBody(request) {
		http.Error(response, "invalid stop request", http.StatusBadRequest)
		return
	}
	// The answer is complete before shutdown begins: closing the server waits
	// for requests that are still being served.
	response.WriteHeader(http.StatusNoContent)
	handler.once.Do(func() { close(handler.requested) })
}
