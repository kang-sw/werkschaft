package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// --- test doubles ---

// fakeSessionStore implements SessionReader and SessionWriter for tests.
// It stores overrides per session key in memory.
type fakeSessionStore struct {
	mu       sync.Mutex
	sessions map[string]map[string]string
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{sessions: map[string]map[string]string{}}
}

func (f *fakeSessionStore) GetOverride(sessionKey, itemKey string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.sessions[sessionKey]
	if !ok {
		return "", false
	}
	v, ok := m[itemKey]
	return v, ok
}

func (f *fakeSessionStore) SetOverride(sessionKey, itemKey, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.sessions[sessionKey]; !ok {
		f.sessions[sessionKey] = map[string]string{}
	}
	f.sessions[sessionKey][itemKey] = value
	return nil
}

func (f *fakeSessionStore) DeleteOverride(sessionKey, itemKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.sessions[sessionKey]
	if !ok {
		return nil
	}
	delete(m, itemKey)
	return nil
}

// ListOverrideKeys implements the optional key-enumeration interface consumed by
// ScopedShow to discover session-only keys (not visible from file scopes).
func (f *fakeSessionStore) ListOverrideKeys(sessionKey string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.sessions[sessionKey]
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// --- helpers ---

// newTestResolver creates a Resolver with an isolated temp-dir project scope,
// an isolated temp-dir global scope, and an optional fake session store.
func newTestResolver(t *testing.T, builtinDefaults map[string]string, sess *fakeSessionStore) (Resolver, Options) {
	projectRoot := t.TempDir()
	t.Helper()
	opts := Options{ProjectRoot: projectRoot,
		CacheHome:  t.TempDir(),
		ConfigHome: t.TempDir(),
	}
	var sr SessionReader
	var sw SessionWriter
	if sess != nil {
		sr = sess
		sw = sess
	}
	return NewResolver(opts, builtinDefaults, sr, sw), opts
}

// --- tests ---

// TestScopePrecedenceSessionOverProject verifies that a session-scope value
// wins over a project-scope value for the same item key.
func TestScopePrecedenceSessionOverProject(t *testing.T) {
	sess := newFakeSessionStore()
	r, opts := newTestResolver(t, nil, sess)
	const key = "test.item"
	const sessionKey = "test-session-key"

	// Set project value.
	if err := r.Set(key, "project-value", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatalf("set project: %v", err)
	}
	// Set session value.
	if err := r.Set(key, "session-value", SetOptions{ExplicitScope: ScopeSession, SessionKey: sessionKey}); err != nil {
		t.Fatalf("set session: %v", err)
	}

	rv, err := r.Get(sessionKey, key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if rv.Value != "session-value" || rv.Scope != ScopeSession {
		t.Fatalf("expected session-value/session, got %q/%q", rv.Value, rv.Scope)
	}
	_ = opts
}

// TestScopePrecedenceProjectOverGlobal verifies that a project-scope value wins
// over a global-scope value.
func TestScopePrecedenceProjectOverGlobal(t *testing.T) {
	r, _ := newTestResolver(t, nil, nil)
	const key = "test.item"

	if err := r.Set(key, "global-value", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatalf("set global: %v", err)
	}
	if err := r.Set(key, "project-value", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatalf("set project: %v", err)
	}

	rv, err := r.Get("", key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if rv.Value != "project-value" || rv.Scope != ScopeProject {
		t.Fatalf("expected project-value/project, got %q/%q", rv.Value, rv.Scope)
	}
}

// TestScopePrecedenceGlobalOverBuiltin verifies that a global-scope value wins
// over the builtin default.
func TestScopePrecedenceGlobalOverBuiltin(t *testing.T) {
	builtins := map[string]string{"test.item": "builtin-value"}
	r, _ := newTestResolver(t, builtins, nil)
	const key = "test.item"

	if err := r.Set(key, "global-value", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatalf("set global: %v", err)
	}

	rv, err := r.Get("", key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if rv.Value != "global-value" || rv.Scope != ScopeGlobal {
		t.Fatalf("expected global-value/global, got %q/%q", rv.Value, rv.Scope)
	}
}

// TestScopePrecedenceBuiltinFloor verifies that the builtin floor is returned
// when no other scope holds the key.
func TestScopePrecedenceBuiltinFloor(t *testing.T) {
	builtins := map[string]string{"test.item": "builtin-value"}
	r, _ := newTestResolver(t, builtins, nil)

	rv, err := r.Get("", "test.item")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if rv.Value != "builtin-value" || rv.Scope != ScopeBuiltin {
		t.Fatalf("expected builtin-value/builtin, got %q/%q", rv.Value, rv.Scope)
	}
}

// TestScopeReportingGetReportsResolvedScope verifies that Get reports the
// correct source scope in ResolvedValue.Scope.
func TestScopeReportingGetReportsResolvedScope(t *testing.T) {
	sess := newFakeSessionStore()
	builtins := map[string]string{"item": "b"}
	r, _ := newTestResolver(t, builtins, sess)

	// Only builtin available.
	rv, _ := r.Get("sk", "item")
	if rv.Scope != ScopeBuiltin {
		t.Errorf("expected builtin scope, got %s", rv.Scope)
	}

	// Add global.
	if err := r.Set("item", "g", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	rv, _ = r.Get("sk", "item")
	if rv.Scope != ScopeGlobal || rv.Value != "g" {
		t.Errorf("expected global scope, got %s/%s", rv.Scope, rv.Value)
	}

	// Add project.
	if err := r.Set("item", "p", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	rv, _ = r.Get("sk", "item")
	if rv.Scope != ScopeProject || rv.Value != "p" {
		t.Errorf("expected project scope, got %s/%s", rv.Scope, rv.Value)
	}

	// Add session.
	if err := r.Set("item", "s", SetOptions{ExplicitScope: ScopeSession, SessionKey: "sk"}); err != nil {
		t.Fatal(err)
	}
	rv, _ = r.Get("sk", "item")
	if rv.Scope != ScopeSession || rv.Value != "s" {
		t.Errorf("expected session scope, got %s/%s", rv.Scope, rv.Value)
	}
}

// TestExplicitScopeOverridesDeclaredDefault verifies that passing an explicit
// scope on Set overrides the item's declared default scope.
func TestExplicitScopeOverridesDeclaredDefault(t *testing.T) {
	// Register the item's declared default as project.
	RegisterDefaultScope("default-project-item", ScopeProject)
	t.Cleanup(func() { delete(scopeRegistry, "default-project-item") })

	r, opts := newTestResolver(t, nil, nil)
	const key = "default-project-item"

	// Use explicit global scope — should land in global, not project.
	if err := r.Set(key, "global-forced", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatalf("set: %v", err)
	}

	// Verify project file does NOT contain the key.
	projectCfg, err := Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := projectCfg.Overrides[key]; ok {
		t.Error("value landed in project scope but explicit global was requested")
	}

	// Verify global file DOES contain the key.
	globalCfg, err := loadGlobalConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	if globalCfg.Overrides == nil || globalCfg.Overrides[key] != "global-forced" {
		t.Errorf("global file does not contain value: %v", globalCfg.Overrides)
	}
}

// TestDefaultScopeFallbackToProject verifies that an item with no declared
// default scope writes to project.
func TestDefaultScopeFallbackToProject(t *testing.T) {
	const key = "unregistered-item-xyz"
	// Ensure it is not in the registry before and after the test.
	delete(scopeRegistry, key)
	t.Cleanup(func() { delete(scopeRegistry, key) })

	r, opts := newTestResolver(t, nil, nil)

	if err := r.Set(key, "val", SetOptions{}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if DefaultScope(key) != ScopeProject {
		t.Errorf("DefaultScope for unregistered key = %s, want project", DefaultScope(key))
	}

	projectCfg, err := Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if projectCfg.Overrides == nil || projectCfg.Overrides[key] != "val" {
		t.Errorf("project overrides = %v", projectCfg.Overrides)
	}
}

func TestWorkflowPreferenceDefaultScopesAreGlobalOnly(t *testing.T) {
	for _, key := range []string{ItemWorkflowSkepticalPosture, ItemBootstrapAlarm} {
		if got := DefaultScope(key); got != ScopeGlobal {
			t.Fatalf("DefaultScope(%q) = %s, want global", key, got)
		}
		if !GlobalOnly(key) {
			t.Fatalf("GlobalOnly(%q) = false, want true", key)
		}
	}
}

// TestWorkflowPreferSubagentDefaultsGlobalButResolvesEveryScope pins the
// scope registration of workflow.prefer_subagent: a write naming no scope
// still lands in global, but the key is no longer global-only, so the repo
// layer can supply it.
func TestWorkflowPreferSubagentDefaultsGlobalButResolvesEveryScope(t *testing.T) {
	if got := DefaultScope(ItemWorkflowPreferSubagent); got != ScopeGlobal {
		t.Fatalf("DefaultScope(%q) = %s, want global", ItemWorkflowPreferSubagent, got)
	}
	if GlobalOnly(ItemWorkflowPreferSubagent) {
		t.Fatalf("GlobalOnly(%q) = true, want the full scope cascade", ItemWorkflowPreferSubagent)
	}
	if !RepoScoped(ItemWorkflowPreferSubagent, true) {
		t.Fatalf("RepoScoped(%q) = false, want true", ItemWorkflowPreferSubagent)
	}
}

// TestWorkflowPreferSubagentFullScopeCascade proves the resolver walks
// session > project > repo > global > builtin for workflow.prefer_subagent:
// each explicit-scope write wins over the layers below it, a session value
// stays private to its session, and each unset peels exactly one layer.
func TestWorkflowPreferSubagentFullScopeCascade(t *testing.T) {
	sess := newFakeSessionStore()
	opts := Options{
		ProjectRoot: t.TempDir(),
		RepoRoot:    t.TempDir(),
		CacheHome:   t.TempDir(),
		ConfigHome:  t.TempDir(),
	}
	r := NewResolver(opts, map[string]string{ItemWorkflowPreferSubagent: "on"}, sess, sess)
	const sessionKey, otherSession = "sk", "other"
	key := ItemWorkflowPreferSubagent
	expect := func(label, session, wantValue string, wantScope Scope) {
		t.Helper()
		rv, err := r.Get(session, key)
		if err != nil {
			t.Fatalf("%s: get: %v", label, err)
		}
		if rv.Value != wantValue || rv.Scope != wantScope {
			t.Fatalf("%s: get = %q/%s, want %q/%s", label, rv.Value, rv.Scope, wantValue, wantScope)
		}
	}

	expect("builtin", sessionKey, "on", ScopeBuiltin)
	if err := r.Set(key, "off", SetOptions{}); err != nil {
		t.Fatalf("default-scope write: %v", err)
	}
	expect("scope-less write lands in global", sessionKey, "off", ScopeGlobal)
	if err := r.Set(key, "on", SetOptions{ExplicitScope: ScopeRepo}); err != nil {
		t.Fatalf("repo write: %v", err)
	}
	expect("repo over global", sessionKey, "on", ScopeRepo)
	if err := r.Set(key, "off", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatalf("project write: %v", err)
	}
	expect("project over repo", sessionKey, "off", ScopeProject)
	if err := r.Set(key, "on", SetOptions{ExplicitScope: ScopeSession, SessionKey: sessionKey}); err != nil {
		t.Fatalf("session write: %v", err)
	}
	expect("session over project", sessionKey, "on", ScopeSession)
	expect("session value stays private", otherSession, "off", ScopeProject)
	expect("keyless read skips the session layer", "", "off", ScopeProject)

	for _, step := range []struct {
		unset     SetOptions
		wantValue string
		wantScope Scope
	}{
		{SetOptions{ExplicitScope: ScopeSession, SessionKey: sessionKey}, "off", ScopeProject},
		{SetOptions{ExplicitScope: ScopeProject}, "on", ScopeRepo},
		{SetOptions{ExplicitScope: ScopeRepo}, "off", ScopeGlobal},
		{SetOptions{}, "on", ScopeBuiltin},
	} {
		if err := r.Unset(key, step.unset); err != nil {
			t.Fatalf("unset %+v: %v", step.unset, err)
		}
		expect("after unset "+string(step.unset.ExplicitScope), sessionKey, step.wantValue, step.wantScope)
	}
}

func TestGlobalOnlyWorkflowPreferenceSkipsSessionAndProject(t *testing.T) {
	sess := newFakeSessionStore()
	builtins := map[string]string{ItemWorkflowSkepticalPosture: "off"}
	r, opts := newTestResolver(t, builtins, sess)
	const sessionKey = "sk"

	if err := r.Set(ItemWorkflowSkepticalPosture, "project-on", SetOptions{ExplicitScope: ScopeProject}); err == nil {
		t.Fatal("explicit project write for global-only item succeeded; want error")
	}
	if err := r.Set(ItemWorkflowSkepticalPosture, "session-on", SetOptions{ExplicitScope: ScopeSession, SessionKey: sessionKey}); err == nil {
		t.Fatal("explicit session write for global-only item succeeded; want error")
	}

	// Simulate orphaned/manual values in lower scopes. Global-only resolution must
	// ignore them and fall through to builtin until a global value exists.
	if err := setOverrideInFile(mustProjectPath(t, opts), ItemWorkflowSkepticalPosture, "project-on"); err != nil {
		t.Fatalf("seed project value: %v", err)
	}
	if err := sess.SetOverride(sessionKey, ItemWorkflowSkepticalPosture, "session-on"); err != nil {
		t.Fatalf("seed session value: %v", err)
	}
	rv, err := r.Get(sessionKey, ItemWorkflowSkepticalPosture)
	if err != nil {
		t.Fatalf("get builtin: %v", err)
	}
	if rv.Value != "off" || rv.Scope != ScopeBuiltin {
		t.Fatalf("global-only get with only session/project values = %q/%s, want off/builtin", rv.Value, rv.Scope)
	}

	if err := r.Set(ItemWorkflowSkepticalPosture, "on", SetOptions{}); err != nil {
		t.Fatalf("default global write: %v", err)
	}
	rv, err = r.Get(sessionKey, ItemWorkflowSkepticalPosture)
	if err != nil {
		t.Fatalf("get global: %v", err)
	}
	if rv.Value != "on" || rv.Scope != ScopeGlobal {
		t.Fatalf("global-only get after global write = %q/%s, want on/global", rv.Value, rv.Scope)
	}
}

// TestUnsetSessionScopeRestoresNextBroaderScope verifies that Unset now
// supports ScopeSession: it removes the session-scoped override and
// resolution falls back to whatever the next-broader scope (or builtin)
// holds, without ever writing an empty-string value in place of the removed
// override.
func TestUnsetSessionScopeRestoresNextBroaderScope(t *testing.T) {
	sess := newFakeSessionStore()
	r, _ := newTestResolver(t, map[string]string{"item": "builtin-val"}, sess)
	const sessionKey = "sk"
	const key = "item"

	// Seed a project-scope value beneath the session override so fallback has
	// somewhere concrete to land other than builtin.
	if err := r.Set(key, "project-val", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatalf("seed project value: %v", err)
	}
	if err := r.Set(key, "session-val", SetOptions{ExplicitScope: ScopeSession, SessionKey: sessionKey}); err != nil {
		t.Fatalf("seed session value: %v", err)
	}

	rv, err := r.Get(sessionKey, key)
	if err != nil {
		t.Fatalf("get before unset: %v", err)
	}
	if rv.Value != "session-val" || rv.Scope != ScopeSession {
		t.Fatalf("get before unset = %q/%s, want session-val/session", rv.Value, rv.Scope)
	}

	if err := r.Unset(key, SetOptions{ExplicitScope: ScopeSession, SessionKey: sessionKey}); err != nil {
		t.Fatalf("unset session scope: %v", err)
	}

	rv, err = r.Get(sessionKey, key)
	if err != nil {
		t.Fatalf("get after unset: %v", err)
	}
	if rv.Value != "project-val" || rv.Scope != ScopeProject {
		t.Fatalf("get after session unset = %q/%s, want fallback to project-val/project (not empty)", rv.Value, rv.Scope)
	}

	// Unsetting again (already absent) is a no-op, not an error.
	if err := r.Unset(key, SetOptions{ExplicitScope: ScopeSession, SessionKey: sessionKey}); err != nil {
		t.Fatalf("re-unset session scope (no-op expected): %v", err)
	}
}

// TestUnsetSessionScopeRequiresSessionKey verifies the explicit error path
// when a session-scope unset is requested without a session key.
func TestUnsetSessionScopeRequiresSessionKey(t *testing.T) {
	sess := newFakeSessionStore()
	r, _ := newTestResolver(t, nil, sess)

	if err := r.Unset("item", SetOptions{ExplicitScope: ScopeSession}); err == nil {
		t.Fatal("unset with session scope and no session key succeeded; want error")
	}
}

// TestGlobalOnlyItemUnsetResetsToBuiltin verifies that Unset on a global-only
// item (like workflow.skeptical_posture) removes the global override and
// resolution falls back to the builtin default — the "reset" semantic the
// ticket asks for, distinct from writing the builtin's current value via Set.
func TestGlobalOnlyItemUnsetResetsToBuiltin(t *testing.T) {
	builtins := map[string]string{ItemWorkflowSkepticalPosture: "off"}
	r, _ := newTestResolver(t, builtins, nil)

	if err := r.Set(ItemWorkflowSkepticalPosture, "on", SetOptions{}); err != nil {
		t.Fatalf("set global override: %v", err)
	}
	rv, err := r.Get("", ItemWorkflowSkepticalPosture)
	if err != nil {
		t.Fatalf("get after set: %v", err)
	}
	if rv.Value != "on" || rv.Scope != ScopeGlobal {
		t.Fatalf("get after set = %q/%s, want on/global", rv.Value, rv.Scope)
	}

	if err := r.Unset(ItemWorkflowSkepticalPosture, SetOptions{}); err != nil {
		t.Fatalf("unset global-only item: %v", err)
	}

	rv, err = r.Get("", ItemWorkflowSkepticalPosture)
	if err != nil {
		t.Fatalf("get after unset: %v", err)
	}
	if rv.Value != "off" || rv.Scope != ScopeBuiltin {
		t.Fatalf("get after unset = %q/%s, want off/builtin (reset, not shadowed)", rv.Value, rv.Scope)
	}
}

func mustProjectPath(t *testing.T, opts Options) string {
	t.Helper()
	path, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// TestGlobalPathUsesConfigHomeEnvVar verifies that $WS_CONFIG_HOME controls
// the global config file location.
func TestGlobalPathUsesConfigHomeEnvVar(t *testing.T) {
	projectRoot := t.TempDir()
	dir := t.TempDir()
	t.Setenv("WS_CONFIG_HOME", dir)

	// opts has no ConfigHome, so env var should be used.
	opts := Options{ProjectRoot: projectRoot, CacheHome: t.TempDir()}
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatalf("GlobalPath: %v", err)
	}
	wantPath := filepath.Join(dir, "config.json")
	if path != wantPath {
		t.Errorf("GlobalPath = %q, want %q", path, wantPath)
	}
}

// TestGlobalPathUsesConfigHomeOption verifies that Options.ConfigHome controls
// the global config file location and takes precedence over the env var.
func TestGlobalPathUsesConfigHomeOption(t *testing.T) {
	projectRoot := t.TempDir()
	dir := t.TempDir()
	t.Setenv("WS_CONFIG_HOME", "/should-be-ignored")

	opts := Options{ProjectRoot: projectRoot, CacheHome: t.TempDir(), ConfigHome: dir}
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatalf("GlobalPath: %v", err)
	}
	wantPath := filepath.Join(dir, "config.json")
	if path != wantPath {
		t.Errorf("GlobalPath = %q, want %q", path, wantPath)
	}
}

// TestGlobalFileCreatedAtConfigHomePath verifies that setting a global-scoped
// value creates the config file under opts.ConfigHome.
func TestGlobalFileCreatedAtConfigHomePath(t *testing.T) {
	r, opts := newTestResolver(t, nil, nil)
	const key = "test.global"

	if err := r.Set(key, "gval", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatalf("set: %v", err)
	}

	globalPath, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(globalPath); os.IsNotExist(err) {
		t.Errorf("global config file was not created at %s", globalPath)
	}

	globalCfg, err := loadGlobalConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	if globalCfg.Overrides == nil || globalCfg.Overrides[key] != "gval" {
		t.Errorf("global overrides = %v", globalCfg.Overrides)
	}
}

// TestConcurrentWritersNoLostWrites verifies that concurrent goroutines
// incrementing a string-encoded counter all land in the file (serialized via
// file lock). Each goroutine sets a unique key; the test checks all N keys are
// present after all goroutines complete.
func TestConcurrentWritersNoLostWrites(t *testing.T) {
	const n = 20
	r, opts := newTestResolver(t, nil, nil)

	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()
			key := fmt.Sprintf("concurrent.key.%d", i)
			if err := r.Set(key, fmt.Sprintf("v%d", i), SetOptions{ExplicitScope: ScopeProject}); err != nil {
				t.Errorf("goroutine %d set: %v", i, err)
			}
		}()
	}
	wg.Wait()

	projectCfg, err := Load(opts)
	if err != nil {
		t.Fatalf("load after concurrent writes: %v", err)
	}
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("concurrent.key.%d", i)
		want := fmt.Sprintf("v%d", i)
		if got, ok := projectCfg.Overrides[key]; !ok || got != want {
			t.Errorf("key %s: got %q ok=%v, want %q", key, got, ok, want)
		}
	}
}

// TestConcurrentSharedKeyNoLostWrites verifies the no-lost-writes property for
// the contended-key case: N goroutines each perform a read-modify-write
// incrementing the SAME key, and the final value must equal N. This exercises
// the file-lock serialization under shared-key contention, complementing
// TestConcurrentWritersNoLostWrites which uses distinct keys per goroutine.
func TestConcurrentSharedKeyNoLostWrites(t *testing.T) {
	const n = 20
	const sharedKey = "concurrent.shared"
	r, opts := newTestResolver(t, nil, nil)

	// Seed the key at zero so subsequent readers always find it.
	if err := r.Set(sharedKey, "0", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatalf("seed shared key: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			// Each goroutine atomically reads the current integer value,
			// increments it, and writes it back. The file lock in setOverrideInFile
			// serializes the full read-modify-write so no two goroutines can
			// interleave their read and write, preventing lost updates.
			if err := incrementSharedCounter(r, opts, sharedKey); err != nil {
				t.Errorf("increment: %v", err)
			}
		}()
	}
	wg.Wait()

	projectCfg, err := Load(opts)
	if err != nil {
		t.Fatalf("load after concurrent increments: %v", err)
	}
	got, ok := projectCfg.Overrides[sharedKey]
	if !ok {
		t.Fatalf("shared key missing after concurrent writes")
	}
	gotN, err := strconv.Atoi(got)
	if err != nil {
		t.Fatalf("shared key value %q is not an integer: %v", got, err)
	}
	if gotN != n {
		t.Errorf("shared key final value = %d, want %d (lost writes detected)", gotN, n)
	}
}

// incrementSharedCounter performs a locked read-modify-write increment of the
// integer value stored under key in the project scope. It is intentionally
// implemented via the flock-serialized Set path so that the test proves the
// lock prevents lost updates under concurrent callers.
func incrementSharedCounter(r Resolver, opts Options, key string) error {
	// Read current value under lock (acquire lock implicitly via setOverrideInFile).
	// We perform the read-then-write as a single flock-serialized operation by
	// calling the exported Set with an inline read inside the lock. Since Set
	// calls setOverrideInFile which holds the flock for the entire RMW, we can
	// replicate the pattern directly: read the file, parse, increment, write.
	path, err := Path(opts)
	if err != nil {
		return err
	}
	return setOverrideInFileRMW(path, key, func(current string) string {
		n, _ := strconv.Atoi(current)
		return strconv.Itoa(n + 1)
	})
}

// TestConcurrentGlobalWritersNoLostWrites verifies that concurrent writes to
// the global file are also serialized correctly.
func TestConcurrentGlobalWritersNoLostWrites(t *testing.T) {
	const n = 20
	r, opts := newTestResolver(t, nil, nil)

	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()
			key := fmt.Sprintf("global.key.%d", i)
			if err := r.Set(key, fmt.Sprintf("gv%d", i), SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
				t.Errorf("goroutine %d set global: %v", i, err)
			}
		}()
	}
	wg.Wait()

	globalCfg, err := loadGlobalConfig(opts)
	if err != nil {
		t.Fatalf("load global after concurrent writes: %v", err)
	}
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("global.key.%d", i)
		want := fmt.Sprintf("gv%d", i)
		if got, ok := globalCfg.Overrides[key]; !ok || got != want {
			t.Errorf("key %s: got %q ok=%v, want %q", key, got, ok, want)
		}
	}
}

