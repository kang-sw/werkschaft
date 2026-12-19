package mcp

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func childrenByKey(children []sessionChild) map[string]sessionChild {
	out := make(map[string]sessionChild, len(children))
	for _, child := range children {
		out[child.key] = child
	}
	return out
}

func TestSessionStoreChildrenReturnsImmediateControlDelegateAndLeafChildren(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	store := newSessionStore()
	parentRoot := t.TempDir()
	childRoot := t.TempDir()

	writeSessionRecordForTest(t, store, "parent-key-00", parentRoot, roleLead, "")
	writeSessionRecordForTest(t, store, "delegate-one-00", childRoot, roleDelegate, "parent-key-00")
	writeSessionRecordForTest(t, store, "delegate-two-00", childRoot, roleDelegate, "parent-key-00")
	writeSessionRecordForTest(t, store, "control-one-00", childRoot, roleLead, "parent-key-00")

	children, err := store.children("parent-key-00", 1)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if len(children) != 3 {
		t.Fatalf("len(children) = %d, want 3: %#v", len(children), children)
	}
	byKey := childrenByKey(children)
	for key, wantScope := range map[string]toolRole{
		"control-one-00":  roleLead,
		"delegate-one-00": roleDelegate,
		"delegate-two-00": roleDelegate,
	} {
		child, ok := byKey[key]
		if !ok {
			t.Fatalf("missing child %q in %#v", key, children)
		}
		if child.scope != wantScope {
			t.Fatalf("%s scope = %q, want %q", key, child.scope, wantScope)
		}
		if child.depth != 1 || child.parent != "parent-key-00" || !child.live {
			t.Fatalf("%s child metadata = %#v, want depth=1 parent=parent-key-00 live=true", key, child)
		}
	}
}

func TestSessionStoreChildrenDepthBoundingAndFullSubtree(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	store := newSessionStore()
	root := t.TempDir()

	writeSessionRecordForTest(t, store, "lead-root-00", root, roleLead, "")
	writeSessionRecordForTest(t, store, "delegate-mid-00", root, roleDelegate, "lead-root-00")
	writeSessionRecordForTest(t, store, "leaf-final-00", root, roleLeaf, "delegate-mid-00")

	depthOne, err := store.children("lead-root-00", 1)
	if err != nil {
		t.Fatalf("children depth 1: %v", err)
	}
	if len(depthOne) != 1 || depthOne[0].key != "delegate-mid-00" {
		t.Fatalf("depth 1 children = %#v, want only delegate-mid-00", depthOne)
	}

	full, err := store.children("lead-root-00", 0)
	if err != nil {
		t.Fatalf("children full: %v", err)
	}
	if len(full) != 2 {
		t.Fatalf("full children len = %d, want 2: %#v", len(full), full)
	}
	byKey := childrenByKey(full)
	if byKey["delegate-mid-00"].depth != 1 {
		t.Fatalf("delegate depth = %d, want 1", byKey["delegate-mid-00"].depth)
	}
	if byKey["leaf-final-00"].depth != 2 {
		t.Fatalf("leaf depth = %d, want 2", byKey["leaf-final-00"].depth)
	}
}

func TestSessionStoreChildrenLeafAndSiblingIsolation(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	store := newSessionStore()
	root := t.TempDir()

	writeSessionRecordForTest(t, store, "lead-one-00", root, roleLead, "")
	writeSessionRecordForTest(t, store, "lead-two-00", root, roleLead, "")
	writeSessionRecordForTest(t, store, "leaf-one-00", root, roleLeaf, "lead-one-00")
	writeSessionRecordForTest(t, store, "leaf-two-00", root, roleLeaf, "lead-two-00")

	leafChildren, err := store.children("leaf-one-00", 0)
	if err != nil {
		t.Fatalf("leaf children: %v", err)
	}
	if len(leafChildren) != 0 {
		t.Fatalf("leaf children = %#v, want empty", leafChildren)
	}

	children, err := store.children("lead-one-00", 0)
	if err != nil {
		t.Fatalf("lead one children: %v", err)
	}
	if len(children) != 1 || children[0].key != "leaf-one-00" {
		t.Fatalf("lead one children = %#v, want only leaf-one-00", children)
	}
}

