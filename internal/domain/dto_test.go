package domain_test

import (
	"reflect"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// Taskless assistant runs must carry authorization fencing without a task lease.
func TestFenceTasklessAssistantContract(t *testing.T) {
	fenceType := reflect.TypeOf(domain.RunSpec{}.Fence)
	for name, want := range map[string]reflect.Type{
		"PolicyVersion":         reflect.TypeOf(int64(0)),
		"AuthorizationChangeID": reflect.TypeOf(domain.ChangeID("")),
		"ServiceGeneration":     reflect.TypeOf(int64(0)),
	} {
		t.Run(name, func(t *testing.T) {
			field, ok := fenceType.FieldByName(name)
			if !ok {
				t.Fatalf("Fence is missing taskless assistant fencing field %s", name)
			}
			if field.Type != want || !field.IsExported() {
				t.Errorf("Fence.%s must be exported with type %v, got %v", name, want, field)
			}
		})
	}
}
