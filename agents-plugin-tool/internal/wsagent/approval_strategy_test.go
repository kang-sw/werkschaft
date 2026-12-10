package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func approvalStrategyJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatal(err)
	}
	return compact.String()
}

// approvalStrategyStore exercises the real file reader or SQLite hydration,
// including a new runner reopening the durable body after every write.
func approvalStrategyStore(t *testing.T, sqlite bool, body string) (*Runner, string, func() []byte, func() *Runner) {
	t.Helper()
	dir := t.TempDir()
	opts := Options{Backends: BuiltinBackendRegistrations()}
	if !sqlite {
		path := filepath.Join(dir, wsdashboard.SessionPermissionFileName)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { permissionSelections.Delete(dir) })
		read := func() []byte {
			t.Helper()
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}
		reopen := func() *Runner {
			permissionSelections.Delete(dir)
			return &Runner{opts: opts}
		}
		return reopen(), dir, read, reopen
	}
	store, _ := openCutoverTestMeta(t, t.TempDir())
	var members map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &members); err != nil {
		t.Fatal(err)
	}
	var level string
	if err := json.Unmarshal(members["permission_level"], &level); err != nil {
		t.Fatal(err)
	}
	if err := store.PutPermission(context.Background(), "lead", wsmeta.Permission{State: "valid", Level: level, Body: []byte(body)}); err != nil {
		t.Fatal(err)
	}
	load := func() *wsmeta.Snapshot {
		t.Helper()
		snap, err := store.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	read := func() []byte { return load().Permissions["lead"].Body }
	reopen := func() *Runner {
		r := &Runner{opts: opts}
		r.SetMeta(store, load())
		return r
	}
	return reopen(), dir, read, reopen
}

func approvalStrategyRecord() Record {
	return Record{ReplyID: "lead", Lead: true, Backend: BackendClaude, PermissionMode: "auto"}
}

func TestApprovalStrategyPersistence(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		name := "file"
		if sqlite {
			name = "sqlite"
		}
		t.Run(name, func(t *testing.T) {
			body := `{"permission_level":"workdir-write","approval_strategy":"native_auto","future":{"nested":[1,true,"keep"]}}`
			r, dir, read, reopen := approvalStrategyStore(t, sqlite, body)
			rec := approvalStrategyRecord()
			assertStored := func(want ApprovalStrategy, set bool) {
				t.Helper()
				level, explicit, strategy, strategySet, err := r.refreshPermissionSelectionStrategy(rec.ReplyID, dir)
				if err != nil || level != PermissionWorkdirWrite || !explicit || strategy != want || strategySet != set {
					t.Fatalf("selection = %q %v %q %v %v", level, explicit, strategy, strategySet, err)
				}
				var old struct {
					Level PermissionLevel `json:"permission_level"`
				}
				if err := json.Unmarshal(read(), &old); err != nil || old.Level != PermissionWorkdirWrite {
					t.Fatalf("old reader = %+v, %v", old, err)
				}
				var raw map[string]json.RawMessage
				if err := json.Unmarshal(read(), &raw); err != nil {
					t.Fatal(err)
				}
				if approvalStrategyJSON(t, raw["future"]) != `{"nested":[1,true,"keep"]}` {
					t.Fatalf("unknown sibling lost: %s", read())
				}
			}
			assertStored(ApprovalStrategyNativeAuto, true)
			if got := r.configuredLeadApprovalStrategy(rec, dir); got != ApprovalStrategyNativeAuto {
				t.Fatal(got)
			}
			// Existing level writers and grants writers retain unknown strategy bytes.
			if err := r.writePermissionSelection(rec.ReplyID, dir, PermissionWorkdirWrite); err != nil {
				t.Fatal(err)
			}
			r = reopen()
			assertStored(ApprovalStrategyNativeAuto, true)
			if err := r.writePermissionGrants(rec.ReplyID, dir, PermissionWorkdirWrite, capabilityGrants{}); err != nil {
				t.Fatal(err)
			}
			r = reopen()
			assertStored(ApprovalStrategyNativeAuto, true)
			if err := r.writePermissionSelectionStrategy(rec.ReplyID, dir, PermissionWorkdirWrite, strategyClear); err != nil {
				t.Fatal(err)
			}
			r = reopen()
			assertStored("", false)
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(read(), &raw)
			if _, ok := raw["approval_strategy"]; ok {
				t.Fatalf("opt-out wrote manual: %s", read())
			}
			if err := r.writePermissionSelectionStrategy(rec.ReplyID, dir, PermissionWorkdirWrite, strategySetNativeAuto); err != nil {
				t.Fatal(err)
			}
			r = reopen()
			assertStored(ApprovalStrategyNativeAuto, true)
		})
	}
}

