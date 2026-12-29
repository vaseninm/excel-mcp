package relay

import (
	"context"
	"net/http"
	"strings"

	"excel-mcp/internal/protocol"
)

// WorkbooksPath serves the owner's own overview of open workbooks. Unlike
// SessionsPath it carries no session id, so it cannot be used to address a
// workbook, and it also names books whose panel is reconnecting.
const WorkbooksPath = "/v1/workbooks"

// ControlWorkbook is display data for the Mac application, never a target.
type ControlWorkbook struct {
	Name        string `json:"name"`
	ActiveSheet string `json:"active_sheet"`
	Connected   bool   `json:"connected"`
}

// WorkbookOverviewSource is optional: a backend without it answers 404.
type WorkbookOverviewSource interface {
	WorkbookOverview(context.Context) ([]ControlWorkbook, error)
}

func (handler *ControlHTTPHandler) serveWorkbooks(response http.ResponseWriter, request *http.Request) {
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(response, http.MethodGet)
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "workbook overview does not accept query parameters", http.StatusBadRequest)
		return
	}
	source, ok := handler.backend.(WorkbookOverviewSource)
	if !ok {
		http.NotFound(response, request)
		return
	}
	workbooks, err := source.WorkbookOverview(request.Context())
	if err != nil {
		writeControlError(response, err)
		return
	}
	for _, workbook := range workbooks {
		if strings.TrimSpace(workbook.Name) == "" || strings.TrimSpace(workbook.ActiveSheet) == "" {
			writeControlError(response, ErrTransportUnavailable)
			return
		}
	}
	if workbooks == nil {
		workbooks = []ControlWorkbook{}
	}
	handler.writeJSON(response, map[string]any{"version": protocol.CurrentVersion, "workbooks": workbooks})
}
