package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wsexec"
)

// workflowModeSecretKey stands in for a real session key: the dashboard may
// use it internally for session-scoped writes but must never return it.
const workflowModeSecretKey = "workflow-mode-secret-session-key"

// workflowModeSessionStore is an in-memory per-session override store behind
// the fixture's ConfigBackend.Session hook. The real SessionWriter is covered
// by the MCP tests; here it only has to make session-layer writes visible to
// the next snapshot handler call in the same fixture.
type workflowModeSessionStore struct {
	effective map[string]map[string]string
}

func (s *workflowModeSessionStore) effectiveFor(replyID string) map[string]string {
	out := make(map[string]string, len(s.effective[replyID]))
	for k, v := range s.effective[replyID] {
		out[k] = v
	}
	return out
}

type workflowModeSessionWriter struct {
	store   *workflowModeSessionStore
	replyID string
}

func (w workflowModeSessionWriter) SetOverride(sessionKey, itemKey, value string) error {
	if sessionKey != workflowModeSecretKey {
		return fmt.Errorf("unexpected session key")
	}
	if w.store.effective[w.replyID] == nil {
		w.store.effective[w.replyID] = map[string]string{}
	}
	w.store.effective[w.replyID][itemKey] = value
	return nil
}

func (w workflowModeSessionWriter) DeleteOverride(sessionKey, itemKey string) error {
	if sessionKey != workflowModeSecretKey {
		return fmt.Errorf("unexpected session key")
	}
	delete(w.store.effective[w.replyID], itemKey)
	return nil
}

