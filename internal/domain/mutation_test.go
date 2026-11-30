package domain_test

import (
	"github.com/brianuuuu/xinghe/internal/domain"
	"reflect"
	"testing"
)

func TestMutationPayloads(t *testing.T) {
	// Check every arm, including absent, mismatched, unknown and multiple payloads.
	for _, sample := range []interface{}{domain.BusinessMutation{}, domain.RuntimeMutation{}} {
		typ := reflect.TypeOf(sample)
		t.Run(typ.Name(), func(t *testing.T) {
			check := func(value reflect.Value, valid bool) {
				t.Helper()
				err := value.Interface().(interface{ Validate() error }).Validate()
				if (err == nil) != valid {
					t.Fatalf("%v: unexpected validation %v", value.Interface(), err)
				}
			}
			check(reflect.New(typ).Elem(), false)
			for i := 1; i < typ.NumField(); i++ {
				if typ.Field(i).Name == "ExpectedRunState" || typ.Field(i).Name == "ExpectedLockRunID" {
					continue
				}
				v := reflect.New(typ).Elem()
				name := typ.Field(i).Name
				// Kind values use the named payload's lower camel-case spelling.
				kind := string(name[0]+('a'-'A')) + name[1:]
				v.Field(0).SetString(kind)
				check(v, false)
				v.Field(i).Set(reflect.New(typ.Field(i).Type.Elem()))
				check(v, true)
				v.Field(0).SetString("unregistered")
				check(v, false)
				v.Field(0).SetString(kind)
				other := 1
				if other == i {
					other = 2
				}
				v.Field(other).Set(reflect.New(typ.Field(other).Type.Elem()))
				check(v, false)
			}
		})
	}
}

func TestCandidateHasNoAuthority(t *testing.T) {
	forbidden := map[reflect.Type]bool{
		reflect.TypeOf(domain.PrincipalID("")):      true,
		reflect.TypeOf(domain.SessionID("")):        true,
		reflect.TypeOf(domain.PermissionSnapshot{}): true,
		reflect.TypeOf(domain.CommandContext{}):     true,
	}
	seen := make(map[reflect.Type]bool)
	var visit func(reflect.Type)
	visit = func(typ reflect.Type) {
		if forbidden[typ] {
			t.Errorf("candidate carries authority type %v", typ)
		}
		if seen[typ] {
			return
		}
		seen[typ] = true
		switch typ.Kind() {
		case reflect.Ptr, reflect.Slice:
			visit(typ.Elem())
		case reflect.Map, reflect.Interface:
			t.Errorf("untyped candidate payload: %v", typ)
		case reflect.Struct:
			for i := 0; i < typ.NumField(); i++ {
				field := typ.Field(i)
				switch field.Name {
				case "IsAdmin", "Permissions", "AuthorizationKey", "AuthorizationChangeID", "ConfirmedChangeID":
					t.Errorf("candidate carries %s", field.Name)
				}
				visit(field.Type)
			}
		}
	}
	visit(reflect.TypeOf(domain.Candidate{}))
}
