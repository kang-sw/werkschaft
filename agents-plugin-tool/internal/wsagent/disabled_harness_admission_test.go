package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func disabledHarnessRefused(t *testing.T, err error, harness string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected disabled_harness refusal for %s", harness)
	}
	if !errors.Is(err, wsconfig.ErrDisabledHarness) {
		t.Fatalf("error %v does not wrap wsconfig.ErrDisabledHarness", err)
	}
	if !strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), `"`+harness+`"`) {
		t.Fatalf("error %q does not name disabled harness %s", err, harness)
	}
}

func disabledHarnessWriteRestrictedProfile(t *testing.T, root string) {
	t.Helper()
	writeStructured(t, filepath.Join(root, ".ws-workflow", "config.json"), map[string]string{
		ProfilePrefix + "restricted": `{"backend":"claude","model":"claude-opus-4-6","tools":["Read"],"ws_tools":["compact"]}`,
	})
}

func disabledHarnessSnapshot(env *switchTestEnv, id string) Record {
	env.t.Helper()
	return env.diskRecord(id)
}

// disabledHarnessSendAndSettle is sendAndSettle for tests with more than one
// conversation sharing a backend: it observes the send on whichever process
// actually increased its send count instead of assuming the latest process.
func disabledHarnessSendAndSettle(t *testing.T, env *switchTestEnv, id, text string, sid string) *wsCompactProc {
	t.Helper()
	_, _, beforeProcs := env.claude.snapshot()
	before := map[*wsCompactProc]int{}
	for _, p := range beforeProcs {
		sends, _ := p.sent()
		before[p] = len(sends)
	}
	if _, err := env.runner.Send(id, text); err != nil {
		t.Fatalf("Send(%s): %v", id, err)
	}
	var proc *wsCompactProc
	eventually(t, "backend proc send", func() bool {
		_, _, procs := env.claude.snapshot()
		for _, p := range procs {
			sends, _ := p.sent()
			if len(sends) > before[p] {
				proc = p
				return true
			}
		}
		return false
	})
	if sid != "" {
		proc.events <- Event{SessionID: sid}
	}
	proc.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "ack: " + text, Final: true}}
	proc.events <- Event{TurnEnd: true}
	eventually(t, "turn idle", func() bool {
		st, err := env.runner.Get(id)
		return err == nil && st.Status == StatusIdle && (sid == "" || env.diskRecord(id).SessionID == sid)
	})
	return proc
}

func TestDisabledHarnessAdmissionCreateLeadCreateAndExplicitPiAlias(t *testing.T) {
	env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
		pi := BuiltinBackendRegistrations()[BackendPiRPC]
		pi.Backend = &switchTestBackend{}
		regs[BackendPiRPC] = pi
	})
	cfg := env.runner.opts.Config
	disabledHarnessWriteRestrictedProfile(t, env.root)
	beforeProfile, err := ResolveProfile(cfg, env.root, "restricted", env.runner.opts.Backends)
	if err != nil {
		t.Fatal(err)
	}

	lead := env.createLead(BackendClaude, LeadOptions{Label: "disabled-lead"})
	worker, err := env.runner.Create("restricted", env.root)
	if err != nil {
		t.Fatalf("baseline Create(restricted): %v", err)
	}
	if lead.Backend != BackendClaude || worker.Backend != BackendClaude {
		t.Fatalf("baseline backends: lead=%+v worker=%+v", lead, worker)
	}
	beforeCount := len(env.runner.List())

	setDisabledHarnessPolicy(t, cfg, BackendClaude)
	_, err = env.runner.CreateLead(BackendClaude, env.root, LeadOptions{Label: "blocked-lead"})
	disabledHarnessRefused(t, err, BackendClaude)
	_, err = env.runner.Create("restricted", env.root)
	disabledHarnessRefused(t, err, BackendClaude)
	if got := len(env.runner.List()); got != beforeCount {
		t.Fatalf("refused creates changed conversation count from %d to %d", beforeCount, got)
	}
	for _, id := range []string{lead.ID, worker.ID} {
		st, err := env.runner.Get(id)
		if err != nil || st.Status == StatusClosed || st.Backend != BackendClaude {
			t.Fatalf("existing conversation %s changed while disabled: %+v, %v", id, st, err)
		}
	}

	clearDisabledHarnessPolicy(t, cfg)
	afterProfile, err := ResolveProfile(cfg, env.root, "restricted", env.runner.opts.Backends)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeProfile.Definition.Tools, afterProfile.Definition.Tools) ||
		!reflect.DeepEqual(beforeProfile.Definition.WSTools, afterProfile.Definition.WSTools) ||
		!reflect.DeepEqual(beforeProfile.Definition.Tools, []string{"Read"}) {
		t.Fatalf("restricted profile broadened across toggle: before=%+v after=%+v", beforeProfile.Definition, afterProfile.Definition)
	}
	if _, err := env.runner.CreateLead(BackendClaude, env.root, LeadOptions{Label: "restored-lead"}); err != nil {
		t.Fatalf("CreateLead after re-enable: %v", err)
	}
	if _, err := env.runner.Create("restricted", env.root); err != nil {
		t.Fatalf("Create after re-enable: %v", err)
	}

	// Fresh explicit pi expands to pi-rpc before the policy check.
	setDisabledHarnessPolicy(t, cfg, BackendPiRPC)
	_, err = env.runner.CreateLead(BackendPi, env.root, LeadOptions{})
	disabledHarnessRefused(t, err, BackendPiRPC)
	clearDisabledHarnessPolicy(t, cfg)
	piLead, err := env.runner.CreateLead(BackendPi, env.root, LeadOptions{Label: "pi-lead"})
	if err != nil || piLead.Backend != BackendPiRPC {
		t.Fatalf("explicit pi CreateLead after re-enable = %+v, %v", piLead, err)
	}
}

