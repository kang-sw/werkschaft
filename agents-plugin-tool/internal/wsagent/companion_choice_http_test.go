package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	support.binarySeen = binaryGeneration.Load()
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

func choiceColdFixture(t *testing.T, listing *choiceListing) (*switchTestEnv, State, *choiceTestSource) {
	t.Helper()
	return newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
		for _, harness := range []string{BackendClaude, BackendCodex} {
			reg := regs[harness]
			reg.Backend = &choiceColdBackend{switchTestBackend: reg.Backend.(*switchTestBackend), listing: listing}
			regs[harness] = reg
		}
	})
}

func TestCompanionChoiceColdLegacyEfforts(t *testing.T) {
	for _, tc := range []struct {
		name, action, raw, profile, model, effort, harness string
		empty                                              bool
	}{
		{"settings_clear", "settings", "{\"model\":\"\"}", "", "", "low", BackendClaude, false},
		{"settings_clear_explicit_profile", "settings", "{\"model\":\"\"}", "profile-model", "", "low", BackendClaude, false},
		{"permission_clear", "settings/permission", "{\"model\":\"\",\"permission_level\":\"workdir-write\"}", "profile-model", "", "low", BackendClaude, false},
		{"effort_only_empty", "settings", "{\"effort\":\"high\"}", "profile-model", "", "high", BackendClaude, true},
		{"permission_effort_only", "settings/permission", "{\"effort\":\"high\",\"permission_level\":\"workdir-write\"}", "profile-model", "", "high", BackendClaude, true},
		{"harness_default", "harness", "{\"harness\":\"codex\"}", "", "", "high", BackendCodex, false},
		{"harness_concrete", "harness", "{\"harness\":\"codex\"}", "profile-model", "profile-model", "high", BackendCodex, false},
		{"strict", "companion-choice", "{\"harness\":\"claude\",\"model\":\"\",\"effort\":\"high\"}", "profile-model", "", "high", BackendClaude, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := &choiceListing{efforts: []string{"low", "high"}}
			env, st, src := choiceColdFixture(t, listing)
			setChoiceProfileDefault(t, env, tc.harness, tc.profile, "high")
			if tc.empty {
				if _, err := env.runner.SetSettings(st.ID, ptr(""), ptr("")); err != nil {
					t.Fatal(err)
				}
			}
			support := env.runner.companionChoices.Load()
			delete(support.cache, tc.harness)
			w := choicePost(t, env, st.ID, tc.action, tc.raw)
			if w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if listing.calls.Load() != 1 {
				t.Fatalf("listings=%d", listing.calls.Load())
			}
			assertChoice(t, env, tc.model, tc.effort)
			rec := env.diskRecord(st.ID)
			if rec.Model != tc.model || rec.Effort != tc.effort || rec.Backend != tc.harness {
				t.Fatalf("disk %+v", rec)
			}
			if tc.action == "settings/permission" {
				c := env.runner.resident(st.ID)
				level, _, err := env.runner.leadPermission(c.record(), c.dir)
				if err != nil || level != PermissionWorkdirWrite {
					t.Fatalf("permission %s %v", level, err)
				}
			}
			// A subsequent save uses the one capability result.
			w = choicePost(t, env, st.ID, "settings", "{\"effort\":\"low\"}")
			if w.Code != 200 || listing.calls.Load() != 1 {
				t.Fatalf("redundant discovery: %d calls=%d %s", w.Code, listing.calls.Load(), w.Body.String())
			}
			if src.saves == 0 {
				t.Fatal("no durable selection")
			}
		})
	}
}

func TestCompanionChoiceColdRefusalPreservesSelection(t *testing.T) {
	testCompanionChoiceColdRefusalPreservesSelection(t)
}

func TestCompanionChoiceColdRefusalNonzeroGeneration(t *testing.T) {
	InvalidateHarnessBinaries()
	if binaryGeneration.Load() == 0 {
		t.Fatal("expected nonzero binary generation")
	}
	testCompanionChoiceColdRefusalPreservesSelection(t)
}

