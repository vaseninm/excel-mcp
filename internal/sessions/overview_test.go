package sessions

import (
	"context"
	"reflect"
	"testing"
	"time"

	"excel-mcp/internal/relay"
)

func TestWorkbookOverviewNamesConnectedAndBrieflyDroppedBooks(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	registry, err := NewRegistry(Config{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	for _, workbook := range []Workbook{
		{ID: "session-c", ConnectionID: "c", Name: "Sales.xlsx", ActiveSheet: "December"},
		{ID: "session-b", ConnectionID: "b", Name: "Budget.xlsx", ActiveSheet: "March"},
		{ID: "session-a", ConnectionID: "a", Name: "Budget.xlsx", ActiveSheet: "Draft"},
		{ID: "session-d", ConnectionID: "d", Name: "Sales.xlsx", ActiveSheet: "Old panel"},
		{ID: "session-e", ConnectionID: "e", Name: "Stock.xlsx", ActiveSheet: "Rest"},
	} {
		if err := registry.Register(workbook); err != nil {
			t.Fatal(err)
		}
	}
	for session, connection := range map[relay.SessionID]ConnectionID{"session-d": "d", "session-e": "e"} {
		if err := registry.Disconnect(session, connection); err != nil {
			t.Fatal(err)
		}
	}
	backend := ControlBackend{Registry: registry}
	open := []relay.ControlWorkbook{
		{Name: "Budget.xlsx", ActiveSheet: "Draft", Connected: true},
		{Name: "Budget.xlsx", ActiveSheet: "March", Connected: true},
		{Name: "Sales.xlsx", ActiveSheet: "December", Connected: true},
	}
	got, err := backend.WorkbookOverview(context.Background())
	if want := append(open[:3:3], relay.ControlWorkbook{Name: "Stock.xlsx", ActiveSheet: "Rest"}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("overview = %+v, %v", got, err)
	}
	now = now.Add(reconnectingFor + time.Second)
	if got, err = backend.WorkbookOverview(context.Background()); err != nil || !reflect.DeepEqual(got, open) {
		t.Fatalf("a long gone book is still named: %+v, %v", got, err)
	}
}
