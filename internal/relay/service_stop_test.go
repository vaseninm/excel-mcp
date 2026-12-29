package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type stopOwner struct{}

func (stopOwner) ValidateBearer(_ context.Context, token string) bool { return token == "owner" }

func TestServiceStopsOnlyForItsOwner(t *testing.T) {
	handler, err := NewServiceStopHandler(stopOwner{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, target, bearer, origin, body string) int {
		request := httptest.NewRequest(method, target, strings.NewReader(body))
		if bearer != "" {
			request.Header.Set("Authorization", "Bearer "+bearer)
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	for want, code := range map[int]int{
		http.StatusUnauthorized:     call(http.MethodPost, ServiceStopPath, "someone", "", ""),
		http.StatusMethodNotAllowed: call(http.MethodGet, ServiceStopPath, "owner", "", ""),
		http.StatusBadRequest:       call(http.MethodPost, ServiceStopPath, "owner", "https://127.0.0.1:3000", ""),
	} {
		if code != want {
			t.Fatal("unexpected answer", code, want)
		}
	}
	if call(http.MethodPost, ServiceStopPath, "owner", "", "x") != http.StatusBadRequest {
		t.Fatal("a body was accepted")
	}
	select {
	case <-handler.Requested():
		t.Fatal("a refused request stops the service")
	default:
	}
	for range 2 {
		if call(http.MethodPost, ServiceStopPath, "owner", "", "") != http.StatusNoContent {
			t.Fatal("the owner was refused")
		}
	}
	<-handler.Requested()
	if _, err := NewServiceStopHandler(nil); err == nil {
		t.Fatal("created without an owner")
	}
}