func testCompanionChoiceColdRefusalPreservesSelection(t *testing.T) {
	t.Helper()
	for _, kind := range []string{"no_lister", "failed", "empty", "cached_failed", "cached_empty", "unsupported", "partial"} {
		t.Run(kind, func(t *testing.T) {
			listing := &choiceListing{}
			var env *switchTestEnv
			var st State
			var src *choiceTestSource
			if kind == "no_lister" {
				env, st, src = newChoiceTest(t)
			} else {
				env, st, src = choiceColdFixture(t, listing)
			}
			if _, err := env.runner.SetSettings(st.ID, ptr("prior"), ptr("low")); err != nil {
				t.Fatal(err)
			}
			before := env.diskRecord(st.ID)
			prior, priorChoice, active, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil {
				t.Fatal(err)
			}
			support := env.runner.companionChoices.Load()
			delete(support.cache, BackendClaude)
			switch kind {
			case "failed":
				listing.err = errors.New("failed")
			case "unsupported":
				listing.efforts = []string{"low"}
			case "partial":
				listing.efforts, listing.err = []string{"high"}, errors.New("partial result")
			case "cached_failed", "cached_empty":
				entry := cachedChoices{at: support.opts.Now(), slotContext: support.choiceContext(BackendClaude, env.runner.opts.Backends[BackendClaude].Backend), binaryGeneration: binaryGeneration.Load()}
				if kind == "cached_failed" {
					entry.err = "failed"
				}
				support.cache[BackendClaude] = entry
			}
			w := choicePost(t, env, st.ID, "settings", "{\"model\":\"after\",\"effort\":\"high\"}")
			if kind == "partial" {
				if w.Code != 200 {
					t.Fatalf("usable error discarded: %d %s", w.Code, w.Body.String())
				}
				assertChoice(t, env, "after", "high")
				return
			}
			if w.Code != 400 {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if kind != "unsupported" && !strings.Contains(w.Body.String(), "supported efforts unavailable; refresh this harness's model choices") {
				t.Fatal(w.Body.String())
			}
			after, afterChoice, afterActive, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil || after != prior || afterChoice != priorChoice || afterActive != active {
				t.Fatalf("selection changed: %v", err)
			}
			if rec := env.diskRecord(st.ID); rec.Model != before.Model || rec.Effort != before.Effort || rec.Backend != before.Backend {
				t.Fatalf("disk changed: %+v", rec)
			}
			want := int32(1)
			if strings.HasPrefix(kind, "cached") || kind == "no_lister" {
				want = 0
			}
			if listing.calls.Load() != want {
				t.Fatalf("listings=%d want=%d", listing.calls.Load(), want)
			}
		})
	}
}

func TestCompanionChoiceColdDeniedDoesNotDiscover(t *testing.T) {
	for _, kind := range []string{"native_auto", "invalid", "stale", "busy", "non_model", "ordinary", "preset", "provider", "unchanged", "unsupported"} {
		t.Run(kind, func(t *testing.T) {
			listing := &choiceListing{efforts: []string{"low", "high"}}
			env, st, src := choiceColdFixture(t, listing)
			delete(env.runner.companionChoices.Load().cache, BackendClaude)
			action, raw := "settings", "{\"model\":\"new\",\"effort\":\"high\"}"
			switch kind {
			case "native_auto":
				action, raw = "settings/permission", "{\"model\":\"new\",\"effort\":\"high\",\"permission_level\":\"workdir-write\",\"approval_strategy\":\"native_auto\"}"
			case "invalid":
				raw = "{\"model\":\"bad model\",\"effort\":\"high\"}"
			case "stale":
				src.id = "new-brain"
			case "busy":
				c := env.runner.resident(st.ID)
				c.do(func() { c.compacting = true })
				defer c.do(func() { c.compacting = false })
			case "non_model":
				raw = "{\"dashboard_control_access\":true}"
			case "ordinary":
				st = env.createLead(BackendClaude, LeadOptions{Model: "prior"})
			case "preset":
				action, raw = "companion-choice", "{\"preset\":\"auto\"}"
			case "provider":
				action, raw = "companion-choice", "{\"harness\":\"claude\",\"model\":\"new\",\"provider\":\"forbidden\",\"effort\":\"high\"}"
			case "unchanged":
				action, raw = "harness", "{\"harness\":\" claude \"}"
			case "unsupported":
				action, raw = "harness", "{\"harness\":\"missing-harness\"}"
			}
			w := choicePost(t, env, st.ID, action, raw)
			if kind == "native_auto" && w.Code != 403 {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if listing.calls.Load() != 0 {
				t.Fatalf("denied/unrelated intent discovered: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestCompanionChoiceHarnessLegacyNormalization(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want       string
		busy, closed, foreign bool
	}{
		{name: "empty", raw: "{\"harness\":\"\"}", want: "harness_unsupported"},
		{name: "missing", raw: "{}", want: "harness_unsupported"},
		{name: "unavailable", raw: "{\"harness\":\"missing-harness\"}", want: "harness_unsupported"},
		{name: "same", raw: "{\"harness\":\" claude \"}", want: "harness_unchanged"},
		{name: "busy_before_same", raw: "{\"harness\":\" claude \"}", busy: true, want: "conversation_busy"},
		{name: "closed_before_empty", raw: "{\"harness\":\"\"}", closed: true, want: "the conversation is closed"},
		{name: "foreign_before_empty", raw: "{\"harness\":\"\"}", foreign: true, want: "handed"},
		{name: "padded", raw: "{\"harness\":\" codex \"}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, st, src := newChoiceTest(t)
			before := env.diskRecord(st.ID)
			c := env.runner.resident(st.ID)
			c.do(func() {
				c.compacting = tc.busy
				c.setStatus(func() { c.closed = tc.closed })
				c.foreignRow.Store(tc.foreign)
			})
			defer c.do(func() { c.compacting = false; c.setStatus(func() { c.closed = false }); c.foreignRow.Store(false) })
			w := choicePost(t, env, st.ID, "harness", tc.raw)
			if tc.want == "" {
				if w.Code != 200 {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
				if rec := env.diskRecord(st.ID); rec.Backend != BackendCodex {
					t.Fatalf("%+v", rec)
				}
			} else {
				if w.Code == 200 || !strings.Contains(w.Body.String(), tc.want) {
					t.Fatalf("%d %s want %s", w.Code, w.Body.String(), tc.want)
				}
				if src.saves != 0 {
					t.Fatal("rejection saved choice")
				}
				rec := env.diskRecord(st.ID)
				if rec.Backend != before.Backend || rec.Model != before.Model || rec.Effort != before.Effort {
					t.Fatalf("changed %+v", rec)
				}
			}
		})
	}
}

type choiceSerializedSource struct {
	*choiceTestSource
	mu     sync.Mutex
	missed chan struct{}
}

func (s *choiceSerializedSource) WithCompanionWorkChoice(id string, apply func(func(string, *wsconfig.CompanionModelChoice) error) (State, error)) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.choiceTestSource.WithCompanionWorkChoice(id, apply)
	var miss *companionEffortMiss
	if s.missed != nil && errors.As(err, &miss) {
		select {
		case s.missed <- struct{}{}:
		default:
		}
	}
	return st, err
}

func TestCompanionChoiceColdRetryRevalidatesOutsideLocks(t *testing.T) {
	for _, kind := range []string{"success", "stale", "busy"} {
		t.Run(kind, func(t *testing.T) {
			listing := &choiceListing{efforts: []string{"low", "high"}}
			env, st, src := choiceColdFixture(t, listing)
			serialized := &choiceSerializedSource{choiceTestSource: src}
			env.runner.SetCompanionPromptSource(serialized)
			c := env.runner.resident(st.ID)
			before := env.diskRecord(st.ID)
			delete(env.runner.companionChoices.Load().cache, BackendClaude)
			var lockHeld bool
			listing.before = func(ctx context.Context) {
				if !serialized.mu.TryLock() {
					lockHeld = true
					return
				}
				serialized.mu.Unlock()
				// A round trip through the conversation must work during discovery.
				done := make(chan struct{})
				go func() {
					c.do(func() {
						switch kind {
						case "stale":
							src.id = "new-brain"
						case "busy":
							c.compacting = true
						}
					})
					close(done)
				}()
				select {
				case <-done:
				case <-ctx.Done():
				}
			}
			req := httptest.NewRequest(http.MethodPost, RoutePrefix+"/"+st.ID+"/settings", strings.NewReader("{\"model\":\"after\",\"effort\":\"high\"}"))
			ctx, cancel := context.WithDeadline(req.Context(), wstestutil.Deadline(t, 0))
			defer cancel()
			req = req.WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			env.runner.Handler().ServeHTTP(w, req)
			defer c.do(func() { c.compacting = false })
			if lockHeld {
				t.Fatal("lifecycle lock held during discovery")
			}
			if listing.calls.Load() != 1 {
				t.Fatalf("listings=%d HTTP %d %s", listing.calls.Load(), w.Code, w.Body.String())
			}
			if kind == "success" {
				if w.Code != 200 {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
				assertChoice(t, env, "after", "high")
			} else {
				if w.Code != 409 {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
				rec := env.diskRecord(st.ID)
				if src.saves != 0 || rec.Model != before.Model || rec.Effort != before.Effort {
					t.Fatal("failed revalidation mutated selection")
				}
			}
		})
	}
}

func TestCompanionChoiceColdHarnessAuthority(t *testing.T) {
	for _, user := range []bool{false, true} {
		for _, strict := range []bool{false, true} {
			t.Run(strings.Join([]string{map[bool]string{false: "automatic", true: "user"}[user], map[bool]string{false: "legacy", true: "strict"}[strict]}, "/"), func(t *testing.T) {
				listing := &choiceListing{efforts: []string{"high"}}
				env, st, src := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
					claude := regs[BackendClaude]
					claude.Permission = PermissionPolicy{LegacyDefault: PermissionReadOnly}
					regs[BackendClaude] = claude
					codex := regs[BackendCodex]
					codex.Permission = PermissionPolicy{LegacyDefault: PermissionFull}
					codex.Backend = &choiceColdBackend{switchTestBackend: codex.Backend.(*switchTestBackend), listing: listing}
					regs[BackendCodex] = codex
				})
				setChoiceProfileDefault(t, env, BackendCodex, "target", "high")
				delete(env.runner.companionChoices.Load().cache, BackendCodex)
				before := env.diskRecord(st.ID)
				var err error
				if strict {
					_, err = env.runner.setCompanionChoice(context.Background(), st.ID, companionChoiceRequest{Harness: ptr(BackendCodex), Model: ptr("target"), Effort: ptr("high")}, user)
				} else {
					_, err = env.runner.switchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}, user)
				}
				if user {
					if err != nil || listing.calls.Load() != 1 {
						t.Fatalf("user err=%v listings=%d", err, listing.calls.Load())
					}
					assertChoice(t, env, "target", "high")
				} else {
					var re *requestError
					if !errors.As(err, &re) || re.status != 403 || listing.calls.Load() != 0 {
						t.Fatalf("automatic err=%v listings=%d", err, listing.calls.Load())
					}
					if src.saves != 0 || env.diskRecord(st.ID).Backend != before.Backend {
						t.Fatal("denied intent mutated selection")
					}
				}
			})
		}
	}
}

func TestCompanionChoiceColdProviderSharesPickerFlight(t *testing.T) {
	for _, provider := range []string{"", "openrouter"} {
		t.Run(provider, func(t *testing.T) {
			listing := &choiceListing{models: []ModelChoice{{ID: "shared", Efforts: []string{"high"}}}, efforts: []string{"high"}, entered: make(chan struct{}), release: make(chan struct{})}
			backend := &choiceColdProvider{listing: listing}
			env, st, src := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
				backend.switchTestBackend = regs[BackendClaude].Backend.(*switchTestBackend)
				reg := regs[BackendWerk]
				reg.Backend, reg.ProcessKind = backend, ProcessExternal
				regs[BackendWerk] = reg
			})
			serialized := &choiceSerializedSource{choiceTestSource: src, missed: make(chan struct{}, 1)}
			env.runner.SetCompanionPromptSource(serialized)
			support := env.runner.companionChoices.Load()
			_, ready := support.pickerListing(BackendWerk, backend)
			if ready {
				t.Fatal("cold ordinary reader reported ready")
			}
			var release sync.Once
			defer release.Do(func() { close(listing.release) })
			wstestutil.WaitSignal(t, "ordinary provider listing started", listing.entered)
			done := make(chan struct{})
			var got State
			var err error
			go func() {
				got, err = env.runner.setCompanionChoice(context.Background(), st.ID, companionChoiceRequest{Harness: ptr(BackendWerk), Provider: ptr(provider), Model: ptr("shared"), Effort: ptr("high")}, true)
				close(done)
			}()
			wstestutil.WaitSignal(t, "Brain joined cold capability miss", serialized.missed)
			release.Do(func() { close(listing.release) })
			wstestutil.WaitSignal(t, "Brain provider choice finished", done)
			if err != nil || got.Provider != provider || got.Effort != "high" {
				t.Fatalf("state %+v err %v", got, err)
			}
			if listing.calls.Load() != 1 {
				t.Fatalf("parallel provider listing: %d", listing.calls.Load())
			}
			_, choice, active, err := wsconfig.CompanionWorkSelection(env.runner.opts.Config)
			if err != nil || !active || choice.Provider != provider {
				t.Fatalf("raw provider changed: %+v %v", choice, err)
			}
			if rec := env.diskRecord(st.ID); rec.Provider != provider {
				t.Fatalf("disk %+v", rec)
			}
		})
	}
}

func TestCompanionChoiceColdCanceledWait(t *testing.T) {
	for _, provider := range []bool{false, true} {
		t.Run(map[bool]string{false: "harness", true: "provider"}[provider], func(t *testing.T) {
			listing := &choiceListing{efforts: []string{"high"}, entered: make(chan struct{}), release: make(chan struct{})}
			backend := &choiceColdProvider{listing: listing}
			env, st, src := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
				if provider {
					backend.switchTestBackend = regs[BackendClaude].Backend.(*switchTestBackend)
					reg := regs[BackendWerk]
					reg.Backend, reg.ProcessKind = backend, ProcessExternal
					regs[BackendWerk] = reg
				} else {
					reg := regs[BackendClaude]
					reg.Backend = &choiceColdBackend{switchTestBackend: reg.Backend.(*switchTestBackend), listing: listing}
					regs[BackendClaude] = reg
				}
			})
			support := env.runner.companionChoices.Load()
			delete(support.cache, BackendClaude)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var release sync.Once
			defer release.Do(func() { close(listing.release) })
			done := make(chan struct{})
			var err error
			harness := BackendClaude
			if provider {
				harness = BackendWerk
			}
			go func() {
				_, err = env.runner.setCompanionChoice(ctx, st.ID, companionChoiceRequest{Harness: ptr(harness), Model: ptr("shared"), Effort: ptr("high")}, true)
				close(done)
			}()
			wstestutil.WaitSignal(t, "listing started", listing.entered)
			cancel()
			wstestutil.WaitSignal(t, "canceled request returned", done)
			if !errors.Is(err, context.Canceled) || src.saves != 0 {
				t.Fatalf("cancellation saved selection: %v", err)
			}
			// The outstanding ordinary flight remains the only listing.
			if provider {
				support.pickerListing(BackendWerk, backend)
			}
			if listing.calls.Load() != 1 {
				t.Fatalf("listings=%d", listing.calls.Load())
			}
			release.Do(func() { close(listing.release) })
			wstestutil.Wait(t, "listing released", func() (bool, string) {
				if provider {
					support.pickerMu.Lock()
					defer support.pickerMu.Unlock()
					return !support.pickerBusy[BackendWerk], "provider busy"
				}
				support.choicesMu.Lock()
				defer support.choicesMu.Unlock()
				return support.listings[BackendClaude] == nil, "harness busy"
			})
		})
	}
}

