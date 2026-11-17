package protocol

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestSharedProtocolFixtures(t *testing.T) {
	raw, err := os.ReadFile("../../shared/fixtures/protocol.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name   string          `json:"name"`
		Schema string          `json:"schema"`
		Valid  bool            `json:"valid"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatal("shared protocol fixture set is empty")
	}
	for _, fixture := range fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			err := Validate(fixture.Schema, fixture.Data)
			if fixture.Valid && err != nil {
				t.Fatalf("valid fixture rejected: %v", err)
			}
			if !fixture.Valid && err == nil {
				t.Fatal("invalid fixture accepted")
			}
		})
	}
}

func TestStrictJSONDecoding(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"duplicate root key", `{"session":"a","session":"b"}`, "duplicate object key"},
		{"duplicate nested key", `{"outer":{"x":1,"x":2}}`, "duplicate object key"},
		{"trailing value", `{} {}`, "trailing JSON token"},
		{"positive overflow", `1e400`, "finite JSON number range"},
		{"negative overflow", `-1e400`, "finite JSON number range"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodeStrict([]byte(test.raw))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("decodeStrict() error = %v, want containing %q", err, test.want)
			}
		})
	}
}

func TestToolDefinitions(t *testing.T) {
	definitions, err := ToolDefinitions()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"copy_range", "delete_rows", "execute_officejs", "find", "get_operation_status",
		"get_range", "get_selection", "get_workbook_context", "inspect_formula",
		"list_workbooks", "modify_object", "modify_sheet", "modify_structure",
		"recalculate", "restore_operation", "set_data_validation", "set_range", "switch_workbook",
	}
	got := make([]string, len(definitions))
	for i, definition := range definitions {
		got[i] = definition.Name
		if definition.Description == "" {
			t.Errorf("tool %q has no canonical description", definition.Name)
		}
		var schema map[string]any
		if err := json.Unmarshal(definition.Schema, &schema); err != nil {
			t.Fatalf("tool %q schema: %v", definition.Name, err)
		}
		if schema["type"] != "object" {
			t.Errorf("tool %q schema type = %v, want object", definition.Name, schema["type"])
		}
		if strings.Contains(string(definition.Schema), `"$ref":"#/$defs/`) {
			if _, ok := schema["$defs"].(map[string]any); !ok {
				t.Errorf("tool %q has local references without $defs", definition.Name)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool names = %v, want %v", got, want)
	}
}

func TestValidateUnknownSchema(t *testing.T) {
	err := Validate("not_a_schema", []byte(`{}`))
	if !errors.Is(err, ErrUnknownSchema) {
		t.Fatalf("Validate() error = %v, want ErrUnknownSchema", err)
	}
}