func TestSessionStoreChildrenMarksDeadRoots(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	store := newSessionStore()
	root := t.TempDir()
	deadRoot := filepath.Join(t.TempDir(), "missing")

	writeSessionRecordForTest(t, store, "lead-root-00", root, roleLead, "")
	writeSessionRecordForTest(t, store, "dead-child-00", deadRoot, roleDelegate, "lead-root-00")

	children, err := store.children("lead-root-00", 1)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if len(children) != 1 {
		t.Fatalf("children len = %d, want 1: %#v", len(children), children)
	}
	if children[0].live {
		t.Fatalf("dead child live = true, want false: %#v", children[0])
	}
}

func TestSessionChildrenFiltersDeadByDefaultAndIncludesWhenRequested(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	deadRoot := filepath.Join(t.TempDir(), "missing")

	writeSessionRecordForTest(t, server.sessions, "lead-root-00", root, roleLead, "")
	writeSessionRecordForTest(t, server.sessions, "live-child-00", root, roleDelegate, "lead-root-00")
	writeSessionRecordForTest(t, server.sessions, "dead-child-00", deadRoot, roleDelegate, "lead-root-00")

	resp := callToolOnce(t, server, 1, "session.children", map[string]any{"session_key": "lead-root-00"})
	if toolIsError(t, resp) {
		t.Fatalf("session.children returned isError: %s", resp)
	}
	text := toolText(t, resp)
	if !strings.Contains(text, "live-child-00") {
		t.Fatalf("text output missing live child key: %q", text)
	}
	if strings.Contains(text, "dead-child-00") {
		t.Fatalf("default text output included dead child: %q", text)
	}

	withDead := callToolOnce(t, server, 2, "session.children", map[string]any{"session_key": "lead-root-00", "include_dead": true})
	if toolIsError(t, withDead) {
		t.Fatalf("session.children include_dead returned isError: %s", withDead)
	}
	withDeadText := toolText(t, withDead)
	if !strings.Contains(withDeadText, "dead-child-00") || !strings.Contains(withDeadText, "live: no") {
		t.Fatalf("include_dead text missing dead child/live flag: %q", withDeadText)
	}
}