func TestApprovalStrategyStoredValuesFailClosed(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		for _, value := range []string{`"native_auto"`, `"manual"`, `"future_auto"`, `null`, `42`, `{"future":true}`} {
			name := "file/"
			if sqlite {
				name = "sqlite/"
			}
			t.Run(name+value, func(t *testing.T) {
				body := `{"permission_level":"workdir-write","approval_strategy":` + value + `,"future":true}`
				r, dir, read, reopen := approvalStrategyStore(t, sqlite, body)
				rec := approvalStrategyRecord()
				want := ApprovalStrategyManual
				if value == `"native_auto"` {
					want = ApprovalStrategyNativeAuto
				}
				if got := r.configuredLeadApprovalStrategy(rec, dir); got != want {
					t.Fatalf("configured = %q, want %q", got, want)
				}
				if err := r.writePermissionGrants(rec.ReplyID, dir, PermissionWorkdirWrite, capabilityGrants{}); err != nil {
					t.Fatal(err)
				}
				r = reopen()
				_, _, stored, set, err := r.cachedPermissionSelectionStrategy(rec.ReplyID, dir)
				if err != nil || !set || stored != want {
					t.Fatalf("hydration = %q %v %v", stored, set, err)
				}
				var members map[string]json.RawMessage
				_ = json.Unmarshal(read(), &members)
				if approvalStrategyJSON(t, members["approval_strategy"]) != value || string(members["future"]) != "true" {
					t.Fatalf("unrelated rewrite lost raw values: %s", read())
				}
				for _, mode := range []string{"acceptEdits", "plan", ""} {
					rec.PermissionMode = mode
					if got := r.configuredLeadApprovalStrategy(rec, dir); got != ApprovalStrategyManual {
						t.Fatalf("mode %q = %q", mode, got)
					}
				}
				rec.PermissionMode = "auto"
				if err := r.writePermissionSelection(rec.ReplyID, dir, PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
				r = reopen()
				if got := r.configuredLeadApprovalStrategy(rec, dir); got != ApprovalStrategyManual {
					t.Fatalf("lowered = %q", got)
				}
			})
		}
	}
}

func TestApprovalStrategyLegacyInterpretation(t *testing.T) {
	t.Parallel()
	parent := ParentRef{ReplyID: "parent"}
	for _, tc := range []struct {
		name, mode, role string
		parent           *ParentRef
		want             ApprovalStrategy
	}{
		{"top-level", "auto", "", nil, ApprovalStrategyNativeAuto},
		{"empty-mode", "", "", nil, ApprovalStrategyManual},
		{"companion-auto", "auto", companionRoleWork, nil, ApprovalStrategyManual},
		{"companion-default", "default", companionRoleBody, nil, ApprovalStrategyManual},
		{"studio-auto", "auto", companionRoleRigStudio, nil, ApprovalStrategyManual},
		{"studio-default", "default", companionRoleRigStudio, nil, ApprovalStrategyManual},
		{"parented", "auto", "", &parent, ApprovalStrategyManual},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := approvalStrategyRecord()
			rec.PermissionMode, rec.CompanionRole, rec.Parent = tc.mode, tc.role, tc.parent
			if got := resolveLeadApprovalStrategy(rec, PermissionWorkdirWrite, true, "", false); got != tc.want {
				t.Fatalf("legacy = %q, want %q", got, tc.want)
			}
			r := &Runner{opts: Options{Backends: BuiltinBackendRegistrations()}}
			st := r.permissionState(closedState(rec), rec, t.TempDir())
			want := tc.want
			if want == ApprovalStrategyManual {
				want = ""
			}
			if st.ApprovalStrategy != want {
				t.Fatalf("closed projection = %q, want %q", st.ApprovalStrategy, want)
			}
		})
	}
}

func TestApprovalStrategyExecSets(t *testing.T) {
	t.Parallel()
	want := []string{"exec.shell", "exec.run", "exec.locked", "exec.write"}
	if !slices.Equal(NativeAutoExcludedExecTools, want) {
		t.Fatal(NativeAutoExcludedExecTools)
	}
	for _, tool := range append(slices.Clone(want), "exec.spawn", "exec.list", "exec.tail", "exec.stop", "call", "do", "fs.write") {
		if IsNativeAutoExcludedExec(tool) != slices.Contains(want, tool) || IsNativeAutoIndirectBlockedExec(tool) != (slices.Contains(want, tool) || tool == "exec.spawn") {
			t.Fatal(tool)
		}
	}
}