func TestDisabledHarnessTurnExistingLeadAndWorkerRefusesInputAndRestores(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	cfg := env.runner.opts.Config
	disabledHarnessWriteRestrictedProfile(t, env.root)
	lead := env.createLead(BackendClaude, LeadOptions{Label: "turn-lead"})
	worker, err := env.runner.Create("restricted", env.root)
	if err != nil {
		t.Fatalf("Create(restricted): %v", err)
	}
	disabledHarnessSendAndSettle(t, env, lead.ID, "before-lead", "claude-lead-sid")
	disabledHarnessSendAndSettle(t, env, worker.ID, "before-worker", "claude-worker-sid")
	beforeLead := disabledHarnessSnapshot(env, lead.ID)
	beforeWorker := disabledHarnessSnapshot(env, worker.ID)

	setDisabledHarnessPolicy(t, cfg, BackendClaude)
	for _, tc := range []struct {
		name   string
		id     string
		before Record
	}{
		{"lead", lead.ID, beforeLead},
		{"worker", worker.ID, beforeWorker},
	} {
		if _, err := env.runner.Send(tc.id, "blocked"); err == nil {
			t.Fatalf("%s Send while disabled succeeded", tc.name)
		} else {
			disabledHarnessRefused(t, err, BackendClaude)
		}
		called := false
		err := env.runner.PageInput(tc.id, func() bool {
			called = true
			return true
		})
		disabledHarnessRefused(t, err, BackendClaude)
		if called {
			t.Fatalf("%s PageInput invoked the write while disabled", tc.name)
		}
		after := disabledHarnessSnapshot(env, tc.id)
		if after.Sends != tc.before.Sends || after.SessionID != tc.before.SessionID || after.ClosedAt != tc.before.ClosedAt || after.Backend != BackendClaude {
			t.Fatalf("%s record changed by refused input: before=%+v after=%+v", tc.name, tc.before, after)
		}
	}

	_, err = env.runner.Deliver(worker.ID, Delivery{Text: "mail"})
	disabledHarnessRefused(t, err, BackendClaude)
	_, err = env.runner.Restart(lead.ID)
	disabledHarnessRefused(t, err, BackendClaude)
	disabledHarnessRefused(t, env.runner.DeliverMeetingTranscript(lead.ID, "meeting"), BackendClaude)
	c := env.runner.resident(lead.ID)
	if c == nil {
		t.Fatal("lead conversation is not resident")
	}
	var gen uint64
	c.do(func() { gen = c.alarmActivityGen })
	disabledHarnessRefused(t, env.runner.DeliverAlarmCheck(lead.ID, gen, "alarm"), BackendClaude)
	accepted, err := env.runner.DeliverCron(lead.ID, wsinbox.Cron{ID: "cron-disabled", Name: "check", At: "2026-12-18T09:00:00Z"}, "cron prompt")
	if accepted {
		t.Fatal("DeliverCron accepted a disabled harness prompt")
	}
	disabledHarnessRefused(t, err, BackendClaude)

	afterLead := disabledHarnessSnapshot(env, lead.ID)
	afterWorker := disabledHarnessSnapshot(env, worker.ID)
	if afterLead.Sends != beforeLead.Sends || afterLead.SessionID != beforeLead.SessionID ||
		afterWorker.Sends != beforeWorker.Sends || afterWorker.SessionID != beforeWorker.SessionID {
		t.Fatalf("refused direct delivery mutated records: lead %+v -> %+v, worker %+v -> %+v", beforeLead, afterLead, beforeWorker, afterWorker)
	}

	clearDisabledHarnessPolicy(t, cfg)
	disabledHarnessSendAndSettle(t, env, lead.ID, "after-lead", "")
	disabledHarnessSendAndSettle(t, env, worker.ID, "after-worker", "")
	restoredLead := disabledHarnessSnapshot(env, lead.ID)
	restoredWorker := disabledHarnessSnapshot(env, worker.ID)
	if restoredLead.SessionID != beforeLead.SessionID || restoredLead.Backend != BackendClaude ||
		restoredWorker.SessionID != beforeWorker.SessionID || restoredWorker.Backend != BackendClaude {
		t.Fatalf("re-enable did not restore stored sessions: lead %+v, worker %+v", restoredLead, restoredWorker)
	}
}