// workflowModeTestBackend mirrors the production dashboard catalog's
// workflow.mode rule (enum from the registry, default wsflow, registry-backed
// normalization) and workflow.prefer_subagent rule in isolation; production catalog validation itself is
// covered by the MCP tests.
func workflowModeTestBackend(t *testing.T) (*ConfigBackend, *workflowModeSessionStore) {
	t.Helper()
	specs := wsflowmode.List()
	enum := make([]string, 0, len(specs))
	for _, spec := range specs {
		enum = append(enum, string(spec.ID))
	}
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{{
		// workflow.prefer_subagent mirrors the production rule's on/off enum
		// and builtin on so the workspace snapshot field can be driven through
		// the real set/reset routes.
		Key:     wsconfig.ItemWorkflowPreferSubagent,
		Default: "on",
		Enum:    []string{"on", "off"},
	}, {
		Key:     wsconfig.ItemWorkflowMode,
		Default: string(wsflowmode.DefaultID()),
		Enum:    enum,
		Normalize: func(value string) (string, error) {
			canonical := strings.ToLower(strings.TrimSpace(value))
			if !wsflowmode.IsValid(wsflowmode.ModeID(canonical)) {
				return "", fmt.Errorf("%s must be one of %s; got %q", wsconfig.ItemWorkflowMode, strings.Join(enum, ", "), value)
			}
			return canonical, nil
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	store := &workflowModeSessionStore{effective: map[string]map[string]string{}}
	backend := &ConfigBackend{
		Catalog: catalog,
		Options: wsconfig.Options{
			CacheHome:  filepath.Join(t.TempDir(), "cache"),
			ConfigHome: filepath.Join(t.TempDir(), "global"),
		},
		Session: func(reg Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
			effective := store.effectiveFor(reg.ReplyID)
			return wsconfigservice.SessionLayer{Effective: effective, Own: effective},
				workflowModeSessionWriter{store: store, replyID: reg.ReplyID}, workflowModeSecretKey, true
		},
	}
	return backend, store
}

// Wire shapes decoded from real HTTP responses (never the server's private
// snapshot types), so a field rename or drop on the wire fails here.
type wfModeGlobalWire struct {
	ConfiguredMode string `json:"configured_mode"`
	SourceScope    string `json:"source_scope"`
}

type wfModeWorkspaceWire struct {
	ConfiguredMode   string `json:"configured_mode"`
	EffectiveMode    string `json:"effective_mode"`
	SourceScope      string `json:"source_scope"`
	Fallback         bool   `json:"fallback"`
	FallbackReason   string `json:"fallback_reason"`
}

type wfModeMetaWire struct {
	ID                     string   `json:"id"`
	DisplayOrder           int      `json:"display_order"`
	TitleKey               string   `json:"title_key"`
	SummaryKey             string   `json:"summary_key"`
	BadgeKey               string   `json:"badge_key"`
	HiddenTutorialChapters []string `json:"hidden_tutorial_chapters"`
	NonSWOnboardingCopy    bool     `json:"non_sw_onboarding_copy"`
}

func workflowModeChapterIDs(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("assets", "dashboard-onboarding.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "var CHAPTERS = [")
	if start < 0 {
		t.Fatal("dashboard-onboarding.js has no CHAPTERS list")
	}
	rest := text[start:]
	end := strings.Index(rest, "];")
	if end < 0 {
		t.Fatal("dashboard-onboarding.js CHAPTERS list is unterminated")
	}
	var ids []string
	for _, m := range regexp.MustCompile(`id:\s*"([^"]+)"`).FindAllStringSubmatch(rest[:end], -1) {
		ids = append(ids, m[1])
	}
	return ids
}

func workflowModeAssertKeys(t *testing.T, label string, raw map[string]json.RawMessage, want ...string) {
	t.Helper()
	if len(raw) != len(want) {
		t.Fatalf("%s has %d keys, want exactly %v", label, len(raw), want)
	}
	for _, key := range want {
		if _, ok := raw[key]; !ok {
			t.Fatalf("%s is missing key %q (has %v)", label, key, want)
		}
	}
}

// workflowModeAssertModesWire pins the top-level modes projection: 7 keys per
// entry, registry order and locale keys, non-null chapter arrays, and the
// vanilla hidden set measured against the onboarding asset's actual CHAPTERS.
func workflowModeAssertModesWire(t *testing.T, modes []wfModeMetaWire, rawModes []map[string]json.RawMessage) {
	t.Helper()
	specs := wsflowmode.List()
	if len(modes) != len(specs) || len(rawModes) != len(specs) {
		t.Fatalf("modes = %d entries, want registry's %d", len(modes), len(specs))
	}
	for i, spec := range specs {
		workflowModeAssertKeys(t, "modes entry", rawModes[i],
			"id", "display_order", "title_key", "summary_key", "badge_key", "hidden_tutorial_chapters", "non_sw_onboarding_copy")
		if raw := strings.TrimSpace(string(rawModes[i]["hidden_tutorial_chapters"])); raw == "null" || !strings.HasPrefix(raw, "[") {
			t.Fatalf("modes[%d].hidden_tutorial_chapters = %s, want a JSON array", i, raw)
		}
		got := modes[i]
		if got.ID != string(spec.ID) || got.DisplayOrder != spec.DisplayOrder ||
			got.TitleKey != spec.TitleKey || got.SummaryKey != spec.SummaryKey || got.BadgeKey != spec.BadgeKey ||
			got.NonSWOnboardingCopy != spec.NonSWOnboardingCopy || !slices.Equal(got.HiddenTutorialChapters, spec.HiddenTutorialChapters) {
			t.Fatalf("modes[%d] = %+v, want registry projection of %+v", i, got, spec)
		}
		for _, key := range []string{got.TitleKey, got.SummaryKey, got.BadgeKey} {
			if !strings.HasPrefix(key, "js.workflow.mode.") {
				t.Fatalf("modes[%d] locale key %q does not follow the registry key shape", i, key)
			}
		}
	}

	chapters := workflowModeChapterIDs(t)
	wantChapters := []string{"harness", "workflow", "vrm", "tier-routing", "compaction", "worktree", "review-gates"}
	if !slices.Equal(chapters, wantChapters) {
		t.Fatalf("onboarding CHAPTERS = %v, want %v", chapters, wantChapters)
	}
	hiddenByMode := make(map[string][]string, len(modes))
	for _, mode := range modes {
		hiddenByMode[mode.ID] = mode.HiddenTutorialChapters
	}
	if got := hiddenByMode[string(wsflowmode.ModeVanilla)]; !slices.Equal(got, []string{"worktree", "review-gates"}) {
		t.Fatalf("vanilla hidden chapters = %v, want [worktree review-gates]", got)
	}
	if got := hiddenByMode[string(wsflowmode.ModeWSFlow)]; len(got) != 0 {
		t.Fatalf("wsflow hidden chapters = %v, want none", got)
	}
	var remaining []string
	for _, id := range chapters {
		if !slices.Contains(hiddenByMode[string(wsflowmode.ModeVanilla)], id) {
			remaining = append(remaining, id)
		}
	}
	if want := []string{"harness", "workflow", "vrm", "tier-routing", "compaction"}; !slices.Equal(remaining, want) {
		t.Fatalf("chapters remaining in vanilla = %v, want %v", remaining, want)
	}
}

// workflowModeSnapshotViaHTTP GETs the real snapshot route and checks the
// exact global (2 keys) and workspace (5 keys) wire objects plus the full
// modes projection on every call.
func workflowModeSnapshotViaHTTP(t *testing.T, d *Daemon, query string) (wfModeGlobalWire, wfModeWorkspaceWire) {
	t.Helper()
	got := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot"+query, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("snapshot %q = %d %s", query, got.Code, got.Body)
	}
	if strings.Contains(got.Body.String(), workflowModeSecretKey) {
		t.Fatalf("snapshot %q exposed the session key", query)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(got.Body.Bytes(), &top); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"global_workflow_mode", "workspace_workflow_mode", "modes"} {
		if _, ok := top[field]; !ok {
			t.Fatalf("snapshot %q has no %q field", query, field)
		}
	}
	var rawGlobal, rawWorkspace map[string]json.RawMessage
	if err := json.Unmarshal(top["global_workflow_mode"], &rawGlobal); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(top["workspace_workflow_mode"], &rawWorkspace); err != nil {
		t.Fatal(err)
	}
	workflowModeAssertKeys(t, "global_workflow_mode", rawGlobal, "configured_mode", "source_scope")
	workflowModeAssertKeys(t, "workspace_workflow_mode", rawWorkspace,
		"configured_mode", "effective_mode", "source_scope", "fallback", "fallback_reason")
	var global wfModeGlobalWire
	var workspace wfModeWorkspaceWire
	var modes []wfModeMetaWire
	var rawModes []map[string]json.RawMessage
	if err := json.Unmarshal(top["global_workflow_mode"], &global); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(top["workspace_workflow_mode"], &workspace); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(top["modes"], &modes); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(top["modes"], &rawModes); err != nil {
		t.Fatal(err)
	}
	workflowModeAssertModesWire(t, modes, rawModes)
	return global, workspace
}

func workflowModeExpect(t *testing.T, label string, global wfModeGlobalWire, workspace wfModeWorkspaceWire, wantGlobal wfModeGlobalWire, wantWorkspace wfModeWorkspaceWire) {
	t.Helper()
	if global != wantGlobal {
		t.Errorf("%s global_workflow_mode = %+v, want %+v", label, global, wantGlobal)
	}
	if workspace != wantWorkspace {
		t.Errorf("%s workspace_workflow_mode = %+v, want %+v", label, workspace, wantWorkspace)
	}
}

func workflowModeMutate(t *testing.T, d *Daemon, action, body string) *httptest.ResponseRecorder {
	t.Helper()
	got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, transferOwnOrigin)
	if strings.Contains(got.Body.String(), workflowModeSecretKey) {
		t.Fatalf("%s %s exposed the session key: %s", action, body, got.Body)
	}
	return got
}

func workflowModeExpectStatus(t *testing.T, label string, got *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if got.Code != wantStatus || (wantCode != "" && !strings.Contains(got.Body.String(), wantCode)) {
		t.Fatalf("%s = %d %s, want %d containing %q", label, got.Code, got.Body, wantStatus, wantCode)
	}
}

func workflowModeGitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not installed: %v", err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", dir, err, out)
	}
}