func TestApprovalStrategyCachedReadsTouchNoFiles(t *testing.T) {
	r, dir, _, _ := approvalStrategyStore(t, false, `{"permission_level":"workdir-write","approval_strategy":"native_auto"}`)
	rec := approvalStrategyRecord()
	if got := r.configuredLeadApprovalStrategy(rec, dir); got != ApprovalStrategyNativeAuto {
		t.Fatal(got)
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 200 {
		if got := r.configuredLeadApprovalStrategy(rec, dir); got != ApprovalStrategyNativeAuto {
			t.Fatal(got)
		}
	}
	if got := wsstate.FileIOCounters()["file_io_total"] - before; got != 0 {
		t.Fatalf("cached strategy reads made %d file operations", got)
	}
}

func approvalStrategyHarness(t *testing.T) *leadHarness {
	t.Helper()
	h := permissionHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.ApprovalCapabilities = BuiltinBackendRegistrations()[BackendClaude].ApprovalCapabilities
	h.opts.Backends[BackendClaude] = reg
	return h
}

func assertApprovalStrategyStatus(t *testing.T, err error, want int) {
	t.Helper()
	var re *requestError
	if !errors.As(err, &re) || re.status != want {
		t.Fatalf("error = %v, want status %d", err, want)
	}
}

func TestApprovalStrategyCapabilities(t *testing.T) {
	regs := BuiltinBackendRegistrations()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk, BackendPi} {
		cap := regs[backend].ApprovalCapabilities
		if cap.NativeClassification != (backend == BackendClaude) || cap.PendingApproval != (backend != BackendPi) || cap.RetryAfterDenial {
			t.Fatalf("%s capabilities = %+v", backend, cap)
		}
	}
	// Use complete registrations in this harness: partial test registrations
	// intentionally carry no capability promises.
	sh := newSupportHarness(t)
	for name, reg := range regs {
		sh.config.Backends[name] = reg
	}
	sh.restart()
	found := map[string]bool{}
	for _, harness := range sh.support.harnesses() {
		found[harness.Harness] = true
		if harness.ApprovalCapabilities != regs[harness.Harness].ApprovalCapabilities {
			t.Fatalf("support %s = %+v", harness.Harness, harness.ApprovalCapabilities)
		}
	}
	// Tracker support currently exposes the Claude support profile. Other
	// backend capabilities are checked directly above, without adding profiles.
	if !found[BackendClaude] {
		t.Fatal("support omitted Claude")
	}
	var nilRunner *Runner
	if nilRunner.supportsNativeClassification(BackendClaude) {
		t.Fatal("nil runner supports classification")
	}
}

func TestApprovalStrategyHTTPSelection(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t).start()
	res := h.route(localBrowser, http.MethodPost, "/agents/leads/permission", map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "workdir-write", "approval_strategy": "native_auto"})
	if res.status != http.StatusCreated {
		t.Fatalf("create: %d %s", res.status, res.body)
	}
	st := decodeState(t, res)
	if st.PermissionMode != "auto" || st.ApprovalStrategy != ApprovalStrategyNativeAuto || st.ApprovalStrategyEffective != "" {
		t.Fatalf("created: %+v", st)
	}
	path := "/agents/" + st.ID + "/settings/permission"
	for _, strategy := range []string{"manual", "native_auto"} {
		res = h.route(localBrowser, http.MethodPost, path, map[string]any{"permission_level": "workdir-write", "approval_strategy": strategy})
		if res.status != http.StatusOK {
			t.Fatalf("settings %s: %d %s", strategy, res.status, res.body)
		}
		st = decodeState(t, res)
		wantMode, wantStrategy := "acceptEdits", ApprovalStrategy("")
		if strategy == "native_auto" {
			wantMode, wantStrategy = "auto", ApprovalStrategyNativeAuto
		}
		if st.PermissionMode != wantMode || st.ApprovalStrategy != wantStrategy {
			t.Fatalf("settings: %+v", st)
		}
		if strategy == "manual" {
			raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, st.ID), wsdashboard.SessionPermissionFileName))
			if err != nil {
				t.Fatal(err)
			}
			var members map[string]json.RawMessage
			_ = json.Unmarshal(raw, &members)
			if _, ok := members["approval_strategy"]; ok {
				t.Fatalf("manual persisted: %s", raw)
			}
		}
	}
	for _, target := range []string{"/agents/leads", "/agents/" + st.ID + "/settings", "/agents"} {
		res := h.route(localBrowser, http.MethodPost, target, map[string]any{"root": h.root, "harness": BackendClaude, "approval_strategy": "native_auto"})
		if res.status != http.StatusBadRequest {
			t.Fatalf("legacy %s: %d %s", target, res.status, res.body)
		}
	}
	for _, strategy := range []any{"sidecar_auto", nil, "null", "future_auto", "", 42, true, map[string]any{}} {
		for _, target := range []string{path, "/agents/leads/permission"} {
			body := map[string]any{"permission_level": "workdir-write", "approval_strategy": strategy}
			if target != path {
				body["root"], body["harness"] = h.root, BackendClaude
			}
			res := h.route(localBrowser, http.MethodPost, target, body)
			if res.status != http.StatusBadRequest {
				t.Fatalf("invalid %v: %d %s", strategy, res.status, res.body)
			}
		}
	}
	for _, level := range []string{"read-only", "full"} {
		for _, target := range []string{path, "/agents/leads/permission"} {
			body := map[string]any{"permission_level": level, "permission_full_ack": true, "approval_strategy": "native_auto"}
			if target != path {
				body["root"], body["harness"] = h.root, BackendClaude
			}
			res := h.route(localBrowser, http.MethodPost, target, body)
			if res.status != http.StatusBadRequest {
				t.Fatalf("invalid level %s: %d %s", level, res.status, res.body)
			}
		}
	}
	_, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{ApprovalStrategy: ApprovalStrategyNativeAuto, permissionUser: true})
	assertApprovalStrategyStatus(t, err, http.StatusBadRequest)
	_, err = h.runner.CreateLead(BackendClaude, h.root, LeadOptions{ApprovalStrategy: ApprovalStrategyNativeAuto, PermissionLevel: PermissionWorkdirWrite})
	assertApprovalStrategyStatus(t, err, http.StatusForbidden)
	_, err = h.runner.CreateLead(BackendClaude, h.root, LeadOptions{ApprovalStrategy: ApprovalStrategyNativeAuto, CompanionRole: companionRoleWork, PermissionLevel: PermissionWorkdirWrite, permissionUser: true})
	assertApprovalStrategyStatus(t, err, http.StatusBadRequest)
}