func TestDisabledHarnessWakeAndRestartPreserveStoredSessions(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	cfg := env.runner.opts.Config
	disabledHarnessWriteRestrictedProfile(t, env.root)
	lead := env.createLead(BackendClaude, LeadOptions{Label: "restart-lead"})
	worker, err := env.runner.Create("restricted", env.root)
	if err != nil {
		t.Fatalf("Create(restricted): %v", err)
	}
	disabledHarnessSendAndSettle(t, env, lead.ID, "before-lead", "claude-lead-sid")
	disabledHarnessSendAndSettle(t, env, worker.ID, "before-worker", "claude-worker-sid")
	beforeLead := disabledHarnessSnapshot(env, lead.ID)
	beforeWorker := disabledHarnessSnapshot(env, worker.ID)
	startsBefore, _, procsBefore := env.claude.snapshot()
	sendsBefore := make(map[*wsCompactProc]int, len(procsBefore))
	for _, p := range procsBefore {
		sends, _ := p.sent()
		sendsBefore[p] = len(sends)
	}

	setDisabledHarnessPolicy(t, cfg, BackendClaude)
	opts := env.runner.opts
	env.runner.Close()
	env.runner = NewRunner(opts)
	env.runner.Start(nil)
	t.Cleanup(env.runner.Close)

	for _, tc := range []struct {
		name string
		id   string
	}{
		{"lead", lead.ID},
		{"worker", worker.ID},
	} {
		st, err := env.runner.Get(tc.id)
		if err != nil || st.Status == StatusClosed || st.Backend != BackendClaude {
			t.Fatalf("%s after disabled restart = %+v, %v", tc.name, st, err)
		}
		if _, err := env.runner.Send(tc.id, "blocked"); err == nil {
			t.Fatalf("%s Send after disabled restart succeeded", tc.name)
		} else {
			disabledHarnessRefused(t, err, BackendClaude)
		}
		err = env.runner.PageInput(tc.id, func() bool { t.Fatalf("%s PageInput wrote after disabled restart", tc.name); return true })
		disabledHarnessRefused(t, err, BackendClaude)
	}
	_, err = env.runner.Restart(lead.ID)
	disabledHarnessRefused(t, err, BackendClaude)
	startsAfter, _, procsAfter := env.claude.snapshot()
	if len(startsAfter) != len(startsBefore) || len(procsAfter) != len(procsBefore) {
		t.Fatalf("disabled wake/restart changed backend starts/procs: starts %d -> %d, procs %d -> %d", len(startsBefore), len(startsAfter), len(procsBefore), len(procsAfter))
	}
	for _, p := range procsAfter {
		sends, _ := p.sent()
		beforeCount, known := sendsBefore[p]
		if !known || len(sends) != beforeCount {
			t.Fatalf("disabled wake/restart changed sends on process %d: before=%d (known=%v) after=%d %q", p.idx, beforeCount, known, len(sends), sends)
		}
	}
	afterLead := disabledHarnessSnapshot(env, lead.ID)
	afterWorker := disabledHarnessSnapshot(env, worker.ID)
	if afterLead.Backend != beforeLead.Backend || afterLead.SessionID != beforeLead.SessionID || afterLead.ClosedAt != beforeLead.ClosedAt ||
		afterWorker.Backend != beforeWorker.Backend || afterWorker.SessionID != beforeWorker.SessionID || afterWorker.ClosedAt != beforeWorker.ClosedAt {
		t.Fatalf("disabled restart mutated records: lead %+v -> %+v, worker %+v -> %+v", beforeLead, afterLead, beforeWorker, afterWorker)
	}

	clearDisabledHarnessPolicy(t, cfg)
	disabledHarnessSendAndSettle(t, env, lead.ID, "after-lead", "")
	disabledHarnessSendAndSettle(t, env, worker.ID, "after-worker", "")
	restoredLead := disabledHarnessSnapshot(env, lead.ID)
	restoredWorker := disabledHarnessSnapshot(env, worker.ID)
	if restoredLead.SessionID != beforeLead.SessionID || restoredLead.Backend != BackendClaude ||
		restoredWorker.SessionID != beforeWorker.SessionID || restoredWorker.Backend != BackendClaude {
		t.Fatalf("re-enable did not restore post-restart sessions: lead %+v, worker %+v", restoredLead, restoredWorker)
	}
}

