package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DecodeStrictJSON decodes snake_case protocol fields and rejects ambiguous keys.
func DecodeStrictJSON(raw []byte, dst any) error {
	if !utf8.Valid(raw) {
		return fmt.Errorf("invalid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := uniqueJSONValue(dec, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON value")
	}
	converted, err := convertJSONFields(raw, reflect.TypeOf(dst))
	if err != nil {
		return err
	}
	return json.Unmarshal(converted, dst)
}

func uniqueJSONValue(dec *json.Decoder, depth int) error {
	if depth > 32 {
		return fmt.Errorf("JSON nesting exceeds limit")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		seen := map[string]bool{}
		for dec.More() {
			token, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			if !ok || seen[key] {
				return fmt.Errorf("duplicate or invalid JSON key")
			}
			seen[key] = true
			if err = uniqueJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for dec.More() {
			if err = uniqueJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = dec.Token()
	return err
}

func convertJSONFields(raw json.RawMessage, typ reflect.Type) (json.RawMessage, error) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || reflect.PointerTo(typ).Implements(reflect.TypeFor[json.Unmarshaler]()) {
		return raw, nil
	}
	switch typ.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		out := make(map[string]json.RawMessage, len(fields))
		for _, field := range reflect.VisibleFields(typ) {
			if !field.IsExported() || field.Anonymous {
				continue
			}
			tag := strings.Split(field.Tag.Get("json"), ",")[0]
			if tag == "-" {
				continue
			}
			name, key := tag, tag
			if tag == "" {
				name, key = snakeJSONField(field.Name), field.Name
			}
			value, ok := fields[name]
			if !ok {
				continue
			}
			b, err := convertJSONFields(value, field.Type)
			if err != nil {
				return nil, err
			}
			out[key] = b
			delete(fields, name)
		}
		if len(fields) != 0 {
			return nil, fmt.Errorf("unknown JSON field")
		}
		return json.Marshal(out)
	case reflect.Slice:
		if typ.Elem().Kind() == reflect.Uint8 {
			return raw, nil
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, err
		}
		for i, value := range rows {
			b, err := convertJSONFields(value, typ.Elem())
			if err != nil {
				return nil, err
			}
			rows[i] = b
		}
		return json.Marshal(rows)
	default:
		return raw, nil
	}
}

func snakeJSONField(s string) string {
	runes := []rune(s)
	var out strings.Builder
	for i, c := range runes {
		if unicode.IsUpper(c) && i > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]) || i+1 < len(runes) && unicode.IsLower(runes[i+1])) {
			out.WriteByte('_')
		}
		out.WriteRune(unicode.ToLower(c))
	}
	return out.String()
}
