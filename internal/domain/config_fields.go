package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

// objectFields reads a previously validated JSON object in wire order. The
// ordinary map decoder would silently choose the last profile or action.
func objectFields(data []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("expected a JSON object")
	}
	values := make(map[string]json.RawMessage)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("expected a field name")
		}
		if _, exists := values[key]; exists {
			return nil, errors.New("Repeated fields are not allowed.")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		values[key] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return values, nil
}

// CheckConfigFields complements strict typed decoding for plain configuration
// records. Partial updates key off exact field presence, whereas encoding/json
// also accepts case aliases. RawMessage fields have their own typed decoder.
func CheckConfigFields(data []byte, record any) error {
	return checkConfigFields(data, reflect.TypeOf(record), true)
}

func checkRequiredConfigFields(data []byte, record any) error {
	return checkConfigFields(data, reflect.TypeOf(record), false)
}

func checkConfigFields(data []byte, typ reflect.Type, allowNull bool) error {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) && !allowNull {
		return errors.New("configuration values cannot be null")
	}
	if typ == reflect.TypeFor[json.RawMessage]() || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	// Only the collection's selector-or-locator union differs from its
	// exported Go fields. Validate that wire shape on input, never on storage reads.
	if typ == reflect.TypeFor[CollectionSpec]() {
		return ValidateStrictCollectionJSON(data)
	}
	switch typ.Kind() {
	case reflect.Struct, reflect.Map:
		fields, err := objectFields(data)
		if err != nil {
			return err
		}
		if typ.Kind() == reflect.Map {
			for _, value := range fields {
				if err := checkConfigFields(value, typ.Elem(), allowNull); err != nil {
					return err
				}
			}
			return nil
		}
		// The list requests embed pageInput. JSON flattens its exported
		// cursor and limit fields even though the embedded type is private.
		for _, field := range reflect.VisibleFields(typ) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if !field.IsExported() || name == "-" || (field.Anonymous && name == "") {
				continue
			}
			if name == "" {
				name = field.Name
			}
			if value, supplied := fields[name]; supplied {
				if err := checkConfigFields(value, field.Type, allowNull); err != nil {
					return err
				}
				delete(fields, name)
			}
		}
		if len(fields) != 0 {
			return errors.New("configuration contains an unsupported field")
		}
	case reflect.Slice, reflect.Array:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		for _, item := range items {
			if err := checkConfigFields(item, typ.Elem(), allowNull); err != nil {
				return err
			}
		}
	}
	return nil
}
