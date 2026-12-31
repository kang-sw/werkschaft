package wsagent

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
)

type workflowModeLeadKeys struct {
	*fakeLeadKeys
	mu          sync.Mutex
	overrides   map[string]map[string]string
	deletedKeys []string
	setErr      error
	// setErrItem limits setErr to SetOverride calls for this item when set.
	setErrItem string
	// deletedOverrides logs DeleteOverride calls as key+"|"+item.
	deletedOverrides []string
}

func newWorkflowModeLeadKeys(base *fakeLeadKeys) *workflowModeLeadKeys {
	return &workflowModeLeadKeys{
		fakeLeadKeys: base,
		overrides:    map[string]map[string]string{},
	}
}

func (k *workflowModeLeadKeys) GetOverride(key, item string) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	m := k.overrides[key]
	if m == nil {
		return "", false
	}
	v, ok := m[item]
	return v, ok
}

func (k *workflowModeLeadKeys) SetOverride(key, item, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.setErr != nil && (k.setErrItem == "" || k.setErrItem == item) {
		return k.setErr
	}
	if k.overrides[key] == nil {
		k.overrides[key] = map[string]string{}
	}
	k.overrides[key][item] = value
	return nil
}

func (k *workflowModeLeadKeys) DeleteOverride(key, item string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.deletedOverrides = append(k.deletedOverrides, key+"|"+item)
	if m := k.overrides[key]; m != nil {
		delete(m, item)
	}
	return nil
}

func (k *workflowModeLeadKeys) DeleteLeadKey(key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.deletedKeys = append(k.deletedKeys, key)
	delete(k.overrides, key)
	return nil
}

func (k *workflowModeLeadKeys) hasOverride(key, item string) (string, bool) {
	return k.GetOverride(key, item)
}

func (k *workflowModeLeadKeys) overrideDeletes() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.deletedOverrides)
}

func (k *workflowModeLeadKeys) deleted() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.deletedKeys)
}

func newWorkflowModeCreateHarness(t *testing.T, withGit bool) (*leadHarness, *workflowModeLeadKeys) {
	t.Helper()
	h := permissionHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.ApprovalCapabilities = BuiltinBackendRegistrations()[BackendClaude].ApprovalCapabilities
	h.opts.Backends[BackendClaude] = reg
	if withGit {
		initGitRepo(t, h.root)
	}
	keys := newWorkflowModeLeadKeys(h.keys)
	h.opts.LeadKeys = keys
	return h, keys
}

