package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const harnessTiersPath = "/api/config/harness-tiers"

const harnessTiersResetSlots = `"slots":{"small":{"action":"reset"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}`

func harnessTiersDaemon(t *testing.T) (*Daemon, *ConfigBackend) {
	t.Helper()
	backend := settingsTestBackend(t)
	d := authFixture(t)
	d.config = backend
	return d, backend
}

func postHarnessTiers(t *testing.T, d *Daemon, body, origin string) *httptest.ResponseRecorder {
	t.Helper()
	return settingsRequest(t, d, http.MethodPost, harnessTiersPath, body, origin)
}

func decodeHarnessTiersResponse(t *testing.T, got *httptest.ResponseRecorder) harnessTiersResponse {
	t.Helper()
	var resp harnessTiersResponse
	if err := json.Unmarshal(got.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not a harness-tiers result: %v (%s)", err, got.Body)
	}
	return resp
}

func checkHarnessTiersSlot(t *testing.T, resp harnessTiersResponse, tier string, wantStored *wsconfig.AgentTier, wantResolved wsconfig.AgentTier) {
	t.Helper()
	slot, ok := resp.Slots[tier]
	if !ok {
		t.Fatalf("response missing slot %q: %+v", tier, resp.Slots)
	}
	if wantStored == nil {
		if slot.Stored != nil {
			t.Fatalf("slot %s stored = %+v, want null (reset)", tier, *slot.Stored)
		}
	} else if slot.Stored == nil || *slot.Stored != *wantStored {
		t.Fatalf("slot %s stored = %+v, want %+v", tier, slot.Stored, *wantStored)
	}
	if slot.Resolved != wantResolved {
		t.Fatalf("slot %s resolved = %+v, want %+v", tier, slot.Resolved, wantResolved)
	}
}

