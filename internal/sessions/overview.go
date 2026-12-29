package sessions

import (
	"context"
	"sort"
	"time"

	"excel-mcp/internal/relay"
)

// reconnectingFor is how long a dropped book is still named. Its panel retries
// by itself; a closed book looks the same, so the name goes after a minute.
const reconnectingFor = time.Minute

// WorkbookOverview names the open books for the owner's own window.
func (backend ControlBackend) WorkbookOverview(ctx context.Context) ([]relay.ControlWorkbook, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backend.Registry == nil {
		return nil, relay.ErrTransportUnavailable
	}
	snapshots, now := backend.Registry.Sessions(), backend.Registry.now()
	result := make([]relay.ControlWorkbook, 0, len(snapshots))
	connected := make(map[string]bool)
	for _, snapshot := range snapshots {
		if snapshot.Connected {
			connected[snapshot.Workbook.Name] = true
			result = append(result, relay.ControlWorkbook{Name: snapshot.Workbook.Name, ActiveSheet: snapshot.Workbook.ActiveSheet, Connected: true})
		}
	}
	for _, snapshot := range snapshots {
		// A reopened panel can register the same book anew: do not list it twice.
		if !snapshot.Connected && !connected[snapshot.Workbook.Name] && now.Sub(snapshot.DisconnectedAt) <= reconnectingFor {
			result = append(result, relay.ControlWorkbook{Name: snapshot.Workbook.Name, ActiveSheet: snapshot.Workbook.ActiveSheet})
		}
	}
	sort.SliceStable(result, func(left, right int) bool {
		if result[left].Name != result[right].Name {
			return result[left].Name < result[right].Name
		}
		return result[left].ActiveSheet < result[right].ActiveSheet
	})
	return result, nil
}
