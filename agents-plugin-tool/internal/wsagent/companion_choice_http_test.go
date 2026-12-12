package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type choiceTestSource struct {
	entered chan struct{}
	release chan struct{}
	id      string
	opts    wsconfig.Options
	fail    bool
	saves   int
}

func (*choiceTestSource) BrainPromptHead(string) string        { return "" }
func (*choiceTestSource) BrainPromptHeadForLang(string) string { return "" }
func (s *choiceTestSource) WithCompanionWorkChoice(id string, apply func(func(string, *wsconfig.CompanionModelChoice) error) (State, error)) (State, error) {
	if id != s.id {
		return State{}, ErrCompanionChoiceStale
	}
	return apply(func(preset string, choice *wsconfig.CompanionModelChoice) error {
		if s.entered != nil {
			close(s.entered)
			<-s.release
		}
		if s.fail {
			return errors.New("choice save failed")
		}
		s.saves++
		return wsconfig.SaveCompanionWorkChoice(s.opts, preset, choice)
	})
}

func newChoiceTest(t *testing.T) (*switchTestEnv, State, *choiceTestSource) {
	t.Helper()
	return newChoiceTestWith(t, nil)
}

func newChoiceTestWith(t *testing.T, customize func(map[string]BackendRegistration)) (*switchTestEnv, State, *choiceTestSource) {
	t.Helper()
	env := newSwitchTestEnv(t, customize)
	st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, Model: "sonnet", Effort: "low"})
	src := &choiceTestSource{id: st.ID, opts: env.runner.opts.Config}
	env.runner.SetCompanionPromptSource(src)
	support := NewSupport(SupportOptions{Runner: env.runner, Dir: env.dir, DeferLoad: true})
	for _, h := range []string{BackendClaude, BackendCodex, BackendAgy} {
		support.cache[h] = cachedChoices{efforts: []string{"low", "high"},
			binaryGeneration: binaryGeneration.Load(), slotContext: support.choiceContext(h, env.runner.opts.Backends[h].Backend)}
	}
	return env, st, src
}

func choicePost(t *testing.T, env *switchTestEnv, id, action, raw string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, RoutePrefix+"/"+id+"/"+action, strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	env.runner.Handler().ServeHTTP(w, req)
	return w
}

func assertChoice(t *testing.T, env *switchTestEnv, model, effort string) {
	t.Helper()
	_, choice, active, err := wsconfig.CompanionWorkSelection(env.runner.opts.Config)
	if err != nil || !active || choice.Model != model || choice.Effort != effort {
		t.Fatalf("choice = %+v active=%v err=%v", choice, active, err)
	}
}

func TestCompanionChoiceSettingsDelegation(t *testing.T) {
	for _, action := range []string{"settings", "settings/permission", "companion-choice"} {
		t.Run(action, func(t *testing.T) {
			env, st, _ := newChoiceTest(t)
			raw := `{"model":"opus","effort":"high","computer_use_access":true,"dashboard_control_access":true}`
			if action == "settings/permission" {
				raw = `{"model":"opus","effort":"high","permission_level":"workdir-write","computer_use_access":true,"dashboard_control_access":true}`
			} else if action == "companion-choice" {
				raw = `{"harness":"claude","model":"opus","effort":"high"}`
			}
			w := choicePost(t, env, st.ID, action, raw)
			if w.Code != http.StatusOK {
				t.Fatalf("%d: %s", w.Code, w.Body.String())
			}
			var got State
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.CompanionRole != companionRoleWork || got.Model != "opus" || got.Effort != "high" {
				t.Fatalf("state = %+v", got)
			}
			if action != "companion-choice" && (!got.ComputerUseAccess || !got.DashboardControlAccess) {
				t.Fatalf("independent fields lost: %+v", got)
			}
			assertChoice(t, env, "opus", "high")
			got, err := env.runner.SetSettings(st.ID, nil, ptr("low"))
			if err != nil || got.Model != "opus" {
				t.Fatalf("SetSettings: %+v %v", got, err)
			}
			assertChoice(t, env, "opus", "low")
			read := httptest.NewRecorder()
			env.runner.Handler().ServeHTTP(read, httptest.NewRequest(http.MethodGet, RoutePrefix+"/"+st.ID, nil))
			if !bytes.Contains(read.Body.Bytes(), []byte(`"companion_role":"companion-work"`)) {
				t.Fatal(read.Body.String())
			}
		})
	}
}