func TestSessionChildrenJSONOutputStableFields(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})

	writeSessionRecordForTest(t, server.sessions, "lead-root-00", root, roleLead, "")
	writeSessionRecordForTest(t, server.sessions, "delegate-one-00", root, roleDelegate, "lead-root-00")
	writeSessionRecordForTest(t, server.sessions, "leaf-one-00", root, roleLeaf, "delegate-one-00")

	resp := callToolOnce(t, server, 1, "session.children", map[string]any{"session_key": "lead-root-00", "depth": 0, "format": "json"})
	if toolIsError(t, resp) {
		t.Fatalf("session.children json returned isError: %s", resp)
	}
	var parsed struct {
		SessionKey string               `json:"session_key"`
		Depth      int                  `json:"depth"`
		Children   []sessionChildOutput `json:"children"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(toolText(t, resp))), &parsed); err != nil {
		t.Fatalf("parse session.children json: %v\n%s", err, toolText(t, resp))
	}
	if parsed.SessionKey != "lead-root-00" || parsed.Depth != 0 {
		t.Fatalf("json wrapper = %#v, want session_key lead-root-00 depth 0", parsed)
	}
	if len(parsed.Children) != 2 {
		t.Fatalf("json children len = %d, want 2: %#v", len(parsed.Children), parsed.Children)
	}
	byKey := map[string]sessionChildOutput{}
	for _, child := range parsed.Children {
		byKey[child.Key] = child
	}
	if byKey["delegate-one-00"].Scope != "delegate" || byKey["delegate-one-00"].Parent != "lead-root-00" || byKey["delegate-one-00"].Depth != 1 || !byKey["delegate-one-00"].Live || byKey["delegate-one-00"].Root != root {
		t.Fatalf("delegate json child = %#v", byKey["delegate-one-00"])
	}
	if byKey["leaf-one-00"].Scope != "leaf" || byKey["leaf-one-00"].Parent != "delegate-one-00" || byKey["leaf-one-00"].Depth != 2 {
		t.Fatalf("leaf json child = %#v", byKey["leaf-one-00"])
	}
}

func TestSessionChildrenScopeAndUnnotedFilters(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	writeSessionRecordForTest(t, server.sessions, "lead-root-00", root, roleLead, "")
	for _, child := range []struct {
		key, parent, note string
		role              toolRole
	}{
		{"control-fresh-00", "lead-root-00", "", roleLead},
		{"control-noted-00", "lead-root-00", "finished", roleLead},
		{"delegate-fresh-00", "lead-root-00", "", roleDelegate},
		{"delegate-noted-00", "lead-root-00", "reviewed", roleDelegate},
		{"leaf-fresh-00", "delegate-noted-00", "", roleLeaf},
		{"control-nested-00", "delegate-noted-00", "", roleLead},
	} {
		writeSessionRecordForTest(t, server.sessions, child.key, root, child.role, child.parent)
		note := child.note
		if err := server.sessions.mutateRecord(child.key, partKey, func(r *sessionRecord) error {
			r.Note = note
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	deadRoot := filepath.Join(t.TempDir(), "missing")
	writeSessionRecordForTest(t, server.sessions, "control-dead-00", deadRoot, roleLead, "lead-root-00")
	for _, tc := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"default", nil, []string{"control-fresh-00", "control-noted-00", "delegate-fresh-00", "delegate-noted-00"}},
		{"control", map[string]any{"scope": "control"}, []string{"control-fresh-00", "control-noted-00"}},
		{"delegate", map[string]any{"scope": "delegate"}, []string{"delegate-fresh-00", "delegate-noted-00"}},
		{"any", map[string]any{"scope": "any"}, []string{"control-fresh-00", "control-noted-00", "delegate-fresh-00", "delegate-noted-00"}},
		{"unnoted", map[string]any{"unnoted_only": true}, []string{"control-fresh-00", "delegate-fresh-00"}},
		{"noted allowed", map[string]any{"unnoted_only": false}, []string{"control-fresh-00", "control-noted-00", "delegate-fresh-00", "delegate-noted-00"}},
		{"worker lookup", map[string]any{"scope": "control", "unnoted_only": true}, []string{"control-fresh-00"}},
		{"full subtree", map[string]any{"depth": 0}, []string{"control-fresh-00", "control-noted-00", "delegate-fresh-00", "delegate-noted-00", "leaf-fresh-00", "control-nested-00"}},
		{"nested match", map[string]any{"scope": "control", "unnoted_only": true, "depth": 0}, []string{"control-fresh-00", "control-nested-00"}},
		{"any includes leaf", map[string]any{"scope": "any", "unnoted_only": true, "depth": 0}, []string{"control-fresh-00", "delegate-fresh-00", "leaf-fresh-00", "control-nested-00"}},
		{"include dead", map[string]any{"scope": "control", "unnoted_only": true, "include_dead": true}, []string{"control-fresh-00", "control-dead-00"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"session_key": "lead-root-00", "format": "json"}
			for key, value := range tc.args {
				args[key] = value
			}
			resp := callToolOnce(t, server, 1, "session.children", args)
			if toolIsError(t, resp) {
				t.Fatalf("session.children: %s", resp)
			}
			var parsed struct {
				Children []sessionChildOutput `json:"children"`
			}
			if err := json.Unmarshal([]byte(toolText(t, resp)), &parsed); err != nil {
				t.Fatal(err)
			}
			got := make(map[string]bool)
			for _, child := range parsed.Children {
				got[child.Key] = true
			}
			if len(parsed.Children) != len(tc.want) {
				t.Fatalf("children = %#v, want %v", parsed.Children, tc.want)
			}
			for _, key := range tc.want {
				if !got[key] {
					t.Fatalf("missing %s: %#v", key, parsed.Children)
				}
			}
			delete(args, "format")
			textResp := callToolOnce(t, server, 2, "session.children", args)
			if toolIsError(t, textResp) {
				t.Fatalf("session.children text: %s", textResp)
			}
			text := toolText(t, textResp)
			if strings.Count(text, "- key: ") != len(tc.want) {
				t.Fatalf("unexpected text rows: %s", text)
			}
			for _, key := range tc.want {
				if !strings.Contains(text, "- key: "+key+" ") {
					t.Fatalf("missing %s: %s", key, text)
				}
			}
		})
	}
}

func TestSessionChildrenRejectsInvalidFilters(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	writeSessionRecordForTest(t, server.sessions, "lead-root-00", root, roleLead, "")
	for _, args := range []map[string]any{
		{"scope": "leaf"}, {"scope": ""}, {"scope": true}, {"unnoted_only": "true"},
	} {
		args["session_key"] = "lead-root-00"
		resp := callToolOnce(t, server, 1, "session.children", args)
		if !toolIsError(t, resp) {
			t.Fatalf("invalid filters accepted: %s", resp)
		}
	}
}

func TestSessionChildrenMissingSessionKeyErrors(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})

	resp := callToolOnce(t, server, 1, "session.children", map[string]any{})
	if !toolIsError(t, resp) {
		t.Fatalf("missing session_key should return tool error: %s", resp)
	}
	if text := toolText(t, resp); !strings.Contains(text, "session.children: session_key is required") {
		t.Fatalf("missing session_key error text = %q", text)
	}
}

// TestGetOverrideWalksParentChain pins the session parent-walk rule: a key with
// no own override resolves the nearest ancestor's session override, a key's own
// override always wins, a parentless key behaves as before, and a corrupt
// parent cycle or a missing ancestor terminates the walk.
func TestGetOverrideWalksParentChain(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	store := newSessionStore()
	const item = "review_phase"
	writeSessionRecordForTest(t, store, "grand-lead-00", "/work", roleLead, "")
	writeSessionRecordForTest(t, store, "mid-worker-00", "/work", roleLead, "grand-lead-00")
	writeSessionRecordForTest(t, store, "leaf-review-00", "/work", roleLeaf, "mid-worker-00")
	writeSessionRecordForTest(t, store, "lone-key-00", "/work", roleLead, "")
	if err := store.setOverride("grand-lead-00", item, "full"); err != nil {
		t.Fatalf("setOverride grand: %v", err)
	}

	// (i) a child with no own override resolves its parent's override, and
	// (iii) a grandchild resolves through two links.
	for _, key := range []string{"mid-worker-00", "leaf-review-00"} {
		if v, ok := store.getOverride(key, item); !ok || v != "full" {
			t.Fatalf("getOverride(%q) = (%q, %v), want inherited (\"full\", true)", key, v, ok)
		}
	}

	// (ii) a child's own override beats the parent's, and the nearest ancestor
	// wins for its own descendants.
	if err := store.setOverride("mid-worker-00", item, "off"); err != nil {
		t.Fatalf("setOverride mid: %v", err)
	}
	for _, key := range []string{"mid-worker-00", "leaf-review-00"} {
		if v, ok := store.getOverride(key, item); !ok || v != "off" {
			t.Fatalf("getOverride(%q) = (%q, %v), want nearest (\"off\", true)", key, v, ok)
		}
	}
	if v, ok := store.getOverride("grand-lead-00", item); !ok || v != "full" {
		t.Fatalf("ancestor's own value changed: (%q, %v)", v, ok)
	}

	// (iv) a key without Parent behaves as before: absent stays absent.
	if v, ok := store.getOverride("lone-key-00", item); ok {
		t.Fatalf("parentless key resolved %q, want absent", v)
	}

	// (v) a parent cycle terminates without a value.
	writeSessionRecordForTest(t, store, "cycle-one-00", "/work", roleLead, "cycle-two-00")
	writeSessionRecordForTest(t, store, "cycle-two-00", "/work", roleLead, "cycle-one-00")
	if v, ok := store.getOverride("cycle-one-00", item); ok {
		t.Fatalf("cycle resolved %q, want absent", v)
	}
	if keys := store.listOverrideKeys("cycle-one-00"); keys != nil {
		t.Fatalf("cycle listOverrideKeys = %v, want nil", keys)
	}

	// A missing (pruned) ancestor stops the walk at the first unreadable link.
	writeSessionRecordForTest(t, store, "orphan-key-00", "/work", roleLead, "pruned-key-00")
	if v, ok := store.getOverride("orphan-key-00", item); ok {
		t.Fatalf("orphan resolved %q, want absent", v)
	}

	// listOverrideKeys enumerates the same lineage getOverride resolves.
	if keys := store.listOverrideKeys("leaf-review-00"); len(keys) != 1 || keys[0] != item {
		t.Fatalf("listOverrideKeys(leaf) = %v, want [%s]", keys, item)
	}
}

// TestGetOverrideParentWalkDoesNotTouchAncestors guards session liveness: a
// child read refreshes only the child's own last_touched_at in sessions.db,
// never an ancestor's.
func TestGetOverrideParentWalkDoesNotTouchAncestors(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now().Truncate(time.Second)
	store := newSessionStore()
	store.now = func() time.Time { return now }
	writeSessionRecordForTest(t, store, "idle-lead-00", "/work", roleLead, "")
	writeSessionRecordForTest(t, store, "busy-child-00", "/work", roleLead, "idle-lead-00")
	if err := store.setOverride("idle-lead-00", "review_phase", "full"); err != nil {
		t.Fatalf("setOverride: %v", err)
	}
	old := now.Add(-2 * touchGuardWindow)
	for _, key := range []string{"idle-lead-00", "busy-child-00"} {
		sessionTestSetTouched(t, store, key, old)
	}
	if v, ok := store.getOverride("busy-child-00", "review_phase"); !ok || v != "full" {
		t.Fatalf("getOverride(child) = (%q, %v), want inherited", v, ok)
	}
	// Causal barrier: verify the child's touch committed before checking ancestor.
	if got := sessionTestTouched(t, store, "busy-child-00"); !got.Equal(now) {
		t.Fatalf("child last_touched_at = %v after getOverride, want %v", got, now)
	}
	if got := sessionTestTouched(t, store, "idle-lead-00"); !got.Equal(old) {
		t.Fatalf("ancestor last_touched_at moved to %v after getOverride, want untouched %v", got, old)
	}

	now = now.Add(touchGuardWindow + time.Minute)
	if keys := store.listOverrideKeys("busy-child-00"); len(keys) != 1 || keys[0] != "review_phase" {
		t.Fatalf("listOverrideKeys(child) = %v, want [review_phase]", keys)
	}
	if got := sessionTestTouched(t, store, "busy-child-00"); !got.Equal(now) {
		t.Fatalf("child last_touched_at = %v after listOverrideKeys, want %v", got, now)
	}
	if got := sessionTestTouched(t, store, "idle-lead-00"); !got.Equal(old) {
		t.Fatalf("ancestor last_touched_at moved to %v after listOverrideKeys, want untouched %v", got, old)
	}
}

// TestResolverSessionScopeInheritsParentOverride pins the parent walk at the
// resolver boundary: an inherited session value outranks project scope and
// reports ScopeSession, while a parentless key falls through to project.
func TestResolverSessionScopeInheritsParentOverride(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cache)
	store := newSessionStore()
	writeSessionRecordForTest(t, store, "tuned-lead-00", "/work", roleLead, "")
	writeSessionRecordForTest(t, store, "spawned-worker-00", "/work", roleLead, "tuned-lead-00")
	writeSessionRecordForTest(t, store, "other-lead-00", "/work", roleLead, "")
	adapter := sessionConfigAdapter{s: store}
	opts := wsconfig.Options{CacheHome: cache, ConfigHome: t.TempDir(), ProjectRoot: t.TempDir()}
	resolver := wsconfig.NewResolver(opts, map[string]string{"review_phase": "off"}, adapter, adapter)
	if err := resolver.Set("review_phase", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatalf("set project: %v", err)
	}
	if err := resolver.Set("review_phase", "full", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: "tuned-lead-00"}); err != nil {
		t.Fatalf("set session: %v", err)
	}
	got, err := resolver.Get("spawned-worker-00", "review_phase")
	if err != nil {
		t.Fatalf("Get child: %v", err)
	}
	if got.Value != "full" || got.Scope != wsconfig.ScopeSession {
		t.Fatalf("child resolved %+v, want inherited session value full", got)
	}
	got, err = resolver.Get("other-lead-00", "review_phase")
	if err != nil {
		t.Fatalf("Get other: %v", err)
	}
	if got.Value != "off" || got.Scope != wsconfig.ScopeProject {
		t.Fatalf("parentless key resolved %+v, want project off", got)
	}
}

// --- ferrule hidden re-login (relogin_session_key) ---

// TestFerruleReloginReturnsSameKeyWithoutMint verifies that a re-login with
// an existing parent-less lead key returns that same key bound to the same
// root, mints nothing, and renders both the text and JSON shapes a fresh
// mint renders.
func TestFerruleReloginReturnsSameKeyWithoutMint(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	canonical := canonicalRootForTest(t, root)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})

	key, _ := parseLoginResponse(t, callLogin(t, server, 1, root, nil))
	before := sessionKeyFileCount(t, server)

	resp := callLogin(t, server, 2, root, map[string]any{"relogin_session_key": key})
	if toolIsError(t, resp) {
		t.Fatalf("re-login with an own parent-less lead key returned isError: %s", resp)
	}
	gotKey, gotRoot := parseLoginResponse(t, resp)
	if gotKey != key {
		t.Fatalf("re-login returned key %q, want the same key %q", gotKey, key)
	}
	if gotRoot != canonical {
		t.Fatalf("re-login root = %q, want canonical %q", gotRoot, canonical)
	}
	if after := sessionKeyFileCount(t, server); after != before {
		t.Fatalf("re-login minted a key: before=%d after=%d", before, after)
	}

	respJSON := callLogin(t, server, 3, root, map[string]any{"relogin_session_key": " " + key + " ", "format": "json"})
	if toolIsError(t, respJSON) {
		t.Fatalf("json re-login returned isError: %s", respJSON)
	}
	var parsed struct {
		SessionKey string `json:"session_key"`
		Root       string `json:"root"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(toolText(t, respJSON))), &parsed); err != nil {
		t.Fatalf("could not parse json re-login response: %v", err)
	}
	if parsed.SessionKey != key || parsed.Root != canonical {
		t.Fatalf("json re-login = %+v, want key %q root %q", parsed, key, canonical)
	}
	if after := sessionKeyFileCount(t, server); after != before {
		t.Fatalf("json re-login minted a key: before=%d after=%d", before, after)
	}
}