// workflowModeWithoutGit empties PATH (an explicit empty directory, with the
// Windows registry fallback disabled for the test) so resolving the project
// exercises the bounded no-Git plain-folder classifier, not a cached answer
// or a host Git found through fallback. The returned restore is idempotent.
func workflowModeWithoutGit(t *testing.T) func() {
	t.Helper()
	restoreFallback := wsexec.DisableWindowsFallbackForTest()
	orig, had := os.LookupEnv("PATH")
	if err := os.Setenv("PATH", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	restored := false
	return func() {
		if restored {
			return
		}
		restored = true
		restoreFallback()
		if had {
			_ = os.Setenv("PATH", orig)
		} else {
			_ = os.Unsetenv("PATH")
		}
	}
}

var (
	wfBuiltinWSFlow = wfModeWorkspaceWire{ConfiguredMode: "wsflow", EffectiveMode: "wsflow", SourceScope: "builtin", Fallback: false, FallbackReason: ""}
	wfGlobalBuiltin = wfModeGlobalWire{ConfiguredMode: "wsflow", SourceScope: "builtin"}
	wfPlainFallback = wfModeWorkspaceWire{ConfiguredMode: "wsflow", EffectiveMode: "vanilla", SourceScope: "builtin", Fallback: true, FallbackReason: "non_git_workspace"}
)

// A plain temp folder resolves to the vanilla fallback (context-free, via a
// worktree context, project-only target, and with Git entirely absent),
// explicit global vanilla suppresses it, and a later `git init` clears it.
func TestWorkflowModeSnapshotPlainNoGitAndPostGitInit(t *testing.T) {
	backend, _ := workflowModeTestBackend(t)
	f := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	worktree := settingsID("worktree", f.project)
	workspace := settingsID("workspace", f.project)

	// Context-free global: no inspection anchor, so no fallback can apply and
	// the builtin floor answers both objects.
	global, mode := workflowModeSnapshotViaHTTP(t, f.d, "")
	workflowModeExpect(t, "context-free", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)

	// The fixture project is a plain folder: the workspace object falls back
	// to vanilla while the global object stays at the builtin floor.
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "?scope=builtin&worktree="+worktree)
	workflowModeExpect(t, "plain worktree context", global, mode, wfGlobalBuiltin, wfPlainFallback)

	// Project-only selection anchors on the verified target workspace itself.
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "?scope=project&target="+workspace)
	workflowModeExpect(t, "plain project target", global, mode, wfGlobalBuiltin, wfPlainFallback)

	// With Git absent the same folder must still classify as plain through
	// the bounded filesystem classifier; drop the cached plain identity so
	// the answer cannot be the earlier probe's.
	restoreGit := workflowModeWithoutGit(t)
	defer restoreGit()
	wsstate.ForgetPlainRoot(f.project)
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "?scope=builtin&worktree="+worktree)
	workflowModeExpect(t, "plain without git", global, mode, wfGlobalBuiltin, wfPlainFallback)
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "")
	workflowModeExpect(t, "context-free without git", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)
	restoreGit()

	// Explicit global vanilla in the plain folder: not a fallback.
	workflowModeExpectStatus(t, "set global vanilla", workflowModeMutate(t, f.d, "set",
		`{"scope":"global","key":"workflow.mode","value":"vanilla"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "?scope=builtin&worktree="+worktree)
	workflowModeExpect(t, "explicit vanilla plain", global, mode,
		wfModeGlobalWire{ConfiguredMode: "vanilla", SourceScope: "global"},
		wfModeWorkspaceWire{ConfiguredMode: "vanilla", EffectiveMode: "vanilla", SourceScope: "global", Fallback: false, FallbackReason: ""})
	workflowModeExpectStatus(t, "reset global", workflowModeMutate(t, f.d, "reset",
		`{"scope":"global","key":"workflow.mode"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "?scope=builtin&worktree="+worktree)
	workflowModeExpect(t, "plain after global reset", global, mode, wfGlobalBuiltin, wfPlainFallback)

	// `git init` promotes the folder: the remembered plain identity notices
	// the new .git entry and the fallback clears everywhere it applied.
	workflowModeGitInit(t, f.project)
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "?scope=builtin&worktree="+worktree)
	workflowModeExpect(t, "git default", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, "?scope=project&target="+workspace)
	workflowModeExpect(t, "git project target", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)
}