func TestCompanionChoiceColdRetryRechecksPermission(t *testing.T) {
	listing := &choiceListing{efforts: []string{"high"}}
	env, st, src := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendCodex]
		reg.Backend = &choiceColdBackend{switchTestBackend: reg.Backend.(*switchTestBackend), listing: listing}
		reg.PermissionLevels = []PermissionLevel{PermissionReadOnly}
		reg.Permission = PermissionPolicy{NativeModes: map[PermissionLevel]string{PermissionReadOnly: "read-only"}, LegacyDefault: PermissionReadOnly}
		regs[BackendCodex] = reg
	})
	setChoiceProfileDefault(t, env, BackendCodex, "target", "high")
	delete(env.runner.companionChoices.Load().cache, BackendCodex)
	c := env.runner.resident(st.ID)
	var permissionErr error
	listing.before = func(context.Context) {
		c.do(func() { permissionErr = c.setPermissionSelection(PermissionFull, "", true, true) })
	}
	w := choicePost(t, env, st.ID, "harness", "{\"harness\":\"codex\"}")
	if permissionErr != nil {
		t.Fatal(permissionErr)
	}
	if w.Code != 400 || !strings.Contains(w.Body.String(), "not supported on codex") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if listing.calls.Load() != 1 || src.saves != 0 {
		t.Fatalf("listings=%d saves=%d", listing.calls.Load(), src.saves)
	}
	if rec := env.diskRecord(st.ID); rec.Backend != BackendClaude || rec.Model != "sonnet" || rec.Effort != "low" {
		t.Fatalf("choice changed %+v", rec)
	}
}

