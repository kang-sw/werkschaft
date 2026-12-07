package wsremote

import (
	"reflect"
	"testing"
	"time"
)

func TestDirectorySemanticChanges(t *testing.T) {
	base := SessionDirectoryEntry{SessionReplyID: "session", UpdatedAt: time.Unix(100, 0)}
	for i := 1; i <= 100; i++ {
		next := base
		next.UpdatedAt = base.UpdatedAt.Add(time.Duration(i) * time.Second)
		up, rm := DiffSessionDirectories([]SessionDirectoryEntry{base}, []SessionDirectoryEntry{next})
		if len(up)+len(rm) != 0 {
			t.Fatal("timestamp jitter produced delta")
		}
	}
	// Exercise every semantic field so additions cannot silently lose notifications.
	typ := reflect.TypeOf(base)
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.Name == "UpdatedAt" {
			continue
		}
		t.Run(field.Name, func(t *testing.T) {
			next := base
			v := reflect.ValueOf(&next).Elem().Field(i)
			switch v.Kind() {
			case reflect.String:
				v.SetString(v.String() + "changed")
			case reflect.Bool:
				v.SetBool(!v.Bool())
			case reflect.Int:
				v.SetInt(v.Int() + 1)
			default:
				t.Fatalf("add semantic fixture for %s", field.Name)
			}
			next.UpdatedAt = base.UpdatedAt.Add(time.Second)
			up, _ := DiffSessionDirectories([]SessionDirectoryEntry{base}, []SessionDirectoryEntry{next})
			if len(up) != 1 || !up[0].UpdatedAt.Equal(next.UpdatedAt) {
				t.Fatalf("missing semantic upsert: %v", up)
			}
		})
	}
	up, rm := DiffSessionDirectories(nil, []SessionDirectoryEntry{base})
	if len(up) != 1 || len(rm) != 0 {
		t.Fatal("missing addition")
	}
	up, rm = DiffSessionDirectories([]SessionDirectoryEntry{base}, nil)
	if len(up) != 0 || len(rm) != 1 {
		t.Fatal("missing removal")
	}
}