func TestWorkflowModeHTTPCreateValidation(t *testing.T) {
	t.Parallel()
	h, keys := newWorkflowModeCreateHarness(t, true)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")
	h.start()

	clone := func(base map[string]any) map[string]any {
		out := make(map[string]any, len(base)+1)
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

			// Omitted preserves workspace default inheritance (no session override).
			res := post(clone(target.base))
			if res.status != http.StatusCreated {
				t.Fatalf("omitted = %d %s, want 201", res.status, res.body)
			}
			omitted := decodeState(t, res)
			if v, ok := keys.hasOverride(h.record(omitted.ID).WSKey, wsconfig.ItemWorkflowMode); ok {
				t.Fatalf("omitted wrote session override %q", v)
			}

			// Empty string also preserves workspace default inheritance.
			body := clone(target.base)
			body["workflow_mode"] = ""
			res = post(body)
			if res.status != http.StatusCreated {
				t.Fatalf("empty = %d %s, want 201", res.status, res.body)
			}
			empty := decodeState(t, res)
			if v, ok := keys.hasOverride(h.record(empty.ID).WSKey, wsconfig.ItemWorkflowMode); ok {
				t.Fatalf("empty wrote session override %q", v)
			}

			// Explicit vanilla persists override and projects immediately pre-launch.
			body = clone(target.base)
			body["workflow_mode"] = "vanilla"
			res = post(body)
			if res.status != http.StatusCreated {
				t.Fatalf("vanilla = %d %s, want 201", res.status, res.body)
			}
			van := decodeState(t, res)
			if v, ok := keys.hasOverride(h.record(van.ID).WSKey, wsconfig.ItemWorkflowMode); !ok || v != "vanilla" {
				t.Fatalf("vanilla override = (%q, %v), want (\"vanilla\", true)", v, ok)
			}
			meta, ok := h.runner.SessionMeta(van.ID)
			if !ok || meta.WorkflowModeActive != "vanilla" || meta.WorkflowModeEffective != "vanilla" || !meta.WorkflowModeOverride || meta.WorkflowModeStale {
				t.Fatalf("pre-launch vanilla SessionMeta = %+v (ok=%v)", meta, ok)
			}

			// Explicit wsflow normalizes case/whitespace.
			body = clone(target.base)
			body["workflow_mode"] = "  WSFLOW  "
			res = post(body)
			if res.status != http.StatusCreated {
				t.Fatalf("normalized wsflow = %d %s, want 201", res.status, res.body)
			}
			ws := decodeState(t, res)
			if v, ok := keys.hasOverride(h.record(ws.ID).WSKey, wsconfig.ItemWorkflowMode); !ok || v != "wsflow" {
				t.Fatalf("normalized override = (%q, %v), want (\"wsflow\", true)", v, ok)
			}

			// Invalid values, null, and non-strings fail HTTP 400 with zero side effects.
			beforeList, beforeKeys := len(h.runner.List()), h.keys.n
			for _, invalid := range []any{nil, "bogus", true, 42, []any{}, map[string]any{"mode": "vanilla"}} {
				body := clone(target.base)
				body["workflow_mode"] = invalid
				res := post(body)
				if res.status != http.StatusBadRequest {
					t.Fatalf("invalid %#v = %d %s, want 400", invalid, res.status, res.body)
				}
			}
			if len(h.runner.List()) != beforeList || h.keys.n != beforeKeys {
				t.Fatalf("invalid requests had side effects (list %d->%d, keys %d->%d)", beforeList, len(h.runner.List()), beforeKeys, h.keys.n)
			}
		})
	}

	// Companion and hire leads reject workflow_mode.
	if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{CompanionRole: "director", WorkflowMode: "vanilla"}); requestStatus(err) != http.StatusBadRequest {
		t.Fatalf("companion workflow_mode err = %d (%v), want 400", requestStatus(err), err)
	}
	if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{HireRequestID: "req-1", WorkflowMode: "vanilla"}); requestStatus(err) != http.StatusBadRequest {
		t.Fatalf("hire workflow_mode err = %d (%v), want 400", requestStatus(err), err)
	}
}

func TestWorkflowModePlainFolderDirectAPIAllowsWSFlowFallback(t *testing.T) {
	t.Parallel()
	h, keys := newWorkflowModeCreateHarness(t, false)
	h.start()

	res := h.route(localBrowser, http.MethodPost, "/agents/leads", map[string]any{
		"root":          h.root,
		"harness":       BackendClaude,
		"workflow_mode": "wsflow",
	})
	if res.status != http.StatusCreated {
		t.Fatalf("plain folder wsflow = %d %s, want 201", res.status, res.body)
	}
	st := decodeState(t, res)
	if v, ok := keys.hasOverride(h.record(st.ID).WSKey, wsconfig.ItemWorkflowMode); !ok || v != "wsflow" {
		t.Fatalf("override = (%q, %v), want (\"wsflow\", true)", v, ok)
	}
	meta, ok := h.runner.SessionMeta(st.ID)
	if !ok || meta.WorkflowModeActive != "vanilla" || meta.WorkflowModeEffective != "vanilla" || meta.WorkflowModeOverride || !meta.WorkflowModeFallback || meta.WorkflowModeStale {
		t.Fatalf("plain folder SessionMeta = %+v (ok=%v)", meta, ok)
	}
}