func harnessTiersGlobalFile(t *testing.T, backend *ConfigBackend) (string, []byte) {
	t.Helper()
	path, err := wsconfig.GlobalPath(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, content
}

func harnessTiersGlobalLeaf(t *testing.T, backend *ConfigBackend, tier, harness string) (wsconfig.AgentTier, bool) {
	t.Helper()
	files, err := wsconfig.FileLayers(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	leaf, ok := files[wsconfig.ScopeGlobal].Agents.ModelAliases[tier][harness]
	return leaf, ok
}

func TestHarnessTiersGlobalMixedSetResetResponseEvidence(t *testing.T) {
	d, backend := harnessTiersDaemon(t)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(backend.Options, "small", "claude", "global-small-old", "claude", "high"); err != nil {
		t.Fatal(err)
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(backend.Options, "large", "claude", "global-large-old", "claude", "low"); err != nil {
		t.Fatal(err)
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(backend.Options, "small", "agy", "keep-agy-small", "agy", "low"); err != nil {
		t.Fatal(err)
	}

	body := `{"scope":"global","context":{"worktree":"","session":""},"harness":" CLAUDE ",` +
		`"slots":{"small":{"action":"set","model":"ht-small-new","effort":"low"},` +
		`"medium":{"action":"reset"},` +
		`"large":{"action":"set","effort":"xhigh"},` +
		`"xlarge":{"action":"set","backend":" Claude ","model":"ht-xl-new"}}}`
	got := postHarnessTiers(t, d, body, transferOwnOrigin)
	if got.Code != http.StatusOK {
		t.Fatalf("harness-tiers = %d %s", got.Code, got.Body)
	}
	resp := decodeHarnessTiersResponse(t, got)
	if resp.Scope != wsconfig.ScopeGlobal || resp.Target != "" || resp.Context != (configContext{}) {
		t.Fatalf("response selection = %+v, want global with empty target/context", resp.configSelection)
	}
	if resp.Harness != "claude" {
		t.Fatalf("response harness = %q, want canonical claude", resp.Harness)
	}
	if len(resp.Slots) != 4 {
		t.Fatalf("response slots = %d, want 4", len(resp.Slots))
	}
	checkHarnessTiersSlot(t, resp, "small",
		&wsconfig.AgentTier{Backend: "claude", Model: "ht-small-new", Effort: "low"},
		wsconfig.AgentTier{Backend: "claude", Model: "ht-small-new", Effort: "low"})
	// A reset stores null but resolves through the built-in defaults.
	checkHarnessTiersSlot(t, resp, "medium", nil,
		wsconfig.AgentTier{Backend: "claude", Model: "sonnet", Effort: "medium"})
	// An effort-only set seeds backend/model from the existing stored leaf.
	checkHarnessTiersSlot(t, resp, "large",
		&wsconfig.AgentTier{Backend: "claude", Model: "global-large-old", Effort: "xhigh"},
		wsconfig.AgentTier{Backend: "claude", Model: "global-large-old", Effort: "xhigh"})
	checkHarnessTiersSlot(t, resp, "xlarge",
		&wsconfig.AgentTier{Backend: "claude", Model: "ht-xl-new"},
		wsconfig.AgentTier{Backend: "claude", Model: "ht-xl-new"})

	if leaf, ok := harnessTiersGlobalLeaf(t, backend, "small", "claude"); !ok || leaf.Model != "ht-small-new" {
		t.Fatalf("persisted small/claude = %+v, %v", leaf, ok)
	}
	if leaf, ok := harnessTiersGlobalLeaf(t, backend, "small", "agy"); !ok || leaf.Model != "keep-agy-small" {
		t.Fatalf("unrelated small/agy leaf changed = %+v, %v", leaf, ok)
	}
}

func TestHarnessTiersProjectWerkProviderPreservation(t *testing.T) {
	d, backend := harnessTiersDaemon(t)
	root := settingsTestWorkspace(t, d)
	target := settingsID("workspace", root)
	if _, err := wsconfig.SetAgentTierValue(backend.Options, true, "small", "werk",
		wsconfig.AgentTier{Model: "global-werk-small", Effort: "low", Provider: "openai"}); err != nil {
		t.Fatal(err)
	}

	body := `{"scope":"project","target":"` + target + `","harness":"werk",` +
		`"slots":{"small":{"action":"set","model":"proj-werk-small","effort":"high"},` +
		`"medium":{"action":"set","model":"proj-werk-med","provider":""},` +
		`"large":{"action":"set","model":"proj-werk-large","provider":"local/desk-2"},` +
		`"xlarge":{"action":"reset"}}}`
	got := postHarnessTiers(t, d, body, transferOwnOrigin)
	if got.Code != http.StatusOK {
		t.Fatalf("project werk harness-tiers = %d %s", got.Code, got.Body)
	}
	resp := decodeHarnessTiersResponse(t, got)
	if resp.Scope != wsconfig.ScopeProject || resp.Target != target || resp.Harness != "werk" {
		t.Fatalf("response selection/harness = %+v %q", resp.configSelection, resp.Harness)
	}
	// Absent provider preserves the inherited global provider, even though
	// the model changed; it is never copied from another slot.
	checkHarnessTiersSlot(t, resp, "small",
		&wsconfig.AgentTier{Model: "proj-werk-small", Effort: "high", Provider: "openai"},
		wsconfig.AgentTier{Model: "proj-werk-small", Effort: "high", Provider: "openai"})
	// Present-but-empty provider is the explicit default representation.
	checkHarnessTiersSlot(t, resp, "medium",
		&wsconfig.AgentTier{Model: "proj-werk-med"},
		wsconfig.AgentTier{Model: "proj-werk-med", Provider: wsconfig.WerkDefaultProvider})
	checkHarnessTiersSlot(t, resp, "large",
		&wsconfig.AgentTier{Model: "proj-werk-large", Provider: "local/desk-2"},
		wsconfig.AgentTier{Model: "proj-werk-large", Provider: "local/desk-2"})
	checkHarnessTiersSlot(t, resp, "xlarge", nil, wsconfig.AgentTier{})

	projectOpts := backend.Options
	projectOpts.ProjectRoot = root
	stored, _, err := wsconfig.ReadStoredConfig(projectOpts, wsconfig.ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	if leaf := stored.Agents.ModelAliases["small"]["werk"]; leaf.Provider != "openai" || leaf.Model != "proj-werk-small" {
		t.Fatalf("persisted project small/werk = %+v", leaf)
	}
	if _, ok := stored.Agents.ModelAliases["xlarge"]["werk"]; ok {
		t.Fatalf("persisted project xlarge/werk present after reset: %+v", stored.Agents.ModelAliases["xlarge"])
	}
	if leaf, ok := harnessTiersGlobalLeaf(t, backend, "small", "werk"); !ok || leaf.Model != "global-werk-small" || leaf.Provider != "openai" {
		t.Fatalf("project write touched the global werk leaf = %+v, %v", leaf, ok)
	}
}

func TestHarnessTiersMalformedNoWrite(t *testing.T) {
	d, backend := harnessTiersDaemon(t)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(backend.Options, "small", "claude", "seed-small", "claude", "low"); err != nil {
		t.Fatal(err)
	}
	_, seed := harnessTiersGlobalFile(t, backend)

	valid := `{"scope":"global","harness":"claude",` + harnessTiersResetSlots + `}`
	oversize := `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","model":"` +
		strings.Repeat("a", 1<<20) + `"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`
	manySlots := `{"scope":"global","harness":"claude","slots":{`
	for i := 0; i < 16; i++ {
		if i > 0 {
			manySlots += ","
		}
		manySlots += `"slot` + string([]byte{byte('a' + i)}) + `":{"action":"reset"}`
	}
	manySlots += `}}`
	cases := []struct {
		name string
		body string
	}{
		{"unknown top field", `{"scope":"global","harness":"claude","bogus":"x",` + harnessTiersResetSlots + `}`},
		{"wrong-case top key", `{"Scope":"global","harness":"claude",` + harnessTiersResetSlots + `}`},
		{"wrong-case harness key", `{"scope":"global","Harness":"claude",` + harnessTiersResetSlots + `}`},
		{"duplicate top key", `{"scope":"global","scope":"global","harness":"claude",` + harnessTiersResetSlots + `}`},
		{"escaped duplicate top key", `{"scope":"global","sc\u006fpe":"global","harness":"claude",` + harnessTiersResetSlots + `}`},
		{"duplicate context key", `{"scope":"global","context":{"worktree":"","worktree":""},"harness":"claude",` + harnessTiersResetSlots + `}`},
		{"unknown context field", `{"scope":"global","context":{"bogus":""},"harness":"claude",` + harnessTiersResetSlots + `}`},
		{"null context", `{"scope":"global","context":null,"harness":"claude",` + harnessTiersResetSlots + `}`},
		{"null scope", `{"scope":null,"harness":"claude",` + harnessTiersResetSlots + `}`},
		{"null target", `{"scope":"global","target":null,"harness":"claude",` + harnessTiersResetSlots + `}`},
		{"null harness", `{"scope":"global","harness":null,` + harnessTiersResetSlots + `}`},
		{"missing harness", `{"scope":"global",` + harnessTiersResetSlots + `}`},
		{"numeric harness", `{"scope":"global","harness":7,` + harnessTiersResetSlots + `}`},
		{"retired pi harness", `{"scope":"global","harness":"pi",` + harnessTiersResetSlots + `}`},
		{"default harness", `{"scope":"global","harness":"default",` + harnessTiersResetSlots + `}`},
		{"extension harness", `{"scope":"global","harness":"custom-harness",` + harnessTiersResetSlots + `}`},
		{"empty harness", `{"scope":"global","harness":"  ",` + harnessTiersResetSlots + `}`},
		{"null slots", `{"scope":"global","harness":"claude","slots":null}`},
		{"array slots", `{"scope":"global","harness":"claude","slots":[]}`},
		{"missing slots field", `{"scope":"global","harness":"claude"}`},
		{"empty slots", `{"scope":"global","harness":"claude","slots":{}}`},
		{"missing slot", `{"scope":"global","harness":"claude","slots":{"small":{"action":"reset"},"medium":{"action":"reset"},"large":{"action":"reset"}}}`},
		{"unknown slot", `{"scope":"global","harness":"claude","slots":{"small":{"action":"reset"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"},"huge":{"action":"reset"}}}`},
		{"wrong-case slot name", `{"scope":"global","harness":"claude","slots":{"SMALL":{"action":"reset"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"duplicate slot escaped", `{"scope":"global","harness":"claude","slots":{"small":{"action":"reset"},"sm\u0061ll":{"action":"reset"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"null slot", `{"scope":"global","harness":"claude","slots":{"small":null,"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"wrong-case slot field", `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","Model":"x"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"duplicate slot field", `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","model":"a","model":"b"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"unknown slot field", `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","bogus":"x"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"null model", `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","model":null},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"null action", `{"scope":"global","harness":"claude","slots":{"small":{"action":null},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"boolean model", `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","model":true},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"missing action", `{"scope":"global","harness":"claude","slots":{"small":{"model":"x"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"unknown action", `{"scope":"global","harness":"claude","slots":{"small":{"action":"delete"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"reset with model", `{"scope":"global","harness":"claude","slots":{"small":{"action":"reset","model":"x"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"reset with empty provider field", `{"scope":"global","harness":"werk","slots":{"small":{"action":"reset","provider":""},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"backend mismatch", `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","backend":"codex","model":"x"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"non-werk provider", `{"scope":"global","harness":"claude","slots":{"small":{"action":"set","model":"x","provider":"openai"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`},
		{"trailing JSON", valid + ` {}`},
		{"trailing garbage", valid + ` x`},
		{"truncated", `{"scope":"global",`},
		{"empty body", ``},
		{"top-level array", `[]`},
		{"top-level null", `null`},
		{"oversize", oversize},
		{"trailing whitespace oversize", valid + strings.Repeat(" ", 1<<20)},
		{"many unknown slots", manySlots},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := postHarnessTiers(t, d, tc.body, transferOwnOrigin)
			if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), `"invalid_request"`) {
				t.Fatalf("malformed body = %d %s, want 400 invalid_request", got.Code, got.Body)
			}
			_, after := harnessTiersGlobalFile(t, backend)
			if string(after) != string(seed) {
				t.Fatalf("malformed body mutated the global config:\nbefore: %s\nafter: %s", seed, after)
			}
		})
	}
}

func TestHarnessTiersAuthMethodAndScopeFailures(t *testing.T) {
	d, backend := harnessTiersDaemon(t)
	root := settingsTestWorkspace(t, d)
	worktreeID := settingsID("worktree", root)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(backend.Options, "small", "claude", "seed-small", "claude", "low"); err != nil {
		t.Fatal(err)
	}
	_, seed := harnessTiersGlobalFile(t, backend)
	validGlobal := `{"scope":"global","harness":"claude",` + harnessTiersResetSlots + `}`

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		got := settingsRequest(t, d, method, harnessTiersPath, validGlobal, transferOwnOrigin)
		if got.Code != http.StatusMethodNotAllowed || !strings.Contains(got.Body.String(), `"method_not_allowed"`) {
			t.Fatalf("%s = %d %s, want 405 method_not_allowed", method, got.Code, got.Body)
		}
	}
	if got := postHarnessTiers(t, d, validGlobal, "http://evil.example"); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), `"forbidden"`) {
		t.Fatalf("evil origin = %d %s, want 403 forbidden", got.Code, got.Body)
	}
	if got := postHarnessTiers(t, d, validGlobal, ""); got.Code != http.StatusForbidden {
		t.Fatalf("originless = %d %s, want 403 forbidden", got.Code, got.Body)
	}

	cases := []struct {
		name, body, code string
		status           int
	}{
		{"builtin scope", `{"scope":"builtin","harness":"claude",` + harnessTiersResetSlots + `}`, "scope_unsupported", http.StatusConflict},
		{"repo scope", `{"scope":"repo","target":"` + worktreeID + `","harness":"claude",` + harnessTiersResetSlots + `}`, "scope_unsupported", http.StatusConflict},
		{"session scope unknown target", `{"scope":"session","target":"expired","context":{"worktree":"` + worktreeID + `","session":"expired"},"harness":"claude",` + harnessTiersResetSlots + `}`, "target_not_found", http.StatusNotFound},
		{"project without target", `{"scope":"project","harness":"claude",` + harnessTiersResetSlots + `}`, "target_not_found", http.StatusNotFound},
		{"project unknown target", `{"scope":"project","target":"missing-workspace","harness":"claude",` + harnessTiersResetSlots + `}`, "target_not_found", http.StatusNotFound},
		{"global with target", `{"scope":"global","target":"anything","harness":"claude",` + harnessTiersResetSlots + `}`, "invalid_request", http.StatusBadRequest},
		{"unknown scope", `{"scope":"missing","harness":"claude",` + harnessTiersResetSlots + `}`, "invalid_request", http.StatusBadRequest},
		{"missing scope", `{"harness":"claude",` + harnessTiersResetSlots + `}`, "invalid_request", http.StatusBadRequest},
		{"unknown context worktree", `{"scope":"global","context":{"worktree":"missing"},"harness":"claude",` + harnessTiersResetSlots + `}`, "invalid_context", http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := postHarnessTiers(t, d, tc.body, transferOwnOrigin)
			if got.Code != tc.status || !strings.Contains(got.Body.String(), `"`+tc.code+`"`) {
				t.Fatalf("%s = %d %s, want %d %s", tc.name, got.Code, got.Body, tc.status, tc.code)
			}
			_, after := harnessTiersGlobalFile(t, backend)
			if string(after) != string(seed) {
				t.Fatalf("%s mutated the global config", tc.name)
			}
		})
	}
}

func TestHarnessTiersLegacyCoexistence(t *testing.T) {
	d, backend := harnessTiersDaemon(t)
	body := `{"scope":"global","harness":"codex","slots":{"small":{"action":"set","model":"ht-codex-small"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`
	if got := postHarnessTiers(t, d, body, transferOwnOrigin); got.Code != http.StatusOK {
		t.Fatalf("harness-tiers = %d %s", got.Code, got.Body)
	}
	if leaf, ok := harnessTiersGlobalLeaf(t, backend, "small", "codex"); !ok || leaf.Model != "ht-codex-small" {
		t.Fatalf("atomic small/codex = %+v, %v", leaf, ok)
	}

	setBody := `{"scope":"global","key":"agents.tier","selectors":{"tier":"small","harness":"codex"},"value":{"backend":"codex","model":"legacy-codex-small"}}`
	if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", setBody, transferOwnOrigin); got.Code != http.StatusOK {
		t.Fatalf("legacy set = %d %s", got.Code, got.Body)
	}
	if leaf, ok := harnessTiersGlobalLeaf(t, backend, "small", "codex"); !ok || leaf.Model != "legacy-codex-small" {
		t.Fatalf("legacy small/codex = %+v, %v", leaf, ok)
	}
	resetBody := `{"scope":"global","key":"agents.tier","selectors":{"tier":"small","harness":"codex"}}`
	if got := settingsRequest(t, d, http.MethodPost, "/api/config/reset", resetBody, transferOwnOrigin); got.Code != http.StatusOK {
		t.Fatalf("legacy reset = %d %s", got.Code, got.Body)
	}
	if _, ok := harnessTiersGlobalLeaf(t, backend, "small", "codex"); ok {
		t.Fatal("legacy reset left the small/codex leaf")
	}

	again := `{"scope":"global","harness":"codex","slots":{"small":{"action":"set","model":"ht-codex-again"},"medium":{"action":"reset"},"large":{"action":"reset"},"xlarge":{"action":"reset"}}}`
	if got := postHarnessTiers(t, d, again, transferOwnOrigin); got.Code != http.StatusOK {
		t.Fatalf("harness-tiers again = %d %s", got.Code, got.Body)
	}
	if leaf, ok := harnessTiersGlobalLeaf(t, backend, "small", "codex"); !ok || leaf.Model != "ht-codex-again" {
		t.Fatalf("atomic-again small/codex = %+v, %v", leaf, ok)
	}
}

func TestHarnessTiersLoadErrorIs500(t *testing.T) {
	d, backend := harnessTiersDaemon(t)
	path, err := wsconfig.GlobalPath(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"agents":`), 0o600); err != nil {
		t.Fatal(err)
	}
	body := `{"scope":"global","harness":"claude",` + harnessTiersResetSlots + `}`
	got := postHarnessTiers(t, d, body, transferOwnOrigin)
	if got.Code != http.StatusInternalServerError || !strings.Contains(got.Body.String(), `"config_error"`) {
		t.Fatalf("corrupt global config = %d %s, want 500 config_error", got.Code, got.Body)
	}
}

func TestHarnessTiersValidSessionScopeIs409NoWrite(t *testing.T) {
	backend := settingsTestBackend(t)
	fixture := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	d := fixture.d
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(backend.Options, "small", "claude", "seed-small", "claude", "low"); err != nil {
		t.Fatal(err)
	}
	_, seed := harnessTiersGlobalFile(t, backend)
	worktree := settingsID("worktree", fixture.project)
	body := `{"scope":"session","target":"boardsession","context":{"worktree":"` + worktree + `","session":"boardsession"},"harness":"claude",` + harnessTiersResetSlots + `}`
	got := postHarnessTiers(t, d, body, transferOwnOrigin)
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), `"scope_unsupported"`) {
		t.Fatalf("valid session scope = %d %s, want 409 scope_unsupported", got.Code, got.Body)
	}
	_, after := harnessTiersGlobalFile(t, backend)
	if string(after) != string(seed) {
		t.Fatalf("session-scope rejection mutated the global config:\nbefore: %s\nafter: %s", seed, after)
	}
}