func TestCompanionChoiceProviderWarmGenericHTTP(t *testing.T) {
	for _, provider := range []string{"", "openrouter"} {
		for _, current := range []string{"ready_supported", "ready_unsupported", "cold_supported", "cold_unavailable"} {
			t.Run(fmt.Sprintf("provider_%q/%s", provider, current), func(t *testing.T) {
				priorEffort := "low"
				if current == "ready_unsupported" || current == "cold_unavailable" {
					priorEffort = "high"
				}
				listing := &choiceListing{models: []ModelChoice{{ID: "shared", Efforts: []string{priorEffort}}}, efforts: []string{"low", "high"}}
				backend := &choiceColdProvider{listing: listing}
				env, st, src := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
					backend.switchTestBackend = regs[BackendClaude].Backend.(*switchTestBackend)
					reg := regs[BackendWerk]
					reg.Backend, reg.ProcessKind = backend, ProcessExternal
					regs[BackendWerk] = reg
				})
				if _, err := env.runner.SetSettings(st.ID, ptr("prior"), ptr("low")); err != nil {
					t.Fatal(err)
				}
				before := env.diskRecord(st.ID)
				selector, priorChoice, priorActive, err := wsconfig.CompanionWorkSelection(src.opts)
				if err != nil {
					t.Fatal(err)
				}
				support := env.runner.companionChoices.Load()
				support.RefreshChoices(BackendWerk)
				if listing.calls.Load() != 1 {
					t.Fatalf("generic warm calls=%d", listing.calls.Load())
				}
				backend.revision++
				switch current {
				case "cold_unavailable":
					listing.models, listing.efforts, listing.err = nil, nil, errors.New("provider listing unavailable")
				case "ready_unsupported":
					listing.models = []ModelChoice{{ID: "shared", Efforts: []string{"low"}}}
				default:
					listing.models = []ModelChoice{{ID: "shared", Efforts: []string{"high"}}}
				}
				if strings.HasPrefix(current, "ready") {
					support.waitPickerListing(context.Background(), BackendWerk, backend)
				}
				w := choicePost(t, env, st.ID, "companion-choice", fmt.Sprintf("{\"harness\":\"werk\",\"provider\":%q,\"model\":\"shared\",\"effort\":\"high\"}", provider))
				if listing.calls.Load() != 2 {
					t.Fatalf("expected one targeted provider attempt after generic warm, got %d", listing.calls.Load())
				}
				want := http.StatusOK
				if current == "ready_unsupported" || current == "cold_unavailable" {
					want = http.StatusBadRequest
				}
				if w.Code != want {
					t.Fatalf("%d %s, want %d", w.Code, w.Body.String(), want)
				}
				if want == http.StatusOK {
					var got State
					if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
						t.Fatal(err)
					}
					if got.Provider != provider || got.Model != "shared" || got.Effort != "high" {
						t.Fatalf("state %+v", got)
					}
					_, choice, active, err := wsconfig.CompanionWorkSelection(src.opts)
					if err != nil || !active || choice.Harness != BackendWerk || choice.Provider != provider || choice.Model != "shared" || choice.Effort != "high" {
						t.Fatalf("pair %+v %v", choice, err)
					}
					rec := env.diskRecord(st.ID)
					if rec.Backend != BackendWerk || rec.Provider != provider || rec.Model != "shared" || rec.Effort != "high" {
						t.Fatalf("disk %+v", rec)
					}
				} else {
					after, choice, active, err := wsconfig.CompanionWorkSelection(src.opts)
					if err != nil || after != selector || choice != priorChoice || active != priorActive {
						t.Fatalf("rejected choice changed pair: %+v %v", choice, err)
					}
					rec := env.diskRecord(st.ID)
					if rec.Backend != before.Backend || rec.Model != before.Model || rec.Effort != before.Effort || rec.Provider != before.Provider {
						t.Fatalf("rejected choice changed disk: %+v", rec)
					}
					if current == "cold_unavailable" && !strings.Contains(w.Body.String(), "supported efforts unavailable; refresh this harness's model choices") {
						t.Fatal(w.Body.String())
					}
				}
			})
		}
	}
}