func TestApprovalStrategyHTTPUnsupportedBackends(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendAgy, BackendCodex, BackendWerk} {
		t.Run(backend, func(t *testing.T) {
			h := approvalStrategyHarness(t)
			reg := BuiltinBackendRegistrations()[backend]
			// These requests never launch; keep the fixture free of CLI discovery.
			reg.Binary = nil
			reg.Backend = &fakeBackend{}
			h.opts.Backends[backend] = reg
			h.start()
			st := h.lead(backend, LeadOptions{})
			for _, target := range []string{"/agents/leads/permission", "/agents/" + st.ID + "/settings/permission"} {
				body := map[string]any{"permission_level": "workdir-write", "approval_strategy": "native_auto"}
				if target == "/agents/leads/permission" {
					body["harness"], body["root"] = backend, h.root
				}
				res := h.route(localBrowser, http.MethodPost, target, body)
				if res.status != http.StatusBadRequest {
					t.Fatalf("%s: %d %s", target, res.status, res.body)
				}
			}
		})
	}
}

func TestApprovalStrategyHTTPChildRefusal(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t).start()
	st := h.lead(BackendClaude, LeadOptions{})
	parent := h.lead(BackendClaude, LeadOptions{})
	c := h.runner.conv(st.ID)
	c.do(func() { c.update(func(rec *Record) { rec.Parent = &ParentRef{Kind: "agent", ReplyID: parent.ID} }) })
	res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "workdir-write", "approval_strategy": "native_auto"})
	if res.status != http.StatusForbidden {
		t.Fatalf("child: %d %s", res.status, res.body)
	}
}

func TestApprovalStrategyAgentAuthorization(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t).start()
	st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite, permissionUser: true})
	if st.PermissionMode != "acceptEdits" {
		t.Fatal(st.PermissionMode)
	}
	_, err := h.runner.SetPermissionSelection(st.ID, PermissionWorkdirWrite, ApprovalStrategyNativeAuto)
	assertApprovalStrategyStatus(t, err, http.StatusForbidden)
	_, err = h.runner.SetNativePermissionMode(st.ID, "auto")
	assertApprovalStrategyStatus(t, err, http.StatusForbidden)
	_, err = h.runner.SetPermissionSelection(st.ID, PermissionWorkdirWrite, ApprovalStrategySidecarAuto)
	assertApprovalStrategyStatus(t, err, http.StatusBadRequest)
	res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "workdir-write", "approval_strategy": "native_auto"})
	if res.status != http.StatusOK {
		t.Fatalf("user enable: %d %s", res.status, res.body)
	}
	if _, err := h.runner.SetNativePermissionMode(st.ID, "auto"); err != nil {
		t.Fatalf("agent mode keep: %v", err)
	}
	if _, err := h.runner.SetPermissionSelection(st.ID, PermissionWorkdirWrite, ApprovalStrategyNativeAuto); err != nil {
		t.Fatalf("agent strategy keep: %v", err)
	}
	got, err := h.runner.SetPermissionSelection(st.ID, PermissionWorkdirWrite, ApprovalStrategyManual)
	if err != nil || got.ApprovalStrategy != "" || got.PermissionMode != "acceptEdits" {
		t.Fatalf("agent drop: %+v %v", got, err)
	}
}

func TestApprovalStrategyTransitionsClearStoredSelection(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"workdir-write", "read-only", "full", "acceptEdits", "plan"} {
		t.Run(target, func(t *testing.T) {
			h := approvalStrategyHarness(t).start()
			st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite, ApprovalStrategy: ApprovalStrategyNativeAuto, permissionUser: true})
			var err error
			if target == "acceptEdits" || target == "plan" {
				_, err = h.runner.SetNativePermissionMode(st.ID, target)
			} else {
				_, err = h.runner.act(st.ID, func(c *conv) error { return c.setPermissionLevel(PermissionLevel(target), true, target == "full") })
			}
			if err != nil {
				t.Fatal(err)
			}
			dir := wsdashboard.SessionDir(h.dir, st.ID)
			_, _, strategy, set, err := h.runner.refreshPermissionSelectionStrategy(st.ID, dir)
			if err != nil || set || strategy != "" {
				t.Fatalf("stored = %q %v %v", strategy, set, err)
			}
			got := h.state(st.ID)
			if got.PermissionMode == "auto" || got.ApprovalStrategy != "" || got.ApprovalStrategyEffective != "" {
				t.Fatalf("transition: %+v", got)
			}
		})
	}
}