func TestCompanionChoiceMixedFailurePreservesState(t *testing.T) {
	for _, kind := range []string{"effort", "save", "record", "permission", "busy", "ambiguous", "wrong_role", "stale"} {
		t.Run(kind, func(t *testing.T) {
			env, st, src := newChoiceTest(t)
			if _, err := env.runner.SetSettings(st.ID, ptr("before"), nil); err != nil {
				t.Fatal(err)
			}
			before := env.diskRecord(st.ID)
			selector, priorChoice, priorActive, loadErr := wsconfig.CompanionWorkSelection(src.opts)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			action, raw := "settings", `{"model":"after","effort":"high","computer_use_access":true,"dashboard_control_access":true}`
			status := http.StatusBadRequest
			switch kind {
			case "effort":
				raw = `{"model":"after","effort":"max","computer_use_access":true}`
			case "save":
				src.fail = true
				status = http.StatusInternalServerError
			case "record":
				c := env.runner.resident(st.ID)
				c.do(func() {
					c.onPersistRecord = func(rec Record) error {
						if rec.Model == "after" {
							return errors.New("record failed")
						}
						return nil
					}
				})
				status = http.StatusInternalServerError
			case "permission":
				action = "settings/permission"
				raw = `{"model":"after","permission_level":"workdir-write","approval_strategy":"native_auto","computer_use_access":true}`
				status = http.StatusForbidden
			case "busy":
				c := env.runner.resident(st.ID)
				c.do(func() { c.setStatus(func() { c.turn = true }) })
				t.Cleanup(func() { c.do(func() { c.setStatus(func() { c.turn = false }) }) })
				status = http.StatusConflict
			case "ambiguous":
				action = "companion-choice"
				raw = `{"preset":"auto","harness":"claude","model":"after"}`
			case "wrong_role":
				other := env.createLead(BackendClaude, LeadOptions{Model: "before"})
				st.ID = other.ID
				before = env.diskRecord(st.ID)
				action = "companion-choice"
				raw = `{"harness":"claude","model":"after"}`
			case "stale":
				src.id = "new-brain"
				status = http.StatusConflict
			}
			w := choicePost(t, env, st.ID, action, raw)
			if w.Code != status {
				t.Fatalf("status %d want %d: %s", w.Code, status, w.Body.String())
			}
			if kind == "permission" && !strings.Contains(w.Body.String(), "approval_strategy native_auto applies to top-level lead sessions only") {
				t.Fatal(w.Body.String())
			}
			after := env.diskRecord(st.ID)
			if after.Model != before.Model || after.Effort != before.Effort || after.ComputerUseAccess != before.ComputerUseAccess || after.DashboardControlAccess != before.DashboardControlAccess || after.PermissionMode != before.PermissionMode {
				t.Fatalf("failed choice mutated record: before=%+v after=%+v", before, after)
			}
			current, picked, active, loadErr := wsconfig.CompanionWorkSelection(src.opts)
			if loadErr != nil || current != selector || picked != priorChoice || active != priorActive {
				t.Fatalf("failed choice changed selector %q -> %q", selector, current)
			}
		})
	}
}

func TestCompanionChoiceOrdinaryAndLocalGates(t *testing.T) {
	env, brain, src := newChoiceTest(t)
	ordinary := env.createLead(BackendClaude, LeadOptions{Model: "sonnet"})
	w := choicePost(t, env, ordinary.ID, "settings", `{"model":"opus","effort":"whatever"}`)
	if w.Code != 200 || src.saves != 0 {
		t.Fatalf("ordinary semantics: %d %s saves=%d", w.Code, w.Body.String(), src.saves)
	}
	for _, auth := range []struct {
		local, own bool
		status     int
	}{{false, true, 404}, {true, false, 403}} {
		env.trustedFn = func(*http.Request) (bool, bool) { return auth.local, auth.own }
		w := choicePost(t, env, brain.ID, "companion-choice", `{"harness":"claude","model":"opus"}`)
		if w.Code != auth.status {
			t.Fatalf("gate %d: %s", w.Code, w.Body.String())
		}
	}
}