func TestWorkflowModeTurnOneVanillaCaptureAndSiblingIsolation(t *testing.T) {
	t.Parallel()
	h, _ := newWorkflowModeCreateHarness(t, true)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")

	var mu sync.Mutex
	manualModes := map[string]wsflowmode.ModeID{}
	nativeAutoModes := map[string]wsflowmode.ModeID{}
	h.opts.LeadManualWithMode = func(_, _, key string, mode wsflowmode.ModeID) (string, error) {
		mu.Lock()
		manualModes[key] = mode
		mu.Unlock()
		return "MANUAL[" + string(mode) + "]", nil
	}
	h.opts.LeadNativeAutoAllowedToolsWithMode = func(_, _, key string, _ Record, mode wsflowmode.ModeID, _ wsfs.ScratchBinding) ([]string, error) {
		mu.Lock()
		nativeAutoModes[key] = mode
		mu.Unlock()
		return []string{"mcp__ws__runtime_read"}, nil
	}
	h.start()

	van := h.lead(BackendClaude, LeadOptions{WorkflowMode: "vanilla"}).ID
	sib := h.lead(BackendClaude, LeadOptions{}).ID

	vanKey := h.record(van).WSKey
	sibKey := h.record(sib).WSKey

	h.send(van, "one")
	h.send(sib, "two")
	eventually(t, "both leads delivered first input", func() bool {
		return len(h.userInputs(h.holder(van))) == 1 && len(h.userInputs(h.holder(sib))) == 1
	})
	eventually(t, "both leads stamped", func() bool {
		return h.record(van).WorkflowModeApplied == "vanilla" && h.record(sib).WorkflowModeApplied == "wsflow"
	})

	mu.Lock()
	vanManual, sibManual := manualModes[vanKey], manualModes[sibKey]
	vanAutoRule, sibAutoRule := nativeAutoModes[vanKey], nativeAutoModes[sibKey]
	mu.Unlock()
	if vanManual != wsflowmode.ModeVanilla || sibManual != wsflowmode.ModeWSFlow {
		t.Fatalf("manual modes = vanilla:%q sibling:%q, want vanilla/wsflow", vanManual, sibManual)
	}
	if vanAutoRule != wsflowmode.ModeVanilla || sibAutoRule != wsflowmode.ModeWSFlow {
		t.Fatalf("native-auto modes = vanilla:%q sibling:%q, want vanilla/wsflow", vanAutoRule, sibAutoRule)
	}

	// Child spawned from vanilla lead inherits ParentWorkflowMode == vanilla.
	vanMeta, ok := h.runner.SessionMeta(van)
	if !ok || vanMeta.WorkflowModeActive != "vanilla" || !vanMeta.WorkflowModeOverride || vanMeta.WorkflowModeStale {
		t.Fatalf("launched vanilla SessionMeta = %+v (ok=%v)", vanMeta, ok)
	}
	sibMeta, ok := h.runner.SessionMeta(sib)
	if !ok || sibMeta.WorkflowModeActive != "wsflow" || sibMeta.WorkflowModeOverride || sibMeta.WorkflowModeStale {
		t.Fatalf("launched sibling SessionMeta = %+v (ok=%v)", sibMeta, ok)
	}

	vanRec := h.record(van)
	if got := routerLeadWorkflowMode(vanRec, workflowModeProjection{}); got != wsflowmode.ModeVanilla {
		t.Fatalf("routerLeadWorkflowMode(van) = %q, want vanilla", got)
	}
	child, err := h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		Root:               h.root,
		Prompt:             "work",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: van},
		PermissionLevel:    PermissionReadOnly,
		delegatedAuthority: true,
		parentWorkflowMode: routerLeadWorkflowMode(vanRec, workflowModeProjection{}),
	})
	if err != nil {
		t.Fatalf("Spawn worker child from vanilla lead: %v", err)
	}
	if got := h.record(child.ID).ParentWorkflowMode; got != wsflowmode.ModeVanilla {
		t.Fatalf("child ParentWorkflowMode = %q, want vanilla", got)
	}

	// Ensure native-auto tool hook also receives vanilla when configured.
	vanAuto := h.lead(BackendClaude, LeadOptions{
		WorkflowMode:     "vanilla",
		PermissionLevel:  PermissionWorkdirWrite,
		ApprovalStrategy: ApprovalStrategyNativeAuto,
		permissionUser:   true,
	}).ID
	vanAutoKey := h.record(vanAuto).WSKey
	h.send(vanAuto, "auto")
	eventually(t, "native-auto lead delivered input", func() bool {
		return len(h.userInputs(h.holder(vanAuto))) == 1
	})
	mu.Lock()
	gotAuto := nativeAutoModes[vanAutoKey]
	mu.Unlock()
	if gotAuto != wsflowmode.ModeVanilla {
		t.Fatalf("native-auto allowed tools mode = %q, want vanilla", gotAuto)
	}
}