func TestApprovalStrategyEffectiveLaunchedInvariant(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t).start()
	st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite, permissionUser: true})
	h.send(st.ID, "hold the running turn")
	c := h.runner.conv(st.ID)
	c.do(func() {
		if c.proc == nil || !c.turn {
			t.Error("fixture did not reach a running turn")
		}
		if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyNativeAuto, true, false); err != nil {
			t.Error(err)
		}
		if !c.dirtyPermission || c.launchedNativeAuto || c.effectiveApprovalStrategy() != ApprovalStrategyManual {
			t.Error("enabling treated the old allowlist process as native auto")
		}
	})
	if got := h.state(st.ID); got.ApprovalStrategy != ApprovalStrategyNativeAuto || got.ApprovalStrategyEffective != "" {
		t.Errorf("pending relaunch: %+v", got)
	}
	// Simulate the future launch seam proving that the split allowlist was
	// installed. This leaf never makes that claim in production.
	c.do(func() {
		c.setStatus(func() { c.launchedNativeAuto = true; c.activeMode = "auto" })
		c.dirtyPermission = false
	})
	if got := h.state(st.ID); got.ApprovalStrategyEffective != ApprovalStrategyNativeAuto {
		t.Errorf("launched: %+v", got)
	}
	c.do(func() {
		c.setStatus(func() { c.activeMode = "plan" })
		if c.effectiveApprovalStrategy() != ApprovalStrategyManual {
			t.Error("mismatching active mode was effective")
		}
		c.setStatus(func() { c.activeMode = "" })
		if c.effectiveApprovalStrategy() != ApprovalStrategyNativeAuto {
			t.Error("pending active mode lost valid launch proof")
		}
		if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyManual, true, false); err != nil {
			t.Error(err)
		}
		if !c.dirtyPermission || !c.launchedNativeAuto || c.effectiveApprovalStrategy() != ApprovalStrategyManual {
			t.Error("disabling did not revoke effective auto immediately")
		}
	})
	if got := h.state(st.ID); got.ApprovalStrategyEffective != "" {
		t.Errorf("disabled: %+v", got)
	}
	if _, err := h.runner.Stop(st.ID); err != nil {
		t.Error(err)
	}
	c.do(func() {
		if c.launchedNativeAuto || c.effectiveApprovalStrategy() != ApprovalStrategyManual {
			t.Error("process clear retained launch proof")
		}
	})
}

func TestApprovalStrategyRelaunchAtTurnBoundary(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t).start()
	st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite, permissionUser: true})
	h.send(st.ID, "running")
	holder := h.holder(st.ID)
	res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "workdir-write", "approval_strategy": "native_auto"})
	if res.status != http.StatusOK {
		t.Errorf("enable: %d %s", res.status, res.body)
	}
	if got := h.state(st.ID); !got.Process || got.ApprovalStrategyEffective != "" {
		t.Errorf("active turn: %+v", got)
	}
	h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
	eventually(t, "old process stopped at the turn boundary", func() bool { return !h.state(st.ID).Process })
	if h.holders.opCount("stop") != 1 {
		t.Errorf("relaunch did not retire old process: %v", h.holders.opList())
	}
}

// Calls and reads stay on the owning conversation loop.
type approvalStrategyLiveProcess struct {
	Process
	modes  []string
	active string
}

func (p *approvalStrategyLiveProcess) SetPermissionMode(mode string) error {
	p.modes = append(p.modes, mode)
	p.active = mode
	return nil
}

func (p *approvalStrategyLiveProcess) activePermissionMode() string { return p.active }

func TestApprovalStrategyLiveModeGuard(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t).start()
	st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite, permissionUser: true})
	h.send(st.ID, "running")
	c := h.runner.conv(st.ID)
	c.do(func() {
		original := c.proc
		spy := &approvalStrategyLiveProcess{Process: original, active: "acceptEdits"}
		c.setStatus(func() { c.proc = spy })
		defer c.setStatus(func() { c.proc = original })
		if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyNativeAuto, true, false); err != nil {
			t.Error(err)
			return
		}
		if len(spy.modes) != 0 || !c.dirtyPermission {
			t.Error("enabled auto live on the old allowlist process")
		}
		c.setStatus(func() { c.launchedNativeAuto = true; c.activeMode = "auto" })
		c.dirtyPermission = false
		if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyManual, true, false); err != nil {
			t.Error(err)
			return
		}
		if !slices.Equal(spy.modes, []string{"acceptEdits"}) || !c.dirtyPermission {
			t.Error("live mode application cleared required allowlist relaunch")
		}
	})
}