func TestCompanionChoicePresetAndHarnessDelegation(t *testing.T) {
	env, st, src := newChoiceTest(t)
	if _, err := env.runner.SetSettings(st.ID, ptr("before"), nil); err != nil {
		t.Fatal(err)
	}
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex, Model: "gpt-5", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	assertChoice(t, env, "gpt-5", "high")
	if err := env.runner.SwitchCompanionHarness(context.Background(), env.diskRecord(st.ID).WSKey, HarnessSwitchSpec{Backend: BackendClaude, Model: "opus", Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	assertChoice(t, env, "opus", "low")
	// Auto is legal even with a cold capability cache and no tier model.
	env.runner.companionChoices.Store(nil)
	w := choicePost(t, env, st.ID, "companion-choice", `{"preset":"auto"}`)
	if w.Code != 200 {
		t.Fatalf("auto: %d %s", w.Code, w.Body.String())
	}
	selector, _, active, err := wsconfig.CompanionWorkSelection(src.opts)
	if err != nil || selector != "auto" || active {
		t.Fatalf("preset: %q %v %v", selector, active, err)
	}
}

func TestCompanionChoiceBlockedSaveDoesNotPublish(t *testing.T) {
	env, st, src := newChoiceTest(t)
	src.entered, src.release, src.fail = make(chan struct{}), make(chan struct{}), true
	done := make(chan struct{})
	var writeErr error
	var release sync.Once
	t.Cleanup(func() {
		release.Do(func() { close(src.release) })
		wstestutil.WaitSignal(t, "choice writer stopped", done)
	})
	go func() { _, writeErr = env.runner.SetSettings(st.ID, ptr("pending"), nil); close(done) }()
	wstestutil.WaitSignal(t, "choice reached save", src.entered)
	current, err := env.runner.Get(st.ID)
	if err != nil || current.Model != st.Model || current.Effort != st.Effort {
		t.Fatalf("pending selection leaked: %+v %v", current, err)
	}
	release.Do(func() { close(src.release) })
	wstestutil.WaitSignal(t, "choice save rejected", done)
	if writeErr == nil {
		t.Fatal("expected failed save")
	}
	if got := env.diskRecord(st.ID); got.Model != st.Model {
		t.Fatalf("disk not restored: %+v", got)
	}
}

func TestCompanionChoiceCrossHarnessFailuresDoNotSave(t *testing.T) {
	for _, kind := range []string{"start", "record", "save"} {
		t.Run(kind, func(t *testing.T) {
			env, st, src := newChoiceTest(t)
			if _, err := env.runner.SetSettings(st.ID, ptr("before"), nil); err != nil {
				t.Fatal(err)
			}
			env.sendAndSettle(st.ID, "remember my first message", env.claude, "source-session")
			selector, old, _, _ := wsconfig.CompanionWorkSelection(src.opts)
			switch kind {
			case "start":
				env.codex.mu.Lock()
				env.codex.failStartAt = 1
				env.codex.mu.Unlock()
			case "record":
				c := env.runner.resident(st.ID)
				c.do(func() {
					c.onPersistRecord = func(rec Record) error {
						if rec.Backend == BackendCodex {
							return errors.New("target record failure")
						}
						return nil
					}
				})
			case "save":
				src.fail = true
			}
			err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex, Model: "target", Effort: "high"})
			if err == nil {
				t.Fatal("expected switch failure")
			}
			current, chosen, active, loadErr := wsconfig.CompanionWorkSelection(src.opts)
			if loadErr != nil || !active || current != selector || chosen != old {
				t.Fatalf("failed switch conferred choice: %q %+v %v %v", current, chosen, active, loadErr)
			}
			rec := env.diskRecord(st.ID)
			if rec.Backend != BackendClaude || rec.Model != "before" || rec.SessionID != "source-session" {
				t.Fatalf("source not restored: %+v", rec)
			}
			cur, err := env.runner.Get(st.ID)
			if err != nil || cur.Backend != BackendClaude || cur.Model != "before" {
				t.Fatalf("memory not restored: %+v %v", cur, err)
			}
		})
	}
}