func TestDisabledHarnessSwitchHarnessRefusesExplicitTargetsAndRestores(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	cfg := env.runner.opts.Config
	lead := env.createLead(BackendClaude, LeadOptions{Label: "switch-lead"})
	disabledHarnessSendAndSettle(t, env, lead.ID, "before", "claude-switch-sid")
	before := disabledHarnessSnapshot(env, lead.ID)

	setDisabledHarnessPolicy(t, cfg, BackendCodex+","+BackendPiRPC)
	ctx := context.Background()
	err := env.runner.SwitchHarness(ctx, lead.ID, HarnessSwitchSpec{Backend: BackendCodex})
	disabledHarnessRefused(t, err, BackendCodex)
	// Fresh explicit pi expands to pi-rpc before switch preflight and policy.
	err = env.runner.SwitchHarness(ctx, lead.ID, HarnessSwitchSpec{Backend: BackendPi})
	disabledHarnessRefused(t, err, BackendPiRPC)

	w := env.httpSwitch(lead.ID, HarnessSwitchSpec{Backend: BackendCodex}, true, true)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "disabled_harness") || !strings.Contains(w.Body.String(), `"codex"`) {
		t.Fatalf("disabled HTTP switch = %d %q, want 409 disabled_harness codex", w.Code, w.Body.String())
	}
	w = env.httpSwitch(lead.ID, HarnessSwitchSpec{Backend: BackendPi}, true, true)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "disabled_harness") || !strings.Contains(w.Body.String(), `"pi-rpc"`) {
		t.Fatalf("disabled HTTP pi switch = %d %q, want 409 disabled_harness pi-rpc", w.Code, w.Body.String())
	}
	after := disabledHarnessSnapshot(env, lead.ID)
	if after.Backend != before.Backend || after.SessionID != before.SessionID || after.ClosedAt != before.ClosedAt {
		t.Fatalf("refused switch mutated lead: before=%+v after=%+v", before, after)
	}

	clearDisabledHarnessPolicy(t, cfg)
	if err := env.runner.SwitchHarness(ctx, lead.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatalf("SwitchHarness after re-enable: %v", err)
	}
	switchedState, err := env.runner.Get(lead.ID)
	if err != nil || switchedState.ID != lead.ID || switchedState.Backend != BackendCodex {
		t.Fatalf("switched lead = %+v, %v, want same ID on codex", switchedState, err)
	}
}

