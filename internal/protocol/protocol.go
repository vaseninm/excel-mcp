// Package protocol validates JSON values at the Excel Live MCP process boundary.
package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	sharedschemas "excel-mcp/shared/schemas"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

const toolDefinitionPrefix = "tool_"

// CurrentVersion is emitted by relay-owned protocol messages. Compatible
// incoming 1.x envelopes remain valid according to the canonical schema.
const CurrentVersion = "1.0.0"

var (
	// ErrUnknownSchema indicates that a requested name is not present in the
	// canonical schema's $defs object.
	ErrUnknownSchema = errors.New("unknown protocol schema")

	defaultOnce      sync.Once
	defaultValidator *validator
	defaultErr       error
)

// ToolDefinition is one public MCP tool definition derived from a tool_* entry
// in the canonical protocol schema.
type ToolDefinition struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type validator struct {
	compiled map[string]*jsonschema.Schema
	tools    []ToolDefinition
}

// Validate strictly decodes raw as one JSON value and validates it against a
// named entry in the canonical schema's $defs object.
func Validate(schemaName string, raw []byte) error {
	v, err := defaultInstance()
	if err != nil {
		return err
	}
	return v.validate(schemaName, raw)
}

// ValidateTool validates arguments for a public MCP tool.
func ValidateTool(name string, raw []byte) error {
	if strings.HasPrefix(name, toolDefinitionPrefix) {
		return fmt.Errorf("tool name %q must not include %q: %w", name, toolDefinitionPrefix, ErrUnknownSchema)
	}
	return Validate(toolDefinitionPrefix+name, raw)
}

// ValidateCommand validates an Add-in command envelope, including correlations
// that JSON Schema cannot express as equality between sibling properties.
func ValidateCommand(raw []byte) error { return Validate("command", raw) }

// ValidateRelayCommand validates a relay command envelope.
func ValidateRelayCommand(raw []byte) error { return Validate("relay_command", raw) }

// ValidateResult validates a result envelope.
func ValidateResult(raw []byte) error { return Validate("result", raw) }

// ValidateAcknowledgement validates an Add-in delivery acknowledgement.
func ValidateAcknowledgement(raw []byte) error { return Validate("acknowledgement", raw) }

// ValidateStreamControl validates a relay-owned ready or heartbeat event.
func ValidateStreamControl(raw []byte) error { return Validate("stream_control", raw) }

// ValidateClientRegistration validates a relay-issued MCP connection identity.
func ValidateClientRegistration(raw []byte) error { return Validate("client_registration", raw) }

// ValidateSessionRegistration validates an Add-in workbook registration request.
func ValidateSessionRegistration(raw []byte) error { return Validate("session_registration", raw) }

// ValidateSessionRegistrationResult validates a relay-issued workbook session identity.
func ValidateSessionRegistrationResult(raw []byte) error {
	return Validate("session_registration_result", raw)
}

// ValidateRecoverySnapshotRegistration validates the transient Add-in
// snapshot registration envelope before any digest or token is issued.
func ValidateRecoverySnapshotRegistration(raw []byte) error {
	return Validate("recovery_snapshot_registration", raw)
}

// ValidateRecoverySnapshotRegistrationResult validates the durable ACK shape.
func ValidateRecoverySnapshotRegistrationResult(raw []byte) error {
	return Validate("recovery_snapshot_registration_result", raw)
}

// ValidateRecoveryBaselineRegistration validates the transient actual
// post-mutation baseline before the host computes its digest.
func ValidateRecoveryBaselineRegistration(raw []byte) error {
	return Validate("recovery_baseline_registration", raw)
}

// ValidateRecoveryBaselineRegistrationResult validates the durable ready ACK.
func ValidateRecoveryBaselineRegistrationResult(raw []byte) error {
	return Validate("recovery_baseline_registration_result", raw)
}

func ValidateRecoveryRestoreAuthorization(raw []byte) error {
	return Validate("recovery_restore_authorization", raw)
}