// TestFerruleReloginRefusesForeignKeys verifies every refusal of the hidden
// re-login: an unknown key, a parent-carrying key, a delegate or leaf key, a
// key bound to another root, and a re-login combined with a parent or a
// non-lead capability. Each is a tool error and mints nothing.
func TestFerruleReloginRefusesForeignKeys(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	otherRoot := t.TempDir()
	initGit(t, root)
	initGit(t, otherRoot)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})

	leadKey, _ := parseLoginResponse(t, callLogin(t, server, 1, root, nil))
	childKey, _ := parseLoginResponse(t, callLogin(t, server, 2, root, map[string]any{"parent_session_key": leadKey}))
	delegateKey, _ := parseLoginResponse(t, callLogin(t, server, 3, root, map[string]any{"capability": "delegate"}))
	leafKey, _ := parseLoginResponse(t, callLogin(t, server, 4, root, map[string]any{"capability": "leaf"}))
	otherRootKey, _ := parseLoginResponse(t, callLogin(t, server, 5, otherRoot, nil))
	before := sessionKeyFileCount(t, server)

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"unknown", map[string]any{"relogin_session_key": "never-minted-key"}, `relogin_session_key "never-minted-key" is not a known session key`},
		{"parent-carrying", map[string]any{"relogin_session_key": childKey}, "carries a parent"},
		{"delegate", map[string]any{"relogin_session_key": delegateKey}, "is a delegate key"},
		{"leaf", map[string]any{"relogin_session_key": leafKey}, "is a leaf key"},
		{"other-root", map[string]any{"relogin_session_key": otherRootKey}, "is bound to another root"},
		{"with-parent", map[string]any{"relogin_session_key": leadKey, "parent_session_key": leadKey}, "cannot be combined with parent_session_key"},
		{"with-delegate-capability", map[string]any{"relogin_session_key": leadKey, "capability": "delegate"}, "requires lead capability"},
	}
	for i, tc := range cases {
		resp := callLogin(t, server, 10+i, root, tc.args)
		if !toolIsError(t, resp) {
			t.Fatalf("%s: re-login should be refused, got: %s", tc.name, resp)
		}
		if text := toolText(t, resp); !strings.Contains(text, tc.want) {
			t.Fatalf("%s: refusal text = %q, want it to contain %q", tc.name, text, tc.want)
		}
		if after := sessionKeyFileCount(t, server); after != before {
			t.Fatalf("%s: refused re-login minted a key: before=%d after=%d", tc.name, before, after)
		}
	}
}

// TestFerruleSchemaOmitsReloginArgument pins that the re-login argument is
// absent from the advertised ferrule schema: the agent-visible surface is
// unchanged, and only an adapter that knows the argument can re-log in.
func TestFerruleSchemaOmitsReloginArgument(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	ordinaryToolInventory(t, server)

	listResp := callToolsList(t, server)
	props := toolPropertiesByName(t, listResp, bootstrapToolName)
	if _, ok := props["relogin_session_key"]; ok {
		t.Fatalf("ferrule schema advertises relogin_session_key: %v", props)
	}
	if entry := toolEntryTextByName(t, listResp, bootstrapToolName); strings.Contains(entry, "relogin") {
		t.Fatalf("ferrule tools/list entry mentions the re-login: %s", entry)
	}
}
