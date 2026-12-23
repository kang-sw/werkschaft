package wsconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// workflowModeOptions anchors every file scope in its own temp home so a test
// can step one scope at a time without another scope shadowing it.
func workflowModeOptions(t *testing.T) Options {
	t.Helper()
	return Options{
		CacheHome:   t.TempDir(),
		ConfigHome:  t.TempDir(),
		ProjectRoot: t.TempDir(),
		RepoRoot:    t.TempDir(),
	}
}

func workflowModeBuiltin() map[string]string {
	return map[string]string{ItemWorkflowMode: "wsflow"}
}

// assertWorkflowModeRawMember checks the on-disk member directly: the mode is
// a strict JSON string in overrides (an older binary decodes overrides as
// map[string]string), siblings and unknown members survive, and no structured
// entry ever appears for the key.
func assertWorkflowModeRawMember(t *testing.T, path, want string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatalf("config file: %v\n%s", err, raw)
	}
	overrides := map[string]json.RawMessage{}
	if err := json.Unmarshal(members["overrides"], &overrides); err != nil {
		t.Fatalf("overrides: %v\n%s", err, raw)
	}
	modeRaw, ok := overrides[ItemWorkflowMode]
	if !ok {
		t.Fatalf("overrides missing %s\n%s", ItemWorkflowMode, raw)
	}
	var mode string
	if err := json.Unmarshal(modeRaw, &mode); err != nil {
		t.Fatalf("%s must be a plain JSON string, got %s: %v", ItemWorkflowMode, modeRaw, err)
	}
	if mode != want {
		t.Fatalf("%s = %q, want %q", ItemWorkflowMode, mode, want)
	}
	var structured map[string]json.RawMessage
	if rawStructured, ok := members["structured_overrides"]; ok {
		if err := json.Unmarshal(rawStructured, &structured); err != nil {
			t.Fatalf("structured_overrides: %v\n%s", err, raw)
		}
	}
	if _, ok := structured[ItemWorkflowMode]; ok {
		t.Fatalf("%s leaked into structured_overrides\n%s", ItemWorkflowMode, raw)
	}
	for bucket := range overrides {
		if strings.HasPrefix(bucket, ItemWorkflowMode+".") {
			t.Fatalf("harness-bucketed override %q written for %s\n%s", bucket, ItemWorkflowMode, raw)
		}
	}
}