func ValidateRecoveryRestoreAuthorizationResult(raw []byte) error {
	return Validate("recovery_restore_authorization_result", raw)
}

func ValidateRecoveryRestoredRegistration(raw []byte) error {
	return Validate("recovery_restored_registration", raw)
}

func ValidateRecoveryRestoredRegistrationResult(raw []byte) error {
	return Validate("recovery_restored_registration_result", raw)
}

// ValidateOperationStatus validates an operation status object.
func ValidateOperationStatus(raw []byte) error { return Validate("operation_status", raw) }

// ValidateError validates a normalized error object.
func ValidateError(raw []byte) error { return Validate("error", raw) }

// ValidateRecovery validates a recovery object.
func ValidateRecovery(raw []byte) error { return Validate("recovery", raw) }

// ValidateRangePage validates a paginated range result.
func ValidateRangePage(raw []byte) error { return Validate("range_page", raw) }

// ValidateFindPage validates a bounded find result.
func ValidateFindPage(raw []byte) error { return Validate("find_page", raw) }

// ToolDefinitions returns the 16 public MCP tool definitions in lexical order.
// Each returned schema is self-contained: it is the canonical tool_* object
// plus the transitively referenced canonical $defs entries.
func ToolDefinitions() ([]ToolDefinition, error) {
	v, err := defaultInstance()
	if err != nil {
		return nil, err
	}
	result := make([]ToolDefinition, len(v.tools))
	for i, tool := range v.tools {
		result[i] = tool
		result[i].Schema = append(json.RawMessage(nil), tool.Schema...)
	}
	return result, nil
}

func defaultInstance() (*validator, error) {
	defaultOnce.Do(func() {
		defaultValidator, defaultErr = newValidator(sharedschemas.ProtocolJSON())
	})
	return defaultValidator, defaultErr
}

func newValidator(raw []byte) (*validator, error) {
	document, err := decodeStrict(raw)
	if err != nil {
		return nil, fmt.Errorf("decode embedded protocol schema: %w", err)
	}
	root, ok := document.(map[string]any)
	if !ok {
		return nil, errors.New("embedded protocol schema must be a JSON object")
	}
	if id, _ := root["$id"].(string); id != sharedschemas.DocumentID {
		return nil, fmt.Errorf("embedded protocol schema has $id %q, want %q", id, sharedschemas.DocumentID)
	}
	rawDefs, ok := root["$defs"].(map[string]any)
	if !ok {
		return nil, errors.New("embedded protocol schema must contain an object $defs")
	}

	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	if err := compiler.AddResource(sharedschemas.DocumentID, document); err != nil {
		return nil, fmt.Errorf("add embedded protocol schema: %w", err)
	}

	v := &validator{
		compiled: make(map[string]*jsonschema.Schema, len(rawDefs)),
	}
	for name := range rawDefs {
		schema, err := compiler.Compile(sharedschemas.DocumentID + "#/$defs/" + escapeJSONPointer(name))
		if err != nil {
			return nil, fmt.Errorf("compile protocol schema %q: %w", name, err)
		}
		v.compiled[name] = schema
	}

	var toolNames []string
	for name := range rawDefs {
		if strings.HasPrefix(name, toolDefinitionPrefix) {
			toolNames = append(toolNames, strings.TrimPrefix(name, toolDefinitionPrefix))
		}
	}
	sort.Strings(toolNames)
	for _, name := range toolNames {
		definitionName := toolDefinitionPrefix + name
		definition := rawDefs[definitionName]
		object, ok := definition.(map[string]any)
		if !ok || object["type"] != "object" {
			return nil, fmt.Errorf("protocol schema %q must have type object", definitionName)
		}
		description, _ := object["description"].(string)
		standalone, err := standaloneSchema(definitionName, rawDefs)
		if err != nil {
			return nil, err
		}
		v.tools = append(v.tools, ToolDefinition{
			Name:        name,
			Description: description,
			Schema:      standalone,
		})
	}

	return v, nil
}

