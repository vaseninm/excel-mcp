package mcpserver

import "testing"

func TestProductionProbeSurfaceExcludesUnpublishedSchemas(t *testing.T) {
	definitions, err := ProductionToolDefinitions()
	if err != nil || len(definitions) != 13 {
		t.Fatal("approved production surface drifted", err)
	}
	seen := make(map[string]bool)
	for _, definition := range definitions {
		if seen[definition.Name] {
			t.Fatal("duplicate public tool")
		}
		seen[definition.Name] = true
	}
	for _, name := range []string{"modify_sheet", "delete_rows", "set_data_validation"} {
		if !seen[name] {
			t.Fatalf("approved tool %q is missing", name)
		}
	}
	for _, name := range []string{"copy_range", "execute_officejs", "modify_structure", "modify_object", "recalculate"} {
		if seen[name] {
			t.Fatal("probe requires unpublished tool")
		}
	}
}