func TestCompanionChoiceSaveFailureRestoresBothProcessKinds(t *testing.T) {
	for _, source := range []string{BackendClaude, BackendWerk} {
		t.Run(source, func(t *testing.T) {
			env, store, _ := newDurableSwitchEnv(t)
			st := env.createLead(source, LeadOptions{CompanionRole: companionRoleWork, Model: "before"})
			src := &choiceTestSource{id: st.ID, opts: env.runner.opts.Config}
			env.runner.SetCompanionPromptSource(src)
			if _, err := env.runner.SetSettings(st.ID, ptr("before"), nil); err != nil {
				t.Fatal(err)
			}
			src.fail = true
			target := BackendWerk
			if source == BackendWerk {
				target = BackendCodex
			}
			if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: target, Model: "after"}); err == nil {
				t.Fatal("expected config save failure")
			}
			common := switchCommonRecord(t, store, st.ID)
			private, hasPrivate := switchPrivateRecord(t, store, st.ID)
			if common.Backend != source || common.Model != "before" || hasPrivate != (source == BackendWerk) {
				t.Fatalf("source authority not restored: common=%+v private=%+v present=%v", common, private, hasPrivate)
			}
			if hasPrivate && (private.Backend != source || private.Model != "before") {
				t.Fatalf("bad private source: %+v", private)
			}
			assertChoice(t, env, "before", "")
		})
	}
}

func TestCompanionChoiceExplicitHarnessDefault(t *testing.T) {
	for _, action := range []string{"settings", "settings/permission", "companion-choice"} {
		t.Run(action, func(t *testing.T) {
			env, st, src := newChoiceTest(t)
			setChoiceProfileDefault(t, env, BackendClaude, "configured-model", "high")
			raw := `{"model":""}`
			if action == "settings/permission" {
				raw = `{"model":"","permission_level":"workdir-write"}`
			} else if action == "companion-choice" {
				raw = `{"harness":"claude","model":"","effort":"low"}`
			}
			w := choicePost(t, env, st.ID, action, raw)
			if w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			var got State
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Model != "" || got.Effort != "low" || got.CompanionRole != companionRoleWork {
				t.Fatalf("default response: %+v", got)
			}
			if action == "settings/permission" && (got.PermissionLevel != PermissionWorkdirWrite || got.PermissionSource != "explicit") {
				t.Fatalf("permission choice lost: %+v", got)
			}
			assertChoice(t, env, "", "low")
			rec := env.diskRecord(st.ID)
			if rec.Backend != BackendClaude || rec.Model != "" || rec.Effort != "low" || rec.Provider != "" {
				t.Fatalf("raw default not persisted: %+v", rec)
			}
			resolved := env.runner.ResolveCompanionWork(src.opts, "medium")
			if !resolved.Direct || !resolved.Available || resolved.Harness != BackendClaude || resolved.Model != "" || resolved.Effort != "low" || resolved.Configured != "" {
				t.Fatalf("default readback: %+v", resolved)
			}
			selector, before, active, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil || !active {
				t.Fatalf("saved default unavailable: %+v %v", before, err)
			}
			w = choicePost(t, env, st.ID, "settings", `{"effort":"unsupported"}`)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("unsupported default effort %d %s", w.Code, w.Body.String())
			}
			now, after, enabled, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil || now != selector || after != before || !enabled {
				t.Fatalf("refused effort changed default: %+v %v", after, err)
			}
			if rec := env.diskRecord(st.ID); rec.Model != "" || rec.Effort != "low" {
				t.Fatalf("refused effort changed record: %+v", rec)
			}
		})
	}
}

func setChoiceProfileDefault(t *testing.T, env *switchTestEnv, harness, model, effort string) {
	t.Helper()
	name := LeadProfileFor(harness, env.runner.opts.Backends)
	rp, err := env.runner.resolve(name, env.root)
	if err != nil {
		t.Fatal(err)
	}
	def := rp.Definition
	def.Model, def.Effort = model, effort
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(env.runner.opts.Config, nil, nil, nil)
	if err := resolver.SetStructured(ProfilePrefix+name, raw, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	resolved, err := env.runner.resolve(name, env.root)
	if err != nil || resolved.Definition.Model != model || resolved.Definition.Effort != effort {
		t.Fatalf("profile default fixture did not resolve: %+v %v", resolved, err)
	}
}

func TestCompanionChoiceHarnessProfileDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, model, effort string
		configured          bool
	}{
		{"concrete", "concrete-default", "high", true},
		{"harness_default_with_effort", "", "high", true},
		{"unconfigured_default", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, st, _ := newChoiceTest(t)
			if tc.configured {
				setChoiceProfileDefault(t, env, BackendCodex, tc.model, tc.effort)
			}
			w := choicePost(t, env, st.ID, "harness", `{"harness":"codex"}`)
			if w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			var got State
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			assertChoice(t, env, tc.model, tc.effort)
			rec := env.diskRecord(st.ID)
			if got.Backend != BackendCodex || got.Model != tc.model || got.Effort != tc.effort || rec.Backend != BackendCodex || rec.Model != tc.model || rec.Effort != tc.effort {
				t.Fatalf("actual target default not applied: state=%+v rec=%+v", got, rec)
			}
		})
	}
}