// Toggling workflow.mode across global, project and session layers in one
// fixture never sticks: each reset falls back to the layer below, the global
// object stays independent of workspace/session winners, and direct repo
// writes stay blocked.
func TestWorkflowModeToggleResetAcrossLayers(t *testing.T) {
	backend, _ := workflowModeTestBackend(t)
	f := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	workflowModeGitInit(t, f.project)
	worktree := settingsID("worktree", f.project)
	workspace := settingsID("workspace", f.project)
	sessionQuery := "?scope=session&target=boardsession&worktree=" + worktree + "&session=boardsession"
	plainQuery := "?scope=builtin&worktree=" + worktree

	vanillaGlobal := wfModeGlobalWire{ConfiguredMode: "vanilla", SourceScope: "global"}
	vanillaFromGlobal := wfModeWorkspaceWire{ConfiguredMode: "vanilla", EffectiveMode: "vanilla", SourceScope: "global"}
	wsflowFromProject := wfModeWorkspaceWire{ConfiguredMode: "wsflow", EffectiveMode: "wsflow", SourceScope: "project"}
	vanillaFromSession := wfModeWorkspaceWire{ConfiguredMode: "vanilla", EffectiveMode: "vanilla", SourceScope: "session"}

	global, mode := workflowModeSnapshotViaHTTP(t, f.d, sessionQuery)
	workflowModeExpect(t, "initial session", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)

	// Global vanilla wins everywhere except the global object keeps its own
	// scope label.
	workflowModeExpectStatus(t, "set global vanilla", workflowModeMutate(t, f.d, "set",
		`{"scope":"global","key":"workflow.mode","value":"vanilla"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, plainQuery)
	workflowModeExpect(t, "global vanilla", global, mode, vanillaGlobal, vanillaFromGlobal)

	// Project wsflow outranks global for the workspace; the global object is
	// untouched by the project win.
	workflowModeExpectStatus(t, "set project wsflow", workflowModeMutate(t, f.d, "set",
		`{"scope":"project","target":"`+workspace+`","key":"workflow.mode","value":"wsflow"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, plainQuery)
	workflowModeExpect(t, "project wsflow over global", global, mode, vanillaGlobal, wsflowFromProject)

	// Session vanilla outranks project for that session only: the same
	// fixture without the session context still resolves project wsflow.
	workflowModeExpectStatus(t, "set session vanilla", workflowModeMutate(t, f.d, "set",
		`{"scope":"session","target":"boardsession","context":{"worktree":"`+worktree+`","session":"boardsession"},"key":"workflow.mode","value":"vanilla"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, sessionQuery)
	workflowModeExpect(t, "session vanilla", global, mode, vanillaGlobal, vanillaFromSession)
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, plainQuery)
	workflowModeExpect(t, "session write does not leak", global, mode, vanillaGlobal, wsflowFromProject)

	// Each reset peels exactly one layer, with no stale state left behind.
	workflowModeExpectStatus(t, "reset session", workflowModeMutate(t, f.d, "reset",
		`{"scope":"session","target":"boardsession","context":{"worktree":"`+worktree+`","session":"boardsession"},"key":"workflow.mode"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, sessionQuery)
	workflowModeExpect(t, "session reset to project", global, mode, vanillaGlobal, wsflowFromProject)

	workflowModeExpectStatus(t, "reset project", workflowModeMutate(t, f.d, "reset",
		`{"scope":"project","target":"`+workspace+`","key":"workflow.mode"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, sessionQuery)
	workflowModeExpect(t, "project reset to global", global, mode, vanillaGlobal, vanillaFromGlobal)

	workflowModeExpectStatus(t, "reset global", workflowModeMutate(t, f.d, "reset",
		`{"scope":"global","key":"workflow.mode"}`), http.StatusOK, "")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, sessionQuery)
	workflowModeExpect(t, "global reset to builtin", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)

	// Invalid values are rejected at both layers without changing state.
	workflowModeExpectStatus(t, "invalid global", workflowModeMutate(t, f.d, "set",
		`{"scope":"global","key":"workflow.mode","value":"bogus"}`), http.StatusBadRequest, "invalid_request")
	workflowModeExpectStatus(t, "invalid session", workflowModeMutate(t, f.d, "set",
		`{"scope":"session","target":"boardsession","context":{"worktree":"`+worktree+`","session":"boardsession"},"key":"workflow.mode","value":"bogus"}`), http.StatusBadRequest, "invalid_request")
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, sessionQuery)
	workflowModeExpect(t, "invalid writes changed nothing", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)

	// Repo scope is proposal-gated: direct set and reset are both refused
	// before any catalog write, and no repo config file appears.
	repoBody := `{"scope":"repo","target":"` + worktree + `","key":"workflow.mode","value":"vanilla"}`
	workflowModeExpectStatus(t, "direct repo set", workflowModeMutate(t, f.d, "set", repoBody),
		http.StatusConflict, "scope_unsupported")
	workflowModeExpectStatus(t, "direct repo reset", workflowModeMutate(t, f.d, "reset",
		`{"scope":"repo","target":"`+worktree+`","key":"workflow.mode"}`), http.StatusConflict, "scope_unsupported")
	repoPath, _ := wsconfig.RepoPath(wsconfig.Options{RepoRoot: f.project})
	if _, err := os.Stat(filepath.Dir(repoPath)); !os.IsNotExist(err) {
		t.Fatalf("direct repo writes touched the repo config directory: %v", err)
	}
	global, mode = workflowModeSnapshotViaHTTP(t, f.d, sessionQuery)
	workflowModeExpect(t, "repo refusal changed nothing", global, mode, wfGlobalBuiltin, wfBuiltinWSFlow)
}

// Repo-scope changes go through the proposal flow only: an invalid proposal
// is rejected with nothing delivered, and a valid one is delivered exactly
// once to the active lead without writing the repo config.
func TestWorkflowModeSettingsProposalRepoGate(t *testing.T) {
	backend, _ := workflowModeTestBackend(t)
	f := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	worktree := settingsID("worktree", f.project)
	store := (wsmailbox.Paths{State: wsstate.Options{CacheHome: filepath.Dir(f.dir)}}).Store()
	queueLen := func(replyID string) int {
		t.Helper()
		mail, err := store.ReplyQueue(replyID)
		if err != nil {
			t.Fatal(err)
		}
		return len(mail)
	}

	proposal := func(body string) *httptest.ResponseRecorder {
		return settingsRequest(t, f.d, http.MethodPost, "/api/config/proposal", body, transferOwnOrigin)
	}
	workflowModeExpectStatus(t, "invalid proposal", proposal(
		`{"target":"`+worktree+`","operations":[{"action":"set","key":"workflow.mode","value":"bogus"}]}`),
		http.StatusBadRequest, "invalid_request")
	if got := queueLen("boardsession") + queueLen("livesession"); got != 0 {
		t.Fatalf("invalid proposal delivered %d messages, want 0", got)
	}

	valid := `{"target":"` + worktree + `","operations":[{"action":"set","key":"workflow.mode","value":"vanilla"}]}`
	got := proposal(valid)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"delivered":true`) {
		t.Fatalf("valid proposal = %d %s", got.Code, got.Body)
	}
	if winner, other := queueLen("boardsession"), queueLen("livesession"); winner != 1 || other != 0 {
		t.Fatalf("proposal mail boardsession=%d livesession=%d, want delivery only to the active lead", winner, other)
	}
	mail, err := store.ReplyQueue("boardsession")
	if err != nil || len(mail) != 1 {
		t.Fatalf("winner mail = %v, %v", mail, err)
	}
	// Decode the delivered message as wire JSON, not the server's types.
	var message struct {
		Target     string `json:"target"`
		Path       string `json:"path"`
		Request    string `json:"request"`
		Operations []struct {
			Key    string          `json:"key"`
			Action string          `json:"action"`
			Value  json.RawMessage `json:"value"`
		} `json:"operations"`
	}
	if err := json.Unmarshal([]byte(mail[0].Content), &message); err != nil {
		t.Fatal(err)
	}
	repoPath, _ := wsconfig.RepoPath(wsconfig.Options{RepoRoot: f.project})
	var proposedValue string
	if len(message.Operations) == 1 {
		_ = json.Unmarshal(message.Operations[0].Value, &proposedValue)
	}
	if message.Target != worktree || message.Path != repoPath || message.Request == "" ||
		len(message.Operations) != 1 || message.Operations[0].Key != wsconfig.ItemWorkflowMode ||
		message.Operations[0].Action != "set" || proposedValue != "vanilla" {
		t.Fatalf("proposal message = %+v value=%q, want one workflow.mode=vanilla set for %s at %s",
			message, proposedValue, worktree, repoPath)
	}
	if _, err := os.Stat(filepath.Dir(repoPath)); !os.IsNotExist(err) {
		t.Fatalf("proposal wrote the repo config directory: %v", err)
	}
	// Delivery is not application: the resolved mode is unchanged.
	global, mode := workflowModeSnapshotViaHTTP(t, f.d, "?scope=builtin&worktree="+worktree)
	workflowModeExpect(t, "after proposal", global, mode, wfGlobalBuiltin, wfPlainFallback)
}

// workflowPreferSubagentSnapshotViaHTTP GETs the real snapshot route and
// returns its workspace_workflow_prefer_subagent wire field, requiring a JSON
// string that is exactly "on" or "off".
func workflowPreferSubagentSnapshotViaHTTP(t *testing.T, d *Daemon, query string) string {
	t.Helper()
	got := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot"+query, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("snapshot %q = %d %s", query, got.Code, got.Body)
	}
	if strings.Contains(got.Body.String(), workflowModeSecretKey) {
		t.Fatalf("snapshot %q exposed the session key", query)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(got.Body.Bytes(), &top); err != nil {
		t.Fatal(err)
	}
	raw, ok := top["workspace_workflow_prefer_subagent"]
	if !ok {
		t.Fatalf("snapshot %q has no workspace_workflow_prefer_subagent field", query)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("snapshot %q workspace_workflow_prefer_subagent = %s, want a JSON string: %v", query, raw, err)
	}
	if value != "on" && value != "off" {
		t.Fatalf("snapshot %q workspace_workflow_prefer_subagent = %q, want on or off", query, value)
	}
	return value
}

// The workspace snapshot field carries the effective non-session
// workflow.prefer_subagent: project > repo > global > builtin on. A session
// override never reaches it, even on a session snapshot of that session,
// and each removed layer falls back to the next one.
func TestWorkflowPreferSubagentWorkspaceSnapshot(t *testing.T) {
	backend, store := workflowModeTestBackend(t)
	f := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	workflowModeGitInit(t, f.project)
	worktree := settingsID("worktree", f.project)
	workspace := settingsID("workspace", f.project)
	sessionQuery := "?scope=session&target=boardsession&worktree=" + worktree + "&session=boardsession"
	worktreeQuery := "?scope=builtin&worktree=" + worktree
	projectQuery := "?scope=project&target=" + workspace
	repoPath, _ := wsconfig.RepoPath(wsconfig.Options{RepoRoot: f.project})
	key := wsconfig.ItemWorkflowPreferSubagent
	expect := func(label, want string, queries ...string) {
		t.Helper()
		for _, query := range queries {
			if got := workflowPreferSubagentSnapshotViaHTTP(t, f.d, query); got != want {
				t.Fatalf("%s: snapshot %q workspace_workflow_prefer_subagent = %q, want %q", label, query, got, want)
			}
		}
	}
	writeRepo := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(repoPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(repoPath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(repoPath)
	}

	expect("builtin", "on", "", sessionQuery, worktreeQuery, projectQuery)

	workflowModeExpectStatus(t, "set global off", workflowModeMutate(t, f.d, "set",
		`{"scope":"global","key":"`+key+`","value":"off"}`), http.StatusOK, "")
	expect("global off", "off", "", sessionQuery, worktreeQuery, projectQuery)

	// The committed repo layer outranks global wherever the workspace is
	// known; a context-free snapshot has no repo layer.
	writeRepo(`{"overrides":{"` + key + `":"on"}}` + "\n")
	expect("repo on over global off", "on", sessionQuery, worktreeQuery)
	expect("context-free ignores repo", "off", "")

	workflowModeExpectStatus(t, "set project off", workflowModeMutate(t, f.d, "set",
		`{"scope":"project","target":"`+workspace+`","key":"`+key+`","value":"off"}`), http.StatusOK, "")
	expect("project off over repo on", "off", sessionQuery, worktreeQuery, projectQuery)

	// A session override is stored, yet the workspace field still answers
	// from the file layers, even on that session's own snapshot.
	workflowModeExpectStatus(t, "set session on", workflowModeMutate(t, f.d, "set",
		`{"scope":"session","target":"boardsession","context":{"worktree":"`+worktree+`","session":"boardsession"},"key":"`+key+`","value":"on"}`), http.StatusOK, "")
	if got := store.effectiveFor("boardsession")[key]; got != "on" {
		t.Fatalf("session override = %q, want on", got)
	}
	expect("session override ignored", "off", sessionQuery, worktreeQuery)

	workflowModeExpectStatus(t, "reset project", workflowModeMutate(t, f.d, "reset",
		`{"scope":"project","target":"`+workspace+`","key":"`+key+`"}`), http.StatusOK, "")
	expect("project reset falls back to repo", "on", sessionQuery, worktreeQuery)

	if err := os.Remove(repoPath); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(repoPath)
	expect("repo removal falls back to global", "off", sessionQuery, worktreeQuery)

	workflowModeExpectStatus(t, "reset global", workflowModeMutate(t, f.d, "reset",
		`{"scope":"global","key":"`+key+`"}`), http.StatusOK, "")
	expect("global reset falls back to builtin", "on", "", sessionQuery, worktreeQuery, projectQuery)
}
