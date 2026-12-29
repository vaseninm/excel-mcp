package mcpserver

import (
	"errors"

	"excel-mcp/internal/protocol"
)

// ProductionToolDefinitions is the approved production CLI surface, not all
// canonical schemas. Internal/experimental handlers may use other definitions
// without publishing them. A probe must not require or expose that superset.
func ProductionToolDefinitions() ([]protocol.ToolDefinition, error) {
	names := map[string]bool{
		"list_workbooks": true, "switch_workbook": true, "get_operation_status": true,
		"get_workbook_context": true, "get_selection": true, "get_range": true,
		"find": true, "inspect_formula": true, "set_range": true, "restore_operation": true,
		"modify_sheet": true, "delete_rows": true, "set_data_validation": true,
	}
	definitions, err := protocol.ToolDefinitions()
	if err != nil {
		return nil, err
	}
	result := make([]protocol.ToolDefinition, 0, len(names))
	for _, definition := range definitions {
		if names[definition.Name] {
			result = append(result, definition)
			delete(names, definition.Name)
		}
	}
	if len(names) != 0 {
		return nil, errors.New("production tool schema missing")
	}
	return result, nil
}