// TestWorkflowModeThroughUpdateConfigFilePreservesUnknownMembers: the T0
// round-trip through updateConfigFile (which projects through
// preserveConfigMembers) and through an explicit preserveConfigMembers call.
// A sibling override, an unknown top-level member, an unknown structured
// member, and an unknown agents-tier leaf all survive both writes, and a
// fresh reader sees the mode after an unrelated write.
func TestWorkflowModeThroughUpdateConfigFilePreservesUnknownMembers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	seed := `{"schema_version":1,"agents":{"tiers":{"small":{"model":"m","future_leaf":true}}},"overrides":{"sibling":"keep"},"structured_overrides":{"future":{"x":1}},"unknown_top":{"nested":[1,2]}}` + "\n"
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	checkPreserved := func(stage string) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var members map[string]any
		if err := json.Unmarshal(raw, &members); err != nil {
			t.Fatalf("%s: %v\n%s", stage, err, raw)
		}
		overrides, _ := members["overrides"].(map[string]any)
		if overrides["sibling"] != "keep" {
			t.Fatalf("%s: sibling override lost: %s", stage, raw)
		}
		if got := members["unknown_top"]; !reflect.DeepEqual(got, map[string]any{"nested": []any{float64(1), float64(2)}}) {
			t.Fatalf("%s: unknown_top = %#v, want preserved\n%s", stage, got, raw)
		}
		structured, _ := members["structured_overrides"].(map[string]any)
		if got := structured["future"]; !reflect.DeepEqual(got, map[string]any{"x": float64(1)}) {
			t.Fatalf("%s: structured future = %#v, want preserved\n%s", stage, got, raw)
		}
		agents, _ := members["agents"].(map[string]any)
		tiers, _ := agents["tiers"].(map[string]any)
		small, _ := tiers["small"].(map[string]any)
		if small["future_leaf"] != true {
			t.Fatalf("%s: agents tier future_leaf lost: %s", stage, raw)
		}
	}

	if _, err := updateConfigFile(path, func(cfg *Config) error {
		cfg.Overrides[ItemWorkflowMode] = "vanilla"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertWorkflowModeRawMember(t, path, "vanilla")
	checkPreserved("updateConfigFile")

	// An unrelated write must not drop or rewrite the mode.
	if _, err := updateConfigFile(path, func(cfg *Config) error {
		cfg.Overrides["sibling"] = "keep"
		cfg.Overrides["unrelated"] = "1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfigFile(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Overrides[ItemWorkflowMode] != "vanilla" || got.Overrides["unrelated"] != "1" {
		t.Fatalf("fresh load after unrelated write = %v", got.Overrides)
	}
	checkPreserved("unrelated write")

	// The explicit projection the writer delegates to flips the value the
	// same way, with the same preservation. Backdate first (the parsed-cache
	// idiom) so the direct payload write below is a distinguishable external
	// edit for the RAM snapshot.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFile(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	cfg.SchemaVersion = schemaVersion
	cfg.Overrides[ItemWorkflowMode] = "wsflow"
	payload, err := preserveConfigMembers(raw, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(payload, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	assertWorkflowModeRawMember(t, path, "wsflow")
	checkPreserved("preserveConfigMembers")
	wstestutil.Wait(t, "workflow.mode after preserveConfigMembers", func() (bool, string) {
		got, err = loadConfigFile(path, "test")
		return err == nil && got.Overrides[ItemWorkflowMode] == "wsflow", fmt.Sprintf("%v %v", got.Overrides, err)
	})
}

// TestWorkflowModeThroughUpdateRepoConfigFilePreservesUnknownMembers: the
// committed repo file keeps every non-overrides member verbatim, holds the
// mode as a plain string among its overrides, and a fresh resolver reads the
// repo layer back.
func TestWorkflowModeThroughUpdateRepoConfigFilePreservesUnknownMembers(t *testing.T) {
	opts := workflowModeOptions(t)
	path, ok := RepoPath(opts)
	if !ok {
		t.Fatal("RepoPath not anchored")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"overrides":{"sibling":"keep"},"structured_overrides":{"future":{"x":1}},"unknown_top":{"nested":[1,2]}}` + "\n"
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := updateRepoConfigFile(path, func(overrides map[string]string, structured map[string]json.RawMessage) error {
		overrides[ItemWorkflowMode] = "vanilla"
		if _, leaked := structured[ItemWorkflowMode]; leaked {
			return fmt.Errorf("%s must never be structured", ItemWorkflowMode)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertWorkflowModeRawMember(t, path, "vanilla")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]any
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	if got := members["unknown_top"]; !reflect.DeepEqual(got, map[string]any{"nested": []any{float64(1), float64(2)}}) {
		t.Fatalf("unknown_top = %#v, want preserved\n%s", got, raw)
	}
	structured, _ := members["structured_overrides"].(map[string]any)
	if got := structured["future"]; !reflect.DeepEqual(got, map[string]any{"x": float64(1)}) {
		t.Fatalf("structured future = %#v, want preserved\n%s", got, raw)
	}

	resolver := NewResolver(opts, workflowModeBuiltin(), nil, nil)
	gotValue, err := resolver.Get("", ItemWorkflowMode)
	if err != nil {
		t.Fatal(err)
	}
	if gotValue.Value != "vanilla" || gotValue.Scope != ScopeRepo {
		t.Fatalf("repo get = %+v, want vanilla/repo", gotValue)
	}

	// Removing the repo override steps back down instead of storing "".
	if err := updateRepoConfigFile(path, func(overrides map[string]string, _ map[string]json.RawMessage) error {
		delete(overrides, ItemWorkflowMode)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	gotValue, err = resolver.Get("", ItemWorkflowMode)
	if err != nil {
		t.Fatal(err)
	}
	if gotValue.Value != "wsflow" || gotValue.Scope != ScopeBuiltin {
		t.Fatalf("get after repo removal = %+v, want wsflow/builtin", gotValue)
	}
}

// TestWorkflowModeResolverPrecedenceStepsDownOnUnset: session > project >
// repo > global > builtin, with a scope-less write landing in global (the
// declared default) and each unset revealing the next layer. The mode is not
// global-only and carries no harness buckets at any scope.
func TestWorkflowModeResolverPrecedenceStepsDownOnUnset(t *testing.T) {
	if GlobalOnly(ItemWorkflowMode) {
		t.Fatal("workflow.mode must resolve through every scope, not global-only")
	}
	if got := DefaultScope(ItemWorkflowMode); got != ScopeGlobal {
		t.Fatalf("DefaultScope(workflow.mode) = %q, want %q", got, ScopeGlobal)
	}
	session := newFakeSessionStore()
	resolver := NewResolver(workflowModeOptions(t), workflowModeBuiltin(), session, session)
	const key = "workflow-mode-session"
	get := func(stage string) ResolvedValue {
		t.Helper()
		got, err := resolver.Get(key, ItemWorkflowMode)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := func(stage string, got ResolvedValue, value string, scope Scope) {
		t.Helper()
		if got.Value != value || got.Scope != scope {
			t.Fatalf("%s = %+v, want %s/%s", stage, got, value, scope)
		}
	}
	set := func(stage, value string, opts SetOptions) {
		t.Helper()
		if err := resolver.Set(ItemWorkflowMode, value, opts); err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
	}
	unset := func(stage string, opts SetOptions) {
		t.Helper()
		if err := resolver.Unset(ItemWorkflowMode, opts); err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
	}

	want("builtin", get("builtin"), "wsflow", ScopeBuiltin)

	set("global default", "vanilla", SetOptions{})
	want("global", get("global"), "vanilla", ScopeGlobal)

	set("repo", "wsflow", SetOptions{ExplicitScope: ScopeRepo})
	want("repo", get("repo"), "wsflow", ScopeRepo)

	set("project", "vanilla", SetOptions{ExplicitScope: ScopeProject})
	want("project", get("project"), "vanilla", ScopeProject)

	set("session", "wsflow", SetOptions{ExplicitScope: ScopeSession, SessionKey: key})
	want("session", get("session"), "wsflow", ScopeSession)
	if keys := session.ListOverrideKeys(key); len(keys) != 1 || keys[0] != ItemWorkflowMode {
		t.Fatalf("session keys = %v, want exactly [%s] (no harness buckets)", keys, ItemWorkflowMode)
	}
	if other, err := resolver.Get("someone-else", ItemWorkflowMode); err != nil || other.Scope == ScopeSession {
		t.Fatalf("other session = %+v, %v; must not see the first session's value", other, err)
	}

	unset("session", SetOptions{ExplicitScope: ScopeSession, SessionKey: key})
	want("after session unset", get("x"), "vanilla", ScopeProject)
	unset("project", SetOptions{ExplicitScope: ScopeProject})
	want("after project unset", get("x"), "wsflow", ScopeRepo)
	unset("repo", SetOptions{ExplicitScope: ScopeRepo})
	want("after repo unset", get("x"), "vanilla", ScopeGlobal)
	unset("global", SetOptions{ExplicitScope: ScopeGlobal})
	want("after global unset", get("x"), "wsflow", ScopeBuiltin)
}

// TestWorkflowModeRAMSnapshotExternalEditReload follows the parsed-cache
// idiom: a warm snapshot is isolated from caller mutation, and an external
// edit to the same file becomes visible through the snapshot reload without
// a new reader.
func TestWorkflowModeRAMSnapshotExternalEditReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"overrides":{"workflow.mode":"vanilla","sibling":"keep"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFile(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Overrides[ItemWorkflowMode] != "vanilla" {
		t.Fatalf("first load = %v", cfg.Overrides)
	}
	cfg.Overrides[ItemWorkflowMode] = "mutated"
	again, err := loadConfigFile(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	if again.Overrides[ItemWorkflowMode] != "vanilla" {
		t.Fatalf("caller mutation poisoned the snapshot: %v", again.Overrides)
	}
	if err := os.WriteFile(path, []byte(`{"overrides":{"workflow.mode":"wsflow","sibling":"keep"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "workflow.mode external edit", func() (bool, string) {
		got, err := loadConfigFile(path, "test")
		return err == nil && got.Overrides[ItemWorkflowMode] == "wsflow" && got.Overrides["sibling"] == "keep",
			fmt.Sprintf("%+v %v", got.Overrides, err)
	})
}

// TestWorkflowModeProjectScopeWithoutGit: with no git on PATH, a plain
// folder still resolves a project-scope path (a descendant gets its own),
// and project overrides round-trip through a fresh resolver. The empty PATH
// directory plus the Windows fallback kill-switch keeps the ErrNotFound
// classifier in charge on every OS.
func TestWorkflowModeProjectScopeWithoutGit(t *testing.T) {
	t.Cleanup(wsexec.DisableWindowsFallbackForTest())
	plain := t.TempDir()
	opts := Options{
		CacheHome:   t.TempDir(),
		ConfigHome:  t.TempDir(),
		ProjectRoot: plain,
		Env:         []string{"PATH=" + t.TempDir()},
	}
	path, err := Path(opts)
	if err != nil {
		t.Fatalf("git-less Path(plain) = %v", err)
	}
	nested := filepath.Join(plain, "sub", "leaf")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	nestedOpts := opts
	nestedOpts.ProjectRoot = nested
	nestedPath, err := Path(nestedOpts)
	if err != nil {
		t.Fatalf("git-less Path(descendant) = %v", err)
	}
	// A plain folder is its own clone: the bounded classifier validates the
	// descendant and its ancestors, but the identity anchors at the selected
	// directory rather than the plain ancestor.
	if nestedPath == path {
		t.Fatalf("descendant shares the plain root's project path %q; want its own clone path", path)
	}
	otherOpts := opts
	otherOpts.ProjectRoot = t.TempDir()
	otherPath, err := Path(otherOpts)
	if err != nil {
		t.Fatalf("git-less Path(other plain) = %v", err)
	}
	if otherPath == path {
		t.Fatalf("distinct plain folders share project path %q", path)
	}

	resolver := NewResolver(opts, workflowModeBuiltin(), nil, nil)
	if err := resolver.Set(ItemWorkflowMode, "vanilla", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	assertWorkflowModeRawMember(t, path, "vanilla")
	fresh := NewResolver(opts, workflowModeBuiltin(), nil, nil)
	got, err := fresh.Get("", ItemWorkflowMode)
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != "vanilla" || got.Scope != ScopeProject {
		t.Fatalf("git-less project get = %+v, want vanilla/project", got)
	}
	other := NewResolver(otherOpts, workflowModeBuiltin(), nil, nil)
	got, err = other.Get("", ItemWorkflowMode)
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != "wsflow" || got.Scope != ScopeBuiltin {
		t.Fatalf("other plain folder = %+v, want wsflow/builtin (project isolation)", got)
	}
}

// writeModeOverrideFile writes one config file directly, bypassing every
// wsconfig writer and snapshot, so a following read can only see the mode
// through a fresh disk read.
func writeModeOverrideFile(t *testing.T, path, mode string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"overrides":{%q:%q}}`+"\n", ItemWorkflowMode, mode)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func freshModePath(t *testing.T, opts Options, scope Scope) string {
	t.Helper()
	var (
		path string
		err  error
	)
	switch scope {
	case ScopeProject:
		path, err = Path(opts)
	case ScopeRepo:
		path, _ = RepoPath(opts)
	case ScopeGlobal:
		path, err = GlobalPath(opts)
	}
	if err != nil {
		t.Fatalf("%s path: %v", scope, err)
	}
	if path == "" {
		t.Fatalf("%s path empty", scope)
	}
	return path
}

func wantFreshMode(t *testing.T, opts Options, wantValue string, wantScope Scope) {
	t.Helper()
	got, err := FreshWorkflowMode(opts, "wsflow")
	if err != nil {
		t.Fatalf("FreshWorkflowMode: %v", err)
	}
	if got.Value != wantValue || got.Scope != wantScope {
		t.Fatalf("FreshWorkflowMode = %+v, want %s/%s", got, wantValue, wantScope)
	}
}

// TestFreshWorkflowModePrecedenceAndDirectEdits: the fresh reader walks
// project > repo > global > builtin, and a direct file edit (no writer,
// no snapshot delivery) is visible at the next call.
func TestFreshWorkflowModePrecedenceAndDirectEdits(t *testing.T) {
	opts := workflowModeOptions(t)

	wantFreshMode(t, opts, "wsflow", ScopeBuiltin)

	globalPath := freshModePath(t, opts, ScopeGlobal)
	writeModeOverrideFile(t, globalPath, "vanilla")
	wantFreshMode(t, opts, "vanilla", ScopeGlobal)

	writeModeOverrideFile(t, globalPath, "wsflow")
	wantFreshMode(t, opts, "wsflow", ScopeGlobal)

	writeModeOverrideFile(t, freshModePath(t, opts, ScopeRepo), "vanilla")
	wantFreshMode(t, opts, "vanilla", ScopeRepo)

	writeModeOverrideFile(t, freshModePath(t, opts, ScopeProject), "wsflow")
	wantFreshMode(t, opts, "wsflow", ScopeProject)
}

// TestFreshWorkflowModeMalformedLayers: the first malformed file in
// precedence order fails the whole read (matching Resolver.Get), while a
// winning upper layer short-circuits malformed lower layers unseen.
func TestFreshWorkflowModeMalformedLayers(t *testing.T) {
	writeMalformed := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{malformed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(opts Options, stage string) {
		t.Helper()
		if _, err := FreshWorkflowMode(opts, "wsflow"); err == nil {
			t.Fatalf("%s: FreshWorkflowMode succeeded, want malformed-layer error", stage)
		}
	}

	opts := workflowModeOptions(t)
	writeModeOverrideFile(t, freshModePath(t, opts, ScopeGlobal), "vanilla")
	writeMalformed(freshModePath(t, opts, ScopeProject))
	wantErr(opts, "malformed project")

	opts = workflowModeOptions(t)
	writeModeOverrideFile(t, freshModePath(t, opts, ScopeGlobal), "vanilla")
	writeMalformed(freshModePath(t, opts, ScopeRepo))
	wantErr(opts, "malformed repo")

	opts = workflowModeOptions(t)
	writeMalformed(freshModePath(t, opts, ScopeGlobal))
	wantErr(opts, "malformed global")

	opts = workflowModeOptions(t)
	writeModeOverrideFile(t, freshModePath(t, opts, ScopeProject), "vanilla")
	writeMalformed(freshModePath(t, opts, ScopeRepo))
	writeMalformed(freshModePath(t, opts, ScopeGlobal))
	wantFreshMode(t, opts, "vanilla", ScopeProject)
}

// TestFreshWorkflowModeRegistersNoSnapshotWatch: the fresh reader must
// not enter any consulted path into the live config snapshots, whose
// directory watchers would keep doing file I/O after the one-shot read.
func TestFreshWorkflowModeRegistersNoSnapshotWatch(t *testing.T) {
	opts := workflowModeOptions(t)
	projectPath := freshModePath(t, opts, ScopeProject)
	repoPath := freshModePath(t, opts, ScopeRepo)
	globalPath := freshModePath(t, opts, ScopeGlobal)
	writeModeOverrideFile(t, globalPath, "vanilla")
	wantFreshMode(t, opts, "vanilla", ScopeGlobal)

	snapshots.Lock()
	registered := map[string]bool{}
	for _, path := range []string{projectPath, repoPath, globalPath} {
		_, file := snapshots.files[path]
		_, dir := snapshots.dirs[filepath.Dir(path)]
		registered[path] = file || dir
	}
	snapshots.Unlock()
	for path, seen := range registered {
		if seen {
			t.Fatalf("FreshWorkflowMode registered a snapshot watch for %s", path)
		}
	}
}
