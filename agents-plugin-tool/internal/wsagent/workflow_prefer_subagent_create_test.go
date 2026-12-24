package wsagent

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func TestWorkflowPreferSubagentHTTPCreateValidation(t *testing.T) {
	t.Parallel()
	h, keys := newWorkflowModeCreateHarness(t, true)
	h.start()

	clone := func(base map[string]any) map[string]any {
		out := make(map[string]any, len(base)+2)
		for k, v := range base {
			out[k] = v
		}
		return out
	}

	targets := []struct {
		name string
		path string
		base map[string]any
	}{
		{"native", "/agents/leads", map[string]any{"root": h.root, "harness": BackendClaude}},
		{"permission", "/agents/leads/permission", map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "read-only"}},
	}

	for _, target := range targets {
		t.Run(target.name, func(t *testing.T) {
			post := func(body map[string]any) reply {
				t.Helper()
				return h.route(localBrowser, http.MethodPost, target.path, body)
			}

			// Omitted and "" create no session override (cascade inheritance).
			for _, tc := range []struct {
				name string
				set  bool
			}{{"omitted", false}, {"empty", true}} {
				body := clone(target.base)
				if tc.set {
					body["workflow_prefer_subagent"] = ""
				}
				res := post(body)
				if res.status != http.StatusCreated {
					t.Fatalf("%s = %d %s, want 201", tc.name, res.status, res.body)
				}
				st := decodeState(t, res)
				if v, ok := keys.hasOverride(h.record(st.ID).WSKey, wsconfig.ItemWorkflowPreferSubagent); ok {
					t.Fatalf("%s wrote session override %q", tc.name, v)
				}
			}

			// Exact "on" and "off" persist as the new lead's session override.
			for _, value := range []string{"on", "off"} {
				body := clone(target.base)
				body["workflow_prefer_subagent"] = value
				res := post(body)
				if res.status != http.StatusCreated {
					t.Fatalf("%q = %d %s, want 201", value, res.status, res.body)
				}
				st := decodeState(t, res)
				if v, ok := keys.hasOverride(h.record(st.ID).WSKey, wsconfig.ItemWorkflowPreferSubagent); !ok || v != value {
					t.Fatalf("%q override = (%q, %v), want (%q, true)", value, v, ok, value)
				}
				if v, ok := keys.hasOverride(h.record(st.ID).WSKey, wsconfig.ItemWorkflowMode); ok {
					t.Fatalf("%q also wrote workflow_mode override %q", value, v)
				}
			}

			// null, non-strings, and non-exact strings fail HTTP 400 before any
			// side effect, even when a valid workflow_mode rides along.
			beforeList, beforeKeys := len(h.runner.List()), h.keys.n
			beforeOverrides := len(keys.overrides)
			invalids := []any{nil, true, false, 0, 42, []any{}, []any{"on"}, map[string]any{"value": "on"}, "ON", "On", "OFF", " on", "on ", "\ton", "o n", "yes", "true", "1", "default", "unset"}
			for _, withMode := range []bool{false, true} {
				for _, invalid := range invalids {
					body := clone(target.base)
					body["workflow_prefer_subagent"] = invalid
					if withMode {
						body["workflow_mode"] = "vanilla"
					}
					res := post(body)
					if res.status != http.StatusBadRequest {
						t.Fatalf("invalid %#v (workflow_mode=%v) = %d %s, want 400", invalid, withMode, res.status, res.body)
					}
				}
			}
			if len(h.runner.List()) != beforeList || h.keys.n != beforeKeys {
				t.Fatalf("invalid requests had side effects (list %d->%d, keys %d->%d)", beforeList, len(h.runner.List()), beforeKeys, h.keys.n)
			}
			keys.mu.Lock()
			afterOverrides := len(keys.overrides)
			keys.mu.Unlock()
			if afterOverrides != beforeOverrides {
				t.Fatalf("invalid requests wrote overrides (%d->%d)", beforeOverrides, afterOverrides)
			}
		})
	}

	// Direct callers get the same exact-value check, and companion and hire
	// leads reject the override.
	for _, opts := range []LeadOptions{
		{WorkflowPreferSubagent: "ON"},
		{WorkflowPreferSubagent: " off"},
		{WorkflowPreferSubagent: "maybe"},
		{CompanionRole: "director", WorkflowPreferSubagent: "off"},
		{HireRequestID: "req-1", WorkflowPreferSubagent: "on"},
	} {
		beforeKeys := h.keys.n
		if _, err := h.runner.CreateLead(BackendClaude, h.root, opts); requestStatus(err) != http.StatusBadRequest {
			t.Fatalf("CreateLead(%+v) err = %d (%v), want 400", opts, requestStatus(err), err)
		}
		if h.keys.n != beforeKeys {
			t.Fatalf("CreateLead(%+v) minted a key before rejecting", opts)
		}
	}
}