func TestApprovalStrategyReattachRequiresRelaunch(t *testing.T) {
	t.Parallel()
	for _, explicit := range []bool{false, true} {
		name := "legacy"
		if explicit {
			name = "explicit"
		}
		t.Run(name, func(t *testing.T) {
			h := approvalStrategyHarness(t).start()
			opts := LeadOptions{}
			if explicit {
				opts = LeadOptions{PermissionLevel: PermissionWorkdirWrite, ApprovalStrategy: ApprovalStrategyNativeAuto, permissionUser: true}
			}
			st := h.lead(BackendClaude, opts)
			h.send(st.ID, "still running")
			holder := h.holder(st.ID)
			h.holders.out(holder, initLine("approval-strategy-session", "auto"))
			h.sync(st.ID, holder)
			h.restart()
			wait(t, "holder scan after reattach", h.runner.rejoined)
			h.sync(st.ID, holder)
			c := h.runner.conv(st.ID)
			c.do(func() {
				if c.proc == nil || c.launchedNativeAuto || !c.dirtyPermission {
					t.Errorf("attach = process %v, launched %v, dirty %v", c.proc != nil, c.launchedNativeAuto, c.dirtyPermission)
				}
				if c.effectiveApprovalStrategy() != ApprovalStrategyManual {
					t.Error("reattach trusted bare allowlist")
				}
				// An existing dirtyMode must not suppress launch reconciliation.
				c.dirtyPermission, c.dirtyMode = false, true
				c.reconcileLeadPermission()
				if !c.dirtyPermission {
					t.Error("dirtyMode suppressed launch reconciliation")
				}
			})
			if got := h.state(st.ID); got.ApprovalStrategy != ApprovalStrategyNativeAuto || got.ApprovalStrategyEffective != "" {
				t.Errorf("reattached: %+v", got)
			}
		})
	}
}

func TestApprovalStrategyColdParentChain(t *testing.T) {
	for _, kind := range []string{"lead", "multi-hop", "manual", "missing", "cycle", "readonly", "scoped", "closed"} {
		t.Run(kind, func(t *testing.T) {
			def := Profile{Backend: BackendClaude, Tools: []string{"Read"}}
			r := &Runner{opts: Options{Dir: t.TempDir(), Backends: BuiltinBackendRegistrations()}, fixedProfile: &ResolvedProfile{Name: "worker", Definition: def}}
			lead := approvalStrategyRecord()
			lead.Root = t.TempDir()
			lead.WSKey = "test-key"
			if kind == "manual" {
				lead.PermissionMode = "acceptEdits"
			}
			if kind == "closed" {
				lead.ClosedAt = "2026-12-10T00:00:00Z"
			}
			persist := func(rec Record, level PermissionLevel) {
				t.Helper()
				dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
				if err := writeRecord(dir, rec); err != nil {
					t.Fatal(err)
				}
				if err := r.writePermissionSelection(rec.ReplyID, dir, level); err != nil {
					t.Fatal(err)
				}
			}
			level := PermissionWorkdirWrite
			if kind == "readonly" {
				level = PermissionReadOnly
			}
			persist(lead, level)
			child := Record{WSKey: "test-key", ReplyID: "child", Backend: BackendClaude, Profile: "worker", Root: lead.Root, Parent: &ParentRef{ReplyID: lead.ReplyID}}
			if kind == "multi-hop" || kind == "cycle" || kind == "scoped" {
				middle := child
				middle.ReplyID = "middle"
				if kind == "cycle" {
					middle.Parent = &ParentRef{ReplyID: child.ReplyID}
				}
				persist(middle, PermissionWorkdirWrite)
				child.Parent = &ParentRef{ReplyID: middle.ReplyID}
				if kind == "scoped" {
					r.fixedProfile.Definition.Tools = []string{"Bash(git status)"}
				}
			}
			if kind == "cycle" {
				persist(child, PermissionWorkdirWrite)
			}
			if kind == "missing" {
				child.Parent = &ParentRef{ReplyID: "missing"}
			}
			want := ApprovalStrategyManual
			if kind == "lead" || kind == "multi-hop" {
				want = ApprovalStrategyNativeAuto
			}
			for _, refresh := range []bool{true, false} {
				got := r.derivedChildApprovalStrategyWithProfiles(child, def, PermissionWorkdirWrite, refresh, map[string]bool{})
				if got != want {
					t.Fatalf("refresh %v: got %s want %s", refresh, got, want)
				}
			}

			before := wsstate.FileIOCounters()["file_io_total"]
			for i := 0; i < 100; i++ {
				if got := r.derivedChildApprovalStrategyWithProfiles(child, def, PermissionWorkdirWrite, false, map[string]bool{}); got != want {
					t.Fatalf("cached strategy: %s want %s", got, want)
				}
			}
			if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
				t.Fatalf("100 cached checks performed %d file operations", delta)
			}
			if kind == "multi-hop" {
				persist(child, PermissionWorkdirWrite)
				live := &conv{r: r, rec: child, dir: wsdashboard.SessionDir(r.opts.Dir, child.ReplyID),
					proc: &approvalStrategyLiveProcess{}, activeMode: "auto", launchedNativeAuto: true, workerApprovalProfile: &def}
				before := wsstate.FileIOCounters()["file_io_total"]
				for i := 0; i < 100; i++ {
					if live.effectiveApprovalStrategy() != want {
						t.Fatal("live cold-parent strategy changed")
					}
				}
				if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
					t.Fatalf("100 live checks performed %d file operations", delta)
				}
				leadDir := wsdashboard.SessionDir(r.opts.Dir, lead.ReplyID)
				if err := r.writePermissionSelection(lead.ReplyID, leadDir, PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
				if live.effectiveApprovalStrategy() != ApprovalStrategyManual {
					t.Fatal("permission change was cached")
				}
				if err := r.writePermissionSelection(lead.ReplyID, leadDir, PermissionWorkdirWrite); err != nil {
					t.Fatal(err)
				}
				// A changed profile must remain cached for live checks and be
				// re-resolved at the explicit launch/config refresh boundary.
				r.fixedProfile.Definition.Tools = []string{"Bash(git status)"}
				if got := r.derivedChildApprovalStrategyWithProfiles(child, def, PermissionWorkdirWrite, false, map[string]bool{}); got != want {
					t.Fatal("live check resolved the profile again")
				}
				if got := r.derivedChildApprovalStrategyWithProfiles(child, def, PermissionWorkdirWrite, true, map[string]bool{}); got != ApprovalStrategyManual {
					t.Fatal("refresh retained old profile")
				}
				r.fixedProfile.Definition.Tools = []string{"Read"}
				r.invalidateColdApprovalParents()
				if got := r.derivedChildApprovalStrategyWithProfiles(child, def, PermissionWorkdirWrite, false, map[string]bool{}); got != want {
					t.Fatal("config invalidation retained old profile")
				}
				lead.ClosedAt = "2026-12-10T00:00:00Z"
				if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, lead.ReplyID), lead); err != nil {
					t.Fatal(err)
				}
				if got := r.derivedChildApprovalStrategyWithProfiles(child, def, PermissionWorkdirWrite, false, map[string]bool{}); got != ApprovalStrategyManual {
					t.Fatal("record mutation retained cold parent")
				}
			}
			if r.resident(lead.ReplyID) != nil {
				t.Fatal("cold lookup installed a conversation")
			}
		})
	}
}