// TestZeroMigrationProjectWinsOverGlobal verifies that a pre-existing project
// config value still wins after a global value is added (no data migration).
func TestZeroMigrationProjectWinsOverGlobal(t *testing.T) {
	r, _ := newTestResolver(t, nil, nil)
	const key = "existing.item"

	// Simulate a pre-existing project value.
	if err := r.Set(key, "pre-existing-project", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatalf("set project: %v", err)
	}
	// Now add a global value (as if a new global layer was introduced).
	if err := r.Set(key, "new-global", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatalf("set global: %v", err)
	}

	rv, err := r.Get("", key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if rv.Value != "pre-existing-project" || rv.Scope != ScopeProject {
		t.Fatalf("expected pre-existing-project/project, got %q/%q", rv.Value, rv.Scope)
	}
}

func TestScopedShowOmitsRetiredSageCompletenessSetting(t *testing.T) {
	r, opts := newTestResolver(t, nil, nil)
	view, err := ScopedShow(&r, opts, "")
	if err != nil {
		t.Fatalf("ScopedShow: %v", err)
	}
	keys := map[string]bool{}
	for _, item := range view.ResolvedOverrides {
		keys[item.Key] = true
	}
	if keys["sage_review_completeness"] {
		t.Fatal("config list advertises the retired completeness setting")
	}
	for _, dead := range []string{"sage_review_design_tier", "sage_review_completeness_tier"} {
		if keys[dead] {
			t.Errorf("config list still advertises deleted key %q", dead)
		}
	}
	for _, key := range []string{ItemSageReview, ItemSageReviewDesign, ItemReviewPhase} {
		if !keys[key] {
			t.Errorf("config list missing active Sage setting %q", key)
		}
	}
}

func TestReviewRuleKeyScopeAndAllowlist(t *testing.T) {
	key := ReviewRulePrefix + "default_posture"
	if got := DefaultScope(key); got != ScopeProject {
		t.Fatalf("DefaultScope(%q) = %s, want %s", key, got, ScopeProject)
	}
	for _, scope := range []Scope{ScopeSession, ScopeProject, ScopeRepo, ScopeGlobal} {
		if !ScopeAllowed(key, scope) {
			t.Errorf("ScopeAllowed(%q, %s) = false, want true", key, scope)
		}
	}
	if !RepoScoped(key, true) {
		t.Errorf("RepoScoped(%q, true) = false, want true", key)
	}
}