func TestWorkflowPreferSubagentCoexistsWithWorkflowModeBeforeManualLoad(t *testing.T) {
	t.Parallel()
	h, keys := newWorkflowModeCreateHarness(t, true)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")

	var mu sync.Mutex
	seen := map[string]string{}
	h.opts.LeadManualWithMode = func(_, _, key string, mode wsflowmode.ModeID) (string, error) {
		v, ok := keys.GetOverride(key, wsconfig.ItemWorkflowPreferSubagent)
		if !ok {
			v = "<unset>"
		}
		mu.Lock()
		seen[key] = string(mode) + "/" + v
		mu.Unlock()
		return "MANUAL", nil
	}
	h.start()

	res := h.route(localBrowser, http.MethodPost, "/agents/leads", map[string]any{
		"root":                     h.root,
		"harness":                  BackendClaude,
		"workflow_mode":            "vanilla",
		"workflow_prefer_subagent": "off",
	})
	if res.status != http.StatusCreated {
		t.Fatalf("both options = %d %s, want 201", res.status, res.body)
	}
	both := decodeState(t, res).ID
	plain := h.lead(BackendClaude, LeadOptions{}).ID
	bothKey, plainKey := h.record(both).WSKey, h.record(plain).WSKey
	if v, ok := keys.hasOverride(bothKey, wsconfig.ItemWorkflowMode); !ok || v != "vanilla" {
		t.Fatalf("workflow_mode override = (%q, %v), want (\"vanilla\", true)", v, ok)
	}
	if v, ok := keys.hasOverride(bothKey, wsconfig.ItemWorkflowPreferSubagent); !ok || v != "off" {
		t.Fatalf("workflow_prefer_subagent override = (%q, %v), want (\"off\", true)", v, ok)
	}

	h.send(both, "one")
	h.send(plain, "two")
	eventually(t, "both leads loaded their manual", func() bool {
		mu.Lock()
		defer mu.Unlock()
		_, a := seen[bothKey]
		_, b := seen[plainKey]
		return a && b
	})
	mu.Lock()
	gotBoth, gotPlain := seen[bothKey], seen[plainKey]
	mu.Unlock()
	if gotBoth != "vanilla/off" {
		t.Fatalf("manual load for both-options lead saw %q, want vanilla/off", gotBoth)
	}
	if gotPlain != "wsflow/<unset>" {
		t.Fatalf("manual load for sibling lead saw %q, want wsflow/<unset>", gotPlain)
	}
}

