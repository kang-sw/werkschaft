package wsconfig

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"os"
	"strings"
	"testing"
)

func TestLockProfilesGlobalOnlyAndOldDecoderRoundTrip(t *testing.T) {
	key := wslockremote.ProfilesConfigKey
	r, opts := newTestResolver(t, nil, newFakeSessionStore())
	for _, scope := range []Scope{ScopeRepo, ScopeProject, ScopeSession, Scope("worktree")} {
		if err := r.Set(key, "{}", SetOptions{ExplicitScope: scope}); err == nil || !strings.Contains(err.Error(), "global-only") {
			t.Fatalf("%s: %v", scope, err)
		}
	}
	value := `{"build":{"host":"build-host","remote_root":"/srv/build","default_timeout_sec":30}}`
	if err := r.Set(key, value, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get("", key)
	if err != nil || got.Value != value || got.Scope != ScopeGlobal {
		t.Fatalf("%+v %v", got, err)
	}
	path, err := r.StructuredScopePath(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Frozen pre-change decoder: the scalar map must retain the opaque JSON string.
	var old struct {
		SchemaVersion       int                        `json:"schema_version"`
		Agents              json.RawMessage            `json:"agents"`
		Overrides           map[string]string          `json:"overrides,omitempty"`
		StructuredOverrides map[string]json.RawMessage `json:"structured_overrides,omitempty"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if old.Overrides[key] != value {
		t.Fatal("old decoder lost value")
	}
	old.Overrides["workflow.lang"] = "en"
	raw, err = json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	reopened := NewResolver(opts, nil, nil, nil)
	got, err = reopened.Get("", key)
	if err != nil || got.Value != value {
		t.Fatalf("round trip: %+v %v", got, err)
	}
}
