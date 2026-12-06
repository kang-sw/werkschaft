package wsconfig

import (
	"path/filepath"
	"testing"
)

func TestComputerUseConfigGlobalOnlyAndValidation(t *testing.T) {
	for _, key := range []string{ComputerUsePathKey, ComputerUseMirrorKey} {
		if !GlobalOnly(key) || DefaultScope(key) != ScopeGlobal {
			t.Fatalf("unsafe scope for %s", key)
		}
	}
	for _, tc := range []struct {
		key, value string
		ok         bool
	}{
		{ComputerUsePathKey, "", true},
		{ComputerUsePathKey, filepath.Join(t.TempDir(), "gotto-hando"), true},
		{ComputerUsePathKey, "relative/gotto-hando", false},
		{ComputerUseMirrorKey, "", true},
		{ComputerUseMirrorKey, "https://mirror.example/release/v0.2.1/", true},
		{ComputerUseMirrorKey, "http://127.0.0.1/release/", false},
		{ComputerUseMirrorKey, "https://user:secret@mirror.example/", false},
		{ComputerUseMirrorKey, "https://mirror.example/?token=secret", false},
	} {
		err := checkSet(tc.key, map[string]string{tc.key: tc.value})
		if (err == nil) != tc.ok {
			t.Fatalf("%s %s: %v", tc.key, tc.value, err)
		}
	}
}
