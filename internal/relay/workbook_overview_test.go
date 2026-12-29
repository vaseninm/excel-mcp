package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type overviewBackend struct {
	*fakeControlBackend
	workbooks []ControlWorkbook
}

func (backend overviewBackend) WorkbookOverview(context.Context) ([]ControlWorkbook, error) {
	return backend.workbooks, nil
}

func TestWorkbookOverviewIsOwnerOnlyReadOnlyAndHasNoSessionID(t *testing.T) {
	backend := overviewBackend{&fakeControlBackend{}, []ControlWorkbook{{Name: "Budget.xlsx", ActiveSheet: "March", Connected: true}, {Name: "Stock.xlsx", ActiveSheet: "Rest"}}}
	handler := testControlHandler(t, backend)
	for name, item := range map[string]struct {
		request *http.Request
		status  int
	}{
		"anonymous": {httptest.NewRequest(http.MethodGet, WorkbooksPath, nil), http.StatusUnauthorized},
		"post":      {controlRequest(http.MethodPost, WorkbooksPath, ""), http.StatusMethodNotAllowed},
		"query":     {controlRequest(http.MethodGet, WorkbooksPath+"?name=x", ""), http.StatusBadRequest},
		"owner":     {controlRequest(http.MethodGet, WorkbooksPath, ""), http.StatusOK},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, item.request)
		if response.Code != item.status {
			t.Fatalf("%s: status %d", name, response.Code)
		}
		if named := strings.Contains(response.Body.String(), "Budget.xlsx"); named != (name == "owner") || strings.Contains(response.Body.String(), "session") {
			t.Fatalf("%s: body %q", name, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	testControlHandler(t, &fakeControlBackend{}).ServeHTTP(response, controlRequest(http.MethodGet, WorkbooksPath, ""))
	if response.Code != http.StatusNotFound {
		t.Fatalf("backend without overview: %d", response.Code)
	}
}
