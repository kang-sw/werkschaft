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
	env := newSwitchTestEnv(t, nil)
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
			selector, _, _, _ := wsconfig.CompanionWorkSelection(src.opts)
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
				raw = `{"model":"after","permission_level":"read-only","approval_strategy":"native_auto","computer_use_access":true}`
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
			after := env.diskRecord(st.ID)
			if after.Model != before.Model || after.Effort != before.Effort || after.ComputerUseAccess != before.ComputerUseAccess || after.DashboardControlAccess != before.DashboardControlAccess {
				t.Fatalf("failed choice mutated record: before=%+v after=%+v", before, after)
			}
			current, _, _, _ := wsconfig.CompanionWorkSelection(src.opts)
			if current != selector {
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

func TestCompanionChoiceUnrepresentableDefaultPreservesSelection(t *testing.T) {
	for _, action := range []string{"settings", "harness"} {
		t.Run(action, func(t *testing.T) {
			env, st, _ := newChoiceTest(t)
			if _, err := env.runner.SetSettings(st.ID, ptr("before"), nil); err != nil {
				t.Fatal(err)
			}
			raw := `{"model":""}`
			if action == "harness" {
				raw = `{"harness":"codex"}`
			}
			w := choicePost(t, env, st.ID, action, raw)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "choose a model or the auto preset") {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			assertChoice(t, env, "before", "low")
			rec := env.diskRecord(st.ID)
			if rec.Backend != BackendClaude || rec.Model != "before" {
				t.Fatalf("rejection mutated source: %+v", rec)
			}
		})
	}
}
