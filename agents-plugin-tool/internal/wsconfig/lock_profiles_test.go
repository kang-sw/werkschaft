package wsconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestLockProfilesGlobalOnlyAndOldDecoderRoundTrip(t *testing.T) {
	key := wslockremote.ProfilesConfigKey
	r, opts := newTestResolver(t, nil, newFakeSessionStore())
	for _, scope := range []Scope{ScopeRepo, ScopeProject, ScopeSession, Scope("worktree")} {
		if err := r.Set(key, "{}", SetOptions{ExplicitScope: scope}); err == nil || !strings.Contains(err.Error(), "global-only") {
			t.Fatalf("%s: %v", scope, err)
		}
	}
	value := `{"build":{"host":"build-host","remote_root":"/srv/build","default_timeout_sec":30,"guard_processes":["*","[","inspect*"],"guard_process_globs":["inspect*","tgv-*.exe","app-?","[*]"]},"other":{"host":"other-host","remote_root":"/srv/other"}}`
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
	InvalidatePath(path)
	reopened := NewResolver(opts, nil, nil, nil)
	got, err = reopened.Get("", key)
	if err != nil || got.Value != value {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	profiles, err := wslockremote.ParseProfiles(got.Value)
	if err != nil || !slices.Equal(profiles["build"].GuardProcesses, []string{"*", "[", "inspect*"}) || !slices.Equal(profiles["build"].GuardProcessGlobs, []string{"inspect*", "tgv-*.exe", "app-?", "[*]"}) {
		t.Fatalf("reopened profile = %+v %v", profiles["build"], err)
	}
}

// Frozen pre-5690 strict profile writer shape: it knows only old profile
// fields, so a whole-map resubmit containing guard_process_globs is refused
// before any config write.
type frozenOldLockProfile struct {
	Host              string   `json:"host"`
	RemoteRoot        string   `json:"remote_root"`
	DefaultTimeoutSec int      `json:"default_timeout_sec,omitempty"`
	GuardProcesses    []string `json:"guard_processes,omitempty"`
}

func frozenOldValidateLockProfilesJSON(raw string) error {
	var entries map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return err
	}
	for name, data := range entries {
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		var p frozenOldLockProfile
		if err := dec.Decode(&p); err != nil {
			return fmt.Errorf("profile %q: %w", name, err)
		}
	}
	return nil
}

func TestLockProfilesGuardGlobsFrozenCompatibility(t *testing.T) {
	key := wslockremote.ProfilesConfigKey
	r, opts := newTestResolver(t, nil, newFakeSessionStore())
	value := `{"build":{"host":"build-host","remote_root":"/srv/build","guard_processes":["*","[","inspect*"],"guard_process_globs":["inspect*","tgv-*.exe","app-?","[*]"]},"other":{"host":"other-host","remote_root":"/srv/other"}}`
	if err := r.Set(key, value, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	path, err := r.StructuredScopePath(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Old lenient reader ignores guard_process_globs and preserves literals.
	var oldLenient map[string]struct {
		Host           string   `json:"host"`
		RemoteRoot     string   `json:"remote_root"`
		GuardProcesses []string `json:"guard_processes"`
	}
	if err := json.Unmarshal([]byte(value), &oldLenient); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(oldLenient["build"].GuardProcesses, []string{"*", "[", "inspect*"}) || oldLenient["build"].Host != "build-host" {
		t.Fatalf("old lenient read = %+v", oldLenient["build"])
	}

	// Old strict writer accepts legacy literal profiles unchanged.
	legacy := `{"build":{"host":"build-host","remote_root":"/srv/build","guard_processes":["*","[","inspect*"]}}`
	if err := frozenOldValidateLockProfilesJSON(legacy); err != nil {
		t.Fatalf("frozen old strict writer rejected legacy profile: %v", err)
	}
	if err := wslockremote.ValidateProfilesJSON(legacy); err != nil {
		t.Fatalf("new strict writer rejected legacy profile: %v", err)
	}
	legacyProfiles, err := wslockremote.ParseProfiles(legacy)
	if err != nil || !slices.Equal(legacyProfiles["build"].GuardProcesses, []string{"*", "[", "inspect*"}) {
		t.Fatalf("legacy parse = %+v %v", legacyProfiles, err)
	}

	// Whole-map re-save editing another profile while build keeps new-only globs.
	var edited map[string]map[string]any
	if err := json.Unmarshal([]byte(value), &edited); err != nil {
		t.Fatal(err)
	}
	edited["other"]["remote_root"] = "/srv/other-edited"
	candidate, err := json.Marshal(edited)
	if err != nil {
		t.Fatal(err)
	}
	oldResave := func(raw string) error {
		if err := frozenOldValidateLockProfilesJSON(raw); err != nil {
			return err
		}
		return r.Set(key, raw, SetOptions{ExplicitScope: ScopeGlobal})
	}
	if err := oldResave(string(candidate)); err == nil {
		t.Fatal("frozen old strict writer accepted a whole-map resave containing guard_process_globs")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("frozen old strict writer refusal changed retained config bytes")
	}

	// New strict writer still refuses a whole-map resave when another profile
	// holds an invalid glob, even though the edit targets the other profile.
	edited["build"]["guard_process_globs"] = []string{"*"}
	invalid, err := json.Marshal(edited)
	if err != nil {
		t.Fatal(err)
	}
	newResave := func(raw string) error {
		if err := wslockremote.ValidateProfilesJSON(raw); err != nil {
			return err
		}
		return r.Set(key, raw, SetOptions{ExplicitScope: ScopeGlobal})
	}
	if err := newResave(string(invalid)); err == nil {
		t.Fatal("new strict writer accepted a whole-map resave with an invalid glob")
	}
	after, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("new strict writer refusal changed retained config bytes")
	}

	// Unrelated old settings write preserves the opaque profile value and reopen
	// restores identical literals and globs without migration.
	var oldConfig struct {
		SchemaVersion       int                        `json:"schema_version"`
		Agents              json.RawMessage            `json:"agents"`
		Overrides           map[string]string          `json:"overrides,omitempty"`
		StructuredOverrides map[string]json.RawMessage `json:"structured_overrides,omitempty"`
	}
	if err := json.Unmarshal(before, &oldConfig); err != nil {
		t.Fatal(err)
	}
	oldConfig.Overrides["workflow.lang"] = "en"
	rewritten, err := json.Marshal(oldConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rewritten, 0600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	reopened := NewResolver(opts, nil, nil, nil)
	got, err := reopened.Get("", key)
	if err != nil || got.Value != value {
		t.Fatalf("reopened = %+v %v", got, err)
	}
	profiles, err := wslockremote.ParseProfiles(got.Value)
	if err != nil || !slices.Equal(profiles["build"].GuardProcesses, []string{"*", "[", "inspect*"}) || !slices.Equal(profiles["build"].GuardProcessGlobs, []string{"inspect*", "tgv-*.exe", "app-?", "[*]"}) {
		t.Fatalf("reopened profile = %+v %v", profiles["build"], err)
	}
}