func TestWorkflowPreferSubagentCreateLeadRollback(t *testing.T) {
	t.Parallel()
	failLabel := func(h *leadHarness) {
		h.runner.SetLeadLabelInitializer(func(_, _ string, _ map[string]struct{}) (string, error) {
			return "", errors.New("label store down")
		}, nil)
	}
	countKey := func(list []string, key string) int {
		n := 0
		for _, v := range list {
			if v == key {
				n++
			}
		}
		return n
	}

	t.Run("fresh key later failure removes both overrides and deletes key once", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		h.start()
		failLabel(h)

		if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WorkflowMode: "vanilla", WorkflowPreferSubagent: "off"}); err == nil {
			t.Fatal("expected CreateLead to fail")
		}
		deleted := keys.deleted()
		if len(deleted) != 1 {
			t.Fatalf("deletedKeys = %v, want exactly one fresh key deletion", deleted)
		}
		key := deleted[0]
		dels := keys.overrideDeletes()
		if countKey(dels, key+"|"+wsconfig.ItemWorkflowMode) != 1 || countKey(dels, key+"|"+wsconfig.ItemWorkflowPreferSubagent) != 1 {
			t.Fatalf("override deletes = %v, want one per item", dels)
		}
		for _, item := range []string{wsconfig.ItemWorkflowMode, wsconfig.ItemWorkflowPreferSubagent} {
			if v, ok := keys.hasOverride(key, item); ok {
				t.Fatalf("%s override survived rollback: %q", item, v)
			}
		}
	})

	t.Run("fresh key later failure with prefer_subagent only", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		h.start()
		failLabel(h)

		if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WorkflowPreferSubagent: "on"}); err == nil {
			t.Fatal("expected CreateLead to fail")
		}
		deleted := keys.deleted()
		if len(deleted) != 1 {
			t.Fatalf("deletedKeys = %v, want 1", deleted)
		}
		if dels := keys.overrideDeletes(); !slices.Equal(dels, []string{deleted[0] + "|" + wsconfig.ItemWorkflowPreferSubagent}) {
			t.Fatalf("override deletes = %v, want only prefer_subagent", dels)
		}
	})

	t.Run("fresh key second write failure removes first override and deletes key once", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		keys.setErr = errors.New("override store unavailable")
		keys.setErrItem = wsconfig.ItemWorkflowPreferSubagent
		h.start()

		_, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WorkflowMode: "vanilla", WorkflowPreferSubagent: "off"})
		if err == nil || !strings.Contains(err.Error(), "persist workflow_prefer_subagent override") {
			t.Fatalf("CreateLead err = %v, want persist workflow_prefer_subagent failure", err)
		}
		deleted := keys.deleted()
		if len(deleted) != 1 {
			t.Fatalf("deletedKeys = %v, want exactly one fresh key deletion", deleted)
		}
		if dels := keys.overrideDeletes(); !slices.Equal(dels, []string{deleted[0] + "|" + wsconfig.ItemWorkflowMode}) {
			t.Fatalf("override deletes = %v, want only the applied workflow_mode", dels)
		}
		if v, ok := keys.hasOverride(deleted[0], wsconfig.ItemWorkflowMode); ok {
			t.Fatalf("workflow_mode override survived second-write failure: %q", v)
		}
	})

	t.Run("preallocated key restores prior values and deletes fresh ones", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		h.start()
		const preKey = "preallocated-prefer-key-1"
		if err := keys.SetOverride(preKey, wsconfig.ItemWorkflowPreferSubagent, "on"); err != nil {
			t.Fatal(err)
		}
		failLabel(h)

		_, err := h.runner.create(LeadProfileClaude, h.root, &LeadOptions{
			WorkflowMode:           "vanilla",
			WorkflowPreferSubagent: "off",
			migrationSeed:          &migrationSeed{preallocatedKey: preKey, ensureLead: true},
		}, nil)
		if err == nil {
			t.Fatal("expected create to fail")
		}
		if len(keys.deleted()) != 0 {
			t.Fatalf("preallocated key was deleted: %v", keys.deleted())
		}
		if v, ok := keys.hasOverride(preKey, wsconfig.ItemWorkflowPreferSubagent); !ok || v != "on" {
			t.Fatalf("prior prefer_subagent = (%q, %v), want (\"on\", true)", v, ok)
		}
		if v, ok := keys.hasOverride(preKey, wsconfig.ItemWorkflowMode); ok {
			t.Fatalf("fresh workflow_mode override survived rollback: %q", v)
		}
	})

	t.Run("preallocated key second write failure restores first prior and keeps key", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		h.start()
		const preKey = "preallocated-prefer-key-2"
		if err := keys.SetOverride(preKey, wsconfig.ItemWorkflowMode, "wsflow"); err != nil {
			t.Fatal(err)
		}
		keys.setErr = errors.New("override store unavailable")
		keys.setErrItem = wsconfig.ItemWorkflowPreferSubagent

		_, err := h.runner.create(LeadProfileClaude, h.root, &LeadOptions{
			WorkflowMode:           "vanilla",
			WorkflowPreferSubagent: "off",
			migrationSeed:          &migrationSeed{preallocatedKey: preKey, ensureLead: true},
		}, nil)
		if err == nil || !strings.Contains(err.Error(), "persist workflow_prefer_subagent override") {
			t.Fatalf("create err = %v, want persist workflow_prefer_subagent failure", err)
		}
		if len(keys.deleted()) != 0 {
			t.Fatalf("preallocated key was deleted: %v", keys.deleted())
		}
		if v, ok := keys.hasOverride(preKey, wsconfig.ItemWorkflowMode); !ok || v != "wsflow" {
			t.Fatalf("prior workflow_mode = (%q, %v), want (\"wsflow\", true)", v, ok)
		}
		if v, ok := keys.hasOverride(preKey, wsconfig.ItemWorkflowPreferSubagent); ok {
			t.Fatalf("failed prefer_subagent write left %q", v)
		}
	})

	t.Run("missing session writer refuses before any write", func(t *testing.T) {
		h := permissionHarness(t)
		h.start()
		if h.runner.sessionConfigWriter() != nil {
			t.Fatal("precondition: base harness key stores must not write session overrides")
		}
		_, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WorkflowPreferSubagent: "off"})
		if requestStatus(err) != http.StatusBadRequest || !strings.Contains(err.Error(), "workflow_prefer_subagent requires a session-override-capable key store") {
			t.Fatalf("CreateLead err = %d (%v), want 400 store refusal", requestStatus(err), err)
		}
	})
}