func TestClaudeChildNativeAutoColdParentMCPRestart(t *testing.T) {
	h := nativeAutoLeadHarness(t)
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	reg := h.opts.Backends[BackendClaude]
	reg.WorkerCapable, reg.WorkerHTTPMCP, reg.WorkerAutoApprove = true, true, true
	reg.WorkerProfile = AgentWorkerProfile(BackendClaude)
	h.opts.Backends[BackendClaude] = reg
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "claude-small", BackendClaude, "high"); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	parent := Record{ReplyID: "coldlead", WSKey: "test-key", Root: h.root, Backend: BackendClaude, Lead: true, PermissionMode: "auto"}
	dir := wsdashboard.SessionDir(h.dir, parent.ReplyID)
	if err := writeRecord(dir, parent); err != nil {
		t.Fatal(err)
	}
	if err := h.runner.writePermissionSelection(parent.ReplyID, dir, PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	h.runner.loadClosed(parent)
	completeRecoveryWorker(t, h, BackendClaude, holder)
	h.idle(id)
	c := h.runner.conv(id)
	c.do(func() {
		c.update(func(rec *Record) { rec.Parent = &ParentRef{ReplyID: parent.ReplyID} })
		c.setStatus(func() { c.reattachedNativeAuto = true; c.launchedNativeAuto = true; c.activeMode = "auto" })
		if c.heldNativeAutoNeedsRelaunch() {
			t.Error("cold parent caused eligibility relaunch")
		}
		c.mcpStale = true
		if !c.restartIfDue() {
			t.Error("stale MCP restart failed")
		}
	})
	second := h.holder(id)
	if second == holder {
		t.Fatal("holder was not replaced")
	}
	h.holders.mu.Lock()
	args := slices.Clone(h.holders.holders[second].spec.Argv)
	h.holders.mu.Unlock()
	if mode, _ := flagValue(args, "--permission-mode"); mode != "auto" {
		t.Fatalf("restart args: %v", args)
	}
	if session, _ := flagValue(args, "--resume"); session != "claude-s1" {
		t.Fatalf("resume args: %v", args)
	}
	h.holders.out(second, initLine("claude-s1", "auto"))
	h.sync(id, second)
	c.do(func() {
		if c.proc == nil || !c.launchedNativeAuto || c.activeMode != "auto" {
			t.Error("auto init rejected on restart")
		}
	})
	if h.runner.resident(parent.ReplyID) != nil {
		t.Fatal("parent became resident")
	}
}

