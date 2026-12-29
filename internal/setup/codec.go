package setup

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"time"
	"unicode/utf8"
)

// All decoding is bounded and fail-closed, including duplicate JSON keys
// (which encoding/json normally accepts using the last value). Parse errors
// intentionally expose neither untrusted field names nor input fragments.
func ReadRuntime(reader io.Reader) (RuntimeConfig, error) {
	var result RuntimeConfig
	if err := decode(reader, &result); err != nil {
		return RuntimeConfig{}, err
	}
	if err := result.Validate(); err != nil {
		return RuntimeConfig{}, err
	}
	return result, nil
}

func ReadInstallation(reader io.Reader) (Installation, error) {
	var result Installation
	if err := decode(reader, &result); err != nil {
		return Installation{}, err
	}
	if err := result.Validate(); err != nil {
		return Installation{}, err
	}
	return result, nil
}

func ReadPlan(reader io.Reader, now time.Time) (Plan, error) {
	var result Plan
	if err := decode(reader, &result); err != nil {
		return Plan{}, err
	}
	if err := result.Validate(now); err != nil {
		return Plan{}, err
	}
	return result, nil
}

func ReadReport(reader io.Reader) (Report, error) {
	var result Report
	if err := decode(reader, &result); err != nil {
		return Report{}, err
	}
	if err := result.Validate(); err != nil {
		return Report{}, err
	}
	return result, nil
}

func decode(reader io.Reader, result any) error {
	if reader == nil {
		return ErrInvalidModel
	}
	data, err := io.ReadAll(io.LimitReader(reader, MaxDocumentBytes+1))
	if err != nil || len(data) > MaxDocumentBytes || !utf8.Valid(data) {
		return ErrInvalidModel
	}
	validator := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueJSON(validator, 0); err != nil {
		return ErrInvalidModel
	}
	if _, err := validator.Token(); err != io.EOF {
		return ErrInvalidModel
	}
	if err := exactFields(data, reflect.TypeOf(result).Elem()); err != nil {
		return ErrInvalidModel
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return ErrInvalidModel
	}
	return nil
}

// encoding/json matches fields case-insensitively. The versioned boundary does
// not: aliases such as "Version" must not override a canonical "version" key.
func exactFields(data []byte, model reflect.Type) error {
	for model.Kind() == reflect.Pointer {
		model = model.Elem()
	}
	if model == reflect.TypeFor[time.Time]() {
		return nil
	}
	switch model.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
			return ErrInvalidModel
		}
		known := make(map[string]reflect.Type)
		for index := 0; index < model.NumField(); index++ {
			field := model.Field(index)
			name := field.Tag.Get("json")
			for i, character := range name {
				if character == ',' {
					name = name[:i]
					break
				}
			}
			known[name] = field.Type
		}
		for name, value := range fields {
			kind, found := known[name]
			if !found {
				return ErrInvalidModel
			}
			if kind.Kind() == reflect.Pointer && bytes.Equal(value, []byte("null")) {
				continue
			}
			if err := exactFields(value, kind); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return ErrInvalidModel
		}
		for _, item := range items {
			if err := exactFields(item, model.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}

func uniqueJSON(decoder *json.Decoder, depth int) error {
	if depth > 32 {
		return ErrInvalidModel
	}
	token, err := decoder.Token()
	if err != nil {
		return ErrInvalidModel
	}
	delimiter, container := token.(json.Delim)
	if !container {
		return nil
	}
	switch delimiter {
	case '{':
		keys := make(map[string]bool)
		for decoder.More() {
			token, err := decoder.Token()
			key, valid := token.(string)
			if err != nil || !valid || keys[key] {
				return ErrInvalidModel
			}
			keys[key] = true
			if err := uniqueJSON(decoder, depth+1); err != nil {
				return err
			}
		}
		if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
			return ErrInvalidModel
		}
	case '[':
		for decoder.More() {
			if err := uniqueJSON(decoder, depth+1); err != nil {
				return err
			}
		}
		if end, err := decoder.Token(); err != nil || end != json.Delim(']') {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	return nil
}