func TestDisabledHarnessSwitchMiniBackendPreservesHistoryAndRestores(t *testing.T) {
	f := newMiniFixture(t)
	ctx := context.Background()
	lead := f.lead(t, BackendClaude)
	first := f.ensure(t, lead)
	p := f.send(t, lead, "mini-private", f.claude)
	settleMini(t, f.r, first.MiniReplyID, p, "mini answer")
	before := miniRecord(t, f.r, first.MiniReplyID)
	beforeState, err := f.manager.State(ctx, lead)
	if err != nil {
		t.Fatal(err)
	}
	ringDir := wslive.RingDir(wsdashboard.SessionDir(f.h.dir, first.MiniReplyID))
	wstestutil.Wait(t, "mini turn-end record persisted", func() (bool, string) {
		recs := chatRecords(t, ringDir)
		if len(recs) == 0 {
			return false, "no chat records"
		}
		last := recs[len(recs)-1]
		return last.Kind == wslive.RingTurn, fmt.Sprintf("records=%d last=%+v", len(recs), last)
	})
	beforeRing := miniRing(t, f, first.MiniReplyID)

	setDisabledHarnessPolicy(t, f.h.opts.Config, BackendCodex)
	if _, err := f.manager.SetHarness(ctx, lead, BackendCodex, "", "", ""); err == nil {
		t.Fatal("SetHarness to disabled codex succeeded")
	} else {
		disabledHarnessRefused(t, err, BackendCodex)
	}
	_, err = f.r.SwitchMiniBackend(ctx, first.MiniReplyID, HarnessSwitchSpec{Backend: BackendCodex})
	disabledHarnessRefused(t, err, BackendCodex)
	after := miniRecord(t, f.r, first.MiniReplyID)
	afterState, stateErr := f.manager.State(ctx, lead)
	if after.Backend != BackendClaude || after.ReplyID != first.MiniReplyID || afterState.MiniReplyID != beforeState.MiniReplyID || after.SessionID != before.SessionID || stateErr != nil || afterState != beforeState {
		t.Fatalf("refused mini switch mutated record: before=%+v/%+v after=%+v/%+v (%v)", before, beforeState, after, afterState, stateErr)
	}
	afterRing := miniRing(t, f, first.MiniReplyID)
	if afterRing != beforeRing || !strings.Contains(afterRing, "mini-private") || !strings.Contains(afterRing, "mini answer") {
		t.Fatalf("mini history changed while disabled: before=%q after=%q", beforeRing, afterRing)
	}

	setDisabledHarnessPolicy(t, f.h.opts.Config, BackendClaude)
	if _, err := f.manager.SetHarness(ctx, lead, "", "", "", ""); err == nil {
		t.Fatal("SetHarness reset to disabled claude succeeded")
	} else {
		disabledHarnessRefused(t, err, BackendClaude)
	}
	if _, err := f.manager.Ensure(ctx, lead); err == nil {
		t.Fatal("Ensure with disabled claude succeeded")
	} else {
		disabledHarnessRefused(t, err, BackendClaude)
	}
	if got := miniRing(t, f, first.MiniReplyID); !strings.Contains(got, "mini-private") {
		t.Fatal("failed Ensure lost mini history")
	}

	clearDisabledHarnessPolicy(t, f.h.opts.Config)
	restored, err := f.manager.Ensure(ctx, lead)
	if err != nil || restored.MiniReplyID != first.MiniReplyID || restored.Resolved.Harness != BackendClaude {
		t.Fatalf("Ensure after re-enable = %+v, %v", restored, err)
	}
	if got := miniRing(t, f, first.MiniReplyID); !strings.Contains(got, "mini-private") || !strings.Contains(got, "mini answer") {
		t.Fatalf("restored mini lost history: %q", got)
	}
}

func TestDisabledHarnessAdmissionCanonicalHTTP409Precedence(t *testing.T) {
	err := errors.Join(
		&requestError{status: http.StatusBadRequest, msg: "bad request"},
		fmt.Errorf("wrapped: %w: harness %q is disabled", wsconfig.ErrDisabledHarness, "claude"),
	)
	if !errors.Is(err, wsconfig.ErrDisabledHarness) {
		t.Fatalf("setup error does not wrap disabled harness: %v", err)
	}
	w := httptest.NewRecorder()
	writeAnswer(w, http.StatusOK, map[string]bool{"ok": true}, err)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "disabled_harness") {
		t.Fatalf("writeAnswer = %d %q, want 409 disabled_harness", w.Code, w.Body.String())
	}
}