func TestCompanionChoiceExplicitCrossHarnessDefaultIsExact(t *testing.T) {
	env, st, _ := newChoiceTest(t)
	setChoiceProfileDefault(t, env, BackendCodex, "configured-model", "high")
	env.sendAndSettle(st.ID, "keep our history", env.claude, "source-default-test")
	w := choicePost(t, env, st.ID, "companion-choice", `{"harness":"codex","model":"","effort":"low"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	assertChoice(t, env, "", "low")
	rec := env.diskRecord(st.ID)
	if rec.Backend != BackendCodex || rec.Model != "" || rec.Effort != "low" || rec.Provider != "" {
		t.Fatalf("staged default replaced by profile: %+v", rec)
	}
	starts, _, _ := env.codex.snapshot()
	if len(starts) == 0 || starts[len(starts)-1].Model != "" || starts[len(starts)-1].Effort != "low" || starts[len(starts)-1].Provider != "" {
		t.Fatalf("staged default launch: %+v", starts)
	}
}

func TestCompanionChoiceBlankAndOmittedSettings(t *testing.T) {
	for _, brain := range []bool{true, false} {
		label := "ordinary"
		if brain {
			label = "brain"
		}
		t.Run(label, func(t *testing.T) {
			env, st, src := newChoiceTest(t)
			if _, err := env.runner.SetSettings(st.ID, ptr("chosen"), nil); err != nil {
				t.Fatal(err)
			}
			if !brain {
				st = env.createLead(BackendClaude, LeadOptions{Model: "ordinary", Effort: "low"})
			}
			old := env.diskRecord(st.ID)
			selector, choice, active, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil {
				t.Fatal(err)
			}
			saves := src.saves
			w := choicePost(t, env, st.ID, "settings", `{}`)
			if w.Code != http.StatusOK {
				t.Fatalf("blank settings %d %s", w.Code, w.Body.String())
			}
			// settings/permission always requires explicit common permission
			// intent, even when the rest is a valid generic settings payload.
			for _, raw := range []string{`{}`, `{"model":"after","effort":"high","computer_use_access":true,"dashboard_control_access":true}`} {
				w := choicePost(t, env, st.ID, "settings/permission", raw)
				if w.Code != http.StatusBadRequest {
					t.Fatalf("missing permission %d %s", w.Code, w.Body.String())
				}
			}
			rec := env.diskRecord(st.ID)
			if rec.Model != old.Model || rec.Effort != old.Effort || rec.ComputerUseAccess != old.ComputerUseAccess || rec.DashboardControlAccess != old.DashboardControlAccess {
				t.Fatalf("blank/rejected request mutated record: before=%+v after=%+v", old, rec)
			}
			now, picked, enabled, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil || now != selector || picked != choice || enabled != active || src.saves != saves {
				t.Fatalf("blank/rejected request changed global choice: %q %+v %v %v saves=%d", now, picked, enabled, err, src.saves)
			}
			w = choicePost(t, env, st.ID, "settings", `{"dashboard_control_access":true}`)
			if w.Code != http.StatusOK || !env.diskRecord(st.ID).DashboardControlAccess {
				t.Fatalf("independent settings %d %s", w.Code, w.Body.String())
			}
			now, picked, enabled, err = wsconfig.CompanionWorkSelection(src.opts)
			if err != nil || now != selector || picked != choice || enabled != active || src.saves != saves {
				t.Fatalf("non-model settings changed global choice: %q %+v %v %v", now, picked, enabled, err)
			}
		})
	}
}

func TestCompanionChoiceEffortOnlyDefaultBoundary(t *testing.T) {
	for _, brain := range []bool{true, false} {
		for _, concrete := range []bool{true, false} {
			label := "ordinary"
			if brain {
				label = "brain"
			}
			if concrete {
				label += "_concrete"
			} else {
				label += "_default"
			}
			t.Run(label, func(t *testing.T) {
				env, st, src := newChoiceTest(t)
				if _, err := env.runner.SetSettings(st.ID, ptr("prior-choice"), nil); err != nil {
					t.Fatal(err)
				}
				if !brain {
					model := ""
					if concrete {
						model = "ordinary"
					}
					st = env.createLead(BackendClaude, LeadOptions{Model: model, Effort: "low"})
				} else if !concrete {
					// A legacy auto Brain may have no concrete model yet.
					c := env.runner.resident(st.ID)
					var setupErr error
					c.do(func() { setupErr = c.update(func(rec *Record) { rec.Model = "" }) })
					if setupErr != nil {
						t.Fatal(setupErr)
					}
				}
				setChoiceProfileDefault(t, env, BackendClaude, "configured-model", "low")
				before := env.diskRecord(st.ID)
				selector, prior, active, err := wsconfig.CompanionWorkSelection(src.opts)
				if err != nil {
					t.Fatal(err)
				}
				saves := src.saves
				w := choicePost(t, env, st.ID, "settings", `{"effort":"high"}`)
				if w.Code != http.StatusOK {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
				var got State
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				rec := env.diskRecord(st.ID)
				if got.Model != before.Model || got.Effort != "high" || rec.Model != before.Model || rec.Effort != "high" {
					t.Fatalf("effort-only changed model: %+v", rec)
				}
				if brain {
					assertChoice(t, env, before.Model, "high")
				} else {
					now, got, enabled, err := wsconfig.CompanionWorkSelection(src.opts)
					if err != nil || now != selector || got != prior || enabled != active || src.saves != saves {
						t.Fatalf("ordinary effort changed global choice: %q %+v %v %v", now, got, enabled, err)
					}
				}
			})
		}
	}
}

// Block the actual target Start call without holding a conversation lock.
type choiceBlockingStartBackend struct {
	*switchTestBackend
	entered, release chan struct{}
	fail             bool
}

func (b *choiceBlockingStartBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	close(b.entered)
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if b.fail {
		return nil, errors.New("target start refused")
	}
	return b.switchTestBackend.Start(ctx, spec)
}

func TestCompanionChoicePendingSwitchReadback(t *testing.T) {
	for _, phase := range []string{"start", "save"} {
		for _, success := range []bool{false, true} {
			outcome := "failure"
			if success {
				outcome = "success"
			}
			t.Run(phase+"/"+outcome, func(t *testing.T) {
				entered, unblock, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var release sync.Once
				customize := func(regs map[string]BackendRegistration) {
					if phase == "start" {
						reg := regs[BackendCodex]
						reg.Backend = &choiceBlockingStartBackend{
							switchTestBackend: reg.Backend.(*switchTestBackend),
							entered:           entered, release: unblock, fail: !success,
						}
						regs[BackendCodex] = reg
					}
				}
				env, st, src := newChoiceTestWith(t, customize)
				if _, err := env.runner.SetSettings(st.ID, ptr("prior"), nil); err != nil {
					t.Fatal(err)
				}
				env.sendAndSettle(st.ID, "retain our conversation", env.claude, "source-pending")
				before := env.diskRecord(st.ID)
				selector, prior, active, err := wsconfig.CompanionWorkSelection(src.opts)
				if err != nil || !active {
					t.Fatalf("initial choice: %+v %v", prior, err)
				}
				if phase == "save" {
					src.entered, src.release, src.fail = entered, unblock, !success
				}
				var writeErr error
				t.Cleanup(func() {
					release.Do(func() { close(unblock) })
					wstestutil.WaitSignal(t, "switch writer stopped", done)
				})
				go func() {
					writeErr = env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex, Model: "next", Effort: "high"})
					close(done)
				}()
				wstestutil.WaitSignal(t, "switch reached "+phase, entered)
				// The internal target remains available to launch/admission while
				// GET and memory/list projections report the accepted selection.
				if rec := env.runner.resident(st.ID).record(); rec.Backend != BackendCodex || rec.Model != "next" {
					t.Fatalf("provisional target missing: %+v", rec)
				}
				assertSelection := func(got State, backend, model, effort string) {
					t.Helper()
					if got.Backend != backend || got.Model != model || got.Effort != effort {
						t.Fatalf("selection = %s/%s/%s, want %s/%s/%s", got.Backend, got.Model, got.Effort, backend, model, effort)
					}
				}
				read := httptest.NewRecorder()
				env.runner.Handler().ServeHTTP(read, httptest.NewRequest(http.MethodGet, RoutePrefix+"/"+st.ID, nil))
				if read.Code != http.StatusOK {
					t.Fatalf("pending GET: %d %s", read.Code, read.Body.String())
				}
				var pending State
				if err := json.Unmarshal(read.Body.Bytes(), &pending); err != nil {
					t.Fatal(err)
				}
				assertSelection(pending, before.Backend, before.Model, before.Effort)
				if pending.Profile != before.Profile || pending.Provider != before.Provider || pending.Tier != before.Tier || pending.TierBundle != before.TierBundle {
					t.Fatalf("pending selection metadata changed: %+v", pending)
				}
				assertSelection(env.runner.resident(st.ID).memoryState(), before.Backend, before.Model, before.Effort)
				current, picked, enabled, err := wsconfig.CompanionWorkSelection(src.opts)
				if err != nil || current != selector || picked != prior || !enabled {
					t.Fatalf("pending switch changed active config: %+v %v", picked, err)
				}
				release.Do(func() { close(unblock) })
				wstestutil.WaitSignal(t, "switch finished", done)
				after, err := env.runner.Get(st.ID)
				if err != nil || (writeErr == nil) != success {
					t.Fatalf("switch outcome: state=%+v err=%v switchErr=%v", after, err, writeErr)
				}
				if success {
					assertSelection(after, BackendCodex, "next", "high")
					assertChoice(t, env, "next", "high")
				} else {
					assertSelection(after, before.Backend, before.Model, before.Effort)
					current, picked, enabled, err := wsconfig.CompanionWorkSelection(src.opts)
					if err != nil || current != selector || picked != prior || !enabled {
						t.Fatalf("failed switch changed active config: %+v %v", picked, err)
					}
				}
				c := env.runner.resident(st.ID)
				c.mu.Lock()
				stillPending := c.pendingCompanionChoice != nil
				c.mu.Unlock()
				if stillPending {
					t.Fatal("finished switch retained a selection projection")
				}
				// A later independent edit must never read through the old copy.
				src.entered, src.release, src.fail = nil, nil, false
				if _, err := env.runner.SetSettings(st.ID, ptr("later"), nil); err != nil {
					t.Fatal(err)
				}
				later, err := env.runner.Get(st.ID)
				if err != nil || later.Model != "later" {
					t.Fatalf("stale pending projection: %+v %v", later, err)
				}
			})
		}
	}
}

func TestCompanionChoicePendingOrdinarySwitchUnchanged(t *testing.T) {
	entered, unblock, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendCodex]
		reg.Backend = &choiceBlockingStartBackend{
			switchTestBackend: reg.Backend.(*switchTestBackend), entered: entered, release: unblock,
		}
		regs[BackendCodex] = reg
	})
	st := env.createLead(BackendClaude, LeadOptions{Model: "prior", Effort: "low"})
	env.sendAndSettle(st.ID, "ordinary history", env.claude, "ordinary-source")
	var release sync.Once
	var writeErr error
	t.Cleanup(func() {
		release.Do(func() { close(unblock) })
		wstestutil.WaitSignal(t, "ordinary switch stopped", done)
	})
	go func() {
		writeErr = env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex, Model: "next", Effort: "high"})
		close(done)
	}()
	wstestutil.WaitSignal(t, "ordinary target starting", entered)
	got, err := env.runner.Get(st.ID)
	if err != nil || got.Backend != BackendCodex || got.Model != "next" || got.Effort != "high" {
		t.Fatalf("ordinary provisional read changed: %+v %v", got, err)
	}
	listed := false
	for _, got := range env.runner.List() {
		if got.ID == st.ID {
			listed = true
			if got.Backend != BackendCodex || got.Model != "next" || got.Effort != "high" {
				t.Fatalf("ordinary list read changed: %+v", got)
			}
		}
	}
	if !listed {
		t.Fatal("ordinary session missing from list")
	}
	release.Do(func() { close(unblock) })
	wstestutil.WaitSignal(t, "ordinary switch completed", done)
	if writeErr != nil {
		t.Fatal(writeErr)
	}
}