// Count the actual cold operations before the first live check. Both store
// configurations use daemon SQLite metadata; the durable case places the middle
// ancestor in the private durable table while the lead remains in shared metadata.
func TestApprovalStrategyColdParentLiveStoreCounts(t *testing.T) {
	for _, durable := range []bool{false, true} {
		name := "metadata"
		if durable {
			name = "durable-and-metadata"
		}
		t.Run(name, func(t *testing.T) {
			h := approvalStrategyHarness(t)
			h.opts.Mail = nil
			h.opts.WSMCP = nil
			reg := h.opts.Backends[BackendClaude]
			if durable {
				reg.ProcessKind = ProcessDurable
			}
			h.opts.Backends[BackendClaude] = reg
			writeStructured(t, filepath.Join(h.opts.Config.ConfigHome, "config.json"), map[string]string{
				ProfilePrefix + "cold-worker": `{"backend":"claude","tools":["Read"]}`,
			})
			r := NewRunner(h.opts)
			t.Cleanup(r.Close)
			store, snap := openCutoverTestMeta(t, t.TempDir())
			r.SetMeta(store, snap)
			// The lead uses the non-durable shared record table in both cases.
			lead := approvalStrategyRecord()
			lead.Root, lead.WSKey = h.root, "cold-lead-key"
			leadDir := wsdashboard.SessionDir(h.dir, lead.ReplyID)
			if err := r.persistSQLiteRecord(leadDir, lead); err != nil {
				t.Fatal(err)
			}
			middle := Record{ReplyID: "middle", WSKey: "cold-middle-key", Root: h.root, Backend: BackendClaude,
				Profile: "cold-worker", Parent: &ParentRef{Kind: ParentConversation, ReplyID: lead.ReplyID}}
			middleDir := wsdashboard.SessionDir(h.dir, middle.ReplyID)
			if err := r.persistAgentRecord(middleDir, middle); err != nil {
				t.Fatal(err)
			}
			child := middle
			child.ReplyID, child.WSKey = "leaf", "cold-leaf-key"
			child.Parent = &ParentRef{Kind: ParentConversation, ReplyID: middle.ReplyID}
			for _, rec := range []Record{lead, middle, child} {
				if err := r.writePermissionSelection(rec.ReplyID, wsdashboard.SessionDir(h.dir, rec.ReplyID), PermissionWorkdirWrite); err != nil {
					t.Fatal(err)
				}
			}
			rp, err := r.resolve("cold-worker", h.root)
			if err != nil {
				t.Fatal(err)
			}
			live := &conv{r: r, rec: child, dir: wsdashboard.SessionDir(h.dir, child.ReplyID),
				proc: &approvalStrategyLiveProcess{}, activeMode: "auto", launchedNativeAuto: true, workerApprovalProfile: &rp.Definition}
			var leadReads, middleReads, resolutions atomic.Int64
			r.coldApproval.onRead = func(id string) {
				switch id {
				case lead.ReplyID:
					leadReads.Add(1)
				case middle.ReplyID:
					middleReads.Add(1)
				default:
					t.Errorf("unexpected ancestor %s", id)
				}
			}
			r.coldApproval.onResolve = func(id string) {
				if id != middle.ReplyID {
					t.Errorf("unexpected profile resolution %s", id)
				}
				resolutions.Add(1)
			}
			check := func(want ApprovalStrategy) {
				t.Helper()
				if got := live.effectiveApprovalStrategy(); got != want {
					t.Fatalf("strategy = %s want %s", got, want)
				}
			}
			counts := func(wantLead, wantMiddle, wantResolve int64) {
				t.Helper()
				if a, b, c := leadReads.Load(), middleReads.Load(), resolutions.Load(); a != wantLead || b != wantMiddle || c != wantResolve {
					t.Fatalf("cold operations lead=%d middle=%d profiles=%d want %d/%d/%d", a, b, c, wantLead, wantMiddle, wantResolve)
				}
			}
			check(ApprovalStrategyNativeAuto)
			counts(1, 1, 1)
			for i := 0; i < 100; i++ {
				check(ApprovalStrategyNativeAuto)
			}
			counts(1, 1, 1)
			var reloads int
			r.opts.LoadProviderConfig = func(wsconfig.Options) error { reloads++; return nil }
			r.reloadProviderConfig()
			if reloads != 1 {
				t.Fatal("provider reload hook did not execute")
			}
			check(ApprovalStrategyNativeAuto)
			counts(2, 2, 2)
			for i := 0; i < 100; i++ {
				check(ApprovalStrategyNativeAuto)
			}
			counts(2, 2, 2)

			// Use the actual parked wake path to install the parent conversation.
			// No launched profile is trusted on a newly hydrated parent, so the old
			// cold profile must no longer supply native-auto eligibility.
			r.loadParked(middle)
			parent := r.unpark(middle.ReplyID)
			if parent == nil || r.resident(middle.ReplyID) != parent {
				t.Fatal("parent wake did not install resident conversation")
			}
			parent.do(func() {})
			check(ApprovalStrategyManual)
			counts(2, 2, 2)
			// Install the running profile ceiling as the launch path does.
			parent.do(func() { parent.mu.Lock(); parent.workerApprovalProfile = &rp.Definition; parent.mu.Unlock() })
			for i := 0; i < 100; i++ {
				check(ApprovalStrategyNativeAuto)
			}
			counts(2, 2, 2)
			r.coldApproval.mu.Lock()
			_, retained := r.coldApproval.entries[middle.ReplyID]
			r.coldApproval.mu.Unlock()
			if retained {
				t.Fatal("resident parent retained stale cold inputs")
			}
		})
	}
}