func (v *validator) validate(schemaName string, raw []byte) error {
	schema, ok := v.compiled[schemaName]
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownSchema, schemaName)
	}
	value, err := decodeStrict(raw)
	if err != nil {
		return fmt.Errorf("decode %s: %w", schemaName, err)
	}
	if err := schema.Validate(value); err != nil {
		return fmt.Errorf("validate %s: %w", schemaName, err)
	}
	if schemaName == "command" || schemaName == "relay_command" {
		if err := validateCommandCorrelations(value); err != nil {
			return fmt.Errorf("validate %s: %w", schemaName, err)
		}
	}
	return nil
}

func validateCommandCorrelations(value any) error {
	command := value.(map[string]any) // command schema already established this.
	arguments := command["arguments"].(map[string]any)
	if argumentSession, ok := arguments["session"]; ok && command["session"] != argumentSession {
		return errors.New("envelope session must match arguments.session")
	}
	if argumentOperationID, ok := arguments["operation_id"]; ok && command["operation_id"] != argumentOperationID {
		return errors.New("envelope operation_id must match arguments.operation_id")
	}
	return nil
}

func standaloneSchema(name string, defs map[string]any) (json.RawMessage, error) {
	base := defs[name].(map[string]any)
	root := make(map[string]any, len(base)+2)
	for key, value := range base {
		root[key] = value
	}
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"

	required := make(map[string]any)
	visiting := map[string]bool{name: true}
	if err := collectReferencedDefinitions(base, defs, required, visiting); err != nil {
		return nil, fmt.Errorf("build MCP schema for %q: %w", name, err)
	}
	if len(required) > 0 {
		root["$defs"] = required
	}
	encoded, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("encode MCP schema for %q: %w", name, err)
	}
	return encoded, nil
}

func collectReferencedDefinitions(value any, defs, result map[string]any, visiting map[string]bool) error {
	switch value := value.(type) {
	case map[string]any:
		if ref, ok := value["$ref"].(string); ok && strings.HasPrefix(ref, "#/$defs/") {
			name := unescapeJSONPointer(strings.TrimPrefix(ref, "#/$defs/"))
			definition, exists := defs[name]
			if !exists {
				return fmt.Errorf("reference %q is missing", ref)
			}
			result[name] = definition
			if !visiting[name] {
				visiting[name] = true
				if err := collectReferencedDefinitions(definition, defs, result, visiting); err != nil {
					return err
				}
			}
		}
		for _, child := range value {
			if err := collectReferencedDefinitions(child, defs, result, visiting); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range value {
			if err := collectReferencedDefinitions(child, defs, result, visiting); err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeStrict(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	value, err := decodeValue(decoder)
	if err != nil {
		return nil, err
	}
	if token, err := decoder.Token(); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("unexpected trailing JSON token %v", token)
	}
	return value, nil
}

func decodeValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		if number, ok := token.(json.Number); ok {
			value, err := strconv.ParseFloat(string(number), 64)
			if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
				return nil, fmt.Errorf("number %q is outside the finite JSON number range", number)
			}
		}
		return token, nil
	}
	switch delim {
	case '{':
		object := make(map[string]any)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("object key is not a string")
			}
			if _, duplicate := object[key]; duplicate {
				return nil, fmt.Errorf("duplicate object key %q", key)
			}
			object[key], err = decodeValue(decoder)
			if err != nil {
				return nil, err
			}
		}
		if closing, err := decoder.Token(); err != nil {
			return nil, err
		} else if closing != json.Delim('}') {
			return nil, errors.New("object is not closed")
		}
		return object, nil
	case '[':
		array := make([]any, 0)
		for decoder.More() {
			item, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			array = append(array, item)
		}
		if closing, err := decoder.Token(); err != nil {
			return nil, err
		} else if closing != json.Delim(']') {
			return nil, errors.New("array is not closed")
		}
		return array, nil
	default:
		return nil, fmt.Errorf("unexpected delimiter %q", delim)
	}
}

func escapeJSONPointer(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "~", "~0"), "/", "~1")
}

func unescapeJSONPointer(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "~1", "/"), "~0", "~")
}
