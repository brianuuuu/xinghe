package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"unicode"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// Transport naming is independent of the existing persisted domain JSON format.
func snake(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		if unicode.IsUpper(c) && i > 0 && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) || i+1 < len(r) && unicode.IsLower(r[i+1])) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(c))
	}
	return b.String()
}
func wire(v any) any {
	b, _ := json.Marshal(v)
	var out any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	_ = dec.Decode(&out)
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			m := map[string]any{}
			for k, v := range x {
				if k == "Presentation" {
					m["presentation"] = v
				} else {
					m[snake(k)] = walk(v)
				}
			}
			return m
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
			return x
		}
		return v
	}
	return walk(out)
}
func decodeWire(w http.ResponseWriter, r *http.Request, v any) error {
	var raw json.RawMessage
	if e := decode(w, r, &raw); e != nil {
		return e
	}
	var convert func(json.RawMessage, reflect.Type) (json.RawMessage, error)
	convert = func(raw json.RawMessage, t reflect.Type) (json.RawMessage, error) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if bytes.Equal(raw, []byte("null")) {
			return raw, nil
		}
		switch t.Kind() {
		case reflect.Struct:
			if t.PkgPath() == "time" {
				return raw, nil
			}
			var m map[string]json.RawMessage
			if json.Unmarshal(raw, &m) != nil {
				return nil, failure(domain.ErrInvalidRequest)
			}
			out := map[string]json.RawMessage{}
			for k, b := range m {
				found := false
				for i := 0; i < t.NumField(); i++ {
					f := t.Field(i)
					tag := strings.Split(f.Tag.Get("json"), ",")[0]
					if tag == "-" {
						continue
					}
					name := tag
					if name == "" {
						name = snake(f.Name)
					}
					if k == name {
						key := tag
						if key == "" {
							key = f.Name
						}
						val, e := convert(b, f.Type)
						if e != nil {
							return nil, e
						}
						out[key] = val
						found = true
						break
					}
				}
				if !found {
					return nil, failure(domain.ErrInvalidRequest)
				}
			}
			return json.Marshal(out)
		case reflect.Slice:
			if t.Elem().Kind() == reflect.Uint8 {
				return raw, nil
			}
			var a []json.RawMessage
			if json.Unmarshal(raw, &a) != nil {
				return nil, failure(domain.ErrInvalidRequest)
			}
			for i := range a {
				b, e := convert(a[i], t.Elem())
				if e != nil {
					return nil, e
				}
				a[i] = b
			}
			return json.Marshal(a)
		}
		return raw, nil
	}
	b, e := convert(raw, reflect.TypeOf(v))
	if e != nil {
		return e
	}
	if json.Unmarshal(b, v) != nil {
		return failure(domain.ErrInvalidRequest)
	}
	return nil
}
func command(r *http.Request, a store.AdminSession, b any) domain.CommandContext {
	raw, _ := json.Marshal(b)
	return domain.CommandContext{PrincipalID: a.PrincipalID, Permissions: domain.PermissionSnapshot{PrincipalID: a.PrincipalID, SessionID: a.ID, IsAdmin: true, ServiceGeneration: a.ServiceGeneration, ExpiresAt: a.ExpiresAt}, IdempotencyKey: r.Header.Get("Idempotency-Key"), RequestSHA256: digest(r.Method + "\n" + r.URL.EscapedPath() + "\n" + string(raw))}
}
