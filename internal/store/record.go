package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// column is private: names come only from the fixed mappings below, never DTO input.
// The same mapping is used for reading and writing nullable/JSON/time fields.
type column struct {
	name           string
	dst            any
	json, optional bool
}

func col(n string, p any) column { return column{name: n, dst: p} }
func opt(n string, p any) column { return column{name: n, dst: p, optional: true} }
func js(n string, p any) column  { return column{name: n, dst: p, json: true} }
func (c column) Scan(src any) error {
	v := reflect.ValueOf(c.dst).Elem()
	if src == nil {
		v.SetZero()
		return nil
	}
	if c.json {
		// Do not reuse slice backing arrays belonging to previously returned rows.
		v.SetZero()
		switch s := src.(type) {
		case string:
			return json.Unmarshal([]byte(s), c.dst)
		case []byte:
			return json.Unmarshal(s, c.dst)
		}
		return fmt.Errorf("invalid JSON column %s", c.name)
	}
	if v.Kind() == reflect.Pointer {
		v.Set(reflect.New(v.Type().Elem()))
		v = v.Elem()
	}
	if v.Type() == reflect.TypeOf(time.Time{}) {
		t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(src))
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(t))
		return nil
	}
	if v.Kind() == reflect.Bool {
		n, ok := src.(int64)
		if !ok || (n != 0 && n != 1) {
			return fmt.Errorf("invalid boolean")
		}
		v.SetBool(n == 1)
		return nil
	}
	s := reflect.ValueOf(src)
	if s.Type().ConvertibleTo(v.Type()) {
		v.Set(s.Convert(v.Type()))
		return nil
	}
	return fmt.Errorf("invalid %s value", c.name)
}
func (c column) value() (any, error) {
	v := reflect.ValueOf(c.dst).Elem()
	if c.json {
		if v.Kind() == reflect.Slice && v.IsNil() {
			return "[]", nil
		}
		b, err := json.Marshal(v.Interface())
		return string(b), err
	}
	wasPointer := v.Kind() == reflect.Pointer
	if wasPointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	if c.optional && !wasPointer && v.IsZero() {
		return nil, nil
	}
	if t, ok := v.Interface().(time.Time); ok {
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	return v.Interface(), nil
}

type record struct {
	table, key string
	columns    []column
}

func (m record) names() string {
	n := make([]string, len(m.columns))
	for i, c := range m.columns {
		n[i] = c.name
	}
	return strings.Join(n, ",")
}
func (m record) destinations() []any {
	d := make([]any, len(m.columns))
	for i, c := range m.columns {
		d[i] = c
	}
	return d
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (r *readRepository) load(m record, id any) error {
	if !r.active {
		return fmt.Errorf("repository is outside its transaction")
	}
	return readError(r.q.QueryRowContext(r.ctx, "SELECT "+m.names()+" FROM "+m.table+" WHERE "+m.key+"=?", id).Scan(m.destinations()...))
}
func (r *repository) save(m record, update bool) error {
	if !r.active {
		return fmt.Errorf("repository is outside its transaction")
	}
	args := make([]any, len(m.columns))
	marks := make([]string, len(m.columns))
	var sets []string
	for i, c := range m.columns {
		v, err := c.value()
		if err != nil {
			return err
		}
		args[i] = v
		marks[i] = "?"
		if c.name != m.key {
			sets = append(sets, c.name+"=excluded."+c.name)
		}
	}
	q := "INSERT INTO " + m.table + "(" + m.names() + ") VALUES(" + strings.Join(marks, ",") + ")"
	if update {
		q += " ON CONFLICT(" + m.key + ") DO UPDATE SET " + strings.Join(sets, ",")
	}
	_, err := r.c.ExecContext(r.ctx, q, args...)
	if err != nil {
		return unavailable("write "+m.table, err)
	}
	return nil
}
func stringValue(v any) string { return fmt.Sprint(v) }