func TestWorkflowModeCreateLeadRollback(t *testing.T) {
	t.Parallel()
	t.Run("fresh key deletes override key and session dir", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		h.start()
		var failedID string
		h.runner.SetLeadLabelInitializer(func(id, _ string, _ map[string]struct{}) (string, error) {
			failedID = id
			return "", errors.New("label store down")
		}, nil)

		if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WorkflowMode: "vanilla"}); err == nil {
			t.Fatal("expected CreateLead to fail")
		}
		deleted := keys.deleted()
		if len(deleted) != 1 {
			t.Fatalf("deletedKeys = %v, want 1 deleted fresh key", deleted)
		}
		if _, ok := keys.hasOverride(deleted[0], wsconfig.ItemWorkflowMode); ok {
			t.Fatal("override survived rollback on fresh key")
		}
		if failedID != "" {
			if _, err := os.Stat(wsdashboard.SessionDir(h.dir, failedID)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("session dir survived rollback: err=%v", err)
			}
		}
	})

	t.Run("preallocated key without prior override deletes override and preserves key", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		h.start()
		const preKey = "preallocated-lead-key-1"
		h.runner.SetLeadLabelInitializer(func(_, _ string, _ map[string]struct{}) (string, error) {
			return "", errors.New("label store down")
		}, nil)

		_, err := h.runner.create(LeadProfileClaude, h.root, &LeadOptions{
			WorkflowMode: "vanilla",
			migrationSeed: &migrationSeed{
				preallocatedKey: preKey,
				ensureLead:      true,
			},
		}, nil)
		if err == nil {
			t.Fatal("expected create to fail")
		}
		if len(keys.deleted()) != 0 {
			t.Fatalf("preallocated key was deleted: %v", keys.deleted())
		}
		if v, ok := keys.hasOverride(preKey, wsconfig.ItemWorkflowMode); ok {
			t.Fatalf("newly written override survived rollback: %q", v)
		}
	})

	t.Run("preallocated key with prior override restores prior value and preserves key", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		h.start()
		const preKey = "preallocated-lead-key-2"
		if err := keys.SetOverride(preKey, wsconfig.ItemWorkflowMode, "wsflow"); err != nil {
			t.Fatal(err)
		}
		h.runner.SetLeadLabelInitializer(func(_, _ string, _ map[string]struct{}) (string, error) {
			return "", errors.New("label store down")
		}, nil)

		_, err := h.runner.create(LeadProfileClaude, h.root, &LeadOptions{
			WorkflowMode: "vanilla",
			migrationSeed: &migrationSeed{
				preallocatedKey: preKey,
				ensureLead:      true,
			},
		}, nil)
		if err == nil {
			t.Fatal("expected create to fail")
		}
		if len(keys.deleted()) != 0 {
			t.Fatalf("preallocated key was deleted: %v", keys.deleted())
		}
		if v, ok := keys.hasOverride(preKey, wsconfig.ItemWorkflowMode); !ok || v != "wsflow" {
			t.Fatalf("prior override = (%q, %v), want (\"wsflow\", true)", v, ok)
		}
	})

	t.Run("SetOverride failure still deletes freshly minted key", func(t *testing.T) {
		h, keys := newWorkflowModeCreateHarness(t, true)
		keys.setErr = errors.New("override store unavailable")
		h.start()

		if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WorkflowMode: "vanilla"}); err == nil {
			t.Fatal("expected CreateLead to fail on SetOverride error")
		}
		if len(keys.deleted()) != 1 {
			t.Fatalf("deletedKeys = %v, want 1 deleted fresh key", keys.deleted())
		}
	})
}
